// Package confluence contains the Confluence tools.
package confluence

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/pipeline"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/toolkit"
)

const pageID = `{"type":"string","pattern":"^[1-9][0-9]{0,17}$","description":"Numeric page ID"}`

// Definitions returns the Confluence tools.
func Definitions(e *pipeline.Env, cat *catalog.Catalog) []pipeline.Definition {
	t := tools{e}
	return []pipeline.Definition{
		{Meta: toolkit.Meta(cat, "confluence_page_get"),
			Input:   json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id"],"properties":{"id":` + pageID + `,"includeBody":{"type":"boolean","default":false},"bodyOffset":{"type":"integer","minimum":0,"maximum":4000000,"default":0,"description":"nextBodyOffset from the previous part"},"maxBodyChars":{"type":"integer","minimum":100,"maximum":20000,"default":8000}}}`),
			Output:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id","title","spaceKey","version"],"properties":{"id":{"type":"string"},"title":{"type":"string"},"spaceKey":{"type":"string"},"version":{"type":"integer"},"body":{"type":"string","description":"Storage-format content. This is only part of the page if nextBodyOffset is present or bodyOffset is above 0."},"bodyChars":{"type":"integer","description":"Length of the full content"},"nextBodyOffset":{"type":"integer"}}}`),
			Prepare: t.get},
		{Meta: toolkit.Meta(cat, "confluence_page_text_replace"),
			Input:   json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id","expectedVersion","find","replace"],"properties":{"id":` + pageID + `,"expectedVersion":{"type":"integer","minimum":1,"maximum":1000000000},"find":{"type":"string","minLength":1,"maxLength":4000,"description":"Exact storage-format text that appears only once"},"replace":{"type":"string","maxLength":10000,"description":"New storage-format text. Leave it empty to delete the text."},"dryRun":{"type":"boolean","default":false}}}`),
			Output:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id","fromVersion","toVersion","preview"],"properties":{"id":{"type":"string"},"fromVersion":{"type":"integer"},"toVersion":{"type":"integer"},"preview":{"type":"boolean","description":"true: an estimate. Nothing was saved."},"before":{"type":"string"},"after":{"type":"string"}}}`),
			Prepare: t.replace},
	}
}

type tools struct{ *pipeline.Env }

type page struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Title  string `json:"title"`
	Space  struct {
		Key string `json:"key"`
	} `json:"space"`
	Version struct {
		Number int `json:"number"`
	} `json:"version"`
	Body struct {
		Storage *struct {
			Value string `json:"value"`
		} `json:"storage"`
	} `json:"body"`
}

func (t tools) fetch(ctx context.Context, id string, body bool) (*page, string, error) {
	expand := "space,version"
	if body {
		expand += ",body.storage"
	}
	var p page
	reqID, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/api/content/{}", Args: []string{id},
		Query: url.Values{"expand": {expand}, "status": {"current"}}, Read: true}, &p)
	switch {
	case err != nil:
		return nil, reqID, err
	case p.Type != "page" || p.Status != "current":
		return nil, reqID, apperr.Hidden()
	case p.ID != id || p.Title == "" || p.Space.Key == "" || p.Version.Number < 1 || body && p.Body.Storage == nil:
		return nil, reqID, errors.New("the page is missing required information")
	}
	return &p, reqID, nil
}

func (t tools) get(_ context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	a := struct {
		ID           string `json:"id"`
		IncludeBody  bool   `json:"includeBody"`
		BodyOffset   int    `json:"bodyOffset"`
		MaxBodyChars int    `json:"maxBodyChars"`
	}{MaxBodyChars: 8000}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	return &pipeline.Plan{Target: "page:" + a.ID, Execute: func(ctx context.Context) (*pipeline.Result, error) {
		p, id, err := t.fetch(ctx, a.ID, a.IncludeBody)
		if err != nil {
			return nil, err
		}
		data := map[string]any{"id": p.ID, "title": p.Title, "spaceKey": p.Space.Key, "version": p.Version.Number}
		if a.IncludeBody {
			body := []rune(p.Body.Storage.Value)
			from := min(a.BodyOffset, len(body))
			to := min(from+a.MaxBodyChars, len(body))
			data["body"], data["bodyChars"] = string(body[from:to]), len(body)
			if to < len(body) {
				data["nextBodyOffset"] = to
			}
		}
		return &pipeline.Result{Data: data, Scope: p.Space.Key, RequestID: id}, nil
	}}, nil
}

func (t tools) replace(ctx context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
	var a struct {
		ID              string `json:"id"`
		ExpectedVersion int    `json:"expectedVersion"`
		Find            string `json:"find"`
		Replace         string `json:"replace"`
		DryRun          bool   `json:"dryRun"`
	}
	if err := toolkit.Decode(raw, &a); err != nil {
		return nil, err
	}
	p, _, err := t.fetch(ctx, a.ID, true)
	if err != nil {
		return nil, err
	}
	body, next := p.Body.Storage.Value, p.Version.Number+1
	result := func(preview bool) map[string]any {
		return map[string]any{"id": p.ID, "fromVersion": p.Version.Number, "toVersion": next, "preview": preview}
	}
	plan := &pipeline.Plan{Target: "page:" + p.ID, Scope: p.Space.Key,
		Check: func(context.Context) error {
			if p.Version.Number != a.ExpectedVersion {
				return apperr.New(apperr.Conflict, "The page version has changed. Nothing was saved.", "Read the page again, and review the new version before editing.")
			}
			// Count overlapping matches too, so the edit is never ambiguous.
			first := strings.Index(body, a.Find)
			if first < 0 || first != strings.LastIndex(body, a.Find) {
				return apperr.New(apperr.ValidationFailed, "The text to find must appear exactly once. Nothing was saved.", "Copy more of the surrounding text from the page content.")
			}
			if a.Find == a.Replace {
				return apperr.New(apperr.ValidationFailed, "The new text is the same as the old text. Nothing was saved.", "Enter different text.")
			}
			return nil
		},
		Execute: func(ctx context.Context) (*pipeline.Result, error) {
			// Confluence rejects this if another edit has already used the next
			// version number. "abort" means it must not merge the changes.
			var r struct {
				Version struct {
					Number int `json:"number"`
				} `json:"version"`
			}
			id, err := t.Client.Do(ctx, atlassian.Request{Method: http.MethodPut, Path: "/rest/api/content/{}", Args: []string{p.ID},
				Query: url.Values{"conflictPolicy": {"abort"}},
				Body: map[string]any{"id": p.ID, "type": "page", "title": p.Title, "version": map[string]int{"number": next},
					"body": map[string]any{"storage": map[string]string{"value": strings.Replace(body, a.Find, a.Replace, 1), "representation": "storage"}}}}, &r)
			if err == nil && r.Version.Number != next {
				err = errors.New("Confluence returned an unexpected version")
			}
			return &pipeline.Result{Data: result(false), RequestID: id}, err
		}}
	if a.DryRun {
		plan.Preview = func(context.Context) (*pipeline.Result, error) {
			data := result(true)
			data["before"], data["after"] = excerpt(a.Find), excerpt(a.Replace)
			return &pipeline.Result{Data: data}, nil
		}
	}
	return plan, nil
}

func excerpt(s string) string {
	if r := []rune(s); len(r) > 1000 {
		return string(r[:1000]) + "… (shortened)"
	}
	return s
}
