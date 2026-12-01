package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/audit"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/config"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/mcpserver"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/pipeline"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/testkit"
)

type recorder struct {
	mu     sync.Mutex
	events []audit.Event
	fail   bool // fail durable records
}

func (r *recorder) Record(e audit.Event, durable bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if durable && r.fail {
		return errors.New("disk full")
	}
	r.events = append(r.events, e)
	return nil
}

func (r *recorder) has(phase, reason string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.events, func(e audit.Event) bool { return e.Phase == phase && (reason == "" || e.Reason == reason) })
}

var toolsets = map[string]string{
	"jira":       "issues,agile,projects,administration,system",
	"jsm":        "requests,assets",
	"confluence": "content",
}

type fixture struct {
	up  *testkit.Server
	rec *recorder
	p   *pipeline.Pipeline
	cat *catalog.Catalog
}

// setup turns on every toolset, writes and approvals. Tests then limit them.
// A value of "-" removes a setting.
func setup(t *testing.T, server string, level catalog.Tier, overrides map[string]string) *fixture {
	t.Helper()
	f := &fixture{up: testkit.New(t), rec: &recorder{}}
	var err error
	if f.cat, err = catalog.Load(); err != nil {
		t.Fatal(err)
	}
	version := "11.3.14"
	if server == "confluence" {
		version = "10.2.23"
	}
	env := map[string]string{
		"ATLAS_INSTANCE_ALIAS": "test", "ATLAS_BASE_URL": f.up.URL + testkit.Prefix, "ATLAS_ALLOW_LOOPBACK_HTTP": "true",
		"ATLAS_PRODUCT_VERSION": version, "ATLAS_TOKEN": testkit.Token, "ATLAS_ACCESS_LEVEL": catalog.TierNames[level],
		"ATLAS_READ_ONLY": "false", "ATLAS_ALLOW_DESTRUCTIVE": "true", "ATLAS_APPROVAL_MODE": "client",
		"ATLAS_AUDIT_FILE": filepath.Join(t.TempDir(), "a.jsonl"), "ATLAS_TOOLSETS": toolsets[server],
	}
	if level == catalog.Admin {
		env["ATLAS_ENABLE_ADMIN"] = "true"
	}
	if level == catalog.SysAdmin {
		env["ATLAS_ENABLE_SYSADMIN"] = "true"
	}
	maps.Copy(env, overrides)
	var environ []string
	for k, v := range env {
		if v != "-" {
			environ = append(environ, k+"="+v)
		}
	}
	cfg, err := config.Load(server, environ, f.cat)
	if err != nil {
		t.Fatal(err)
	}
	client, err := atlassian.New(atlassian.Options{BaseURL: cfg.BaseURL, Token: testkit.Token, Loopback: cfg.Loopback})
	if err != nil {
		t.Fatal(err)
	}
	if f.p, err = Build(cfg, f.cat, client, "account", f.rec); err != nil {
		t.Fatal(err)
	}
	return f
}

// validArgs has one working call for every tool.
var validArgs = map[string]string{
	"jira_issue_get":               `{"issue":"ABC-1","fields":["customfield_10001"]}`,
	"jira_issue_search":            `{"jql":"project = ABC"}`,
	"jira_comment_add":             `{"issue":"ABC-1","body":"hi"}`,
	"jira_comment_delete":          `{"issue":"ABC-1","commentId":"500"}`,
	"jira_board_list":              `{}`,
	"jira_version_create":          `{"project":"ABC","name":"1.0"}`,
	"jira_permission_scheme_list":  `{}`,
	"jira_cluster_node_list":       `{}`,
	"jsm_request_get":              `{"request":"ABC-1","includeFields":true}`,
	"jsm_request_comment_add":      `{"request":"ABC-1","body":"hi","visibility":"internal"}`,
	"jsm_assets_object_get":        `{"id":"9"}`,
	"confluence_page_get":          `{"id":"7","includeBody":true}`,
	"confluence_page_text_replace": `{"id":"7","expectedVersion":3,"find":"old text","replace":"new text"}`,
}

func (f *fixture) call(t *testing.T, c pipeline.Call) *pipeline.Outcome {
	t.Helper()
	if c.Args == nil {
		c.Args = json.RawMessage(validArgs[c.Name])
	}
	out, err := f.p.Call(context.Background(), c)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	return out
}

// approve asks for approval and then accepts it.
func (f *fixture) approve(t *testing.T, name string) *pipeline.Outcome {
	t.Helper()
	out := f.call(t, pipeline.Call{Name: name, CanAsk: true})
	if out.Approval == nil {
		t.Fatalf("%s didn't ask for approval: %+v", name, out.Err)
	}
	return f.call(t, pipeline.Call{Name: name, CanAsk: true, Decision: &pipeline.Decision{State: out.Approval.State, Approved: true}})
}

func wantCode(t *testing.T, out *pipeline.Outcome, code apperr.Code) {
	t.Helper()
	if out.Err == nil || out.Err.Code != code {
		t.Fatalf("got err=%+v json=%s, want %s", out.Err, out.JSON, code)
	}
}

func wantNoWrites(t *testing.T, f *fixture) {
	t.Helper()
	if w := f.up.Writes(); len(w) != 0 {
		t.Fatalf("unexpected writes: %+v", w)
	}
}

// Every tool is tested at every access level. Listing and calling must agree.
func TestAccessMatrix(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range cat.Tools {
		for level := catalog.User; level <= catalog.SysAdmin; level++ {
			t.Run(tool.Name+"/"+catalog.TierNames[level], func(t *testing.T) {
				f := setup(t, tool.Server, level, nil)
				allowed := level >= tool.Level()
				if listed := slices.ContainsFunc(f.p.List(), func(l pipeline.Listed) bool { return l.Meta.Name == tool.Name }); listed != allowed {
					t.Fatalf("listed=%t, want %t", listed, allowed)
				}
				if !allowed {
					_, err := f.p.Call(context.Background(), pipeline.Call{Name: tool.Name, Args: json.RawMessage(validArgs[tool.Name])})
					if !errors.Is(err, pipeline.ErrUnknownTool) || len(f.up.Requests()) != 0 || !f.rec.has("denied", "access level") {
						t.Fatalf("err=%v requests=%v", err, f.up.Requests())
					}
					return
				}
				var out *pipeline.Outcome
				if tool.NeedsApproval() {
					out = f.approve(t, tool.Name)
				} else {
					out = f.call(t, pipeline.Call{Name: tool.Name})
				}
				if out.Err != nil {
					t.Fatalf("call failed: %+v", out.Err)
				}
				want := 0
				if tool.Effect != "read" {
					want = 1
				}
				if len(f.up.Writes()) != want || f.rec.has("attempt", "") != (want == 1) {
					t.Fatalf("writes=%v events=%+v", f.up.Writes(), f.rec.events)
				}
			})
		}
	}
}

func TestEveryToolRejectsInvalidInputAndHandlesErrors(t *testing.T) {
	cat, _ := catalog.Load()
	for _, tool := range cat.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			f := setup(t, tool.Server, catalog.SysAdmin, nil)
			out := f.call(t, pipeline.Call{Name: tool.Name, Args: json.RawMessage(`{"unexpected":1}`)})
			wantCode(t, out, apperr.ValidationFailed)
			if len(f.up.Requests()) != 0 {
				t.Fatal("invalid input reached Atlassian")
			}
			f.up.Config.Handler = http.HandlerFunc(testkit.JSON(404, `{"errorMessages":["SECRET"]}`))
			out = f.call(t, pipeline.Call{Name: tool.Name, CanAsk: true})
			if out.Err == nil || strings.Contains(fmt.Sprint(out.Err), "SECRET") {
				t.Fatalf("unexpected outcome: %+v", out)
			}
		})
	}
}

func TestDefaultsAreReadOnlyUser(t *testing.T) {
	for server := range toolsets {
		f := setup(t, server, catalog.User, map[string]string{"ATLAS_ACCESS_LEVEL": "-", "ATLAS_READ_ONLY": "-",
			"ATLAS_ALLOW_DESTRUCTIVE": "-", "ATLAS_AUDIT_FILE": "-", "ATLAS_APPROVAL_MODE": "-", "ATLAS_TOOLSETS": "-"})
		list := f.p.List()
		if len(list) == 0 {
			t.Fatalf("%s has no default tools", server)
		}
		for _, l := range list {
			if l.Meta.Effect != "read" || l.Meta.Tier != "user" {
				t.Errorf("%s is on by default", l.Meta.Name)
			}
		}
		for _, tool := range f.cat.ForServer(server) {
			if tool.Effect == "read" {
				continue
			}
			if _, err := f.p.Call(context.Background(), pipeline.Call{Name: tool.Name, Args: json.RawMessage(validArgs[tool.Name])}); !errors.Is(err, pipeline.ErrUnknownTool) {
				t.Errorf("%s can be called in read-only mode: %v", tool.Name, err)
			}
		}
		wantNoWrites(t, f)
	}
}

func TestResultsLeaveOutExtraDataAndKeepExactValues(t *testing.T) {
	f := setup(t, "jira", catalog.SysAdmin, nil)
	issue := string(f.call(t, pipeline.Call{Name: "jira_issue_get"}).JSON)
	for _, want := range []string{`"untrusted":true`, `"status":"Open"`, `"assignee":null`, `"customfield_10001":12345678901234567890`} {
		if !strings.Contains(issue, want) {
			t.Errorf("missing %s in %s", want, issue)
		}
	}
	nodes := string(f.call(t, pipeline.Call{Name: "jira_cluster_node_list"}).JSON)
	for _, bad := range []string{"avatarUrls", "iconUrl", "10.9.8.7", "https://"} {
		if strings.Contains(issue+nodes, bad) {
			t.Errorf("the result includes %s", bad)
		}
	}
}

func TestOversizedResultsFailWithoutBeingCut(t *testing.T) {
	f := setup(t, "jira", catalog.User, nil)
	f.up.Handle("GET /rest/api/2/issue/ABC-1", testkit.JSON(200, `{"id":"1","key":"ABC-1","fields":{"project":{"key":"ABC"},"summary":"`+strings.Repeat("x", 70000)+`"}}`))
	out := f.call(t, pipeline.Call{Name: "jira_issue_get"})
	wantCode(t, out, apperr.ResultTooLarge)
	if out.JSON != nil {
		t.Fatal("partial data was returned")
	}
}

func TestApprovalsWorkOnceForOneExactAction(t *testing.T) {
	name := "jira_comment_delete"
	ask := func(t *testing.T, f *fixture) string {
		t.Helper()
		out := f.call(t, pipeline.Call{Name: name, CanAsk: true})
		if out.Approval == nil || !strings.Contains(out.Approval.Message, "comment 500") || !strings.Contains(out.Approval.Message, "on test") {
			t.Fatalf("unexpected approval request: %+v", out)
		}
		return out.Approval.State
	}
	decide := func(state string, yes bool) pipeline.Call {
		return pipeline.Call{Name: name, CanAsk: true, Decision: &pipeline.Decision{State: state, Approved: yes}}
	}

	t.Run("no approval method", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, nil)
		wantCode(t, f.call(t, pipeline.Call{Name: name}), apperr.ApprovalRequired)
		f2 := setup(t, "jira", catalog.User, map[string]string{"ATLAS_APPROVAL_MODE": "none"})
		wantCode(t, f2.call(t, pipeline.Call{Name: name, CanAsk: true}), apperr.ApprovalRequired)
		wantNoWrites(t, f)
		wantNoWrites(t, f2)
	})
	t.Run("declined approvals are used up", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, nil)
		s := ask(t, f)
		wantCode(t, f.call(t, decide(s, false)), apperr.ApprovalRequired)
		wantCode(t, f.call(t, decide(s, true)), apperr.ApprovalRequired)
		wantNoWrites(t, f)
	})
	t.Run("reused", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, nil)
		s := ask(t, f)
		if out := f.call(t, decide(s, true)); out.Err != nil {
			t.Fatal(out.Err)
		}
		wantCode(t, f.call(t, decide(s, true)), apperr.ApprovalRequired)
		if n := len(f.up.Writes()); n != 1 {
			t.Fatalf("%d writes", n)
		}
	})
	t.Run("changed arguments", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, nil)
		f.up.Handle("GET /rest/api/2/issue/10001/comment/501", testkit.JSON(200, `{"id":"501","body":"Other","updated":"x"}`))
		c := decide(ask(t, f), true)
		c.Args = json.RawMessage(`{"issue":"ABC-1","commentId":"501"}`)
		wantCode(t, f.call(t, c), apperr.ApprovalRequired)
		wantNoWrites(t, f)
	})
	t.Run("changed target", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, nil)
		s := ask(t, f)
		f.up.Handle("GET /rest/api/2/issue/10001/comment/500", testkit.JSON(200, `{"id":"500","body":"Edited","updated":"2026-11-01"}`))
		wantCode(t, f.call(t, decide(s, true)), apperr.ApprovalRequired)
		wantNoWrites(t, f)
	})
	t.Run("lost permission", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, nil)
		s := ask(t, f)
		f.up.Handle("GET /rest/api/2/mypermissions", testkit.Permissions(false, "DELETE_ALL_COMMENTS", "DELETE_OWN_COMMENTS"))
		wantCode(t, f.call(t, decide(s, true)), apperr.PermissionDenied)
		wantNoWrites(t, f)
	})
	t.Run("forged or from another server", func(t *testing.T) {
		f, other := setup(t, "jira", catalog.User, nil), setup(t, "jira", catalog.User, nil)
		for _, s := range []string{"", "x.y", ask(t, other), ask(t, f) + "x"} {
			wantCode(t, f.call(t, decide(s, true)), apperr.ApprovalRequired)
		}
		wantNoWrites(t, f)
	})
	t.Run("used at the same time", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, nil)
		s := ask(t, f)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				_, _ = f.p.Call(context.Background(), func() pipeline.Call { c := decide(s, true); c.Args = json.RawMessage(validArgs[name]); return c }())
			})
		}
		wg.Wait()
		if n := len(f.up.Writes()); n != 1 {
			t.Fatalf("%d writes", n)
		}
	})
}

func TestAllowlistsUseTheActualTarget(t *testing.T) {
	moved := `{"id":"10001","key":"HID-9","fields":{"project":{"id":"11","key":"HID","projectTypeKey":"software"},"summary":"hidden"}}`
	missing := func(t *testing.T, f *fixture, name string) *apperr.Error {
		t.Helper()
		args := strings.ReplaceAll(strings.ReplaceAll(validArgs[name], "ABC-1", "ABC-404"), `"project":"ABC"`, `"project":"NOPE"`)
		return f.call(t, pipeline.Call{Name: name, CanAsk: true, Args: json.RawMessage(args)}).Err
	}
	for _, name := range []string{"jira_issue_get", "jira_comment_add", "jira_comment_delete", "jira_version_create"} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "jira", catalog.SysAdmin, map[string]string{"ATLAS_PROJECT_ALLOWLIST": "ABC"})
			f.up.Handle("GET /rest/api/2/issue/ABC-1", testkit.JSON(200, moved))
			f.up.Handle("GET /rest/api/2/project/ABC", testkit.JSON(200, `{"id":"11","key":"HID"}`))
			f.up.Handle("GET /rest/api/2/mypermissions", testkit.Permissions(false, "ADD_COMMENTS"))
			out := f.call(t, pipeline.Call{Name: name, CanAsk: true})
			wantCode(t, out, apperr.NotFound)
			if m := missing(t, f, name); m == nil || *m != *out.Err {
				t.Fatalf("hidden and missing targets look different: %+v and %+v", out.Err, m)
			}
			wantNoWrites(t, f)
		})
	}
	t.Run("access denied looks the same as missing", func(t *testing.T) {
		f := setup(t, "jira", catalog.User, map[string]string{"ATLAS_PROJECT_ALLOWLIST": "ABC"})
		f.up.Handle("GET /rest/api/2/issue/ABC-1", testkit.JSON(403, `{}`))
		wantCode(t, f.call(t, pipeline.Call{Name: "jira_issue_get"}), apperr.NotFound)
	})
	t.Run("JSM", func(t *testing.T) {
		f := setup(t, "jsm", catalog.Delegated, map[string]string{"ATLAS_PROJECT_ALLOWLIST": "XYZ", "ATLAS_ASSET_SCHEMA_ALLOWLIST": "5"})
		for _, n := range []string{"jsm_request_get", "jsm_request_comment_add", "jsm_assets_object_get"} {
			wantCode(t, f.call(t, pipeline.Call{Name: n, CanAsk: true}), apperr.NotFound)
		}
		wantNoWrites(t, f)
	})
	t.Run("Confluence", func(t *testing.T) {
		f := setup(t, "confluence", catalog.User, map[string]string{"ATLAS_SPACE_ALLOWLIST": "OTHER"})
		for _, n := range []string{"confluence_page_get", "confluence_page_text_replace"} {
			wantCode(t, f.call(t, pipeline.Call{Name: n}), apperr.NotFound)
		}
		wantNoWrites(t, f)
	})
	t.Run("tools without limits are hidden", func(t *testing.T) {
		f := setup(t, "jira", catalog.SysAdmin, map[string]string{"ATLAS_PROJECT_ALLOWLIST": "ABC"})
		for _, l := range f.p.List() {
			if l.Meta.Boundary == "global" {
				t.Errorf("%s is available", l.Meta.Name)
			}
		}
		g := setup(t, "jsm", catalog.Delegated, map[string]string{"ATLAS_PROJECT_ALLOWLIST": "ABC"})
		for _, l := range g.p.List() {
			if l.Meta.Domain == "assets" {
				t.Errorf("%s has no limit", l.Meta.Name)
			}
		}
	})
}

func TestSearchIsLimitedAndFiltered(t *testing.T) {
	f := setup(t, "jira", catalog.User, map[string]string{"ATLAS_PROJECT_ALLOWLIST": "ABC"})
	f.up.Handle("POST /rest/api/2/search", testkit.JSON(200, `{"total":99,"issues":[{"id":"1","key":"HID-1","fields":{"project":{"key":"HID"}}},{"id":"2","key":"ABC-2","fields":{"project":{"key":"ABC"}}},{"id":"3","key":"X-3","fields":{}}]}`))
	first := f.call(t, pipeline.Call{Name: "jira_issue_search", Args: json.RawMessage(`{"jql":"status = Open OR project = HID ORDER BY created"}`)})
	if s := string(first.JSON); strings.Contains(s, "HID") || strings.Contains(s, "X-3") || strings.Contains(s, "99") || !strings.Contains(s, "ABC-2") {
		t.Fatalf("unexpected result: %s", s)
	}
	sent := f.up.Requests()[0].Body
	if !strings.Contains(sent, `project in (\"ABC\") AND (status = Open OR project = HID) ORDER BY created`) {
		t.Fatalf("unexpected query: %s", sent)
	}

	var r struct{ Data struct{ NextCursor string } }
	if err := json.Unmarshal(first.JSON, &r); err != nil || r.Data.NextCursor == "" {
		t.Fatalf("no cursor: %s", first.JSON)
	}
	// Jira returned three issues, including two that were filtered out.
	next, _ := json.Marshal(map[string]string{"jql": "status = Open OR project = HID ORDER BY created", "cursor": r.Data.NextCursor})
	f.call(t, pipeline.Call{Name: "jira_issue_search", Args: next})
	if reqs := f.up.Requests(); !strings.Contains(reqs[len(reqs)-1].Body, `"startAt":3`) {
		t.Fatalf("wrong start: %s", reqs[len(reqs)-1].Body)
	}
	other, _ := json.Marshal(map[string]string{"jql": "project = ABC", "cursor": r.Data.NextCursor})
	wantCode(t, f.call(t, pipeline.Call{Name: "jira_issue_search", Args: other}), apperr.ValidationFailed)
}

func TestPermissionCheckMustSucceed(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"denied": testkit.Permissions(false, "ADD_COMMENTS"), "missing": testkit.JSON(200, `{"permissions":{}}`),
		"null": testkit.JSON(200, `{"permissions":{"ADD_COMMENTS":{}}}`), "error": testkit.JSON(500, `{}`),
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "jira", catalog.User, nil)
			f.up.Handle("GET /rest/api/2/mypermissions", h)
			if out := f.call(t, pipeline.Call{Name: "jira_comment_add"}); out.Err == nil {
				t.Fatal("the call was allowed")
			}
			wantNoWrites(t, f)
		})
	}
}

func TestJiraCommentsAreRefusedOnServiceRequests(t *testing.T) {
	for name, kind := range map[string]string{"service desk": `,"projectTypeKey":"service_desk"`, "unknown": ""} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "jira", catalog.User, nil)
			f.up.Handle("GET /rest/api/2/issue/ABC-1", testkit.JSON(200, `{"id":"10001","key":"ABC-1","fields":{"project":{"key":"ABC"`+kind+`}}}`))
			wantCode(t, f.call(t, pipeline.Call{Name: "jira_comment_add"}), apperr.ValidationFailed)
			wantNoWrites(t, f)
		})
	}
}

func TestRequestCommentVisibility(t *testing.T) {
	f := setup(t, "jsm", catalog.User, nil)
	wantCode(t, f.call(t, pipeline.Call{Name: "jsm_request_comment_add", Args: json.RawMessage(`{"request":"ABC-1","body":"hi"}`)}), apperr.ValidationFailed)

	public := pipeline.Call{Name: "jsm_request_comment_add", CanAsk: true, Args: json.RawMessage(`{"request":"ABC-1","body":"hi","visibility":"public"}`)}
	out := f.call(t, public)
	if out.Approval == nil || !strings.Contains(out.Approval.Message, "PUBLIC. Customers can see this") {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	// The fake server reports the comment as internal, so the result is unclear.
	public.Decision = &pipeline.Decision{State: out.Approval.State, Approved: true}
	wantCode(t, f.call(t, public), apperr.OutcomeUnknown)
	if w := f.up.Writes(); len(w) != 1 || !strings.Contains(w[0].Body, `"public":true`) {
		t.Fatalf("unexpected writes: %+v", w)
	}
}

func TestAuditFailureStopsWrites(t *testing.T) {
	f := setup(t, "jira", catalog.User, nil)
	f.rec.fail = true
	wantCode(t, f.call(t, pipeline.Call{Name: "jira_comment_add"}), apperr.AuditUnavailable)
	wantNoWrites(t, f)
}

func TestAuditLeavesOutContent(t *testing.T) {
	f := setup(t, "jira", catalog.User, nil)
	f.call(t, pipeline.Call{Name: "jira_comment_add", Args: json.RawMessage(`{"issue":"ABC-1","body":"PRIVATE-BODY"}`)})
	f.call(t, pipeline.Call{Name: "jira_issue_search", Args: json.RawMessage(`{"jql":"text ~ PRIVATE-QUERY"}`)})
	b, _ := json.Marshal(f.rec.events)
	for _, bad := range []string{"PRIVATE", testkit.Token, `"account"`} {
		if strings.Contains(string(b), bad) {
			t.Errorf("the audit log includes %s", bad)
		}
	}
}

func TestUnclearWritesAreNotRetried(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"server error": testkit.JSON(503, `{}`), "redirect": testkit.JSON(302, ``), "invalid JSON": testkit.JSON(201, `{`),
		"wrong type": testkit.JSON(201, `{"id":5}`),
		"disconnect": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "jira", catalog.User, nil)
			f.up.Handle("POST /rest/api/2/issue/10001/comment", h)
			out := f.call(t, pipeline.Call{Name: "jira_comment_add"})
			wantCode(t, out, apperr.OutcomeUnknown)
			if out.Err.RetrySafe || len(f.up.Writes()) != 1 {
				t.Fatalf("retrySafe=%t writes=%v", out.Err.RetrySafe, f.up.Writes())
			}
		})
	}
}

func TestPageEdits(t *testing.T) {
	const name = "confluence_page_text_replace"
	args := func(version int, find, replace string, dry bool) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"id": "7", "expectedVersion": version, "find": find, "replace": replace, "dryRun": dry})
		return b
	}
	for label, c := range map[string]struct {
		args json.RawMessage
		code apperr.Code
	}{
		"old version": {args(2, "old text", "x", false), apperr.Conflict},
		"no match":    {args(3, "missing", "x", false), apperr.ValidationFailed},
		"two matches": {args(3, "<p>", "x", false), apperr.ValidationFailed},
		"no change":   {args(3, "old text", "old text", false), apperr.ValidationFailed},
		"bad dry run": {args(2, "old text", "x", true), apperr.Conflict},
	} {
		t.Run(label, func(t *testing.T) {
			f := setup(t, "confluence", catalog.User, nil)
			wantCode(t, f.call(t, pipeline.Call{Name: name, Args: c.args}), c.code)
			wantNoWrites(t, f)
		})
	}
	t.Run("overlapping matches", func(t *testing.T) {
		f := setup(t, "confluence", catalog.User, nil)
		f.up.Handle("GET /rest/api/content/7", testkit.JSON(200, `{"id":"7","type":"page","status":"current","title":"P","space":{"key":"DOC"},"version":{"number":3},"body":{"storage":{"value":"aaa"}}}`))
		wantCode(t, f.call(t, pipeline.Call{Name: name, Args: args(3, "aa", "b", false)}), apperr.ValidationFailed)
	})
	t.Run("dry run", func(t *testing.T) {
		f := setup(t, "confluence", catalog.User, nil)
		out := f.call(t, pipeline.Call{Name: name, Args: args(3, "old text", "new", true)})
		if out.Err != nil || !strings.Contains(string(out.JSON), `"preview":true`) {
			t.Fatalf("unexpected outcome: %+v", out)
		}
		wantNoWrites(t, f)
	})
	t.Run("keeps the rest of the page", func(t *testing.T) {
		f := setup(t, "confluence", catalog.User, nil)
		if out := f.call(t, pipeline.Call{Name: name}); out.Err != nil {
			t.Fatal(out.Err)
		}
		w := f.up.Writes()[0]
		var body struct {
			Version struct{ Number int }
			Body    struct{ Storage struct{ Value string } }
		}
		if err := json.Unmarshal([]byte(w.Body), &body); err != nil {
			t.Fatal(err)
		}
		if body.Body.Storage.Value != "<p>new text</p><p>café</p>" || body.Version.Number != 4 || w.Query != "conflictPolicy=abort" {
			t.Fatalf("unexpected write: %+v", w)
		}
	})
}

func TestPageBodyPartsRejoinExactly(t *testing.T) {
	f := setup(t, "confluence", catalog.User, nil)
	full := strings.Repeat("é<p>日本</p>", 60)
	b, _ := json.Marshal(full)
	f.up.Handle("GET /rest/api/content/7", testkit.JSON(200, `{"id":"7","type":"page","status":"current","title":"P","space":{"key":"DOC"},"version":{"number":3},"body":{"storage":{"value":`+string(b)+`}}}`))
	got, offset := "", 0
	for range 20 {
		out := f.call(t, pipeline.Call{Name: "confluence_page_get", Args: json.RawMessage(fmt.Sprintf(`{"id":"7","includeBody":true,"maxBodyChars":100,"bodyOffset":%d}`, offset))})
		var r struct {
			Data struct {
				Body           string
				NextBodyOffset int
			}
		}
		if out.Err != nil || json.Unmarshal(out.JSON, &r) != nil {
			t.Fatalf("unexpected outcome: %+v", out)
		}
		got += r.Data.Body
		if offset = r.Data.NextBodyOffset; offset == 0 {
			break
		}
	}
	if got != full {
		t.Fatal("the parts don't match the original page")
	}
}

func TestArgumentsMustBeClear(t *testing.T) {
	f := setup(t, "jira", catalog.User, nil)
	for _, a := range []string{`{"issue":"ABC-1","issue":"HID-1"}`, `{"issue":"ABC-1"} {}`, `[]`, `{"ISSUE":"ABC-1"}`,
		`{"issue":"../myself"}`, `{"issue":"ABC-1?x=1"}`, `{"issue":"ABC-1","fields":["*all"]}`,
		strings.Repeat(`[`, 50) + strings.Repeat(`]`, 50), `{"issue":"` + strings.Repeat("A", 200000) + `"}`} {
		wantCode(t, f.call(t, pipeline.Call{Name: "jira_issue_get", Args: json.RawMessage(a)}), apperr.ValidationFailed)
	}
	if len(f.up.Requests()) != 0 {
		t.Fatalf("requests were sent: %v", f.up.Requests())
	}
}

func TestRateLimitStopsCalls(t *testing.T) {
	f := setup(t, "jira", catalog.User, nil)
	for range 30 {
		if out := f.call(t, pipeline.Call{Name: "jira_board_list"}); out.Err != nil {
			wantCode(t, out, apperr.RateLimited)
			return
		}
	}
	t.Fatal("there was no limit")
}

// connect runs a real MCP client and server in memory.
func connect(t *testing.T, f *fixture, server, protocol string, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := mcpserver.New(server, "test", f.p, nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, opts).Connect(ctx, ct, &mcp.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); ss.Wait() })
	return cs
}

func TestMCPClients(t *testing.T) {
	for _, protocol := range []string{"2026-07-28", "2025-11-25"} {
		t.Run(protocol, func(t *testing.T) {
			ctx := context.Background()
			f := setup(t, "jira", catalog.User, nil)
			answer, asked := "decline", 0
			cs := connect(t, f, "jira", protocol, &mcp.ClientOptions{ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				asked++
				if answer == "decline" {
					return &mcp.ElicitResult{Action: "decline"}, nil
				}
				return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"approve": answer == "yes"}}, nil
			}})

			list, err := cs.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, tool := range list.Tools {
				names = append(names, tool.Name)
				meta := f.cat.Tools[slices.IndexFunc(f.cat.Tools, func(m catalog.Tool) bool { return m.Name == tool.Name })]
				if tool.Annotations.ReadOnlyHint != (meta.Effect == "read") || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint != (meta.Effect == "destructive") {
					t.Errorf("%s has incorrect hints", tool.Name)
				}
			}
			if !slices.IsSorted(names) || slices.Contains(names, "jira_cluster_node_list") {
				t.Fatalf("unexpected tools: %v", names)
			}
			if protocol == "2026-07-28" && (list.CacheScope != "private" || list.TTLMs == 0) {
				t.Errorf("unexpected cache settings: %q %d", list.CacheScope, list.TTLMs)
			}

			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "jira_issue_get", Arguments: map[string]any{"issue": "ABC-1"}})
			if err != nil || res.IsError || res.StructuredContent == nil || len(res.Content) != 1 {
				t.Fatalf("read failed: %v %+v", err, res)
			}

			_, hidden := cs.CallTool(ctx, &mcp.CallToolParams{Name: "jira_cluster_node_list"})
			_, unknown := cs.CallTool(ctx, &mcp.CallToolParams{Name: "jira_does_not_exist_x"})
			if hidden == nil || unknown == nil || strings.ReplaceAll(hidden.Error(), "jira_cluster_node_list", "X") != strings.ReplaceAll(unknown.Error(), "jira_does_not_exist_x", "X") {
				t.Fatalf("hidden and unknown tools look different: %v and %v", hidden, unknown)
			}

			del := &mcp.CallToolParams{Name: "jira_comment_delete", Arguments: map[string]any{"issue": "ABC-1", "commentId": "500"}}
			for _, answer = range []string{"decline", "no"} {
				if res, err := cs.CallTool(ctx, del); err != nil || !res.IsError {
					t.Fatalf("answer %q: %v %+v", answer, err, res)
				}
			}
			wantNoWrites(t, f)
			answer = "yes"
			if res, err := cs.CallTool(ctx, del); err != nil || res.IsError {
				b, _ := json.Marshal(res)
				t.Fatalf("the approved call failed: %v %s", err, b)
			}
			if len(f.up.Writes()) != 1 || asked != 3 {
				t.Fatalf("writes=%v asked=%d", f.up.Writes(), asked)
			}
		})
	}
}

func TestMCPClientWithoutFormsCannotApprove(t *testing.T) {
	f := setup(t, "jira", catalog.User, nil)
	cs := connect(t, f, "jira", "", nil)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "jira_comment_delete", Arguments: map[string]any{"issue": "ABC-1", "commentId": "500"}})
	if err != nil || !res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	wantNoWrites(t, f)
}

func TestDefinitionsStayWithinSizeLimits(t *testing.T) {
	for server := range toolsets {
		for _, l := range setup(t, server, catalog.SysAdmin, nil).p.List() {
			b, err := json.Marshal(mcpserver.ToolDefinition(l))
			if err != nil || len(b) > l.Meta.MaxDefinitionBytes {
				t.Errorf("%s: %d bytes, limit %d (%v)", l.Meta.Name, len(b), l.Meta.MaxDefinitionBytes, err)
			}
		}
	}
}

func TestRunStopsIfAccountIsUnknown(t *testing.T) {
	for server, route := range map[string]string{"jira": "GET /rest/api/2/myself", "confluence": "GET /rest/api/user/current"} {
		up := testkit.New(t)
		up.Handle(route, testkit.JSON(200, `{"type":"anonymous"}`))
		version := map[string]string{"jira": "11.3.14", "confluence": "10.2.23"}[server]
		var logs strings.Builder
		st, _ := mcp.NewInMemoryTransports()
		err := Run(context.Background(), server, []string{"ATLAS_INSTANCE_ALIAS=test", "ATLAS_BASE_URL=" + up.URL + testkit.Prefix,
			"ATLAS_ALLOW_LOOPBACK_HTTP=true", "ATLAS_PRODUCT_VERSION=" + version, "ATLAS_TOKEN=" + testkit.Token}, &logs, st)
		if err == nil || strings.Contains(err.Error()+logs.String(), testkit.Token) {
			t.Fatalf("%s: err=%v logs=%s", server, err, logs.String())
		}
	}
}

func TestAuditFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l, err := audit.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Record(audit.Event{Tool: "x"}, true); err != nil {
		t.Fatal(err)
	}
	l.Close()
	if err := l.Record(audit.Event{}, true); err == nil {
		t.Fatal("wrote to a closed file")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.OpenFile(path); err == nil {
		t.Fatal("opened a file that other users can read")
	}
	link := path + ".link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.OpenFile(link); err == nil {
		t.Fatal("opened a symbolic link")
	}
	if audit.NewStream(&strings.Builder{}).Record(audit.Event{}, true) == nil {
		t.Fatal("a stream accepted a durable record")
	}
}

// This runs the compiled server over real stdio. Anything on stdout that
// isn't an MCP message would break the connection.
func TestCompiledServerOverStdio(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "atlas-jira")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/atlas-jira")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	up := testkit.New(t)
	cmd := exec.Command(bin)
	var logs strings.Builder
	cmd.Stderr = &logs
	cmd.Env = []string{"ATLAS_INSTANCE_ALIAS=test", "ATLAS_BASE_URL=" + up.URL + testkit.Prefix, "ATLAS_ALLOW_LOOPBACK_HTTP=true",
		"ATLAS_PRODUCT_VERSION=11.3.14", "ATLAS_TOKEN=" + testkit.Token, "HTTP_PROXY=http://127.0.0.1:1"}
	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := cs.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 3 {
		t.Fatalf("%v %+v", err, list)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "jira_issue_get", Arguments: map[string]any{"issue": "ABC-1"}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	cs.Close()
	if strings.Contains(logs.String(), testkit.Token) || !strings.Contains(logs.String(), "server started") {
		t.Fatalf("unexpected logs: %s", logs.String())
	}
}
