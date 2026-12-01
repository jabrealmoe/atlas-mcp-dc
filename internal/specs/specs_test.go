package specs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func source(id, product, version, role, prefix, body string, ops int) Source {
	sum := sha256.Sum256([]byte(body))
	return Source{ID: id, Product: product, Version: version, Role: role, PathPrefix: prefix,
		URL: "https://" + AllowedHost + "/" + id, SHA256: hex.EncodeToString(sum[:]), Operations: ops}
}

func TestKeyIgnoresParameterNames(t *testing.T) {
	if a, b := Key("get", "/rest/x/{id}/y/{n}"), Key("GET", "/rest/x/{key}/y/{m}"); a != b || a != "GET /rest/x/{}/y/{}" {
		t.Fatalf("got %q and %q", a, b)
	}
}

func TestSourceValidationRejectsUnsafeSources(t *testing.T) {
	good := source("a", "jira", "1", "primary", "", "{}", 0)
	for name, change := range map[string]func(*Source){
		"http":         func(s *Source) { s.URL = "http://" + AllowedHost + "/a" },
		"other host":   func(s *Source) { s.URL = "https://example.com/a" },
		"suffix host":  func(s *Source) { s.URL = "https://" + AllowedHost + ".example.com/a" },
		"userinfo":     func(s *Source) { s.URL = "https://x@" + AllowedHost + "/a" },
		"port":         func(s *Source) { s.URL = "https://" + AllowedHost + ":8443/a" },
		"path in id":   func(s *Source) { s.ID = "../a" },
		"short hash":   func(s *Source) { s.SHA256 = "abc" },
		"unknown role": func(s *Source) { s.Role = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			s := good
			change(&s)
			if s.validate() == nil {
				t.Fatal("unsafe source was accepted")
			}
		})
	}
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestFetchNeverCachesUnverifiedContent(t *testing.T) {
	s := source("a", "jira", "1", "primary", "", "expected", 0)
	for name, resp := range map[string]struct {
		status int
		body   string
	}{
		"changed":   {200, "tampered"},
		"error":     {500, "expected"},
		"too large": {200, strings.Repeat("x", maxSpecBytes+1)},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: resp.status, Body: io.NopCloser(strings.NewReader(resp.body)), Header: http.Header{}}, nil
			})}
			if err := Fetch(context.Background(), c, s, dir); err == nil {
				t.Fatal("expected an error")
			}
			if files, _ := os.ReadDir(dir); len(files) != 0 {
				t.Fatalf("unverified content was saved: %v", files)
			}
		})
	}
}

func TestFetchRefusesRedirects(t *testing.T) {
	calls := 0
	c := NewHTTPClient()
	c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Request: r, Body: io.NopCloser(strings.NewReader("")),
			Header: http.Header{"Location": {"https://example.com/"}}}, nil
	})
	err := Fetch(context.Background(), c, source("a", "jira", "1", "primary", "", "x", 0), t.TempDir())
	if err == nil || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestLoadChecksCachedFileAgain(t *testing.T) {
	dir := t.TempDir()
	s := source("a", "jira", "1", "primary", "", "good", 0)
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(s, dir); err == nil {
		t.Fatal("a changed cache file was accepted")
	}
}

func TestInventoryRemovesOnlySharedJiraOperations(t *testing.T) {
	docs := map[string]string{
		"jira": `{"info":{"version":"1"},"paths":{"/api/2/issue/{id}":{"parameters":[],"get":{}},"/agile/1.0/board":{"get":{}}}}`,
		"jsm":  `{"info":{"version":"1"},"paths":{"/api/2/issue/{key}":{"get":{}},"/servicedeskapi/info":{"get":{}},"/assets/1.0/x":{"get":{}}}}`,
		"conf": `{"info":{"version":"1"},"paths":{"/rest/api/2/issue/{id}":{"get":{}}}}`,
	}
	l := &Lock{ExpectedUniqueOperations: 5, Sources: []Source{
		source("jira", "jira", "1", "primary", "/rest", docs["jira"], 2),
		source("jsm", "jsm", "1", "primary", "/rest", docs["jsm"], 3),
		source("conf", "confluence", "1", "primary", "", docs["conf"], 1),
	}}
	dir := t.TempDir()
	for id, d := range docs {
		if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(d), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ops, err := Inventory(l, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range ops {
		if o.Domain == "jira" && o.SpecID != "jira" {
			t.Errorf("JSM owns shared operation %s", o.Key)
		}
	}
	l.ExpectedUniqueOperations = 4
	if _, err := Inventory(l, dir); err == nil {
		t.Fatal("an unexpected operation count was accepted")
	}
}

func TestParseRejectsUnexpectedDocuments(t *testing.T) {
	for name, doc := range map[string]string{
		"version":        `{"info":{"version":"2"},"paths":{"/api/2/a":{"get":{}}}}`,
		"count":          `{"info":{"version":"1"},"paths":{}}`,
		"unknown domain": `{"info":{"version":"1"},"paths":{"/other":{"get":{}}}}`,
		"invalid JSON":   `{`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(source("a", "jira", "1", "primary", "/rest", doc, 1), []byte(doc)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestCompareFindsSchemaChanges(t *testing.T) {
	a := `{"info":{"version":"1"},"paths":{"/rest/api/a":{"get":{"x":1,"y":2}}},"components":{"schemas":{"S":{"type":"object"}}}}`
	b := `{"info":{"version":"1"},"paths":{"/rest/api/a":{"get":{"y":2,"x":1}}},"components":{"schemas":{"S":{"type":"string"}}}}`
	d, err := Compare(source("a", "confluence", "1", "primary", "", a, 1), []byte(a), source("b", "confluence", "1", "compare", "", b, 1), []byte(b))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 0 || len(d.SchemasChanged) != 1 {
		t.Fatalf("unexpected difference: %+v", d)
	}
}

func TestCommittedLockFile(t *testing.T) {
	l, err := LoadLock("../../specs/sources.lock.json")
	if err != nil {
		t.Fatal(err)
	}
	if l.ExpectedUniqueOperations != 743 || len(l.Sources) != 4 {
		t.Fatalf("unexpected lock file: %+v", l)
	}
}
