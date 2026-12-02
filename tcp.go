package main

// "rtterm nc": one TCP connection opened by the device, relayed to the
// client's standard input and output, like nc or ssh -W.

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"strconv"
	"sync"
	"time"
)

type tcpConn struct {
	id     string // tcpIDLen characters
	client net.Conn
	opened chan byte

	wmu  sync.Mutex // client writes
	once sync.Once

	mu        sync.Mutex
	cond      *sync.Cond
	unacked   int  // bytes sent to the device and not yet acknowledged
	gone      bool // closed by either side
	devEOF    bool // the device's side has no more data
	clientEOF bool // the client has no more data
}

func (c *tcpConn) send(typ byte, data []byte) error {
	b, err := encodeMsg(typ, data)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.client.Write(b)
	return err
}

func (c *tcpConn) end(why string) {
	c.once.Do(func() {
		c.mu.Lock()
		c.gone = true
		c.cond.Broadcast()
		c.mu.Unlock()
		if why != "" {
			c.send(cliStatus, []byte(why))
		}
		c.client.Close()
	})
}

func (d *device) tcpWrite(id string, op byte, data []byte) error {
	return d.write(msgTCP, []byte(id), []byte{op}, data)
}

func (d *device) tcpConn(id string) *tcpConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tcpConns[id]
}

func (d *device) removeTCP(id string) {
	d.mu.Lock()
	delete(d.tcpConns, id)
	d.mu.Unlock()
}

// handleTCPMsg handles a msgTCP message from the device.
func (d *device) handleTCPMsg(data []byte) error {
	if len(data) < tcpIDLen+1 {
		return fmt.Errorf("short tcp message")
	}
	id, op, rest := string(data[:tcpIDLen]), data[tcpIDLen], data[tcpIDLen+1:]
	c := d.tcpConn(id)
	if c == nil {
		return nil
	}
	switch op {
	case tcpOpenResult:
		code := byte(tcpOpenFailed)
		if len(rest) == 1 {
			code = rest[0]
		}
		select {
		case c.opened <- code:
		default:
		}
	case tcpData:
		if c.send(cliData, rest) != nil {
			d.removeTCP(id)
			d.tcpWrite(id, tcpClose, nil)
			c.end("")
			return nil
		}
		var ack [4]byte
		binary.BigEndian.PutUint32(ack[:], uint32(len(rest)))
		return d.tcpWrite(id, tcpAck, ack[:])
	case tcpAck:
		if len(rest) == 4 {
			n := int(binary.BigEndian.Uint32(rest))
			c.mu.Lock()
			if c.unacked -= n; c.unacked < 0 {
				c.unacked = 0
			}
			c.cond.Broadcast()
			c.mu.Unlock()
		}
	case tcpCloseWrite:
		c.send(cliEOF, nil)
		c.mu.Lock()
		c.devEOF = true
		done := c.clientEOF
		c.mu.Unlock()
		// the device forgets the connection once both sides have closed
		if done {
			d.removeTCP(id)
			c.end("")
		}
	case tcpClose:
		d.removeTCP(id)
		c.end("")
	}
	return nil
}

func parseTarget(s string) ([]byte, error) {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return nil, err
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host).To4()
	if ip == nil {
		return nil, fmt.Errorf("%s: the device needs an IPv4 address", host)
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return nil, fmt.Errorf("invalid port %s", port)
	}
	b := append([]byte{}, ip...)
	return binary.BigEndian.AppendUint16(b, uint16(p)), nil
}

func (srv *server) nc(conn net.Conn, r *bufio.Reader, id, target string) {
	c := &tcpConn{id: newSID(), client: conn, opened: make(chan byte, 1)}
	c.cond = sync.NewCond(&c.mu)
	addr, err := parseTarget(target)
	if err != nil {
		c.end(err.Error())
		return
	}
	srv.mu.Lock()
	d := srv.devs[id]
	srv.mu.Unlock()
	if d == nil {
		c.end(fmt.Sprintf("Device %s isn't connected.", id))
		return
	}
	d.mu.Lock()
	d.tcpConns[c.id] = c
	d.mu.Unlock()

	if d.tcpWrite(c.id, tcpOpen, addr) != nil {
		d.removeTCP(c.id)
		c.end("Couldn't reach the device.")
		return
	}
	select {
	case code := <-c.opened:
		if code != tcpOpenOK {
			d.removeTCP(c.id)
			c.end(fmt.Sprintf("%s couldn't connect to %s (refused, or not allowed).", id, target))
			return
		}
	case <-time.After(10 * time.Second):
		d.removeTCP(c.id)
		d.tcpWrite(c.id, tcpClose, nil)
		c.end(fmt.Sprintf("%s didn't answer.", id))
		return
	}
	log.Printf("tcp to %s opened on '%s' (%s…)", target, id, c.id[:8])
	defer log.Printf("tcp to %s closed on '%s' (%s…)", target, id, c.id[:8])

	for {
		typ, data, err := readMsg(r)
		if err != nil {
			// the client went away: abort the connection on the device
			c.mu.Lock()
			gone := c.gone
			c.mu.Unlock()
			if !gone {
				d.removeTCP(c.id)
				d.tcpWrite(c.id, tcpClose, nil)
				c.end("")
			}
			return
		}
		switch typ {
		case cliData:
			for len(data) > 0 {
				n := len(data)
				if n > tcpMaxData {
					n = tcpMaxData
				}
				c.mu.Lock()
				for !c.gone && c.unacked+n > tcpWindow {
					c.cond.Wait()
				}
				gone := c.gone
				c.unacked += n
				c.mu.Unlock()
				if gone {
					return
				}
				if d.tcpWrite(c.id, tcpData, data[:n]) != nil {
					c.end("Device connection lost.")
					return
				}
				data = data[n:]
			}
		case cliEOF:
			c.mu.Lock()
			c.clientEOF = true
			done := c.devEOF
			c.mu.Unlock()
			d.tcpWrite(c.id, tcpCloseWrite, nil)
			if done {
				d.removeTCP(c.id)
				c.end("")
				return
			}
		}
	}
}
