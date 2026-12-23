// tlsfront <listen address> <backend URL> <certificate file>: HTTPS in front of a test server, for
// the interface tests. It writes its certificate first; SSL_CERT_FILE makes the app trust it.
package main

import (
	"encoding/pem"
	"log"
	"net"
	"net/url"
	"os"

	"github.com/Busnes-app/kycalendar-for-linux/core/internal/tlsfront"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("usage: tlsfront <listen address> <backend URL> <certificate file>")
	}
	backend, err := url.Parse(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	at, err := net.ResolveTCPAddr("tcp", os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	cert, err := tlsfront.Certificate(at.IP)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[3], pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}), 0o600); err != nil {
		log.Fatal(err)
	}
	l, err := net.Listen("tcp", os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(tlsfront.Serve(l, cert, backend))
}
