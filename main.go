// rtterm: a terminal-only server for rtty devices.
//
//	rtterm serve [-listen :5912] [-token-file FILE] [-socket PATH] [-group NAME]
//	rtterm list
//	rtterm connect DEVICE
//	rtterm nc DEVICE HOST:PORT
//
// Devices (rtty 9.x) connect to "serve" over TCP, as to rttys. "list" and
// "connect" talk to the daemon over a local Unix socket, so remote use goes
// through SSH: ssh host rtterm connect DEVICE. "nc" relays one TCP connection
// that the device opens (e.g. to its own SSH server), as an SSH ProxyCommand.
// There's no web interface, and no commands, files, HTTP proxy or serial ports.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
)

const defaultSocket = "/run/rtterm/rtterm.sock"

func usage() {
	fmt.Fprintf(os.Stderr, `usage:
  rtterm serve [-listen :5912] [-token-file FILE] [-socket PATH] [-group NAME]
  rtterm list [-socket PATH]
  rtterm connect [-socket PATH] DEVICE    ("~." at the start of a line disconnects)
  rtterm nc [-socket PATH] DEVICE HOST:PORT
                                          (stdin/stdout to a TCP connection from the device;
                                           e.g. ProxyCommand ssh SERVER rtterm nc DEVICE 127.0.0.1:22)
`)
	os.Exit(2)
}

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		usage()
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	sock := fs.String("socket", defaultSocket, "the daemon's Unix socket")
	var err error
	switch os.Args[1] {
	case "serve":
		listen := fs.String("listen", ":5912", "address for devices")
		token := fs.String("token-file", "", "file holding the device token")
		group := fs.String("group", "", "group allowed to use the socket")
		fs.Parse(os.Args[2:])
		err = serve(*listen, *token, *sock, *group)
	case "list":
		fs.Parse(os.Args[2:])
		err = list(*sock)
	case "connect":
		fs.Parse(os.Args[2:])
		if fs.NArg() != 1 {
			usage()
		}
		err = connect(*sock, fs.Arg(0))
	case "nc":
		fs.Parse(os.Args[2:])
		if fs.NArg() != 2 {
			usage()
		}
		err = nc(*sock, fs.Arg(0), fs.Arg(1))
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "rtterm:", err)
		os.Exit(1)
	}
}
