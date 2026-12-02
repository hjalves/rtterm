package main

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/user"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Register reply codes, as rttys.
const (
	regOK               = 0
	regErrProto         = 1
	regErrToken         = 2
	regErrIDConflicting = 4
)

type session struct {
	sid    string
	client net.Conn
	opened chan byte // the device's answer to termopen
	wmu    sync.Mutex
	once   sync.Once
}

// send writes one frame to the client; errors just end the session later.
func (s *session) send(typ byte, data []byte) error {
	b, err := encodeMsg(typ, data)
	if err != nil {
		return err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err = s.client.Write(b)
	return err
}

func (s *session) end(why string) {
	s.once.Do(func() {
		if why != "" {
			s.send(cliStatus, []byte(why))
		}
		s.client.Close()
	})
}

type device struct {
	info  *registerInfo
	addr  string
	since time.Time
	conn  net.Conn
	wmu   sync.Mutex

	mu       sync.Mutex
	sessions map[string]*session
	tcpConns map[string]*tcpConn
	ignored  map[byte]bool
}

func (d *device) write(typ byte, parts ...[]byte) error {
	b, err := encodeMsg(typ, parts...)
	if err != nil {
		return err
	}
	d.wmu.Lock()
	defer d.wmu.Unlock()
	d.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err = d.conn.Write(b)
	return err
}

func (d *device) session(sid string) *session {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessions[sid]
}

func (d *device) removeSession(sid string) {
	d.mu.Lock()
	delete(d.sessions, sid)
	d.mu.Unlock()
}

type server struct {
	token string
	mu    sync.Mutex
	devs  map[string]*device
}

func (srv *server) handleDevice(conn net.Conn) {
	addr := conn.RemoteAddr().String()
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	typ, data, err := readMsg(conn)
	if err != nil || typ != msgRegister {
		log.Printf("device %s: no register message (%v)", addr, err)
		return
	}
	ri, err := parseRegister(data)
	if err != nil {
		log.Printf("device %s: %v", addr, err)
		return
	}
	d := &device{info: ri, addr: addr, since: time.Now(), conn: conn,
		sessions: map[string]*session{}, tcpConns: map[string]*tcpConn{}, ignored: map[byte]bool{}}

	reject := func(code byte, msg string) {
		log.Printf("device '%s' from %s refused: %s", ri.id, addr, msg)
		d.write(msgRegister, []byte{code}, []byte(msg))
	}
	if ri.proto < minProto {
		reject(regErrProto, "unsupported protocol")
		return
	}
	if srv.token != "" && subtle.ConstantTimeCompare([]byte(ri.token), []byte(srv.token)) != 1 {
		reject(regErrToken, "invalid token")
		return
	}

	// A device that reconnects replaces its old connection (which may not
	// have timed out yet), instead of being refused as rttys does.
	srv.mu.Lock()
	old := srv.devs[ri.id]
	srv.devs[ri.id] = d
	srv.mu.Unlock()
	if old != nil {
		log.Printf("device '%s' reconnected from %s; dropping the old connection from %s", ri.id, addr, old.addr)
		old.conn.Close()
	}
	if err := d.write(msgRegister, []byte{regOK}); err != nil {
		return
	}
	log.Printf("device '%s' registered from %s (proto %d, heartbeat %ds)", ri.id, addr, ri.proto, ri.heartbeat)

	defer func() {
		srv.mu.Lock()
		if srv.devs[ri.id] == d {
			delete(srv.devs, ri.id)
		}
		srv.mu.Unlock()
		d.mu.Lock()
		ss, tcs := d.sessions, d.tcpConns
		d.sessions, d.tcpConns = map[string]*session{}, map[string]*tcpConn{}
		d.mu.Unlock()
		for _, s := range ss {
			s.end(fmt.Sprintf("Device %s disconnected.", ri.id))
		}
		for _, c := range tcs {
			c.end(fmt.Sprintf("Device %s disconnected.", ri.id))
		}
		log.Printf("device '%s' (%s) disconnected", ri.id, addr)
	}()

	for {
		// rtty sends a heartbeat every ri.heartbeat seconds
		conn.SetReadDeadline(time.Now().Add(time.Duration(ri.heartbeat*3+10) * time.Second))
		typ, data, err := readMsg(conn)
		if err != nil {
			if err != io.EOF {
				log.Printf("device '%s': %v", ri.id, err)
			}
			return
		}
		switch typ {
		case msgHeartbeat:
			if d.write(msgHeartbeat) != nil {
				return
			}
		case msgTermOpen, msgTermData, msgLogout:
			if len(data) < sidLen {
				log.Printf("device '%s': short %s message", ri.id, msgNames[typ])
				return
			}
			sid, rest := string(data[:sidLen]), data[sidLen:]
			s := d.session(sid)
			if s == nil {
				continue
			}
			switch typ {
			case msgTermOpen:
				code := byte(1)
				if len(rest) > 0 {
					code = rest[0]
				}
				select {
				case s.opened <- code:
				default:
				}
			case msgTermData:
				if s.send(cliData, rest) != nil {
					s.end("")
				}
				// acknowledge what reached the client: rtty pauses a
				// terminal after 4 KB without an acknowledgement
				var ack [2]byte
				binary.BigEndian.PutUint16(ack[:], uint16(len(rest)))
				if d.write(msgAck, []byte(sid), ack[:]) != nil {
					return
				}
			case msgLogout:
				d.removeSession(sid)
				s.end(fmt.Sprintf("Connection to %s closed.", ri.id))
			}
		case msgTCP:
			if err := d.handleTCPMsg(data); err != nil {
				log.Printf("device '%s': %v", ri.id, err)
				return
			}
		default:
			if !d.ignored[typ] {
				log.Printf("device '%s': ignoring %s messages (not supported)", ri.id, msgNames[typ])
				d.ignored[typ] = true
			}
		}
	}
}

func newSID() string {
	b := make([]byte, sidLen/2)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// handleClient serves one local client: "list" or "connect ID COLS ROWS".
func (srv *server) handleClient(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	conn.SetReadDeadline(time.Time{})
	f := strings.Fields(line)
	if len(f) == 0 {
		return
	}
	switch f[0] {
	case "list":
		srv.mu.Lock()
		var ds []*device
		for _, d := range srv.devs {
			ds = append(ds, d)
		}
		srv.mu.Unlock()
		sort.Slice(ds, func(i, j int) bool { return ds[i].info.id < ds[j].info.id })
		for _, d := range ds {
			d.mu.Lock()
			n := len(d.sessions)
			d.mu.Unlock()
			host, _, _ := net.SplitHostPort(d.addr)
			fmt.Fprintf(conn, "%s\t%s\t%s\t%s\t%d\n", d.info.id, host,
				d.since.Format("2006-01-02 15:04"), d.info.desc, n)
		}
	case "connect":
		if len(f) != 4 {
			return
		}
		cols, _ := strconv.Atoi(f[2])
		rows, _ := strconv.Atoi(f[3])
		srv.connect(conn, r, f[1], cols, rows)
	case "nc":
		if len(f) != 3 {
			return
		}
		srv.nc(conn, r, f[1], f[2])
	}
}

func (srv *server) connect(conn net.Conn, r *bufio.Reader, id string, cols, rows int) {
	s := &session{sid: newSID(), client: conn, opened: make(chan byte, 1)}
	srv.mu.Lock()
	d := srv.devs[id]
	srv.mu.Unlock()
	if d == nil {
		s.end(fmt.Sprintf("Device %s isn't connected.", id))
		return
	}
	d.mu.Lock()
	d.sessions[s.sid] = s
	d.mu.Unlock()
	defer d.removeSession(s.sid)

	if d.write(msgTermOpen, []byte(s.sid)) != nil {
		s.end("Couldn't reach the device.")
		return
	}
	select {
	case code := <-s.opened:
		if code != 0 {
			s.end(fmt.Sprintf("%s refused the terminal (busy, or no login program).", id))
			return
		}
	case <-time.After(10 * time.Second):
		s.end(fmt.Sprintf("%s didn't answer.", id))
		return
	}
	log.Printf("terminal opened on '%s' (session %s…)", id, s.sid[:8])
	winsize := func(c, rw int) {
		var b [4]byte
		binary.BigEndian.PutUint16(b[0:], uint16(c))
		binary.BigEndian.PutUint16(b[2:], uint16(rw))
		d.write(msgWinsize, []byte(s.sid), b[:])
	}
	if cols > 0 && rows > 0 {
		winsize(cols, rows)
	}
	for {
		typ, data, err := readMsg(r)
		if err != nil {
			break
		}
		switch typ {
		case cliData:
			if d.write(msgTermData, []byte(s.sid), data) != nil {
				s.end("Device connection lost.")
				return
			}
		case cliWinsize:
			if len(data) == 4 {
				winsize(int(binary.BigEndian.Uint16(data[0:])), int(binary.BigEndian.Uint16(data[2:])))
			}
		}
	}
	// the client went away: end the terminal on the device
	d.write(msgLogout, []byte(s.sid))
	log.Printf("terminal closed on '%s' (session %s…)", id, s.sid[:8])
	s.end("")
}

func serve(listen, tokenFile, sock, group string) error {
	srv := &server{devs: map[string]*device{}}
	if tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return err
		}
		srv.token = strings.TrimSpace(string(b))
	}
	if srv.token == "" {
		log.Printf("warning: no token; any rtty can register")
	}

	os.Remove(sock)
	ul, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	if err := os.Chmod(sock, 0660); err != nil {
		return err
	}
	if group != "" {
		g, err := user.LookupGroup(group)
		if err != nil {
			return err
		}
		gid, _ := strconv.Atoi(g.Gid)
		if err := os.Chown(sock, -1, gid); err != nil {
			return err
		}
	}
	tl, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	log.Printf("devices on %s, terminals through %s", listen, sock)

	go func() {
		for {
			c, err := ul.Accept()
			if err != nil {
				log.Fatal(err)
			}
			go srv.handleClient(c)
		}
	}()
	for {
		c, err := tl.Accept()
		if err != nil {
			return err
		}
		if tc, ok := c.(*net.TCPConn); ok {
			tc.SetKeepAlive(true)
		}
		go srv.handleDevice(c)
	}
}
