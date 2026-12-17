package api

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/abhijitrao/restapi-simulator/internal/sim"
	"github.com/abhijitrao/restapi-simulator/internal/store"
)

func setup(t *testing.T) (*httptest.Server, *sim.Manager) {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sims := sim.NewManager()
	a := New(st, sims, "test")
	ts := httptest.NewServer(a.Handler(fstest.MapFS{"index.html": {Data: []byte("ui")}}))
	t.Cleanup(func() { ts.Close(); sims.StopAll() })
	return ts, sims
}

func call(t *testing.T, ts *httptest.Server, method, path, body string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		b, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, b)
		}
	}
	return resp.StatusCode
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestProfileLifecycle(t *testing.T) {
	ts, _ := setup(t)
	var list []profileView
	if call(t, ts, "GET", "/api/profiles", "", &list) != 200 || len(list) != 1 || list[0].Profile.ID != "pos-devices" {
		t.Fatalf("sample profile missing: %+v", list)
	}
	port := freePort(t)
	var v profileView
	if code := call(t, ts, "POST", "/api/profiles", `{"name":"POS Billing","basePath":"v1/billing","port":`+itoa(port)+`}`, &v); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if v.Profile.ID != "pos-billing" || v.Profile.BasePath != "/v1/billing/" || len(v.Profile.Endpoints) != 1 {
		t.Fatalf("created: %+v", v.Profile)
	}
	v.Profile.Endpoints[0].Path = "pay"
	v.Profile.Endpoints[0].Method = "POST"
	b, _ := json.Marshal(v.Profile)
	if code := call(t, ts, "PUT", "/api/profiles/pos-billing", string(b), &v); code != 200 {
		t.Fatalf("put: %d", code)
	}
	if code := call(t, ts, "POST", "/api/profiles/pos-billing/start", "", &v); code != 200 || !v.Status.Running {
		t.Fatalf("start: %d %+v", code, v.Status)
	}
	resp, err := http.Post("http://127.0.0.1:"+itoa(port)+"/v1/billing/pay", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("mock call: %d", resp.StatusCode)
	}
	var lg struct {
		Version int64          `json:"version"`
		Entries []sim.LogEntry `json:"entries"`
	}
	call(t, ts, "GET", "/api/profiles/pos-billing/log", "", &lg)
	if len(lg.Entries) != 1 || lg.Entries[0].Path != "/v1/billing/pay" {
		t.Fatalf("log: %+v", lg)
	}
	var un map[string]any
	call(t, ts, "GET", "/api/profiles/pos-billing/log?since="+itoa(int(lg.Version)), "", &un)
	if un["unchanged"] != true {
		t.Fatalf("since: %+v", un)
	}
	// export then import as a copy
	req, _ := http.Get(ts.URL + "/api/profiles/pos-billing/export")
	exp, _ := io.ReadAll(req.Body)
	req.Body.Close()
	var imp profileView
	if code := call(t, ts, "POST", "/api/import", string(exp), &imp); code != 201 || imp.Profile.ID == "pos-billing" || imp.Profile.AutoStart {
		t.Fatalf("import: %d %+v", code, imp.Profile)
	}
	if code := call(t, ts, "POST", "/api/profiles/pos-billing/stop", "", &v); code != 200 || v.Status.Running {
		t.Fatalf("stop: %d", code)
	}
	if code := call(t, ts, "DELETE", "/api/profiles/pos-billing", "", nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := call(t, ts, "GET", "/api/profiles/pos-billing", "", nil); code != 404 {
		t.Fatalf("after delete: %d", code)
	}
}

func TestValidationAndSafety(t *testing.T) {
	ts, _ := setup(t)
	var e map[string]string
	bad := `{"name":"x","port":8081,"endpoints":[{"id":"a","method":"GET","path":"p"},{"id":"b","method":"GET","path":"p"}]}`
	if code := call(t, ts, "PUT", "/api/profiles/pos-devices", bad, &e); code != 400 || !strings.Contains(e["error"], "twice") {
		t.Fatalf("duplicate endpoint: %d %v", code, e)
	}
	if code := call(t, ts, "GET", "/api/profiles/..%2F..%2Fetc", "", nil); code != 404 {
		t.Fatalf("traversal: %d", code)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/api/info", nil)
	req.Host = "evil.example"
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("host check: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("POST", ts.URL+"/api/refresh", nil)
	req.Header.Set("Origin", "http://evil.example")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("origin check: %d", resp.StatusCode)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
