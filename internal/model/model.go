// Package model holds the data types that are saved in a profile JSON file.
package model

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// SchemaVersion is written to every profile file so old files can be upgraded later.
const SchemaVersion = 1

// Response kinds. "http" is a normal response; the rest are failures.
const (
	KindHTTP          = "http"
	KindSocketTimeout = "socket_timeout" // read the request, never reply
	KindReset         = "reset"          // read the request, then drop with TCP RST
	KindEmpty         = "empty"          // close the connection without any data
	KindBroken        = "broken"         // 200 with a cut-off JSON body
)

// Scenario modes for the Test scenarios master switch.
const (
	ScOff           = "off"
	ScConnTimeout   = "conn_timeout"   // accept and ignore connections (no request is read)
	ScAbort         = "abort"          // read request, then connection reset
	ScSocketTimeout = "socket_timeout" // read request, never reply
	ScDelay         = "delay"          // slow network: add extra delay
	ScError         = "error"          // reply with an error status
	ScEmpty         = "empty"          // close without data
	ScBroken        = "broken"         // 200 with cut-off JSON
	ScOffline       = "offline"        // stop listening: connection refused
)

// Methods supported for endpoints.
var Methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

var (
	responseKinds = map[string]bool{KindHTTP: true, KindSocketTimeout: true, KindReset: true, KindEmpty: true, KindBroken: true}
	scenarioModes = map[string]bool{ScOff: true, ScConnTimeout: true, ScAbort: true, ScSocketTimeout: true, ScDelay: true, ScError: true, ScEmpty: true, ScBroken: true, ScOffline: true}
	idRe          = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Profile is one app (for example "POS Devices") served on its own port.
type Profile struct {
	SchemaVersion int         `json:"schemaVersion"`
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	IP            string      `json:"ip"`     // "auto" or a fixed IP shown in URLs; the server always listens on all addresses
	Scheme        string      `json:"scheme"` // "http" or "https"
	Port          int         `json:"port"`
	BasePath      string      `json:"basePath"`
	AutoStart     bool        `json:"autoStart"` // start this profile when the app starts (remembers the last running state)
	Endpoints     []Endpoint  `json:"endpoints"`
	Scenario      Scenario    `json:"scenario"`
	CommonDelay   CommonDelay `json:"commonDelay"`
}

// Endpoint is one method + name under the profile's base path, for example POST activate.
type Endpoint struct {
	ID             string     `json:"id"`
	Method         string     `json:"method"`
	Path           string     `json:"path"` // after the base path, e.g. "activate" or "orders/:id"
	ActiveResponse string     `json:"activeResponse"`
	Responses      []Response `json:"responses"`
}

// Response is one saved response for an endpoint.
type Response struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Kind    string            `json:"kind"`
	Status  int               `json:"status"`
	DelayMs int               `json:"delayMs"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body"`
}

// Scenario is the profile-wide failure switch that overrides endpoint responses.
type Scenario struct {
	Mode      string   `json:"mode"`
	DelayMs   int      `json:"delayMs"`   // extra delay, hold time, or wait before failing
	Status    int      `json:"status"`    // for mode "error"
	Percent   int      `json:"percent"`   // 1..100, share of requests affected
	NextN     int      `json:"nextN"`     // 0 = all requests; else only the next N, then the scenario turns off
	Endpoints []string `json:"endpoints"` // endpoint IDs; empty = all
}

// CommonDelay is added to every request, on top of each endpoint's own delay.
type CommonDelay struct {
	Seconds float64 `json:"seconds"`
}

// ValidID reports whether s can be used as a profile, endpoint or response id (and file name).
func ValidID(s string) bool { return idRe.MatchString(s) }

// Active returns the endpoint's active response, or nil.
func (e *Endpoint) Active() *Response {
	for i := range e.Responses {
		if e.Responses[i].ID == e.ActiveResponse {
			return &e.Responses[i]
		}
	}
	if len(e.Responses) > 0 {
		return &e.Responses[0]
	}
	return nil
}

// NormalizeBasePath makes "v1/devices" into "/v1/devices/".
func NormalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	p = "/" + strings.Trim(p, "/")
	if p != "/" {
		p += "/"
	}
	return p
}

// Normalize fills defaults and cleans up user input. It does not fail.
func (p *Profile) Normalize() {
	p.SchemaVersion = SchemaVersion
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		p.Name = "New profile"
	}
	if strings.TrimSpace(p.IP) == "" {
		p.IP = "auto"
	}
	p.Scheme = strings.ToLower(strings.TrimSpace(p.Scheme))
	if p.Scheme == "" {
		p.Scheme = "http"
	}
	p.BasePath = NormalizeBasePath(p.BasePath)
	if p.Endpoints == nil {
		p.Endpoints = []Endpoint{}
	}
	for i := range p.Endpoints {
		e := &p.Endpoints[i]
		e.Method = strings.ToUpper(strings.TrimSpace(e.Method))
		if e.Method == "" {
			e.Method = "GET"
		}
		e.Path = strings.Trim(strings.TrimSpace(e.Path), "/")
		if e.Responses == nil {
			e.Responses = []Response{}
		}
		names := map[string]bool{}
		for j := range e.Responses {
			r := &e.Responses[j]
			r.Name = uniqueName(strings.TrimSpace(r.Name), names)
			if r.Kind == "" {
				r.Kind = KindHTTP
			}
			if r.Kind == KindHTTP && r.Status == 0 {
				r.Status = 200
			}
			if r.DelayMs < 0 {
				r.DelayMs = 0
			}
		}
		if e.Active() != nil && e.ActiveResponse != e.Active().ID {
			e.ActiveResponse = e.Active().ID
		}
	}
	sc := &p.Scenario
	if sc.Mode == "" {
		sc.Mode = ScOff
	}
	if sc.Percent <= 0 || sc.Percent > 100 {
		sc.Percent = 100
	}
	if sc.Status == 0 {
		sc.Status = 503
	}
	if sc.DelayMs < 0 {
		sc.DelayMs = 0
	}
	if sc.NextN < 0 {
		sc.NextN = 0
	}
	if sc.Endpoints == nil {
		sc.Endpoints = []string{}
	}
	if p.CommonDelay.Seconds < 0 {
		p.CommonDelay.Seconds = 0
	}
}

// Validate checks a normalized profile.
func (p *Profile) Validate() error {
	if !idRe.MatchString(p.ID) {
		return errors.New("profile id must be 1-64 letters, digits, - or _")
	}
	if p.Port < 1 || p.Port > 65535 {
		return fmt.Errorf("port %d is not valid (1-65535)", p.Port)
	}
	if p.Scheme != "http" && p.Scheme != "https" {
		return fmt.Errorf("protocol %q is not supported (use http or https)", p.Scheme)
	}
	seen := map[string]bool{}
	for _, e := range p.Endpoints {
		if !idRe.MatchString(e.ID) {
			return fmt.Errorf("endpoint id %q is not valid", e.ID)
		}
		if !validMethod(e.Method) {
			return fmt.Errorf("endpoint %q: method %q is not supported", e.Path, e.Method)
		}
		key := e.Method + " " + e.Path
		if seen[key] {
			return fmt.Errorf("endpoint %s is defined twice", key)
		}
		seen[key] = true
		ids := map[string]bool{}
		for _, r := range e.Responses {
			if !idRe.MatchString(r.ID) {
				return fmt.Errorf("endpoint %s: response id %q is not valid", key, r.ID)
			}
			if ids[r.ID] {
				return fmt.Errorf("endpoint %s: response id %q is used twice", key, r.ID)
			}
			ids[r.ID] = true
			if !responseKinds[r.Kind] {
				return fmt.Errorf("endpoint %s: response type %q is not supported", key, r.Kind)
			}
			if r.Kind == KindHTTP && (r.Status < 100 || r.Status > 999) {
				return fmt.Errorf("endpoint %s: status %d is not valid", key, r.Status)
			}
		}
	}
	if !scenarioModes[p.Scenario.Mode] {
		return fmt.Errorf("scenario %q is not supported", p.Scenario.Mode)
	}
	if p.Scenario.Mode == ScError && (p.Scenario.Status < 100 || p.Scenario.Status > 999) {
		return fmt.Errorf("scenario status %d is not valid", p.Scenario.Status)
	}
	return nil
}

func validMethod(m string) bool {
	for _, x := range Methods {
		if x == m {
			return true
		}
	}
	return false
}

// uniqueName returns name, or "name 2", "name 3"... if it is already used, and marks it used.
func uniqueName(name string, used map[string]bool) string {
	if name == "" {
		name = "Response"
	}
	out := name
	for i := 2; used[strings.ToLower(out)]; i++ {
		out = fmt.Sprintf("%s %d", name, i)
	}
	used[strings.ToLower(out)] = true
	return out
}
