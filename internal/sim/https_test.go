package sim

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/abhijitrao/restapi-simulator/internal/certs"
	"github.com/abhijitrao/restapi-simulator/internal/model"
)

func httpsSetup(t *testing.T) (*Server, *model.Profile, *http.Client) {
	t.Helper()
	cm, err := certs.New(t.TempDir(), func() []string { return nil })
	if err != nil {
		t.Fatal(err)
	}
	p := testProfile(t)
	p.Scheme = "https"
	s := newServer(p, nil)
	s.tlsConfig, s.caPEM = cm.TLSConfig, cm.CAPEM
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(cm.CAPEM())
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: pool}}}
	return s, p, c
}

func httpsURL(p *model.Profile, rest string) string {
	return fmt.Sprintf("https://127.0.0.1:%d%s%s", p.Port, p.BasePath, rest)
}

func TestHTTPSResponseVerifiedByCA(t *testing.T) {
	s, p, c := httpsSetup(t)
	resp, err := c.Post(httpsURL(p, "activate"), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "ACTIVATED") {
		t.Fatalf("got %d %s", resp.StatusCode, b)
	}
	// "localhost" is covered too
	resp, err = c.Get(fmt.Sprintf("https://localhost:%d%sorders/1", p.Port, p.BasePath))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// A client that doesn't trust the CA fails the handshake.
	plain := &http.Client{Timeout: 3 * time.Second}
	if _, err := plain.Get(httpsURL(p, "orders/1")); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("untrusted client: %v", err)
	}
	// CA download from the mock server
	resp, err = c.Get(fmt.Sprintf("https://127.0.0.1:%d%s", p.Port, CAPath))
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "BEGIN CERTIFICATE") {
		t.Fatalf("ca download: %s", b)
	}
	_ = s
}

func TestHTTPSFailureKinds(t *testing.T) {
	s, p, c := httpsSetup(t)
	setActive(t, s, "activate", "reset")
	if _, err := c.Post(httpsURL(p, "activate"), "", nil); err == nil || !isReset(err) {
		t.Fatalf("reset over TLS: %v", err)
	}
	setActive(t, s, "activate", "empty")
	if _, err := c.Post(httpsURL(p, "activate"), "", nil); err == nil {
		t.Fatal("empty over TLS: want error")
	}
	setActive(t, s, "activate", "broken")
	resp, err := c.Post(httpsURL(p, "activate"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var v any
	if json.Unmarshal(b, &v) == nil {
		t.Fatalf("broken over TLS parsed: %s", b)
	}
	setActive(t, s, "activate", "hold")
	c.Timeout = 150 * time.Millisecond
	if _, err := c.Post(httpsURL(p, "activate"), "", nil); err == nil {
		t.Fatal("socket timeout over TLS: want timeout")
	}
}

func TestSwitchHTTPtoHTTPS(t *testing.T) {
	s, p, c := httpsSetup(t)
	np := clone(p)
	np.Scheme = "http"
	if err := s.Update(np); err != nil {
		t.Fatal(err)
	}
	resp, err := client(2 * time.Second).Get(mkURL(np, "orders/1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, err := c.Get(httpsURL(p, "orders/1")); err == nil {
		t.Fatal("https still served after switch to http")
	}
}
