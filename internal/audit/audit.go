// Package audit records decisions and results without request or response
// content. Local files aren't tamper-proof.
package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"sync"
	"time"
)

// Event is one audit record. Don't add request bodies, queries or secrets.
type Event struct {
	Time              time.Time `json:"time"`
	RequestID         string    `json:"requestId"`
	Phase             string    `json:"phase"` // denied, approval-requested, attempt or result
	Caller            string    `json:"caller"`
	Instance          string    `json:"instance"`
	Tool              string    `json:"tool"`
	Level             string    `json:"level"`
	Target            string    `json:"target,omitempty"`
	Reason            string    `json:"reason,omitempty"`
	Result            string    `json:"result,omitempty"`
	ApprovalID        string    `json:"approvalId,omitempty"`
	UpstreamRequestID string    `json:"upstreamRequestId,omitempty"`
}

// Recorder saves events. If durable is true, Record must not return nil
// until the event is saved to stable storage.
type Recorder interface {
	Record(e Event, durable bool) error
}

// CallerID returns a stable ID that doesn't show the account name. Someone
// who knows the account name can still work out its ID.
func CallerID(instance, account string) string {
	sum := sha256.Sum256([]byte(instance + "\x00" + account))
	return hex.EncodeToString(sum[:8])
}

// Log writes events as JSON lines.
type Log struct {
	mu     sync.Mutex
	w      io.Writer
	file   *os.File
	broken bool
}

// NewStream logs to a stream that can't save durable events.
func NewStream(w io.Writer) *Log { return &Log{w: w} }

// OpenFile opens a private, append-only audit file.
func OpenFile(path string) (*Log, error) {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("ATLAS_AUDIT_FILE must be a regular file")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, errors.New("ATLAS_AUDIT_FILE can't be opened")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		f.Close()
		return nil, errors.New("ATLAS_AUDIT_FILE must be a regular file that only its owner can access (0600)")
	}
	return &Log{w: f, file: f}, nil
}

// Record implements Recorder. After a failed write, the file may end with a
// partial line, so every later event is refused.
func (l *Log) Record(e Event, durable bool) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.broken {
		return errors.New("the audit log stopped after an earlier error")
	}
	if durable && l.file == nil {
		return errors.New("durable audit records need a file")
	}
	if _, err := l.w.Write(append(b, '\n')); err != nil {
		l.broken = true
		return err
	}
	if durable {
		if err := l.file.Sync(); err != nil {
			l.broken = true
			return err
		}
	}
	return nil
}

// Close closes the audit file, if there is one.
func (l *Log) Close() error {
	if l.file != nil {
		return l.file.Close()
	}
	return nil
}
