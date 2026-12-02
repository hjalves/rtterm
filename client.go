package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"golang.org/x/term"
)

func list(sock string) error {
	c, err := net.Dial("unix", sock)
	if err != nil {
		return err
	}
	defer c.Close()
	fmt.Fprintln(c, "list")
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "DEVICE\tADDRESS\tCONNECTED SINCE\tDESCRIPTION\tTERMINALS")
	sc := bufio.NewScanner(c)
	n := 0
	for sc.Scan() {
		fmt.Fprintln(w, sc.Text())
		n++
	}
	w.Flush()
	if n == 0 {
		fmt.Println("(no devices connected)")
	}
	return sc.Err()
}

func sendFrame(c net.Conn, typ byte, data []byte) error {
	b, err := encodeMsg(typ, data)
	if err != nil {
		return err
	}
	_, err = c.Write(b)
	return err
}

// connect opens a terminal on a device. "~." at the start of a line
// disconnects, as in ssh; "~~" sends a single "~".
func connect(sock, id string) error {
	c, err := net.Dial("unix", sock)
	if err != nil {
		return err
	}
	defer c.Close()

	in := int(os.Stdin.Fd())
	cols, rows := 80, 24
	if w, h, err := term.GetSize(in); err == nil {
		cols, rows = w, h
	}
	fmt.Fprintf(c, "connect %s %d %d\n", id, cols, rows)

	var restore func()
	if term.IsTerminal(in) {
		old, err := term.MakeRaw(in)
		if err != nil {
			return err
		}
		restore = func() { term.Restore(in, old) }
		defer restore()
	}

	status := make(chan string, 1)
	go func() {
		msg := ""
		for {
			typ, data, err := readMsg(c)
			if err != nil {
				break
			}
			switch typ {
			case cliData:
				os.Stdout.Write(data)
			case cliStatus:
				msg = string(data)
			}
		}
		status <- msg
	}()

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for range winch {
			if w, h, err := term.GetSize(in); err == nil {
				var b [4]byte
				binary.BigEndian.PutUint16(b[0:], uint16(w))
				binary.BigEndian.PutUint16(b[2:], uint16(h))
				sendFrame(c, cliWinsize, b[:])
			}
		}
	}()

	go func() {
		buf := make([]byte, 4096)
		lineStart, tilde := true, false
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				out := make([]byte, 0, n+1)
				for _, b := range buf[:n] {
					switch {
					case tilde && b == '.':
						c.Close() // ends the session; the reader reports it
						return
					case tilde:
						tilde = false
						if b != '~' {
							out = append(out, '~')
						}
						out = append(out, b)
					case lineStart && b == '~':
						tilde = true
					default:
						out = append(out, b)
					}
					lineStart = b == '\r' || b == '\n'
				}
				if len(out) > 0 && sendFrame(c, cliData, out) != nil {
					return
				}
			}
			if err == io.EOF {
				c.(*net.UnixConn).CloseWrite()
				return
			}
			if err != nil {
				return
			}
		}
	}()

	msg := <-status
	if restore != nil {
		restore()
	}
	if msg == "" {
		msg = "Disconnected."
	}
	fmt.Fprintf(os.Stderr, "\r\n%s\r\n", msg)
	return nil
}

// nc relays standard input and output to one TCP connection that the device
// opens to HOST:PORT (an IPv4 address or localhost), like nc or ssh -W.
// Meant as an SSH ProxyCommand. Messages go to standard error only.
func nc(sock, id, target string) error {
	c, err := net.Dial("unix", sock)
	if err != nil {
		return err
	}
	defer c.Close()
	fmt.Fprintf(c, "nc %s %s\n", id, target)

	status := make(chan string, 1)
	go func() {
		msg := ""
		for {
			typ, data, err := readMsg(c)
			if err != nil {
				break
			}
			switch typ {
			case cliData:
				if _, err := os.Stdout.Write(data); err != nil {
					c.Close()
				}
			case cliEOF:
				os.Stdout.Close()
			case cliStatus:
				msg = string(data)
			}
		}
		status <- msg
	}()

	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 && sendFrame(c, cliData, buf[:n]) != nil {
				return
			}
			if err != nil {
				sendFrame(c, cliEOF, nil)
				return
			}
		}
	}()

	if msg := <-status; msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}
