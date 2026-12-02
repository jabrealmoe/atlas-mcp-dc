// Package jsm contains the Jira Service Management request tools.
package jsm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/pipeline"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/toolkit"
)

const requestRef = `{"type":"string","pattern":"^([A-Za-z][A-Za-z0-9_]{0,254}-[1-9][0-9]{0,17}|[1-9][0-9]{0,17})$","description":"Request key or numeric ID"}`

// Definitions returns the request tools.
func Definitions(e *pipeline.Env, cat *catalog.Catalog) []pipeline.Definition {
	t := tools{e}
	return []pipeline.Definition{
		{Meta: toolkit.Meta(cat, "jsm_request_get"),
			Input:   json.RawMessage(`{"type":"object","additionalProperties":false,"required":["request"],"properties":{"request":` + requestRef + `,"includeFields":{"type":"boolean","default":false}}}`),
			Output:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id","key","projectKey"],"properties":{"id":{"type":"string"},"key":{"type":"string"},"projectKey":{"type":"string"},"status":{"type":"string"},"reporter":{"type":"string"},"created":{"type":"string"},"fields":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["label","value"],"properties":{"label":{"type":"string"},"value":{}}}}}}`),
			Prepare: t.get},
		{Meta: toolkit.Meta(cat, "jsm_request_comment_add"),
			Input:   json.RawMessage(`{"type":"object","additionalProperties":false,"required":["request","body","visibility"],"properties":{"request":` + requestRef + `,"body":{"type":"string","minLength":1,"maxLength":10000},"visibility":{"enum":["public","internal"],"description":"public: customers can see it. internal: for the service team."}}}`),
			Output:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["requestKey","commentId","visibility"],"properties":{"requestKey":{"type":"string"},"commentId":{"type":"string"},"visibility":{"enum":["public","internal"]}}}`),
			Prepare: t.commentAdd},
	}
}

type tools struct{ *pipeline.Env }

type request struct {
	IssueID     string `json:"issueId"`
	IssueKey    string `json:"issueKey"`
	ServiceDesk struct {
		ProjectKey string `json:"projectKey"`
	} `json:"serviceDesk"`
	Reporter struct {
		DisplayName string `json:"displayName"`
	} `json:"reporter"`
	CurrentStatus struct {
		Status string `json:"status"`
	} `json:"currentStatus"`
	CreatedDate struct {
		ISO8601 string `json:"iso8601"`
	} `json:"createdDate"`
	Fields []struct {
		Label string          `json:"label"`
		Value json.RawMessage `json:"value"`
	} `json:"requestFieldValues"`
}

func (t tools) fetch(ctx context.Context, ref string) (*request, string, error) {
	var r request
	id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/servicedeskapi/request/{}", Args: []string{ref},
		Query: url.Values{"expand": {"serviceDesk"}}, Read: true}, &r)
	if err == nil && (r.IssueID == "" || r.IssueKey == "" || r.ServiceDesk.ProjectKey == "") {
		err = errors.New("the request is missing its ID, key or project")
	}
	return &r, id, err
}

func (t tools) get(_ context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	var a struct {
		Request       string `json:"request"`
		IncludeFields bool   `json:"includeFields"`
	}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	return &pipeline.Plan{Target: a.Request, Execute: func(ctx context.Context) (*pipeline.Result, error) {
		r, id, err := t.fetch(ctx, a.Request)
		if err != nil {
			return nil, err
		}
		data := map[string]any{"id": r.IssueID, "key": r.IssueKey, "projectKey": r.ServiceDesk.ProjectKey}
		for k, v := range map[string]string{"status": r.CurrentStatus.Status, "reporter": r.Reporter.DisplayName, "created": r.CreatedDate.ISO8601} {
			if v != "" {
				data[k] = v
			}
		}
		if a.IncludeFields {
			fields := []any{}
			for _, f := range r.Fields {
				fields = append(fields, map[string]any{"label": f.Label, "value": f.Value})
			}
			data["fields"] = fields
		}
		return &pipeline.Result{Data: data, Scope: r.ServiceDesk.ProjectKey, RequestID: id}, nil
	}}, nil
}

func (t tools) commentAdd(ctx context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	var a struct {
		Request    string `json:"request"`
		Body       string `json:"body"`
		Visibility string `json:"visibility"`
	}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	r, _, err := t.fetch(ctx, a.Request)
	if err != nil {
		return nil, err
	}
	public := a.Visibility == "public"
	who := "INTERNAL. For the service team."
	if public {
		who = "PUBLIC. Customers can see this and may be notified."
	}
	return &pipeline.Plan{Target: "request:" + r.IssueID, Scope: r.ServiceDesk.ProjectKey,
		Summary: fmt.Sprintf("Add a comment to request %s.\nVisibility: %s\nReporter: %s\nComment: %s",
			atlassian.Clean(r.IssueKey, 64), who, toolkit.Quote(r.Reporter.DisplayName, 80), toolkit.Quote(a.Body, 10000)),
		Fingerprint: toolkit.Fingerprint(r.IssueID, r.IssueKey, r.ServiceDesk.ProjectKey, r.Reporter.DisplayName),
		Execute: func(ctx context.Context) (*pipeline.Result, error) {
			var c struct {
				ID     string `json:"id"`
				Public *bool  `json:"public"`
			}
			id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodPost, Path: "/rest/servicedeskapi/request/{}/comment",
				Args: []string{r.IssueID}, Body: map[string]any{"body": a.Body, "public": public}}, &c)
			if err == nil && (c.Public == nil || *c.Public != public) {
				// The comment exists, but its visibility may be wrong. The
				// pipeline reports this as an unknown outcome.
				err = errors.New("the comment's visibility wasn't confirmed")
			}
			return &pipeline.Result{Data: map[string]any{"requestKey": r.IssueKey, "commentId": c.ID, "visibility": a.Visibility}, RequestID: id}, err
		}}, nil
}
