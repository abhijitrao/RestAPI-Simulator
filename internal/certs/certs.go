// Package certs makes a local certificate authority (CA) and server
// certificates for HTTPS profiles. The CA is created once and kept in the
// data folder, so the device only has to trust it once. Server certificates
// are made in memory and cover every laptop IP; a new one is made when a
// connection arrives on an IP that the current certificate does not cover.
package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Fixed names the server certificate always covers: localhost, and the
// host PC as seen from the Android Studio (10.0.2.2) and Genymotion (10.0.3.2) emulators.
var fixedIPs = []string{"127.0.0.1", "10.0.2.2", "10.0.3.2"}

// Manager holds the CA and the current server certificate.
type Manager struct {
	dir    string
	ips    func() []string // current laptop IPs
	mu     sync.Mutex
	caCert *x509.Certificate
	caKey  *ecdsa.PrivateKey
	caPEM  []byte
	leaf   *tls.Certificate
	covers map[string]bool
}

// New loads the CA from dir, or creates it. ips returns the laptop's current IPs.
func New(dir string, ips func() []string) (*Manager, error) {
	m := &Manager{dir: dir, ips: ips}
	if err := m.loadOrCreateCA(); err != nil {
		return nil, err
	}
	return m, nil
}

// CAPEM returns the CA certificate in PEM form, to install on the device.
func (m *Manager) CAPEM() []byte { return m.caPEM }

// CAFingerprint returns the SHA-256 fingerprint of the CA, for showing in the UI.
func (m *Manager) CAFingerprint() string {
	sum := sha256Sum(m.caCert.Raw)
	out := make([]byte, 0, len(sum)*3)
	for i, b := range sum {
		if i > 0 {
			out = append(out, ':')
		}
		out = append(out, fmt.Sprintf("%02X", b)...)
	}
	return string(out)
}

// TLSConfig returns a server TLS config that picks a certificate covering the local IP.
// HTTP/2 is left off so the failure types (reset, empty reply...) can take over the connection.
func (m *Manager) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			local := ""
			if hello.Conn != nil {
				if ta, ok := hello.Conn.LocalAddr().(*net.TCPAddr); ok {
					local = ta.IP.String()
					if v4 := ta.IP.To4(); v4 != nil {
						local = v4.String()
					}
				}
			}
			return m.leafFor(local, hello.ServerName)
		},
	}
}

// Refresh makes a new server certificate for the current IPs.
func (m *Manager) Refresh() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.makeLeafLocked(nil)
}

func (m *Manager) leafFor(ip, name string) (*tls.Certificate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var extra []string
	if ip != "" && !m.covers[ip] {
		extra = append(extra, ip)
	}
	if name != "" && net.ParseIP(name) == nil && !m.covers[name] {
		extra = append(extra, name)
	}
	if m.leaf == nil || len(extra) > 0 {
		if err := m.makeLeafLocked(extra); err != nil {
			return nil, err
		}
	}
	return m.leaf, nil
}

func (m *Manager) makeLeafLocked(extra []string) error {
	names := map[string]bool{"localhost": true}
	for _, ip := range fixedIPs {
		names[ip] = true
	}
	if m.ips != nil {
		for _, ip := range m.ips() {
			names[ip] = true
		}
	}
	for k := range m.covers { // keep what we covered before, so old URLs keep working
		names[k] = true
	}
	for _, x := range extra {
		names[x] = true
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: "RestSim server", Organization: []string{"RestSim"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(397 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	sort.Strings(list)
	for _, n := range list {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, m.caCert, &key.PublicKey, m.caKey)
	if err != nil {
		return err
	}
	m.leaf = &tls.Certificate{Certificate: [][]byte{der, m.caCert.Raw}, PrivateKey: key}
	m.covers = names
	return nil
}

func (m *Manager) loadOrCreateCA() error {
	certPath := filepath.Join(m.dir, "restsim-ca.crt")
	keyPath := filepath.Join(m.dir, "restsim-ca.key")
	if c, k, err := readCA(certPath, keyPath); err == nil {
		m.caCert, m.caKey = c, k
		m.caPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
		return nil
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "RestSim local CA (" + host + ")", Organization: []string{"RestSim"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return err
	}
	m.caCert, m.caKey, m.caPEM = cert, key, certPEM
	return nil
}

func readCA(certPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}
	kb, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	cBlock, _ := pem.Decode(cb)
	kBlock, _ := pem.Decode(kb)
	if cBlock == nil || kBlock == nil {
		return nil, nil, errors.New("bad CA files")
	}
	cert, err := x509.ParseCertificate(cBlock.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kBlock.Bytes)
	if err != nil {
		return nil, nil, err
	}
	if time.Now().After(cert.NotAfter.Add(-24 * time.Hour)) {
		return nil, nil, errors.New("CA expired")
	}
	return cert, key, nil
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}
