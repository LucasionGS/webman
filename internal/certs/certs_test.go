package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"
)

// makeCert generates a self-signed certificate for the tests.
func makeCert(t *testing.T, issuerCN string, notBefore, notAfter time.Time, dns []string, ips []net.IP, rsaKey bool) []byte {
	t.Helper()
	var pub, priv any
	if rsaKey {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		pub, priv = &k.PublicKey, k
	} else {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		pub, priv = &k.PublicKey, k
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(0xbeef),
		Subject:      pkix.Name{CommonName: "leaf"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	// The issuer name comes from the parent, so sign with a separate CA template.
	parent := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: issuerCN}, NotBefore: notBefore, NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestFillCert(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name      string
		issuer    string
		notAfter  time.Time
		rsaKey    bool
		wantState string
		wantKey   string
		staging   bool
		daysMin   int
		daysMax   int
	}{
		{"valid", "R11", now.Add(60 * 24 * time.Hour), false, StatusValid, "ECDSA P-256", false, 59, 60},
		{"expiring", "R11", now.Add(10 * 24 * time.Hour), true, StatusExpiring, "RSA 2048", false, 9, 10},
		{"expired", "R11", now.Add(-3 * 24 * time.Hour), false, StatusExpired, "ECDSA P-256", false, -4, -3},
		{"staging", "(STAGING) Ersatz Intermediate", now.Add(60 * 24 * time.Hour), false, StatusValid, "ECDSA P-256", true, 59, 60},
		{"pebble", "Pebble Intermediate CA 1a2b", now.Add(60 * 24 * time.Hour), false, StatusValid, "ECDSA P-256", true, 59, 60},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pemData := makeCert(t, tt.issuer, now.Add(-24*time.Hour), tt.notAfter, []string{"a.test", "www.a.test"}, []net.IP{net.ParseIP("10.0.0.1")}, tt.rsaKey)
			var c Cert
			if err := fillCert(&c, pemData); err != nil {
				t.Fatal(err)
			}
			if c.Status != tt.wantState || c.KeyType != tt.wantKey || c.Staging != tt.staging || c.Issuer != tt.issuer {
				t.Errorf("got status=%s key=%s staging=%v issuer=%s", c.Status, c.KeyType, c.Staging, c.Issuer)
			}
			if c.DaysLeft < tt.daysMin || c.DaysLeft > tt.daysMax {
				t.Errorf("DaysLeft = %d, want %d..%d", c.DaysLeft, tt.daysMin, tt.daysMax)
			}
			if len(c.Domains) != 3 || c.Domains[0] != "a.test" || c.Domains[2] != "10.0.0.1" {
				t.Errorf("Domains = %v", c.Domains)
			}
			if c.Serial != "beef" {
				t.Errorf("Serial = %s", c.Serial)
			}
		})
	}
}

func TestFillCertErrors(t *testing.T) {
	var c Cert
	if err := fillCert(&c, []byte("not a pem")); err == nil {
		t.Error("expected an error for non-PEM data")
	}
	bad := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")})
	if err := fillCert(&c, bad); err == nil {
		t.Error("expected an error for a corrupt certificate")
	}
}

func TestFillCertSkipsOtherBlocks(t *testing.T) {
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1}})
	data := append(key, makeCert(t, "R11", time.Now().Add(-time.Hour), time.Now().Add(48*time.Hour), nil, nil, false)...)
	var c Cert
	if err := fillCert(&c, data); err != nil {
		t.Fatal(err)
	}
	if len(c.Domains) != 1 || c.Domains[0] != "leaf" {
		t.Errorf("Domains = %v, want the common name as fallback", c.Domains)
	}
}

func TestLineageOf(t *testing.T) {
	tests := map[string]string{
		"/etc/letsencrypt/live/a.com/fullchain.pem": "a.com",
		"/etc/ssl/certs/a.pem":                      "",
		"/etc/letsencrypt/archive/a.com/cert1.pem":  "",
	}
	for path, want := range tests {
		if got := lineageOf(path); got != want {
			t.Errorf("lineageOf(%q) = %q, want %q", path, got, want)
		}
	}
}
