// Package sim runs the mock HTTP server of each profile and applies responses and test scenarios.
package sim

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/abhijitrao/restapi-simulator/internal/model"
)

// CAPath is where every mock server offers the RestSim CA certificate, so a device can download it.
const CAPath = "/.restsim/ca.crt"

const maxBodyLog = 64 * 1024
const maxBodyRead = 4 * 1024 * 1024

// Status is the runtime state of one profile's server.
type Status struct {
	Running   bool   `json:"running"`   // the user started it
	Listening bool   `json:"listening"` // the port is open (false while "Server offline" is on)
	Error     string `json:"error,omitempty"`
	Remaining int    `json:"remaining"` // requests left for a "next N" scenario
}

// Server is the mock server of one profile.
type Server struct {
	prof atomic.Pointer[model.Profile]
	Log  *Log

	mu        sync.Mutex
	running   bool
	ln        net.Listener
	srv       *http.Server
	lastErr   string
	remaining int
	stopCh    chan struct{} // closed when the server stops, to release held connections
	held      map[net.Conn]struct{}

	rngMu sync.Mutex
	rng   *rand.Rand

	// tlsConfig returns the HTTPS config; caPEM returns the CA certificate for /.restsim/ca.crt.
	tlsConfig func() *tls.Config
	caPEM     func() []byte

	// onScenarioDone is called (in a new goroutine) when a "next N" scenario has used up its requests.
	onScenarioDone func(id string)
}

func newServer(p *model.Profile, onDone func(string)) *Server {
	s := &Server{Log: &Log{}, held: map[net.Conn]struct{}{}, rng: rand.New(rand.NewSource(time.Now().UnixNano())), onScenarioDone: onDone}
	s.prof.Store(p)
	s.remaining = p.Scenario.NextN
	return s
}

// Profile returns the current profile config.
func (s *Server) Profile() *model.Profile { return s.prof.Load() }

// Status returns the runtime state.
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{Running: s.running, Listening: s.ln != nil, Error: s.lastErr, Remaining: s.remaining}
}

// Start opens the port (unless "Server offline" is on).
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	s.running = true
	s.stopCh = make(chan struct{})
	s.lastErr = ""
	if s.Profile().Scenario.Mode == model.ScOffline {
		return nil
	}
	if err := s.listenLocked(); err != nil {
		s.running = false
		close(s.stopCh)
		return err
	}
	return nil
}

// Stop closes the port and drops all open connections.
func (s *Server) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return
	}
	s.running = false
	s.closeListenerLocked()
	close(s.stopCh)
	for c := range s.held {
		_ = c.Close()
	}
	s.held = map[net.Conn]struct{}{}
}

func (s *Server) listenLocked() error {
	p := s.Profile()
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", p.Port))
	if err != nil {
		s.lastErr = friendlyListenErr(p.Port, err)
		return errors.New(s.lastErr)
	}
	var inner net.Listener = &scenarioListener{Listener: ln, s: s}
	if p.Scheme == "https" {
		if s.tlsConfig == nil {
			_ = ln.Close()
			s.lastErr = "HTTPS is not available (no certificate)"
			return errors.New(s.lastErr)
		}
		inner = tls.NewListener(inner, s.tlsConfig())
	}
	s.lastErr = ""
	s.ln = ln
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:     log.New(io.Discard, "", 0), // TLS handshake errors from devices that don't trust the CA yet
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}}
	s.srv = srv
	go func() { _ = srv.Serve(inner) }()
	return nil
}

func (s *Server) closeListenerLocked() {
	if s.srv != nil {
		_ = s.srv.Close()
		s.srv = nil
	}
	if s.ln != nil {
		_ = s.ln.Close()
		s.ln = nil
	}
}

func friendlyListenErr(port int, err error) string {
	msg := err.Error()
	if strings.Contains(msg, "address already in use") || strings.Contains(msg, "Only one usage") {
		return fmt.Sprintf("Port %d is already used by another program", port)
	}
	if strings.Contains(msg, "permission denied") || strings.Contains(msg, "access permissions") {
		return fmt.Sprintf("Not allowed to open port %d (try a port above 1024)", port)
	}
	return fmt.Sprintf("Cannot open port %d: %v", port, err)
}

// Update swaps in a new config. It restarts the port if the port changed and
// opens or closes it when "Server offline" is turned on or off.
func (s *Server) Update(p *model.Profile) error {
	old := s.prof.Swap(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !reflect.DeepEqual(old.Scenario, p.Scenario) {
		s.remaining = p.Scenario.NextN
	}
	if !s.running {
		return nil
	}
	wantOpen := p.Scenario.Mode != model.ScOffline
	portChanged := old.Port != p.Port || old.Scheme != p.Scheme
	if s.ln != nil && (!wantOpen || portChanged) {
		s.closeListenerLocked()
	}
	if wantOpen && s.ln == nil {
		if err := s.listenLocked(); err != nil {
			return err
		}
	}
	return nil
}

// scenarioListener applies "Connection timeout" before any request is read.
type scenarioListener struct {
	net.Listener
	s *Server
}

func (l *scenarioListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		p := l.s.Profile()
		if p.Scenario.Mode == model.ScConnTimeout && l.s.take(p, nil) {
			e := &LogEntry{Time: time.Now(), RemoteIP: hostOnly(c.RemoteAddr().String()), Method: "-", Path: "(connection)",
				Outcome: "Connection timeout: connection ignored" + holdText(p.Scenario.DelayMs), Scenario: true, Pending: true}
			l.s.Log.add(e)
			go func() {
				start := time.Now()
				l.s.hold(c, time.Duration(p.Scenario.DelayMs)*time.Millisecond)
				l.s.Log.update(e, func(e *LogEntry) { e.Pending = false; e.DurationMs = time.Since(start).Milliseconds() })
			}()
			continue
		}
		return c, nil
	}
}

// take decides if a scenario applies to this request (endpoint scope, % and next N).
// ep is nil for connection-level checks and unmatched paths.
func (s *Server) take(p *model.Profile, ep *model.Endpoint) bool {
	sc := p.Scenario
	if sc.Mode == model.ScOff || sc.Mode == model.ScOffline {
		return false
	}
	if len(sc.Endpoints) > 0 && sc.Mode != model.ScConnTimeout {
		if ep == nil || !contains(sc.Endpoints, ep.ID) {
			return false
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sc.NextN > 0 && s.remaining <= 0 {
		return false
	}
	if sc.Percent < 100 {
		s.rngMu.Lock()
		roll := s.rng.Intn(100)
		s.rngMu.Unlock()
		if roll >= sc.Percent {
			return false
		}
	}
	if sc.NextN > 0 {
		s.remaining--
		if s.remaining == 0 && s.onScenarioDone != nil {
			go s.onScenarioDone(p.ID)
		}
	}
	return true
}

// ServeHTTP handles one request from the device.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == CAPath && s.caPEM != nil {
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="restsim-ca.crt"`)
		_, _ = w.Write(s.caPEM())
		return
	}
	start := time.Now()
	p := s.Profile()
	body, _ := io.ReadAll(io.LimitReader(r.Body, maxBodyRead))
	e := &LogEntry{Time: start, RemoteIP: hostOnly(r.RemoteAddr), Method: r.Method, Path: r.URL.RequestURI(),
		ReqHeaders: flatHeaders(r.Header), ReqBody: clip(string(body)), Pending: true}
	s.Log.add(e)
	res := &result{}
	defer func() {
		s.Log.update(e, func(e *LogEntry) {
			e.Pending = false
			e.Status, e.Outcome, e.RespHeaders, e.RespBody = res.status, res.outcome, res.headers, clip(res.body)
			e.Scenario, e.Response = res.scenario, res.response
			e.DurationMs = time.Since(start).Milliseconds()
		})
	}()

	m := match(p, r.Method, r.URL.Path)
	var active *model.Response
	if m.Endpoint != nil {
		e.Endpoint = m.Endpoint.ID
		active = m.Endpoint.Active()
	}
	ctx := r.Context()

	// Common delay applies to every request.
	common := time.Duration(p.CommonDelay.Seconds * float64(time.Second))
	if !s.wait(ctx, common) {
		res.outcome = "Device gave up during common delay"
		return
	}
	prefix := ""
	if common > 0 {
		prefix = "common delay " + durText(common) + " + "
	}

	sc := p.Scenario
	if s.take(p, m.Endpoint) {
		res.scenario = true
		d := time.Duration(sc.DelayMs) * time.Millisecond
		switch sc.Mode {
		case model.ScDelay:
			if !s.wait(ctx, d) {
				res.outcome = "Device gave up during slow network delay"
				return
			}
			prefix += "slow network " + durText(d) + " + "
		case model.ScSocketTimeout:
			res.outcome = "Scenario: socket timeout, no reply" + holdText(sc.DelayMs)
			s.hijackAndHold(w, d)
			return
		default:
			if !s.wait(ctx, d) {
				res.outcome = "Device gave up before the scenario failure"
				return
			}
			s.failure(w, scenarioKind(sc.Mode), sc, active, res)
			res.outcome = "Scenario: " + res.outcome
			return
		}
	}

	if m.Endpoint == nil || active == nil {
		res.status = http.StatusNotFound
		msg := "No endpoint configured"
		switch {
		case !m.InBasePath:
			msg = "Path is outside base path " + p.BasePath
		case m.PathOnly:
			msg = "No " + r.Method + " endpoint for this path"
		case m.Endpoint != nil:
			msg = "Endpoint has no saved response"
		}
		b, _ := json.Marshal(map[string]any{"error": "NOT_FOUND", "message": msg, "method": r.Method, "path": r.URL.Path})
		res.body = string(b)
		res.headers = map[string]string{"Content-Type": "application/json"}
		res.outcome = prefix + msg
		writeHTTP(w, res.status, res.headers, res.body)
		return
	}

	res.response = active.Name
	d := time.Duration(active.DelayMs) * time.Millisecond
	if active.Kind == model.KindSocketTimeout {
		res.outcome = prefix + active.Name + ": socket timeout, no reply" + holdText(active.DelayMs)
		s.hijackAndHold(w, d)
		return
	}
	if !s.wait(ctx, d) {
		res.outcome = prefix + "Device gave up after " + durText(time.Since(start))
		return
	}
	if active.Kind == model.KindHTTP {
		res.status = active.Status
		res.headers = withContentType(active.Headers, active.Body)
		res.body = active.Body
		res.outcome = prefix + active.Name + ", " + durText(d)
		writeHTTP(w, res.status, res.headers, res.body)
		return
	}
	s.failure(w, active.Kind, sc, active, res)
	res.outcome = prefix + active.Name + ": " + res.outcome
}

type result struct {
	status   int
	outcome  string
	headers  map[string]string
	body     string
	scenario bool
	response string
}

func scenarioKind(mode string) string {
	switch mode {
	case model.ScAbort:
		return model.KindReset
	case model.ScEmpty:
		return model.KindEmpty
	case model.ScBroken:
		return model.KindBroken
	case model.ScError:
		return "error"
	}
	return model.KindHTTP
}

// failure writes a failure of the given kind. "error" uses the scenario status.
func (s *Server) failure(w http.ResponseWriter, kind string, sc model.Scenario, active *model.Response, res *result) {
	switch kind {
	case model.KindReset:
		res.outcome = "connection reset"
		if c := hijack(w); c != nil {
			raw := c
			if tc, ok := c.(*tls.Conn); ok {
				raw = tc.NetConn()
			}
			if tc, ok := raw.(*net.TCPConn); ok {
				_ = tc.SetLinger(0) // close with RST
			}
			_ = raw.Close()
		}
	case model.KindEmpty:
		res.outcome = "connection closed, empty reply"
		if c := hijack(w); c != nil {
			_ = c.Close()
		}
	case model.KindBroken:
		src := ""
		if active != nil && active.Kind == model.KindHTTP {
			src = active.Body
		}
		res.status = http.StatusOK
		res.body = brokenJSON(src)
		res.headers = map[string]string{"Content-Type": "application/json"}
		res.outcome = "broken JSON body"
		writeHTTP(w, res.status, res.headers, res.body)
	case "error":
		res.status = sc.Status
		b, _ := json.Marshal(map[string]any{"error": "SIMULATED_ERROR", "status": sc.Status, "message": http.StatusText(sc.Status)})
		res.body = string(b)
		res.headers = map[string]string{"Content-Type": "application/json"}
		res.outcome = fmt.Sprintf("server error %d", sc.Status)
		writeHTTP(w, res.status, res.headers, res.body)
	default:
		res.status = http.StatusOK
		res.outcome = "ok"
		writeHTTP(w, res.status, nil, "")
	}
}

// brokenJSON cuts a JSON body in the middle so it can't be parsed.
func brokenJSON(body string) string {
	body = strings.TrimSpace(body)
	if len(body) < 8 {
		body = `{"status":"OK","data":{"items":[{"id":1,"name":"Item one"},{"id":2,"name":"Item two"}]}}`
	}
	return body[:len(body)/2]
}

// hijackAndHold takes over the connection and sends nothing until d passes
// (0 = until the device gives up or the server stops), then closes it.
func (s *Server) hijackAndHold(w http.ResponseWriter, d time.Duration) {
	if c := hijack(w); c != nil {
		s.hold(c, d)
	}
}

func (s *Server) hold(c net.Conn, d time.Duration) {
	s.mu.Lock()
	stop := s.stopCh
	if !s.running || stop == nil {
		s.mu.Unlock()
		_ = c.Close()
		return
	}
	s.held[c] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.held, c)
		s.mu.Unlock()
		_ = c.Close()
	}()
	gone := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, c); close(gone) }()
	var timer <-chan time.Time
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-timer:
	case <-gone:
	case <-stop:
	}
}

func hijack(w http.ResponseWriter) net.Conn {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil
	}
	c, _, err := hj.Hijack()
	if err != nil {
		return nil
	}
	return c
}

// wait sleeps for d, or returns false if the device closed the request or the server stopped.
func (s *Server) wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func writeHTTP(w http.ResponseWriter, status int, headers map[string]string, body string) {
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("X-RestSim", "1")
	w.WriteHeader(status)
	if status != http.StatusNoContent && status != http.StatusNotModified && status >= 200 {
		_, _ = io.WriteString(w, body)
	}
}

func withContentType(h map[string]string, body string) map[string]string {
	out := map[string]string{}
	has := false
	for k, v := range h {
		out[k] = v
		if strings.EqualFold(k, "Content-Type") {
			has = true
		}
	}
	if !has && body != "" {
		t := strings.TrimSpace(body)
		if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			out["Content-Type"] = "application/json"
		} else {
			out["Content-Type"] = "text/plain; charset=utf-8"
		}
	}
	return out
}

func flatHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = strings.Join(v, ", ")
	}
	return out
}

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

func clip(s string) string {
	if len(s) > maxBodyLog {
		return s[:maxBodyLog] + "\n... (cut, " + fmt.Sprint(len(s)) + " bytes)"
	}
	return s
}

func durText(d time.Duration) string {
	switch {
	case d <= 0:
		return "0 ms"
	case d < time.Second:
		return fmt.Sprintf("%d ms", d.Milliseconds())
	case d%time.Second == 0:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	default:
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
}

func holdText(ms int) string {
	if ms <= 0 {
		return ", held until the device gave up"
	}
	return ", held " + durText(time.Duration(ms)*time.Millisecond)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
