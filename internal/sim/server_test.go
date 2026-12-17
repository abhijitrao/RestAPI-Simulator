package sim

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/abhijitrao/restapi-simulator/internal/model"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func testProfile(t *testing.T) *model.Profile {
	p := &model.Profile{ID: "t", Name: "Test", Port: freePort(t), BasePath: "v1/devices",
		Endpoints: []model.Endpoint{
			{ID: "activate", Method: "POST", Path: "activate", ActiveResponse: "ok", Responses: []model.Response{
				{ID: "ok", Name: "Success", Status: 200, Body: `{"status":"ACTIVATED","deviceId":"T-1001"}`},
				{ID: "bad", Name: "Invalid", Status: 400, Body: `{"error":"INVALID"}`},
				{ID: "reset", Name: "Reset", Kind: model.KindReset},
				{ID: "empty", Name: "Empty", Kind: model.KindEmpty},
				{ID: "broken", Name: "Broken", Kind: model.KindBroken},
				{ID: "hold", Name: "Hold", Kind: model.KindSocketTimeout, DelayMs: 300},
				{ID: "slow", Name: "Slow", Status: 200, DelayMs: 300, Body: `{}`},
			}},
			{ID: "order", Method: "GET", Path: "orders/:id", ActiveResponse: "ok", Responses: []model.Response{
				{ID: "ok", Name: "Order", Status: 200, Body: `{"order":1}`},
			}},
			{ID: "orderlatest", Method: "GET", Path: "orders/latest", ActiveResponse: "ok", Responses: []model.Response{
				{ID: "ok", Name: "Latest", Status: 200, Body: `{"latest":true}`},
			}},
		}}
	p.Normalize()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	return p
}

func startServer(t *testing.T, p *model.Profile) *Server {
	t.Helper()
	s := newServer(p, nil)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s
}

func setActive(t *testing.T, s *Server, ep, resp string) {
	t.Helper()
	p := clone(s.Profile())
	for i := range p.Endpoints {
		if p.Endpoints[i].ID == ep {
			p.Endpoints[i].ActiveResponse = resp
		}
	}
	if err := s.Update(p); err != nil {
		t.Fatal(err)
	}
}

func clone(p *model.Profile) *model.Profile {
	b, _ := json.Marshal(p)
	var c model.Profile
	_ = json.Unmarshal(b, &c)
	return &c
}

func client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true}}
}

func mkURL(p *model.Profile, rest string) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s%s", p.Port, p.BasePath, rest)
}

func TestNormalResponseAndLog(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	resp, err := client(5*time.Second).Post(mkURL(p, "activate"), "application/json", strings.NewReader(`{"serial":"X1"}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "ACTIVATED") {
		t.Fatalf("got %d %s", resp.StatusCode, b)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type %q", ct)
	}
	entries, _ := s.Log.Snapshot(10)
	if len(entries) != 1 || entries[0].ReqBody != `{"serial":"X1"}` || entries[0].Status != 200 || entries[0].Pending {
		t.Fatalf("log %+v", entries)
	}
}

func TestPathParamsAndNotFound(t *testing.T) {
	p := testProfile(t)
	startServer(t, p)
	c := client(5 * time.Second)
	check := func(method, u string, wantCode int, wantBody string) {
		t.Helper()
		req, _ := http.NewRequest(method, u, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != wantCode || !strings.Contains(string(b), wantBody) {
			t.Fatalf("%s %s: got %d %s", method, u, resp.StatusCode, b)
		}
	}
	check("GET", mkURL(p, "orders/42"), 200, `"order":1`)
	check("GET", mkURL(p, "orders/latest"), 200, `"latest":true`) // exact beats :id
	check("GET", mkURL(p, "activate"), 404, "No GET endpoint")
	check("GET", mkURL(p, "missing"), 404, "No endpoint configured")
	check("GET", fmt.Sprintf("http://127.0.0.1:%d/other", p.Port), 404, "outside base path")
}

func TestDelay(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	setActive(t, s, "activate", "slow")
	start := time.Now()
	resp, err := client(5*time.Second).Post(mkURL(p, "activate"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if d := time.Since(start); d < 280*time.Millisecond {
		t.Fatalf("delay too short: %v", d)
	}
}

func isReset(err error) bool {
	// Windows reports a TCP reset as WSAECONNRESET: "forcibly closed by the remote host".
	return errors.Is(err, syscall.ECONNRESET) || strings.Contains(err.Error(), "reset") || strings.Contains(err.Error(), "forcibly closed")
}

func TestFailureKinds(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	c := client(5 * time.Second)

	setActive(t, s, "activate", "reset")
	if _, err := c.Post(mkURL(p, "activate"), "", nil); err == nil || !isReset(err) {
		t.Fatalf("reset: want connection reset, got %v", err)
	}

	setActive(t, s, "activate", "empty")
	if _, err := c.Post(mkURL(p, "activate"), "", nil); err == nil || !(errors.Is(err, io.EOF) || strings.Contains(err.Error(), "EOF")) {
		t.Fatalf("empty: want EOF, got %v", err)
	}

	setActive(t, s, "activate", "broken")
	resp, err := c.Post(mkURL(p, "activate"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var v any
	if resp.StatusCode != 200 || json.Unmarshal(b, &v) == nil {
		t.Fatalf("broken: want 200 with bad JSON, got %d %q", resp.StatusCode, b)
	}

	setActive(t, s, "activate", "hold")
	_, err = client(150*time.Millisecond).Post(mkURL(p, "activate"), "", nil)
	if err == nil || !strings.Contains(err.Error(), "Timeout") {
		t.Fatalf("socket timeout: want client timeout, got %v", err)
	}
	// After the hold time the connection is closed without a reply.
	_, err = client(2*time.Second).Post(mkURL(p, "activate"), "", nil)
	if err == nil {
		t.Fatal("socket timeout: want error after hold")
	}
}

func withScenario(t *testing.T, s *Server, sc model.Scenario) {
	t.Helper()
	p := clone(s.Profile())
	p.Scenario = sc
	p.Normalize()
	if err := s.Update(p); err != nil {
		t.Fatal(err)
	}
}

func TestScenarioErrorNextNAndScope(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	done := make(chan string, 1)
	s.onScenarioDone = func(id string) { done <- id }
	c := client(5 * time.Second)
	withScenario(t, s, model.Scenario{Mode: model.ScError, Status: 503, NextN: 2, Endpoints: []string{"activate"}})

	code := func(method, u string) int {
		req, _ := http.NewRequest(method, u, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := code("GET", mkURL(p, "orders/1")); got != 200 {
		t.Fatalf("out of scope endpoint: got %d", got)
	}
	if got := code("POST", mkURL(p, "activate")); got != 503 {
		t.Fatalf("1st: got %d", got)
	}
	if got := code("POST", mkURL(p, "activate")); got != 503 {
		t.Fatalf("2nd: got %d", got)
	}
	if got := code("POST", mkURL(p, "activate")); got != 200 {
		t.Fatalf("3rd (after next N): got %d", got)
	}
	select {
	case id := <-done:
		if id != "t" {
			t.Fatalf("done id %q", id)
		}
	case <-time.After(time.Second):
		t.Fatal("onScenarioDone not called")
	}
}

func TestScenarioPercent(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	withScenario(t, s, model.Scenario{Mode: model.ScError, Status: 500, Percent: 50})
	c := client(5 * time.Second)
	fails := 0
	for i := 0; i < 200; i++ {
		resp, err := c.Get(mkURL(p, "orders/1"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == 500 {
			fails++
		}
	}
	if fails < 60 || fails > 140 {
		t.Fatalf("50%% scenario failed %d of 200", fails)
	}
}

func TestScenarioAbortEmptyBrokenDelay(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	c := client(5 * time.Second)

	withScenario(t, s, model.Scenario{Mode: model.ScAbort})
	if _, err := c.Get(mkURL(p, "orders/1")); err == nil || !isReset(err) {
		t.Fatalf("abort: got %v", err)
	}
	withScenario(t, s, model.Scenario{Mode: model.ScEmpty})
	if _, err := c.Get(mkURL(p, "orders/1")); err == nil {
		t.Fatal("empty: want error")
	}
	withScenario(t, s, model.Scenario{Mode: model.ScBroken})
	resp, err := c.Get(mkURL(p, "orders/1"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != `{"ord` {
		t.Fatalf("broken: got %q", b)
	}
	withScenario(t, s, model.Scenario{Mode: model.ScDelay, DelayMs: 300})
	start := time.Now()
	resp, err = c.Get(mkURL(p, "orders/1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || time.Since(start) < 280*time.Millisecond {
		t.Fatalf("slow network: %d after %v", resp.StatusCode, time.Since(start))
	}
	withScenario(t, s, model.Scenario{Mode: model.ScSocketTimeout})
	if _, err := client(200 * time.Millisecond).Get(mkURL(p, "orders/1")); err == nil {
		t.Fatal("socket timeout scenario: want timeout")
	}
}

func TestScenarioConnTimeout(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	withScenario(t, s, model.Scenario{Mode: model.ScConnTimeout})
	_, err := client(200 * time.Millisecond).Get(mkURL(p, "orders/1"))
	if err == nil || !strings.Contains(err.Error(), "Timeout") {
		t.Fatalf("want timeout, got %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	entries, _ := s.Log.Snapshot(5)
	if len(entries) == 0 || !strings.Contains(entries[0].Outcome, "Connection timeout") {
		t.Fatalf("log %+v", entries)
	}
}

func TestScenarioOffline(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	withScenario(t, s, model.Scenario{Mode: model.ScOffline})
	_, err := client(time.Second).Get(mkURL(p, "orders/1"))
	if err == nil || !(errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(err.Error(), "refused")) {
		t.Fatalf("want connection refused, got %v", err)
	}
	if st := s.Status(); !st.Running || st.Listening {
		t.Fatalf("status %+v", st)
	}
	withScenario(t, s, model.Scenario{Mode: model.ScOff})
	resp, err := client(time.Second).Get(mkURL(p, "orders/1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestCommonDelay(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	np := clone(s.Profile())
	np.CommonDelay.Seconds = 0.3
	_ = s.Update(np)
	start := time.Now()
	resp, err := client(5 * time.Second).Get(mkURL(p, "orders/1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if time.Since(start) < 280*time.Millisecond {
		t.Fatalf("common delay not applied: %v", time.Since(start))
	}
}

func TestPortChangeRestarts(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	np := clone(p)
	np.Port = freePort(t)
	if err := s.Update(np); err != nil {
		t.Fatal(err)
	}
	resp, err := client(time.Second).Get(mkURL(np, "orders/1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, err := client(time.Second).Get(mkURL(p, "orders/1")); err == nil {
		t.Fatal("old port still open")
	}
}

func TestStopReleasesHeldConnections(t *testing.T) {
	p := testProfile(t)
	s := startServer(t, p)
	withScenario(t, s, model.Scenario{Mode: model.ScSocketTimeout})
	errc := make(chan error, 1)
	go func() {
		_, err := client(10 * time.Second).Get(mkURL(p, "orders/1"))
		errc <- err
	}()
	time.Sleep(150 * time.Millisecond)
	s.Stop()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("want error after stop")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("held connection not released on stop")
	}
}
