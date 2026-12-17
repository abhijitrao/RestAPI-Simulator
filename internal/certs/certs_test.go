package certs

import (
	"crypto/x509"
	"encoding/pem"
	"testing"
)

func TestCAPersistsAndLeafCoversIPs(t *testing.T) {
	dir := t.TempDir()
	m1, err := New(dir, func() []string { return []string{"192.168.1.20"} })
	if err != nil {
		t.Fatal(err)
	}
	m2, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m1.CAFingerprint() != m2.CAFingerprint() {
		t.Fatal("CA not reused from disk")
	}
	leaf, err := m1.leafFor("172.15.1.206", "")
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(leaf.Certificate[0])
	pool := x509.NewCertPool()
	blk, _ := pem.Decode(m1.CAPEM())
	ca, _ := x509.ParseCertificate(blk.Bytes)
	pool.AddCert(ca)
	for _, host := range []string{"192.168.1.20", "172.15.1.206", "127.0.0.1", "10.0.2.2", "localhost"} {
		if _, err := cert.Verify(x509.VerifyOptions{DNSName: host, Roots: pool}); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
}
