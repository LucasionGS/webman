package certs

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
)

// stagingMarkers are issuer name fragments of test CAs (Let's Encrypt staging, Pebble, minica).
var stagingMarkers = []string{"staging", "fake le", "pebble", "minica"}

// fillCert parses the first certificate of a PEM file into c. Name, Path and
// KeyPath are left alone.
func fillCert(c *Cert, data []byte) error {
	x, err := parseX509(data)
	if err != nil {
		return err
	}
	applyX509(c, x, time.Now())
	return nil
}

// parseX509 returns the first CERTIFICATE block of data.
func parseX509(data []byte) (*x509.Certificate, error) {
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, apperr.Failed("No PEM certificate found in the file.")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		x, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, apperr.Wrap(apperr.General, err, "The certificate could not be parsed.")
		}
		return x, nil
	}
}

// applyX509 copies the certificate's facts into c, computing the status against now.
func applyX509(c *Cert, x *x509.Certificate, now time.Time) {
	c.Domains = append([]string{}, x.DNSNames...)
	for _, ip := range x.IPAddresses {
		c.Domains = append(c.Domains, ip.String())
	}
	if len(c.Domains) == 0 && x.Subject.CommonName != "" {
		c.Domains = []string{x.Subject.CommonName}
	}
	c.Issuer = x.Issuer.CommonName
	if c.Issuer == "" && len(x.Issuer.Organization) > 0 {
		c.Issuer = x.Issuer.Organization[0]
	}
	c.Serial = fmt.Sprintf("%x", x.SerialNumber)
	c.NotBefore, c.NotAfter = x.NotBefore, x.NotAfter
	c.KeyType = keyType(x)
	issuer := strings.ToLower(x.Issuer.String())
	c.Staging = false
	for _, m := range stagingMarkers {
		if strings.Contains(issuer, m) {
			c.Staging = true
		}
	}
	c.DaysLeft = int(math.Floor(x.NotAfter.Sub(now).Hours() / 24))
	switch {
	case !now.Before(x.NotAfter):
		c.Status = StatusExpired
	case c.DaysLeft < ExpiringDays:
		c.Status = StatusExpiring
	default:
		c.Status = StatusValid
	}
	c.Error = ""
}

// keyType describes the certificate's public key, e.g. "ECDSA P-256" or "RSA 2048".
func keyType(x *x509.Certificate) string {
	switch k := x.PublicKey.(type) {
	case *rsa.PublicKey:
		return fmt.Sprintf("RSA %d", k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case ed25519.PublicKey:
		return "Ed25519"
	}
	return x.PublicKeyAlgorithm.String()
}
