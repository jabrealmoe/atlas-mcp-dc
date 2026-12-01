// Package assets contains the Assets tools. They run in the JSM server.
package assets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/pipeline"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/toolkit"
)

// Definitions returns the Assets tools.
func Definitions(e *pipeline.Env, cat *catalog.Catalog) []pipeline.Definition {
	return []pipeline.Definition{{
		Meta:   toolkit.Meta(cat, "jsm_assets_object_get"),
		Input:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id"],"properties":{"id":{"type":"string","pattern":"^[1-9][0-9]{0,17}$","description":"Numeric object ID"}}}`),
		Output: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["id","objectKey","label","objectType","schemaId"],"properties":{"id":{"type":"integer"},"objectKey":{"type":"string"},"label":{"type":"string"},"objectType":{"type":"string"},"schemaId":{"type":"string"},"archived":{"type":"boolean"},"updated":{"type":"string"}}}`),
		Prepare: func(_ context.Context, raw json.RawMessage) (*pipeline.Plan, error) {
			var a struct {
				ID string `json:"id"`
			}
			if err := toolkit.Decode(raw, &a); err != nil {
				return nil, err
			}
			return &pipeline.Plan{Target: "object:" + a.ID, Execute: func(ctx context.Context) (*pipeline.Result, error) {
				return get(ctx, e.Client, a.ID)
			}}, nil
		},
	}}
}

func get(ctx context.Context, c *atlassian.Client, objectID string) (*pipeline.Result, error) {
	var o struct {
		ID         json.Number `json:"id"`
		Label      string      `json:"label"`
		ObjectKey  string      `json:"objectKey"`
		Updated    string      `json:"updated"`
		Archived   *bool       `json:"archived"`
		ObjectType struct {
			Name     string      `json:"name"`
			SchemaID json.Number `json:"objectSchemaId"`
		} `json:"objectType"`
	}
	id, err := c.Do(ctx, atlassian.Request{Method: http.MethodGet, Path: "/rest/assets/1.0/object/{}", Args: []string{objectID},
		Query: url.Values{"includeAttributes": {"false"}, "includeExtendedInfo": {"false"}}, Read: true}, &o)
	if err != nil {
		return nil, err
	}
	schema := o.ObjectType.SchemaID.String()
	if o.ID.String() != objectID || schema == "" {
		return nil, errors.New("the object has the wrong ID, or its schema is missing")
	}
	data := map[string]any{"id": o.ID, "objectKey": o.ObjectKey, "label": o.Label, "objectType": o.ObjectType.Name, "schemaId": schema}
	if o.Archived != nil {
		data["archived"] = *o.Archived
	}
	if o.Updated != "" {
		data["updated"] = o.Updated
	}
	return &pipeline.Result{Data: data, Scope: schema, RequestID: id}, nil
}
