// Package api serves the management UI and its JSON API on localhost.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/abhijitrao/restapi-simulator/internal/certs"
	"github.com/abhijitrao/restapi-simulator/internal/model"
	"github.com/abhijitrao/restapi-simulator/internal/netinfo"
	"github.com/abhijitrao/restapi-simulator/internal/sim"
	"github.com/abhijitrao/restapi-simulator/internal/store"
)

// API is the management backend.
type API struct {
	Store   *store.Store
	Sims    *sim.Manager
	Version string
	Certs   *certs.Manager // nil if HTTPS is not available

	mu    sync.Mutex
	addrs []netinfo.Address
	// editMu serialises profile writes so read-modify-write updates don't race.
	editMu sync.Mutex
}

// New makes the API, loads all profiles, and starts those marked autoStart.
func New(st *store.Store, sims *sim.Manager, version string) *API {
	a := &API{Store: st, Sims: sims, Version: version, addrs: netinfo.Detect()}
	sims.OnScenarioDone = a.scenarioDone
	profiles, errs := st.List()
	for _, e := range errs {
		log.Printf("skipping profile: %v", e)
	}
	if len(profiles) == 0 && len(errs) == 0 {
		p := store.SampleProfile()
		if err := st.Save(p); err == nil {
			profiles = append(profiles, p)
		}
	}
	for _, p := range profiles {
		s, _ := sims.Ensure(p)
		if p.AutoStart {
			if err := s.Start(); err != nil {
				log.Printf("profile %q: %v", p.Name, err)
			}
		}
	}
	return a
}

// Handler returns the HTTP handler for the UI and API. ui holds index.html, app.js and app.css.
func (a *API) Handler(ui fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/info", a.info)
	mux.HandleFunc("POST /api/refresh", a.refresh)
	mux.HandleFunc("GET /api/ca.crt", a.caCert)
	mux.HandleFunc("GET /api/profiles", a.list)
	mux.HandleFunc("POST /api/profiles", a.create)
	mux.HandleFunc("POST /api/import", a.importProfile)
	mux.HandleFunc("GET /api/profiles/{id}", a.get)
	mux.HandleFunc("PUT /api/profiles/{id}", a.put)
	mux.HandleFunc("DELETE /api/profiles/{id}", a.del)
	mux.HandleFunc("POST /api/profiles/{id}/clone", a.clone)
	mux.HandleFunc("POST /api/profiles/{id}/start", a.start)
	mux.HandleFunc("POST /api/profiles/{id}/stop", a.stop)
	mux.HandleFunc("GET /api/profiles/{id}/log", a.getLog)
	mux.HandleFunc("DELETE /api/profiles/{id}/log", a.clearLog)
	mux.HandleFunc("GET /api/profiles/{id}/export", a.export)
	mux.Handle("GET /", http.FileServer(http.FS(ui)))
	return localOnly(mux)
}

// localOnly blocks requests whose Host is not localhost, so web pages on other
// sites can't drive the API through DNS rebinding.
func localOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if hh, _, err := net.SplitHostPort(host); err == nil {
			host = hh
		}
		host = strings.Trim(host, "[]")
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			http.Error(w, "RestSim UI is only available on localhost", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" && !strings.Contains(o, "://localhost") && !strings.Contains(o, "://127.0.0.1") && !strings.Contains(o, "://[::1]") {
				http.Error(w, "cross-site request blocked", http.StatusForbidden)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

type infoResp struct {
	Version string            `json:"version"`
	DataDir string            `json:"dataDir"`
	IP      string            `json:"ip"`
	Kind    string            `json:"kind"`      // "wifi", "ethernet" or "" (none found)
	Iface   string            `json:"interface"` // network adapter name
	IPs     []netinfo.Address `json:"ips"`
	HTTPS   bool              `json:"https"`         // HTTPS profiles can run
	CAFP    string            `json:"caFingerprint"` // SHA-256 of the RestSim CA
	CAPath  string            `json:"caPath"`        // path on every mock server to download the CA
}

func (a *API) infoNow() infoResp {
	a.mu.Lock()
	defer a.mu.Unlock()
	addrs := a.addrs
	if addrs == nil {
		addrs = []netinfo.Address{}
	}
	r := infoResp{Version: a.Version, DataDir: a.Store.Dir(), IP: netinfo.Primary(a.addrs), IPs: addrs}
	if len(addrs) > 0 {
		r.Kind, r.Iface = addrs[0].Kind, addrs[0].Interface
	}
	if a.Certs != nil {
		r.HTTPS, r.CAFP, r.CAPath = true, a.Certs.CAFingerprint(), sim.CAPath
	}
	return r
}

func (a *API) info(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, a.infoNow()) }

// refresh detects the Wi-Fi IP again and checks every profile's port.
func (a *API) refresh(w http.ResponseWriter, r *http.Request) {
	addrs := netinfo.Detect()
	a.mu.Lock()
	a.addrs = addrs
	a.mu.Unlock()
	if a.Certs != nil {
		_ = a.Certs.Refresh() // new server certificate for the current IPs
	}
	writeJSON(w, http.StatusOK, a.infoNow())
}

// caCert downloads the RestSim CA certificate, to install on the Android device.
func (a *API) caCert(w http.ResponseWriter, r *http.Request) {
	if a.Certs == nil {
		writeErr(w, store.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="restsim-ca.crt"`)
	_, _ = w.Write(a.Certs.CAPEM())
}

type profileView struct {
	Profile  *model.Profile `json:"profile"`
	Status   sim.Status     `json:"status"`
	IP       string         `json:"ip"`       // the IP shown in URLs
	PortNote string         `json:"portNote"` // port check text
	PortOK   bool           `json:"portOk"`
}

func (a *API) view(p *model.Profile, all []*model.Profile) profileView {
	v := profileView{Profile: p}
	if s := a.Sims.Get(p.ID); s != nil {
		v.Status = s.Status()
	}
	v.IP = p.IP
	if p.IP == "auto" || p.IP == "" {
		v.IP = a.infoNow().IP
	}
	clash := ""
	for _, o := range all {
		if o.ID != p.ID && o.Port == p.Port {
			clash = o.Name
			break
		}
	}
	switch {
	case v.Status.Error != "":
		v.PortNote = v.Status.Error
	case v.Status.Listening:
		v.PortOK = true
		v.PortNote = fmt.Sprintf("Listening on %s:%d", v.IP, p.Port)
	case v.Status.Running:
		v.PortNote = "Server offline scenario is on: port closed"
	case clash != "":
		v.PortNote = fmt.Sprintf("Port %d is also set on profile %q", p.Port, clash)
	case netinfo.PortFree(p.Port):
		v.PortOK = true
		v.PortNote = fmt.Sprintf("Port %d is free", p.Port)
	default:
		v.PortNote = fmt.Sprintf("Port %d is already used by another program", p.Port)
	}
	return v
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	ps, _ := a.Store.List()
	out := make([]profileView, 0, len(ps))
	for _, p := range ps {
		out = append(out, a.view(p, ps))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) viewOne(p *model.Profile) profileView {
	ps, _ := a.Store.List()
	return a.view(p, ps)
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	p, err := a.Store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.viewOne(p))
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func (a *API) newID(name string) string {
	base := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(base) > 40 {
		base = base[:40]
	}
	if base == "" {
		base = "profile"
	}
	id := base
	for i := 0; i < 100; i++ {
		if _, err := a.Store.Get(id); errors.Is(err, store.ErrNotFound) {
			return id
		}
		id = base + "-" + store.NewID()[:4]
	}
	return base + "-" + store.NewID()
}

func (a *API) nextFreePort() int {
	ps, _ := a.Store.List()
	used := map[int]bool{}
	for _, p := range ps {
		used[p.Port] = true
	}
	for port := 8081; port < 9000; port++ {
		if !used[port] {
			return port
		}
	}
	return 8081
}

func (a *API) create(w http.ResponseWriter, r *http.Request) {
	var in model.Profile
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	if in.Port == 0 {
		in.Port = a.nextFreePort()
	}
	if in.BasePath == "" {
		in.BasePath = "/v1/"
	}
	in.ID = a.newID(in.Name)
	in.AutoStart = false
	if in.Endpoints == nil {
		in.Endpoints = []model.Endpoint{{ID: "ping", Method: "GET", Path: "ping", ActiveResponse: "ok", Responses: []model.Response{
			{ID: "ok", Name: "Success", Kind: model.KindHTTP, Status: 200, Headers: map[string]string{"Content-Type": "application/json"}, Body: "{\n  \"ok\": true\n}"},
		}}}
	}
	a.saveAndApply(w, &in, http.StatusCreated)
}

func (a *API) saveAndApply(w http.ResponseWriter, p *model.Profile, code int) {
	if err := a.Store.Save(p); err != nil {
		writeErr(w, badRequest(err))
		return
	}
	if _, err := a.Sims.Ensure(p); err != nil {
		v := a.viewOne(p)
		v.PortNote = err.Error()
		writeJSON(w, code, v)
		return
	}
	writeJSON(w, code, a.viewOne(p))
}

func (a *API) put(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in model.Profile
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	old, err := a.Store.Get(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	in.ID = id
	in.AutoStart = old.AutoStart
	a.saveAndApply(w, &in, http.StatusOK)
}

func (a *API) del(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.editMu.Lock()
	defer a.editMu.Unlock()
	if err := a.Store.Delete(id); err != nil {
		writeErr(w, err)
		return
	}
	a.Sims.Remove(id)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) clone(w http.ResponseWriter, r *http.Request) {
	a.editMu.Lock()
	defer a.editMu.Unlock()
	p, err := a.Store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	p.Name += " (copy)"
	p.ID = a.newID(p.Name)
	p.Port = a.nextFreePort()
	p.AutoStart = false
	p.Scenario.Mode = model.ScOff
	a.saveAndApply(w, p, http.StatusCreated)
}

func (a *API) setRunning(w http.ResponseWriter, r *http.Request, run bool) {
	a.editMu.Lock()
	defer a.editMu.Unlock()
	p, err := a.Store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	s, _ := a.Sims.Ensure(p)
	if run {
		if err := s.Start(); err != nil {
			writeErr(w, badRequest(err))
			return
		}
	} else {
		s.Stop()
	}
	p.AutoStart = run
	_ = a.Store.Save(p)
	writeJSON(w, http.StatusOK, a.viewOne(p))
}

func (a *API) start(w http.ResponseWriter, r *http.Request) { a.setRunning(w, r, true) }
func (a *API) stop(w http.ResponseWriter, r *http.Request)  { a.setRunning(w, r, false) }

func (a *API) getLog(w http.ResponseWriter, r *http.Request) {
	s := a.Sims.Get(r.PathValue("id"))
	if s == nil {
		writeErr(w, store.ErrNotFound)
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if v := s.Log.Version(); since != 0 && v == since {
		writeJSON(w, http.StatusOK, map[string]any{"version": v, "unchanged": true})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	entries, v := s.Log.Snapshot(limit)
	writeJSON(w, http.StatusOK, map[string]any{"version": v, "entries": entries})
}

func (a *API) clearLog(w http.ResponseWriter, r *http.Request) {
	if s := a.Sims.Get(r.PathValue("id")); s != nil {
		s.Log.Clear()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) export(w http.ResponseWriter, r *http.Request) {
	p, err := a.Store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	p.AutoStart = false
	data, _ := json.MarshalIndent(p, "", "  ")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", p.ID+".json"))
	_, _ = w.Write(append(data, '\n'))
}

func (a *API) importProfile(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
	if err != nil {
		writeErr(w, badRequest(err))
		return
	}
	p, err := store.Parse(data)
	if err != nil {
		writeErr(w, badRequest(err))
		return
	}
	a.editMu.Lock()
	defer a.editMu.Unlock()
	p.ID = a.newID(p.Name)
	p.AutoStart = false
	if p.Port == 0 {
		p.Port = a.nextFreePort()
	}
	a.saveAndApply(w, p, http.StatusCreated)
}

// scenarioDone turns a "next N" scenario off once it has used up its requests.
func (a *API) scenarioDone(id string) {
	a.editMu.Lock()
	defer a.editMu.Unlock()
	p, err := a.Store.Get(id)
	if err != nil || p.Scenario.Mode == model.ScOff {
		return
	}
	p.Scenario.Mode = model.ScOff
	if err := a.Store.Save(p); err == nil {
		_, _ = a.Sims.Ensure(p)
	}
}

type httpErr struct {
	code int
	err  error
}

func (e httpErr) Error() string { return e.err.Error() }

func badRequest(err error) error { return httpErr{http.StatusBadRequest, err} }

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 20<<20))
	if err := dec.Decode(v); err != nil {
		return badRequest(fmt.Errorf("invalid JSON: %w", err))
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	var he httpErr
	switch {
	case errors.As(err, &he):
		code = he.code
	case errors.Is(err, store.ErrNotFound):
		code = http.StatusNotFound
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
