package main

// The part of rtty's device protocol (protocol version 6, rtty 9.x) that a
// terminal needs. Every message is: type (1 byte), length (2 bytes, big
// endian), payload. Terminal messages start with a 32-character session ID.

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	msgRegister    = 0
	msgTermOpen    = 1
	msgLogout      = 2
	msgTermData    = 3
	msgWinsize     = 4
	msgCmd         = 5
	msgHeartbeat   = 6
	msgFile        = 7
	msgHTTP        = 8
	msgAck         = 9
	msgSerialPorts = 10
	msgSerialOpen  = 11
	msgTCP         = 12

	attrHeartbeat   = 0
	attrDevID       = 1
	attrDescription = 2
	attrToken       = 3
	attrGroup       = 4

	minProto  = 3 // as rttys
	sidLen    = 32
	maxMsgLen = 0xffff
)

var msgNames = map[byte]string{
	msgRegister: "register", msgTermOpen: "termopen", msgLogout: "logout",
	msgTermData: "termdata", msgWinsize: "winsize", msgCmd: "cmd",
	msgHeartbeat: "heartbeat", msgFile: "file", msgHTTP: "http", msgAck: "ack",
	msgSerialPorts: "serialports", msgSerialOpen: "serialopen", msgTCP: "tcp",
}

func readMsg(r io.Reader) (byte, []byte, error) {
	var hdr [3]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint16(hdr[1:])
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return 0, nil, err
	}
	return hdr[0], data, nil
}

func encodeMsg(typ byte, parts ...[]byte) ([]byte, error) {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	if n > maxMsgLen {
		return nil, errors.New("message too long")
	}
	b := make([]byte, 3, 3+n)
	b[0] = typ
	binary.BigEndian.PutUint16(b[1:], uint16(n))
	for _, p := range parts {
		b = append(b, p...)
	}
	return b, nil
}

// registerInfo is what a device announces when it connects.
type registerInfo struct {
	proto     byte
	heartbeat int
	id, desc  string
	token     string
	group     string
}

func parseRegister(data []byte) (*registerInfo, error) {
	if len(data) < 1 {
		return nil, errors.New("empty register message")
	}
	ri := &registerInfo{proto: data[0], heartbeat: 30}
	b := data[1:]
	for len(b) > 0 {
		if len(b) < 3 {
			return nil, errors.New("truncated register attribute")
		}
		typ, n := b[0], int(binary.BigEndian.Uint16(b[1:3]))
		if len(b) < 3+n {
			return nil, errors.New("truncated register attribute")
		}
		v := b[3 : 3+n]
		switch typ {
		case attrHeartbeat:
			if n == 1 && v[0] > 0 {
				ri.heartbeat = int(v[0])
			}
		case attrDevID:
			ri.id = string(v)
		case attrDescription:
			ri.desc = string(v)
		case attrToken:
			ri.token = string(v)
		case attrGroup:
			ri.group = string(v)
		}
		b = b[3+n:]
	}
	if ri.id == "" {
		return nil, errors.New("register message without a device ID")
	}
	return ri, nil
}

// TCP forwarding (msgTCP): a 32-byte connection ID, an operation and its data.
const (
	tcpOpen       = 0 // server -> device: IPv4 address (4 bytes), port (2 bytes)
	tcpOpenResult = 1 // device -> server: tcpOpenOK or tcpOpenFailed
	tcpData       = 2 // either way, up to tcpMaxData bytes
	tcpCloseWrite = 3 // either way: no more data from this side
	tcpClose      = 4 // either way: abort
	tcpAck        = 5 // either way: bytes delivered (4 bytes, big endian)

	tcpOpenOK     = 0
	tcpOpenFailed = 1

	tcpIDLen   = 32
	tcpMaxData = 32 * 1024
	tcpWindow  = 256 * 1024 // unacknowledged bytes allowed in flight, each way
)

// Client side: the local socket between the rtterm client commands and the
// daemon uses the same framing, with its own types.
const (
	cliData    = 1 // terminal or stream bytes, either way
	cliWinsize = 2 // client -> daemon: cols (2 bytes), rows (2 bytes)
	cliStatus  = 3 // daemon -> client: a text line for the user (then the daemon closes)
	cliEOF     = 4 // nc, either way: no more data from this side
)
