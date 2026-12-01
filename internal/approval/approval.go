// Package approval creates one-time approvals for one exact action.
//
// Used approvals are kept in memory, so this package is only safe for a
// single process. HTTP deployments need a shared store (see decision D007).
package approval

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/seal"
)

const (
	// TTL is how long a person has to respond.
	TTL     = 5 * time.Minute
	purpose = "approval-v1"
	maxUsed = 10000
)

// ErrInvalid is returned for every approval that can't be used.
var ErrInvalid = errors.New("the approval is invalid, expired, already used or for another action")

// Binding identifies the exact action a person sees. Changing any field
// makes the approval invalid.
type Binding struct {
	Caller, Instance, Tool, Arguments, Target string
}

func (b Binding) digest() string {
	j, _ := json.Marshal(b) // A struct of strings always encodes.
	sum := sha256.Sum256(j)
	return hex.EncodeToString(sum[:])
}

type state struct {
	ID      string `json:"i"`
	Digest  string `json:"d"`
	Expires int64  `json:"e"`
}

// Manager issues and consumes approvals.
type Manager struct {
	sealer *seal.Sealer
	now    func() time.Time
	mu     sync.Mutex
	used   map[string]time.Time
}

// NewManager returns a manager. A nil clock uses the system clock.
func NewManager(s *seal.Sealer, now func() time.Time) *Manager {
	if now == nil {
		now = time.Now
	}
	return &Manager{sealer: s, now: now, used: map[string]time.Time{}}
}

// Issue returns an approval ID and a signed state for the client to return.
func (m *Manager) Issue(b Binding) (id, sealed string, err error) {
	var n [16]byte
	rand.Read(n[:])
	id = hex.EncodeToString(n[:])
	sealed, err = m.sealer.Seal(purpose, state{ID: id, Digest: b.digest(), Expires: m.now().Add(TTL).UnixNano()})
	return id, sealed, err
}

// Consume checks a state and uses it up. Call it for every response, even
// when the person says no, so the same state can't be used again.
func (m *Manager) Consume(sealed string, b Binding) (string, error) {
	var s state
	if err := m.sealer.Open(purpose, sealed, &s); err != nil {
		return "", ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for id, exp := range m.used {
		if !now.Before(exp) {
			delete(m.used, id)
		}
	}
	expires := time.Unix(0, s.Expires)
	if _, done := m.used[s.ID]; done || !now.Before(expires) || len(m.used) >= maxUsed {
		return s.ID, ErrInvalid
	}
	// Use it up before comparing, so one approval can't be tried on
	// several different actions.
	m.used[s.ID] = expires
	if s.Digest != b.digest() {
		return s.ID, ErrInvalid
	}
	return s.ID, nil
}
