// Package store keeps one JSON file per profile in a data folder.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/abhijitrao/restapi-simulator/internal/model"
)

// ErrNotFound is returned when a profile does not exist.
var ErrNotFound = errors.New("profile not found")

// Store reads and writes profile files.
type Store struct {
	mu  sync.Mutex
	dir string
}

// DefaultDir is %APPDATA%\restsim\profiles on Windows and ~/.config/restsim/profiles on Linux.
func DefaultDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "restsim", "profiles")
}

// New opens (and creates) the data folder.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create data folder: %w", err)
	}
	return &Store{dir: dir}, nil
}

// Dir returns the data folder.
func (s *Store) Dir() string { return s.dir }

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

// List returns all profiles, sorted by port then name. Broken files are skipped and reported.
func (s *Store) List() ([]*model.Profile, []error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, []error{err}
	}
	var out []*model.Profile
	var errs []error
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p, err := ReadFile(filepath.Join(s.dir, e.Name()))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.Name(), err))
			continue
		}
		p.ID = strings.TrimSuffix(e.Name(), ".json")
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Name < out[j].Name
	})
	return out, errs
}

// Get reads one profile.
func (s *Store) Get(id string) (*model.Profile, error) {
	if !model.ValidID(id) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := ReadFile(s.path(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.ID = id
	return p, nil
}

// Save normalizes, validates and writes a profile atomically.
func (s *Store) Save(p *model.Profile) error {
	p.Normalize()
	if err := p.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp := s.path(p.ID) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(p.ID))
}

// Delete removes a profile file.
func (s *Store) Delete(id string) error {
	if !model.ValidID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.path(id))
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

// ReadFile parses and normalizes a profile file.
func ReadFile(path string) (*model.Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse parses and normalizes profile JSON.
func Parse(data []byte) (*model.Profile, error) {
	var p model.Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("not a valid profile file: %w", err)
	}
	if p.SchemaVersion > model.SchemaVersion {
		return nil, fmt.Errorf("profile schemaVersion %d is newer than this app supports (%d)", p.SchemaVersion, model.SchemaVersion)
	}
	p.Normalize()
	return &p, nil
}

// NewID returns a short random id.
func NewID() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// SampleProfile is created on first run so the app is not empty.
func SampleProfile() *model.Profile {
	j := map[string]string{"Content-Type": "application/json"}
	return &model.Profile{
		ID: "pos-devices", Name: "POS Devices", IP: "auto", Port: 8081, BasePath: "/v1/devices/",
		Endpoints: []model.Endpoint{
			{ID: "activate", Method: "POST", Path: "activate", ActiveResponse: "success", Responses: []model.Response{
				{ID: "success", Name: "Success", Kind: model.KindHTTP, Status: 200, DelayMs: 800, Headers: j,
					Body: "{\n  \"status\": \"ACTIVATED\",\n  \"deviceId\": \"T-1001\",\n  \"merchantId\": \"M-2045\"\n}"},
				{ID: "invalid", Name: "Invalid serial", Kind: model.KindHTTP, Status: 400, DelayMs: 300, Headers: j,
					Body: "{\n  \"error\": \"INVALID_SERIAL\",\n  \"message\": \"Serial number not found\"\n}"},
				{ID: "down", Name: "Server down", Kind: model.KindHTTP, Status: 503, DelayMs: 5000, Headers: j,
					Body: "{\n  \"error\": \"SERVICE_UNAVAILABLE\"\n}"},
				{ID: "timeout", Name: "Timeout", Kind: model.KindSocketTimeout, DelayMs: 60000},
			}},
			{ID: "status", Method: "GET", Path: "status", ActiveResponse: "online", Responses: []model.Response{
				{ID: "online", Name: "Online", Kind: model.KindHTTP, Status: 200, DelayMs: 200, Headers: j,
					Body: "{\n  \"deviceId\": \"T-1001\",\n  \"state\": \"ONLINE\"\n}"},
			}},
		},
	}
}
