package engine

// Which addresses are taken, and what a server must prove before anything is sent to it.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"calendar.example.com": "https://calendar.example.com", " https://Cal.Example:8443/ ": "https://cal.example:8443", "https://[::1]": "https://[::1]",
		"cal.example.": "https://cal.example", "bücher.example": "https://xn--bcher-kva.example", "HTTPS://XN--BCHER-KVA.example": "https://xn--bcher-kva.example",
		"cal。example": "https://cal.example",
		// Not Krotri's, whatever they look like. The last has a Cyrillic letter, and is shown as it is on the wire.
		"notkrotri.app": "https://notkrotri.app", "krotri.app.example.com": "https://krotri.app.example.com", "krotri.application": "https://krotri.application",
		"krotri-app.example": "https://krotri-app.example", "krotri.com": "https://krotri.com", "krоtri.app": "https://xn--krtri-kye.app",
	} {
		if got, err := normalizeOrigin(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "http://calendar.example.com", "https://a@b.example", "https://cal.example/path", "https://cal.example?x=1", "ftp://cal.example", "javascript:alert(1)",
		"http://127.0.0.1:8080", "http://localhost", "http://[::1]", "https://.", "https://a..example", "https://krotri.app@cal.example", "https://xn--.example"} {
		if got, err := normalizeOrigin(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
}

func TestKrotriAddresses(t *testing.T) {
	for _, in := range []string{"krotri.app", "calendar.krotri.app", "id.krotri.app", "a.b.krotri.app", "KROTRI.App", "https://krotri.app:443", "krotri.app:8443", "krotri.app.",
		"calendar.krotri.app.:443", "https://sam@krotri.app", "https://sam:x@calendar.krotri.app", "https://krotri.app/login?x=1#y", "http://krotri.app",
		"krotri。app", "ｋｒｏｔｒｉ.ａｐｐ", "calendar．krotri．app", "kro\u00adtri.app", "krotri.app。", "ⓚrotri.app"} {
		got, err := normalizeOrigin(in)
		if hosted && codeOf(err) != "krotri_account" {
			t.Errorf("%q: %q %v, want it sent to Krotri Account", in, got, err)
		}
		if codeOf(err) == "krotri_account" && !hosted {
			t.Errorf("%q: the KyCalendar build has no Krotri Account to point to", in)
		}
	}
}

func selfSigned(t *testing.T, key any, pub any, alg x509.SignatureAlgorithm) tls.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "t"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true, SignatureAlgorithm: alg}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

func TestTLSFloorAndRedirects(t *testing.T) {
	get := func(cert tls.Certificate, max uint16) error {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		}))
		srv.Config.ErrorLog = nil
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MaxVersion: max, MinVersion: tls.VersionTLS10}
		srv.StartTLS()
		defer srv.Close()
		pool := x509.NewCertPool()
		pool.AddCert(cert.Leaf)
		return (&client{http: newHTTPClient(pool), origin: srv.URL}).get(t.Context(), "/", nil, nil)
	}
	p256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	p224, _ := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	rsa2048, _ := rsa.GenerateKey(rand.Reader, 2048)
	strong := selfSigned(t, p256, p256.Public(), x509.ECDSAWithSHA256)
	if err := get(strong, 0); codeOf(err) != "redirect" {
		t.Errorf("P-256: %v, want the redirect reported and not followed", err)
	}
	if err := get(selfSigned(t, rsa2048, rsa2048.Public(), x509.SHA256WithRSA), 0); codeOf(err) != "redirect" {
		t.Errorf("RSA 2048: %v", err)
	}
	if err := get(selfSigned(t, p224, p224.Public(), x509.ECDSAWithSHA256), 0); err == nil || codeOf(err) == "redirect" {
		t.Errorf("P-224: %v, want refusal", err)
	}
	if err := get(strong, tls.VersionTLS11); err == nil || codeOf(err) == "redirect" {
		t.Errorf("TLS 1.1: %v, want refusal", err)
	}
	if err := checkChain([]*x509.Certificate{{PublicKey: p224.Public(), SignatureAlgorithm: x509.ECDSAWithSHA256}}); err == nil {
		t.Error("the floor passed a P-224 key")
	}
	if err := checkChain([]*x509.Certificate{{PublicKey: p256.Public(), SignatureAlgorithm: x509.ECDSAWithSHA1, RawSubject: []byte("a"), RawIssuer: []byte("b")}}); err == nil {
		t.Error("the floor passed a SHA-1 signature")
	}
	// An unknown authority is refused before the floor is asked.
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	if err := (&client{http: newHTTPClient(x509.NewCertPool()), origin: srv.URL}).get(t.Context(), "/", nil, nil); codeOf(err) != "bad_certificate" {
		t.Errorf("unknown authority: %v", err)
	}
}
