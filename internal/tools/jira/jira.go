// Package jira contains the Jira platform and Agile tools.
package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/pipeline"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/toolkit"
)

const (
	issueRef  = `{"type":"string","pattern":"^([A-Za-z][A-Za-z0-9_]{0,254}-[1-9][0-9]{0,17}|[1-9][0-9]{0,17})$","description":"Issue key or numeric ID"}`
	numericID = `{"type":"string","pattern":"^[1-9][0-9]{0,17}$"}`
	issueOut  = `{"type":"object","additionalProperties":false,"required":["id","key","fields"],"properties":{"id":{"type":"string"},"key":{"type":"string"},"fields":{"type":"object","description":"A missing field wasn't returned. A null field has no value."}}}`
)

var basicFields = []string{"summary", "status", "assignee", "priority", "issuetype", "project", "updated"}

// Definitions returns the Jira tools.
func Definitions(e *pipeline.Env, cat *catalog.Catalog) []pipeline.Definition {
	def := func(name, in, out string, f func(context.Context, json.RawMessage) (*pipeline.Plan, error)) pipeline.Definition {
		return pipeline.Definition{Meta: toolkit.Meta(cat, name), Input: json.RawMessage(in), Output: json.RawMessage(out), Prepare: f}
	}
	t := tools{e}
	return []pipeline.Definition{
		def("jira_issue_get",
			`{"type":"object","additionalProperties":false,"required":["issue"],"properties":{"issue":`+issueRef+`,"fields":{"type":"array","maxItems":20,"uniqueItems":true,"description":"More fields to return","items":{"type":"string","pattern":"^(description|labels|components|reporter|created|duedate|fixVersions|resolution|customfield_[1-9][0-9]{0,9})$"}}}}`,
			issueOut, t.issueGet),
		def("jira_issue_search",
			`{"type":"object","additionalProperties":false,"required":["jql"],"properties":{"jql":{"type":"string","minLength":1,"maxLength":4000},"maxResults":{"type":"integer","minimum":1,"maximum":50,"default":20},"cursor":{"type":"string","maxLength":4096,"description":"nextCursor from the previous page"}}}`,
			`{"type":"object","additionalProperties":false,"required":["issues"],"properties":{"issues":{"type":"array","items":`+issueOut+`},"nextCursor":{"type":"string"},"limitReached":{"type":"boolean","description":"There are more results than paging allows. Narrow the search."}}}`,
			t.issueSearch),
		def("jira_comment_add",
			`{"type":"object","additionalProperties":false,"required":["issue","body"],"properties":{"issue":`+issueRef+`,"body":{"type":"string","minLength":1,"maxLength":30000,"description":"Comment text, usually Jira wiki markup"}}}`,
			`{"type":"object","additionalProperties":false,"required":["issueKey","commentId"],"properties":{"issueKey":{"type":"string"},"commentId":{"type":"string"}}}`,
			t.commentAdd),
		def("jira_comment_delete",
			`{"type":"object","additionalProperties":false,"required":["issue","commentId"],"properties":{"issue":`+issueRef+`,"commentId":`+numericID+`}}`,
			`{"type":"object","additionalProperties":false,"required":["issueKey","commentId","deleted"],"properties":{"issueKey":{"type":"string"},"commentId":{"type":"string"},"deleted":{"const":true}}}`,
			t.commentDelete),
		def("jira_board_list",
			`{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string","minLength":1,"maxLength":100},"type":{"enum":["scrum","kanban"]},"maxResults":{"type":"integer","minimum":1,"maximum":50,"default":20},"cursor":{"type":"string","maxLength":4096,"description":"nextCursor from the previous page"}}}`,
			`{"type":"object","additionalProperties":false,"required":["boards"],"properties":{"boards":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["id","name","type"],"properties":{"id":{"type":"integer"},"name":{"type":"string"},"type":{"type":"string"}}}},"nextCursor":{"type":"string"},"limitReached":{"type":"boolean","description":"There are more results than paging allows. Use a filter."}}}`,
			t.boardList),
		def("jira_version_create",
			`{"type":"object","additionalProperties":false,"required":["project","name"],"properties":{"project":{"type":"string","pattern":"^([A-Z][A-Z0-9_]{0,254}|[1-9][0-9]{0,17})$","description":"Project key or numeric ID"},"name":{"type":"string","minLength":1,"maxLength":255},"description":{"type":"string","maxLength":2000},"releaseDate":{"type":"string","pattern":"^[0-9]{4}-[0-9]{2}-[0-9]{2}$","description":"Planned release date (YYYY-MM-DD)"}}}`,
			`{"type":"object","additionalProperties":false,"required":["id","name","projectKey"],"properties":{"id":{"type":"string"},"name":{"type":"string"},"projectKey":{"type":"string"}}}`,
			t.versionCreate),
		def("jira_permission_scheme_list", `{"type":"object","additionalProperties":false}`,
			`{"type":"object","additionalProperties":false,"required":["schemes"],"properties":{"schemes":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["id","name"],"properties":{"id":{"type":"integer"},"name":{"type":"string"},"description":{"type":"string"}}}}}}`,
			t.schemeList),
		def("jira_cluster_node_list", `{"type":"object","additionalProperties":false}`,
			`{"type":"object","additionalProperties":false,"required":["nodes"],"properties":{"nodes":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["id","state","alive"],"properties":{"id":{"type":"string"},"state":{"type":"string"},"alive":{"type":"boolean"},"version":{"type":"string"}}}}}}`,
			t.nodeList),
	}
}

type tools struct{ *pipeline.Env }

type issue struct {
	ID     string                     `json:"id"`
	Key    string                     `json:"key"`
	Fields map[string]json.RawMessage `json:"fields"`
}

func (i issue) project() (p struct {
	ID             string `json:"id"`
	Key            string `json:"key"`
	ProjectTypeKey string `json:"projectTypeKey"`
}) {
	_ = json.Unmarshal(i.Fields["project"], &p) // A missing project fails the scope check.
	return p
}

// compact keeps only the requested fields.
func (i issue) compact(fields []string) (map[string]any, error) {
	out := map[string]any{}
	for _, name := range fields {
		raw, ok := i.Fields[name]
		if !ok {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if name == "project" {
			v = i.project().Key
		} else if !strings.HasPrefix(name, "customfield_") {
			// Custom fields can have any structure, so return them unchanged.
			v = label(v)
		}
		out[name] = v
	}
	return map[string]any{"id": i.ID, "key": i.Key, "fields": out}, nil
}

// label replaces standard Jira objects with their display names.
func label(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = label(x[i])
		}
		return out
	case map[string]any:
		for _, k := range []string{"displayName", "name", "value", "key"} {
			if s, ok := x[k].(string); ok {
				return s
			}
		}
	}
	return v
}

// resolve finds an issue's permanent ID and current project. Issue keys can
// be old, because issues can move and projects can be renamed.
func (t tools) resolve(ctx context.Context, ref string) (*issue, error) {
	var i issue
	if _, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/api/2/issue/{}", Args: []string{ref},
		Query: url.Values{"fields": {"project"}, "updateHistory": {"false"}}, Read: true}, &i); err != nil {
		return nil, err
	}
	if i.ID == "" || i.Key == "" || i.project().Key == "" {
		return nil, errors.New("the issue is missing its ID, key or project")
	}
	return &i, nil
}

func (t tools) issueGet(_ context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	var a struct {
		Issue  string   `json:"issue"`
		Fields []string `json:"fields"`
	}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	fields := append(slices.Clone(basicFields), a.Fields...)
	return &pipeline.Plan{Target: a.Issue, Execute: func(ctx context.Context) (*pipeline.Result, error) {
		var i issue
		id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/api/2/issue/{}", Args: []string{a.Issue},
			Query: url.Values{"fields": {strings.Join(fields, ",")}, "updateHistory": {"false"}}, Read: true}, &i)
		if err != nil {
			return nil, err
		}
		data, err := i.compact(fields)
		return &pipeline.Result{Data: data, Scope: i.project().Key, RequestID: id}, err
	}}, nil
}

func (t tools) issueSearch(_ context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	a := struct {
		JQL        string `json:"jql"`
		MaxResults int    `json:"maxResults"`
		Cursor     string `json:"cursor"`
	}{MaxResults: 20}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("search %d %s", a.MaxResults, a.JQL)
	start, err := toolkit.Start(t.Sealer, t.Caller, key, a.Cursor)
	if err != nil {
		return nil, err
	}
	jql := a.JQL
	if projects, restricted := t.Policy.Allowlist("project"); restricted {
		if jql, err = scopeJQL(jql, projects); err != nil {
			return nil, err
		}
	}
	return &pipeline.Plan{Target: "search", Execute: func(ctx context.Context) (*pipeline.Result, error) {
		var r struct {
			Issues []issue `json:"issues"`
			Total  *int    `json:"total"`
		}
		id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodPost, Path: "/rest/api/2/search", Read: true,
			Body: map[string]any{"jql": jql, "startAt": start, "maxResults": a.MaxResults, "fields": basicFields}}, &r)
		if err != nil {
			return nil, err
		}
		issues := []any{}
		for _, i := range r.Issues {
			if !t.Policy.InScope("project", i.project().Key) {
				continue
			}
			c, err := i.compact(basicFields)
			if err != nil {
				return nil, err
			}
			issues = append(issues, c)
		}
		// Jira may return fewer issues than requested. Don't return the total,
		// because it could reveal restricted data.
		next := start + len(r.Issues)
		more := len(r.Issues) == a.MaxResults
		if r.Total != nil {
			more = next < *r.Total
		}
		data := map[string]any{"issues": issues}
		if err := t.page(data, key, next, more && len(r.Issues) > 0); err != nil {
			return nil, err
		}
		return &pipeline.Result{Data: data, Filtered: true, RequestID: id}, nil
	}}, nil
}

// page adds a cursor, or shows that the paging limit was reached.
func (t tools) page(data map[string]any, key string, next int, more bool) error {
	if !more {
		return nil
	}
	if next > toolkit.MaxOffset {
		data["limitReached"] = true
		return nil
	}
	c, err := toolkit.NextCursor(t.Sealer, t.Caller, key, next)
	data["nextCursor"] = c
	return err
}

func (t tools) commentAdd(ctx context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	var a struct {
		Issue string `json:"issue"`
		Body  string `json:"body"`
	}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	i, err := t.resolve(ctx, a.Issue)
	if err != nil {
		return nil, err
	}
	return &pipeline.Plan{Target: "issue:" + i.ID, Scope: i.project().Key, IssueID: i.ID,
		Check: func(context.Context) error {
			// Comments added through this API may be visible to customers. If
			// the project type is missing, refuse the comment.
			if k := i.project().ProjectTypeKey; k == "" || k == "service_desk" {
				return apperr.New(apperr.ValidationFailed, "This is a Service Management issue, or its project type is unknown. Nothing was added.",
					"Use jsm_request_comment_add, if available, so the visibility is clear.")
			}
			return nil
		},
		Execute: func(ctx context.Context) (*pipeline.Result, error) {
			var r struct {
				ID string `json:"id"`
			}
			id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodPost, Path: "/rest/api/2/issue/{}/comment",
				Args: []string{i.ID}, Body: map[string]string{"body": a.Body}}, &r)
			return &pipeline.Result{Data: map[string]any{"issueKey": i.Key, "commentId": r.ID}, RequestID: id}, err
		}}, nil
}

func (t tools) commentDelete(ctx context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	var a struct {
		Issue     string `json:"issue"`
		CommentID string `json:"commentId"`
	}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	i, err := t.resolve(ctx, a.Issue)
	if err != nil {
		return nil, err
	}
	var c struct {
		ID      string `json:"id"`
		Body    string `json:"body"`
		Updated string `json:"updated"`
		Author  struct {
			DisplayName string `json:"displayName"`
		} `json:"author"`
	}
	if _, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/api/2/issue/{}/comment/{}",
		Args: []string{i.ID, a.CommentID}, Read: true}, &c); err != nil {
		return nil, err
	}
	if c.ID != a.CommentID {
		return nil, errors.New("Jira returned a different comment")
	}
	return &pipeline.Plan{Target: "issue:" + i.ID + "/comment:" + c.ID, Scope: i.project().Key, IssueID: i.ID,
		Summary: fmt.Sprintf("Permanently delete comment %s on %s. This can't be undone.\nAuthor: %s\nLast updated: %s\nComment: %s",
			c.ID, atlassian.Clean(i.Key, 64), toolkit.Quote(c.Author.DisplayName, 80), atlassian.Clean(c.Updated, 40), toolkit.Quote(c.Body, 300)),
		Fingerprint: toolkit.Fingerprint(i.ID, i.Key, c.ID, c.Updated, c.Author.DisplayName, c.Body),
		Execute: func(ctx context.Context) (*pipeline.Result, error) {
			id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodDelete, Path: "/rest/api/2/issue/{}/comment/{}", Args: []string{i.ID, c.ID}}, nil)
			return &pipeline.Result{Data: map[string]any{"issueKey": i.Key, "commentId": c.ID, "deleted": true}, RequestID: id}, err
		}}, nil
}

func (t tools) boardList(_ context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	a := struct {
		Name       string `json:"name"`
		Type       string `json:"type"`
		MaxResults int    `json:"maxResults"`
		Cursor     string `json:"cursor"`
	}{MaxResults: 20}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("boards %d %q %q", a.MaxResults, a.Name, a.Type)
	start, err := toolkit.Start(t.Sealer, t.Caller, key, a.Cursor)
	if err != nil {
		return nil, err
	}
	return &pipeline.Plan{Target: "boards", Execute: func(ctx context.Context) (*pipeline.Result, error) {
		q := url.Values{"startAt": {strconv.Itoa(start)}, "maxResults": {strconv.Itoa(a.MaxResults)}}
		if a.Name != "" {
			q.Set("name", a.Name)
		}
		if a.Type != "" {
			q.Set("type", a.Type)
		}
		// The spec shows one board here, but its paging options mean the
		// response should be a page. If "values" is missing, return an error
		// so it doesn't look like there are no boards.
		var r struct {
			Values *[]struct {
				ID   json.Number `json:"id"`
				Name string      `json:"name"`
				Type string      `json:"type"`
			} `json:"values"`
			IsLast *bool `json:"isLast"`
		}
		id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/agile/1.0/board", Query: q, Read: true}, &r)
		if err != nil {
			return nil, err
		}
		if r.Values == nil {
			return nil, apperr.New(apperr.Upstream, "Jira returned boards in an unexpected format.", "Ask the operator to check the product version.")
		}
		n := len(*r.Values)
		more := n == a.MaxResults
		if r.IsLast != nil {
			more = !*r.IsLast
		}
		data := map[string]any{"boards": *r.Values}
		if err := t.page(data, key, start+n, more && n > 0); err != nil {
			return nil, err
		}
		return &pipeline.Result{Data: data, RequestID: id}, nil
	}}, nil
}

func (t tools) versionCreate(ctx context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	var a struct {
		Project     string `json:"project"`
		Name        string `json:"name"`
		Description string `json:"description"`
		ReleaseDate string `json:"releaseDate"`
	}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	var p struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if _, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/api/2/project/{}", Args: []string{a.Project}, Read: true}, &p); err != nil {
		return nil, err
	}
	projectID, err := strconv.ParseInt(p.ID, 10, 64)
	if err != nil || p.Key == "" {
		return nil, errors.New("the project is missing its ID or key")
	}
	return &pipeline.Plan{Target: "project:" + p.ID, Scope: p.Key, ProjectID: p.ID,
		Execute: func(ctx context.Context) (*pipeline.Result, error) {
			body := map[string]any{"projectId": projectID, "name": a.Name}
			if a.Description != "" {
				body["description"] = a.Description
			}
			if a.ReleaseDate != "" {
				body["releaseDate"] = a.ReleaseDate
			}
			var r struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodPost, Path: "/rest/api/2/version", Body: body}, &r)
			return &pipeline.Result{Data: map[string]any{"id": r.ID, "name": r.Name, "projectKey": p.Key}, RequestID: id}, err
		}}, nil
}

func (t tools) schemeList(context.Context, json.RawMessage) (*pipeline.Plan, error) {
	return &pipeline.Plan{Target: "permission-schemes", Execute: func(ctx context.Context) (*pipeline.Result, error) {
		var r struct {
			Schemes *[]struct {
				ID          json.Number `json:"id"`
				Name        string      `json:"name"`
				Description string      `json:"description,omitempty"`
			} `json:"permissionSchemes"`
		}
		id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/api/2/permissionscheme", Read: true}, &r)
		if err != nil {
			return nil, err
		}
		if r.Schemes == nil {
			return nil, errors.New("permissionSchemes is missing")
		}
		return &pipeline.Result{Data: map[string]any{"schemes": *r.Schemes}, RequestID: id}, nil
	}}, nil
}

func (t tools) nodeList(context.Context, json.RawMessage) (*pipeline.Plan, error) {
	return &pipeline.Plan{Target: "cluster", Execute: func(ctx context.Context) (*pipeline.Result, error) {
		// The spec shows one node but describes a list. Decoding fails if the
		// response isn't a list.
		var r []struct {
			NodeID, State, NodeVersion string
			Alive                      bool
		}
		id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/api/2/cluster/nodes", Read: true}, &r)
		if err != nil {
			return nil, err
		}
		nodes := []any{}
		for _, n := range r {
			nodes = append(nodes, map[string]any{"id": n.NodeID, "state": n.State, "alive": n.Alive, "version": n.NodeVersion})
		}
		return &pipeline.Result{Data: map[string]any{"nodes": nodes}, RequestID: id}, nil
	}}, nil
}
