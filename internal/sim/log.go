package sim

import (
	"sync"
	"time"
)

const maxLogEntries = 500

// LogEntry is one call from the device.
type LogEntry struct {
	Seq         int64             `json:"seq"`
	Time        time.Time         `json:"time"`
	RemoteIP    string            `json:"remoteIp"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	ReqHeaders  map[string]string `json:"reqHeaders,omitempty"`
	ReqBody     string            `json:"reqBody,omitempty"`
	Endpoint    string            `json:"endpoint,omitempty"` // endpoint id
	Response    string            `json:"response,omitempty"` // response name
	Status      int               `json:"status"`             // 0 = no HTTP status (failure)
	Outcome     string            `json:"outcome"`            // short text for the log table
	RespHeaders map[string]string `json:"respHeaders,omitempty"`
	RespBody    string            `json:"respBody,omitempty"`
	Scenario    bool              `json:"scenario"`
	Pending     bool              `json:"pending"`
	DurationMs  int64             `json:"durationMs"`
}

// Log keeps the newest entries of one profile in memory.
type Log struct {
	mu      sync.Mutex
	entries []*LogEntry
	seq     int64
	version int64
	// OnDone, if set, is called with a copy of each entry when it finishes.
	OnDone func(LogEntry)
}

func (l *Log) add(e *LogEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	l.version++
	e.Seq = l.seq
	l.entries = append(l.entries, e)
	if len(l.entries) > maxLogEntries {
		l.entries = l.entries[len(l.entries)-maxLogEntries:]
	}
}

// update changes an entry under the log lock.
func (l *Log) update(e *LogEntry, fn func(*LogEntry)) {
	l.mu.Lock()
	fn(e)
	l.version++
	done, cp := l.OnDone, *e
	l.mu.Unlock()
	if done != nil && !cp.Pending {
		done(cp)
	}
}

// Snapshot returns copies of the entries, newest first, and the log version.
func (l *Log) Snapshot(limit int) ([]LogEntry, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit <= 0 || limit > len(l.entries) {
		limit = len(l.entries)
	}
	out := make([]LogEntry, 0, limit)
	for i := len(l.entries) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, *l.entries[i])
	}
	return out, l.version
}

// Version returns the log version; it changes on every add or update.
func (l *Log) Version() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.version
}

// Clear removes all entries.
func (l *Log) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = nil
	l.version++
}
