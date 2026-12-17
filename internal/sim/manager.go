package sim

import (
	"crypto/tls"
	"sync"

	"github.com/abhijitrao/restapi-simulator/internal/model"
)

// Manager holds one Server per profile.
type Manager struct {
	mu      sync.Mutex
	servers map[string]*Server
	// OnScenarioDone is called when a "next N" scenario has used up its requests.
	OnScenarioDone func(id string)
	// OnLog, if set, gets every finished request (used by headless mode).
	OnLog func(profile string, e LogEntry)
	// TLS and CA are used by HTTPS profiles; nil means HTTPS is not available.
	TLS func() *tls.Config
	CA  func() []byte
}

// NewManager makes an empty manager.
func NewManager() *Manager { return &Manager{servers: map[string]*Server{}} }

// Ensure returns the server for a profile, creating it, or updating its config.
func (m *Manager) Ensure(p *model.Profile) (*Server, error) {
	m.mu.Lock()
	s, ok := m.servers[p.ID]
	if !ok {
		s = newServer(p, func(id string) {
			if m.OnScenarioDone != nil {
				m.OnScenarioDone(id)
			}
		})
		s.tlsConfig, s.caPEM = m.TLS, m.CA
		if m.OnLog != nil {
			name := p.Name
			s.Log.OnDone = func(e LogEntry) { m.OnLog(name, e) }
		}
		m.servers[p.ID] = s
		m.mu.Unlock()
		return s, nil
	}
	m.mu.Unlock()
	return s, s.Update(p)
}

// Get returns the server of a profile, or nil.
func (m *Manager) Get(id string) *Server {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.servers[id]
}

// Remove stops and forgets a profile's server.
func (m *Manager) Remove(id string) {
	m.mu.Lock()
	s := m.servers[id]
	delete(m.servers, id)
	m.mu.Unlock()
	if s != nil {
		s.Stop()
	}
}

// StopAll stops every server.
func (m *Manager) StopAll() {
	m.mu.Lock()
	list := make([]*Server, 0, len(m.servers))
	for _, s := range m.servers {
		list = append(list, s)
	}
	m.mu.Unlock()
	for _, s := range list {
		s.Stop()
	}
}
