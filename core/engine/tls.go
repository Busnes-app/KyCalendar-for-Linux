package engine

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// The suite's certificate floor (KyCalendar-for-Android core/Tls.kt CertFloor): RSA of at least
// 2048 bits, elliptic curves of at least 256, SHA-2 or better on every signature but a
// self-signed root's. A key type the floor does not measure is refused.
const (
	minRSABits = 2048
	minECBits  = 256
)

var strongSignatures = map[x509.SignatureAlgorithm]bool{
	x509.SHA256WithRSA: true, x509.SHA384WithRSA: true, x509.SHA512WithRSA: true,
	x509.SHA256WithRSAPSS: true, x509.SHA384WithRSAPSS: true, x509.SHA512WithRSAPSS: true,
	x509.ECDSAWithSHA256: true, x509.ECDSAWithSHA384: true, x509.ECDSAWithSHA512: true,
}

var errCertFloor = errors.New("the server's certificate is too weak")

func checkChain(chain []*x509.Certificate) error {
	if len(chain) == 0 {
		return fmt.Errorf("%w: no certificate", errCertFloor)
	}
	for i, c := range chain {
		switch key := c.PublicKey.(type) {
		case *rsa.PublicKey:
			if key.N.BitLen() < minRSABits {
				return fmt.Errorf("%w: RSA key of %d bits", errCertFloor, key.N.BitLen())
			}
		case *ecdsa.PublicKey:
			if key.Curve.Params().BitSize < minECBits {
				return fmt.Errorf("%w: elliptic-curve key of %d bits", errCertFloor, key.Curve.Params().BitSize)
			}
		default:
			return fmt.Errorf("%w: %s key", errCertFloor, c.PublicKeyAlgorithm)
		}
		selfSignedRoot := i == len(chain)-1 && string(c.RawSubject) == string(c.RawIssuer)
		if !selfSignedRoot && !strongSignatures[c.SignatureAlgorithm] {
			return fmt.Errorf("%w: %s signature", errCertFloor, c.SignatureAlgorithm)
		}
	}
	return nil
}

// verifyFloor accepts a connection when one verified chain meets the floor.
func verifyFloor(cs tls.ConnectionState) error {
	err := fmt.Errorf("%w: no verified chain", errCertFloor)
	for _, chain := range cs.VerifiedChains {
		if err = checkChain(chain); err == nil {
			return nil
		}
	}
	return err
}

// newHTTPClient trusts the system's certificate authorities (roots nil) plus the floor, never
// follows a redirect, so a session never leaves its server, and keeps no cookie jar.
func newHTTPClient(roots *x509.CertPool) *http.Client {
	return &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 45 * time.Second,
			IdleConnTimeout:       90 * time.Second,
			// An answer's head has a limit of its own; its body has maxBody.
			MaxResponseHeaderBytes: 256 << 10,
			TLSClientConfig: &tls.Config{
				MinVersion:       tls.VersionTLS12,
				RootCAs:          roots,
				VerifyConnection: verifyFloor,
			},
		},
	}
}
