// Package testkit has a small fake Atlassian server. Its responses were
// written for this project and weren't copied from Atlassian.
package testkit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Token is the fake credential that the server accepts.
const Token = "test-token-not-a-secret"

// Prefix is a context path, so tests catch URLs that leave it out.
const Prefix = "/ctx"

// Request is one recorded request.
type Request struct {
	Method, Path, Query, Body string
}

// Server is a fake Atlassian server. The first route with a matching
// "METHOD /path" is used.
type Server struct {
	*httptest.Server
	mu     sync.Mutex
	routes map[string]http.HandlerFunc
	log    []Request
}

// JSON returns a handler with a fixed JSON response.
func JSON(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "req-1")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

// Permissions returns a mypermissions response.
func Permissions(allowed bool, keys ...string) http.HandlerFunc {
	m := map[string]any{}
	for _, k := range keys {
		m[k] = map[string]bool{"havePermission": allowed}
	}
	b, _ := json.Marshal(map[string]any{"permissions": m})
	return JSON(200, string(b))
}

// New starts a server with responses for every Phase 1 tool.
func New(t testing.TB) *Server {
	s := &Server{routes: map[string]http.HandlerFunc{}}
	issue := `{"id":"10001","key":"ABC-1","fields":{"summary":"Example","status":{"name":"Open","iconUrl":"https://x.example/i"},"assignee":null,"priority":{"name":"High"},"issuetype":{"name":"Task"},"project":{"id":"10","key":"ABC","projectTypeKey":"software","avatarUrls":{"48x48":"https://x.example/a"}},"updated":"2026-11-01","customfield_10001":12345678901234567890}}`
	for k, v := range map[string]string{
		"GET /rest/api/2/myself":                          `{"key":"JIRAUSER1"}`,
		"GET /rest/api/user/current":                      `{"type":"known","userKey":"abc123"}`,
		"GET /rest/api/2/issue/ABC-1":                     issue,
		"GET /rest/api/2/issue/10001":                     issue,
		"POST /rest/api/2/search":                         `{"startAt":0,"maxResults":20,"total":1,"issues":[` + issue + `]}`,
		"POST /rest/api/2/issue/10001/comment":            `{"id":"501"}`,
		"GET /rest/api/2/issue/10001/comment/500":         `{"id":"500","body":"Hello","updated":"2026-11-01","author":{"displayName":"Sam"}}`,
		"GET /rest/api/2/project/ABC":                     `{"id":"10","key":"ABC"}`,
		"POST /rest/api/2/version":                        `{"id":"77","name":"1.0"}`,
		"GET /rest/api/2/permissionscheme":                `{"permissionSchemes":[{"id":1,"name":"Default","self":"https://x.example"}]}`,
		"GET /rest/api/2/cluster/nodes":                   `[{"nodeId":"n1","state":"ACTIVE","alive":true,"nodeVersion":"11.3.14","ip":"10.9.8.7"}]`,
		"GET /rest/agile/1.0/board":                       `{"values":[{"id":3,"name":"Board","type":"scrum","self":"https://x.example"}],"isLast":true}`,
		"GET /rest/servicedeskapi/request/ABC-1":          `{"issueId":"10001","issueKey":"ABC-1","serviceDesk":{"projectKey":"ABC"},"reporter":{"displayName":"Ana"},"currentStatus":{"status":"Open"},"requestFieldValues":[{"label":"Summary","value":null}]}`,
		"POST /rest/servicedeskapi/request/10001/comment": `{"id":"600","public":false}`,
		"GET /rest/assets/1.0/object/9":                   `{"id":9,"label":"Laptop","objectKey":"IT-9","archived":false,"objectType":{"name":"Laptop","objectSchemaId":4}}`,
		"GET /rest/api/content/7":                         `{"id":"7","type":"page","status":"current","title":"Page","space":{"key":"DOC"},"version":{"number":3},"body":{"storage":{"value":"<p>old text</p><p>café</p>"}}}`,
		"PUT /rest/api/content/7":                         `{"id":"7","version":{"number":4}}`,
	} {
		s.Handle(k, JSON(200, v))
	}
	s.Handle("DELETE /rest/api/2/issue/10001/comment/500", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	s.Handle("GET /rest/api/2/mypermissions", Permissions(true, "BROWSE_PROJECTS", "ADD_COMMENTS", "DELETE_ALL_COMMENTS",
		"DELETE_OWN_COMMENTS", "ADMINISTER_PROJECTS", "ADMINISTER", "SYSTEM_ADMIN"))
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		path, ok := strings.CutPrefix(r.URL.Path, Prefix)
		s.mu.Lock()
		s.log = append(s.log, Request{r.Method, path, r.URL.RawQuery, string(body)})
		h := s.routes[r.Method+" "+path]
		s.mu.Unlock()
		switch {
		case r.Header.Get("Authorization") != "Bearer "+Token:
			JSON(401, `{}`)(w, r)
		case !ok || h == nil:
			JSON(404, `{"errorMessages":["SECRET-PROJECT is hidden"]}`)(w, r)
		default:
			h(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// Handle adds or replaces a route.
func (s *Server) Handle(route string, h http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes[route] = h
}

// Requests returns the recorded requests. Writes leaves out GET requests and
// searches.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.log...)
}

// Writes returns requests that could have changed something.
func (s *Server) Writes() []Request {
	var out []Request
	for _, r := range s.Requests() {
		if r.Method != http.MethodGet && r.Path != "/rest/api/2/search" {
			out = append(out, r)
		}
	}
	return out
}
