// Package specs downloads, verifies and inventories Atlassian's published
// OpenAPI documents. Documents are cached locally and never committed.
package specs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// AllowedHost is the only host from which specs may be downloaded.
	AllowedHost  = "dac-static.atlassian.com"
	maxSpecBytes = 8 << 20
)

// Source pins one published document by URL and content hash.
type Source struct {
	ID         string `json:"id"`
	Product    string `json:"product"`
	Version    string `json:"version"`
	Role       string `json:"role"` // primary or compare
	URL        string `json:"url"`
	SHA256     string `json:"sha256"`
	PathPrefix string `json:"pathPrefix"`
	Operations int    `json:"operations"`
}

// Lock is the committed list of pinned documents.
type Lock struct {
	CheckedOn                string   `json:"checkedOn"`
	ExpectedUniqueOperations int      `json:"expectedUniqueOperations"`
	Sources                  []Source `json:"sources"`
}

// Operation is one HTTP operation. Key is its identity across documents.
type Operation struct {
	Key         string
	Method      string
	Path        string
	OperationID string
	Tag         string
	Domain      string
	SpecID      string
	Raw         json.RawMessage
}

var (
	idPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	hashPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	paramPattern = regexp.MustCompile(`\{[^{}/]+\}`)
	methods      = []string{"get", "post", "put", "delete", "patch", "head", "options", "trace"}
)

// LoadLock reads and validates a lock file.
func LoadLock(path string) (*Lock, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var l Lock
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, s := range l.Sources {
		if err := s.validate(); err != nil {
			return nil, err
		}
		if seen[s.ID] {
			return nil, fmt.Errorf("duplicate source %q", s.ID)
		}
		seen[s.ID] = true
	}
	if len(l.Sources) == 0 {
		return nil, errors.New("lock file has no sources")
	}
	return &l, nil
}

func (s Source) validate() error {
	if !idPattern.MatchString(s.ID) || strings.Contains(s.ID, "..") {
		return fmt.Errorf("source %q: invalid id", s.ID)
	}
	if !hashPattern.MatchString(s.SHA256) {
		return fmt.Errorf("source %s: sha256 must be 64 lowercase hex characters", s.ID)
	}
	if s.Role != "primary" && s.Role != "compare" {
		return fmt.Errorf("source %s: invalid role %q", s.ID, s.Role)
	}
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "https" || u.Host != AllowedHost || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("source %s: URL must be https://%s/...", s.ID, AllowedHost)
	}
	return nil
}

// Verify reports an error unless b has the pinned hash.
func (s Source) Verify(b []byte) error {
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != s.SHA256 {
		return fmt.Errorf("%s: hash mismatch: got %s, pinned %s; review the upstream change before updating the lock file", s.ID, got, s.SHA256)
	}
	return nil
}

// CachePath returns the local path for a source.
func (s Source) CachePath(dir string) string { return filepath.Join(dir, s.ID+".json") }

// NewHTTPClient returns a client that refuses redirects.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are not allowed for pinned specs")
		},
	}
}

// Fetch downloads a source, verifies it and then writes it to the cache.
func Fetch(ctx context.Context, c *http.Client, s Source, dir string) error {
	if err := s.validate(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", s.ID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: unexpected status %s", s.ID, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSpecBytes+1))
	if err != nil {
		return fmt.Errorf("%s: %w", s.ID, err)
	}
	if len(b) > maxSpecBytes {
		return fmt.Errorf("%s: document exceeds %d bytes", s.ID, maxSpecBytes)
	}
	if err := s.Verify(b); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".spec-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.CachePath(dir))
}

// Load reads a cached source, verifying its hash every time.
func Load(s Source, dir string) ([]byte, error) {
	b, err := os.ReadFile(s.CachePath(dir))
	if err != nil {
		return nil, fmt.Errorf("%s is not cached (run `go run ./tools/specsync fetch`): %w", s.ID, err)
	}
	return b, s.Verify(b)
}

// Key returns the identity of an operation. Path parameter names are ignored
// because the same operation can use different names in different documents.
func Key(method, path string) string {
	return strings.ToUpper(method) + " " + paramPattern.ReplaceAllString(path, "{}")
}

// Domain returns the coverage domain of a full REST path.
func Domain(product, path string) string {
	switch {
	case product == "confluence" && strings.HasPrefix(path, "/rest/api/"):
		return "confluence"
	case product == "confluence":
		return "unknown"
	case strings.HasPrefix(path, "/rest/agile/1.0/"):
		return "agile"
	case strings.HasPrefix(path, "/rest/servicedeskapi/"):
		return "jsm"
	case strings.HasPrefix(path, "/rest/assets/1.0/"):
		return "assets"
	case strings.HasPrefix(path, "/rest/api/2/"), strings.HasPrefix(path, "/rest/auth/1/"):
		return "jira"
	}
	return "unknown"
}

// Parse lists the operations in a document, sorted by key.
func Parse(s Source, b []byte) ([]Operation, error) {
	var doc struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", s.ID, err)
	}
	if doc.Info.Version != s.Version {
		return nil, fmt.Errorf("%s: document version is %q, expected %q", s.ID, doc.Info.Version, s.Version)
	}
	var ops []Operation
	seen := map[string]string{}
	for path, item := range doc.Paths {
		full := s.PathPrefix + path
		for method, raw := range item {
			if !slices.Contains(methods, method) {
				continue
			}
			var meta struct {
				OperationID string   `json:"operationId"`
				Tags        []string `json:"tags"`
			}
			if err := json.Unmarshal(raw, &meta); err != nil {
				return nil, fmt.Errorf("%s: %s %s: %w", s.ID, method, path, err)
			}
			op := Operation{
				Key: Key(method, full), Method: strings.ToUpper(method), Path: full,
				OperationID: meta.OperationID, Domain: Domain(s.Product, full), SpecID: s.ID, Raw: raw,
			}
			if len(meta.Tags) > 0 {
				op.Tag = meta.Tags[0]
			}
			if op.Domain == "unknown" {
				return nil, fmt.Errorf("%s: no domain for %s", s.ID, op.Key)
			}
			if prev, dup := seen[op.Key]; dup {
				return nil, fmt.Errorf("%s: %q and %q share key %s", s.ID, prev, full, op.Key)
			}
			seen[op.Key] = full
			ops = append(ops, op)
		}
	}
	if len(ops) != s.Operations {
		return nil, fmt.Errorf("%s: found %d operations, expected %d", s.ID, len(ops), s.Operations)
	}
	slices.SortFunc(ops, func(a, b Operation) int { return strings.Compare(a.Key, b.Key) })
	return ops, nil
}

// Inventory returns the unique operations from all primary sources. Jira and
// JSM share operations, and the earlier source in the lock file owns them.
// Confluence keys are scoped separately because both products use /rest/api.
func Inventory(l *Lock, dir string) ([]Operation, error) {
	var out []Operation
	seen := map[string]bool{}
	for _, s := range l.Sources {
		if s.Role != "primary" {
			continue
		}
		b, err := Load(s, dir)
		if err != nil {
			return nil, err
		}
		ops, err := Parse(s, b)
		if err != nil {
			return nil, err
		}
		scope := "jira "
		if s.Product == "confluence" {
			scope = "confluence "
		}
		for _, op := range ops {
			if !seen[scope+op.Key] {
				seen[scope+op.Key] = true
				out = append(out, op)
			}
		}
	}
	if len(out) != l.ExpectedUniqueOperations {
		return nil, fmt.Errorf("found %d unique operations, expected %d", len(out), l.ExpectedUniqueOperations)
	}
	return out, nil
}

// Difference describes how two documents differ.
type Difference struct {
	Added, Removed, Changed                      []string
	SchemasAdded, SchemasRemoved, SchemasChanged []string
}

// Compare reports operation and component schema differences.
func Compare(sa Source, a []byte, sb Source, b []byte) (*Difference, error) {
	oa, err := Parse(sa, a)
	if err != nil {
		return nil, err
	}
	ob, err := Parse(sb, b)
	if err != nil {
		return nil, err
	}
	index := func(ops []Operation) map[string]json.RawMessage {
		m := map[string]json.RawMessage{}
		for _, o := range ops {
			m[o.Key] = o.Raw
		}
		return m
	}
	schemas := func(b []byte) (map[string]json.RawMessage, error) {
		var d struct {
			Components struct {
				Schemas map[string]json.RawMessage `json:"schemas"`
			} `json:"components"`
		}
		err := json.Unmarshal(b, &d)
		return d.Components.Schemas, err
	}
	ca, err := schemas(a)
	if err != nil {
		return nil, err
	}
	cb, err := schemas(b)
	if err != nil {
		return nil, err
	}
	var d Difference
	if d.Added, d.Removed, d.Changed, err = diff(index(oa), index(ob)); err != nil {
		return nil, err
	}
	if d.SchemasAdded, d.SchemasRemoved, d.SchemasChanged, err = diff(ca, cb); err != nil {
		return nil, err
	}
	return &d, nil
}

func diff(a, b map[string]json.RawMessage) (added, removed, changed []string, err error) {
	for k, vb := range b {
		va, ok := a[k]
		if !ok {
			added = append(added, k)
			continue
		}
		x, err := canonical(va)
		if err != nil {
			return nil, nil, nil, err
		}
		y, err := canonical(vb)
		if err != nil {
			return nil, nil, nil, err
		}
		if !bytes.Equal(x, y) {
			changed = append(changed, k)
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			removed = append(removed, k)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	slices.Sort(changed)
	return added, removed, changed, nil
}

// canonical re-encodes JSON with sorted keys and exact numbers.
func canonical(raw json.RawMessage) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}
