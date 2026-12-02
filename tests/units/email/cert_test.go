package email_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"sync"
	"time"
)

// certificate is a key and a self-signed certificate, with the pool that trusts it.
type certificate = func() (tls.Certificate, *x509.CertPool)

// makeCert builds a self-signed CA certificate for the loopback host and lets change edit the
// template first. An ECDSA P-256 key is cheap, but every fake would otherwise make its own, so each
// kind below is made once per test binary.
func makeCert(change func(*x509.Certificate)) certificate {
	return sync.OnceValues(func() (tls.Certificate, *x509.CertPool) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		template := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: "notify email test"},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(24 * time.Hour),
			KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			BasicConstraintsValid: true,
			IsCA:                  true,
			DNSNames:              []string{"localhost"},
			IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		}
		if change != nil {
			change(template)
		}
		der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if err != nil {
			panic(err)
		}
		parsed, err := x509.ParseCertificate(der)
		if err != nil {
			panic(err)
		}
		pool := x509.NewCertPool()
		pool.AddCert(parsed)
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: parsed}, pool
	})
}

// testCert is the fake's certificate, valid for 127.0.0.1: the pool trusts it, which is what
// email.WithRootCAs is for.
var testCert = makeCert(nil)

// leakyCert is what an on-path attacker presents: a certificate for no host of ours whose names
// hold the leak markers and a line end, text that x509's own errors would quote.
var leakyCert = makeCert(func(c *x509.Certificate) {
	c.Subject.CommonName = leakUser
	c.DNSNames = []string{leakRcpt, leakUser + "\nrefused by the fake", leakPass}
	c.IPAddresses = nil
})

// leakyLocalCert carries leakyCert's markers but is also valid for localhost, so an untrusted copy
// fails on its authority alone. With leakyCert both checks fail, and which one is reported depends on
// the verifier: macOS's own reports the authority, Go's (Linux) checks the host name first.
var leakyLocalCert = makeCert(func(c *x509.Certificate) {
	c.Subject.CommonName = leakUser
	c.DNSNames = []string{"localhost", leakRcpt, leakUser + "\nrefused by the fake", leakPass}
	c.IPAddresses = nil
})

// expiredCert is valid for the host and has expired, so only its dates are wrong.
var expiredCert = makeCert(func(c *x509.Certificate) {
	c.NotBefore = time.Now().Add(-48 * time.Hour)
	c.NotAfter = time.Now().Add(-24 * time.Hour)
})
