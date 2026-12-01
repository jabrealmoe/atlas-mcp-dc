// Package pipeline is the only path from a tool call to Atlassian.
package pipeline

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"golang.org/x/time/rate"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/approval"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/audit"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/config"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/policy"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/seal"
)

const (
	callTimeout = 60 * time.Second
	maxArgs     = 128 << 10
	maxDepth    = 16
)

// ErrUnknownTool is returned for both unknown and hidden tools.
var ErrUnknownTool = errors.New("unknown tool")

// Result is a tool's output before the pipeline checks it.
type Result struct {
	Data any
	// Scope is the actual project, space or schema that a read returned.
	Scope string
	// Filtered means every item was checked against the allowlist.
	Filtered bool
	// RequestID is Atlassian's ID for the main request, if there is one.
	RequestID string
}

// Plan describes one resolved action. Preparing a plan must not change
// anything in Atlassian.
type Plan struct {
	// Target is a safe ID for audit logs, such as an issue ID.
	Target string
	// Scope is the target's actual project, space or schema. It's required
	// before any write when an allowlist is set.
	Scope string
	// Summary tells a person exactly what they're approving.
	Summary string
	// Fingerprint changes when the target changes.
	Fingerprint string
	// IssueID or ProjectID is where Jira checks permission. If both are
	// empty, Jira checks a global permission.
	IssueID, ProjectID string
	// Check runs after the scope check and before approval.
	Check func(context.Context) error
	// Preview is set only for a dry run. It replaces Execute and must not
	// make changes.
	Preview func(context.Context) (*Result, error)
	Execute func(context.Context) (*Result, error)
}

// Definition connects reviewed metadata to a tool's code and schemas.
type Definition struct {
	Meta    catalog.Tool
	Input   json.RawMessage
	Output  json.RawMessage // schema for Result.Data
	Prepare func(ctx context.Context, args json.RawMessage) (*Plan, error)
}

// Env is what a tool's code can use.
type Env struct {
	Client *atlassian.Client
	Policy *policy.Policy
	Sealer *seal.Sealer
	Caller string
}

// Decision is a person's response to an approval request.
type Decision struct {
	State    string
	Approved bool
}

// Call is one tool call.
type Call struct {
	Name string
	Args json.RawMessage
	// CanAsk reports whether the client supports approval forms.
	CanAsk   bool
	Decision *Decision
}

// ApprovalRequest asks for approval of one exact action.
type ApprovalRequest struct{ Message, State string }

// Outcome has exactly one field set.
type Outcome struct {
	JSON     json.RawMessage
	Approval *ApprovalRequest
	Err      *apperr.Error
}

type tool struct {
	Definition
	input, output *jsonschema.Resolved
	outputJSON    json.RawMessage
	limit         *rate.Limiter
}

// Pipeline runs tools for one caller and one instance.
type Pipeline struct {
	cfg       *config.Config
	policy    *policy.Policy
	client    *atlassian.Client
	approvals *approval.Manager
	audit     audit.Recorder
	caller    string
	tools     map[string]*tool
	order     []string
	limit     *rate.Limiter
}

// New returns a pipeline. Every catalog tool for this server needs exactly
// one definition.
func New(cfg *config.Config, env *Env, approvals *approval.Manager, rec audit.Recorder, cat *catalog.Catalog, defs []Definition) (*Pipeline, error) {
	p := &Pipeline{cfg: cfg, policy: env.Policy, client: env.Client, approvals: approvals, audit: rec,
		caller: env.Caller, tools: map[string]*tool{}, limit: rate.NewLimiter(10, 20)}
	for _, d := range defs {
		if _, dup := p.tools[d.Meta.Name]; dup {
			return nil, fmt.Errorf("%s is defined twice", d.Meta.Name)
		}
		in, err := resolve(d.Input)
		if err != nil {
			return nil, fmt.Errorf("%s input: %w", d.Meta.Name, err)
		}
		wrapped := WrapSchema(d.Output)
		out, err := resolve(wrapped)
		if err != nil {
			return nil, fmt.Errorf("%s output: %w", d.Meta.Name, err)
		}
		l := rate.NewLimiter(5, 10)
		if d.Meta.NeedsApproval() {
			// Each action takes two calls: one to ask and one to act. Allow
			// both, so an approved action isn't blocked by its own request.
			l = rate.NewLimiter(1, 10)
		} else if d.Meta.Effect != "read" {
			l = rate.NewLimiter(1, 5)
		}
		p.tools[d.Meta.Name] = &tool{Definition: d, input: in, output: out, outputJSON: wrapped, limit: l}
	}
	metas := cat.ForServer(cfg.Server)
	for _, m := range metas {
		if _, ok := p.tools[m.Name]; !ok {
			return nil, fmt.Errorf("%s has no code", m.Name)
		}
		p.order = append(p.order, m.Name)
	}
	if len(metas) != len(p.tools) {
		return nil, errors.New("a tool is missing from this server's catalog")
	}
	return p, nil
}

func resolve(raw json.RawMessage) (*jsonschema.Resolved, error) {
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return s.Resolve(nil)
}

// WrapSchema adds a label showing that the data isn't trusted.
func WrapSchema(data json.RawMessage) json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["untrusted","data"],"properties":{"untrusted":{"const":true},"data":` + string(data) + `}}`)
}

// Listed is a tool that clients are allowed to see.
type Listed struct {
	Meta          catalog.Tool
	Input, Output json.RawMessage
}

// List returns allowed tools in a fixed order.
func (p *Pipeline) List() []Listed {
	var out []Listed
	for _, n := range p.order {
		if t := p.tools[n]; p.policy.Check(t.Meta) == "" {
			out = append(out, Listed{t.Meta, t.Input, t.outputJSON})
		}
	}
	return out
}

// Call runs every check and then the tool. The only error it returns is
// ErrUnknownTool. All other problems are in Outcome.Err.
func (p *Pipeline) Call(ctx context.Context, c Call) (*Outcome, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	ev := audit.Event{RequestID: newID(), Caller: p.caller, Instance: p.cfg.InstanceAlias,
		Tool: atlassian.Clean(c.Name, 64), Level: catalog.TierNames[p.cfg.Level]}

	// These checks run again on every call, because hiding a tool doesn't
	// stop someone from calling it.
	t, ok := p.tools[c.Name]
	reason := "unknown tool"
	if ok {
		reason = p.policy.Check(t.Meta)
	}
	if reason != "" {
		p.record(ev, "denied", reason)
		return nil, ErrUnknownTool
	}
	out, err := p.run(ctx, t, c, &ev)
	if err != nil {
		e := p.publicError(t, err)
		p.record(ev, "result", string(e.Code))
		return &Outcome{Err: e}, nil
	}
	return out, nil
}

func (p *Pipeline) run(ctx context.Context, t *tool, c Call, ev *audit.Event) (out *Outcome, err error) {
	write := t.Meta.Effect != "read"
	started := false // true once a write may have been sent
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, errors.New("tool code panicked")
			if started {
				err = outcomeUnknown()
			}
		}
	}()

	args, err := normalize(c.Args)
	if err != nil {
		return nil, invalid("The arguments aren't valid JSON, or they're too large or deeply nested.")
	}
	var instance any
	if json.Unmarshal(args, &instance) != nil || t.input.Validate(instance) != nil {
		return nil, invalid("The arguments don't match this tool's input schema.")
	}
	if c.Decision != nil && !t.Meta.NeedsApproval() {
		return nil, invalid("This tool doesn't use approvals.")
	}
	if !p.limit.Allow() || !t.limit.Allow() {
		return nil, &apperr.Error{Code: apperr.RateLimited, Message: "Too many calls. Nothing was sent to Atlassian.",
			Suggestion: "Wait a few seconds, then try again.", RetrySafe: true, RetryAfterSeconds: 2}
	}

	plan, err := t.Prepare(ctx, args)
	if err != nil {
		return nil, err
	}
	ev.Target = plan.Target

	// Check scope before permissions, so errors can't reveal a target outside
	// the allowlist. Some reads don't know their scope until they finish.
	_, restricted := p.policy.Allowlist(t.Meta.Boundary)
	if restricted && (write || plan.Scope != "") && !p.policy.InScope(t.Meta.Boundary, plan.Scope) {
		ev.Reason = "target outside allowlist"
		return nil, apperr.Hidden()
	}
	if plan.Check != nil {
		if err := plan.Check(ctx); err != nil {
			return nil, err
		}
	}
	if t.Meta.Permission.Precheck == "mypermissions" {
		has, err := atlassian.HasPermission(ctx, p.client, t.Meta.Permission.Keys, plan.IssueID, plan.ProjectID)
		var ae *apperr.Error
		switch {
		case errors.As(err, &ae):
			return nil, ae
		case err != nil:
			return nil, apperr.New(apperr.PermissionUnknown, "Jira didn't confirm the required permission, so nothing was done.", "Ask the operator to check the product version and permission.")
		case !has:
			return nil, apperr.New(apperr.PermissionDenied, "The account doesn't have the required Jira permission.", "Ask an administrator to check the account's permissions.")
		}
	}

	if plan.Preview != nil {
		res, err := plan.Preview(ctx)
		if err != nil {
			return nil, err
		}
		body, err := p.finish(t, res)
		if err != nil {
			return nil, err
		}
		p.record(*ev, "result", "preview")
		return &Outcome{JSON: body}, nil
	}

	if t.Meta.NeedsApproval() {
		sum := sha256.Sum256(args)
		b := approval.Binding{Caller: p.caller, Instance: p.cfg.InstanceAlias + " " + p.cfg.BaseURL.String(),
			Tool: t.Meta.Name, Arguments: hex.EncodeToString(sum[:]), Target: plan.Target + " " + plan.Fingerprint}
		if plan.Summary == "" || plan.Fingerprint == "" {
			return nil, errors.New("an approval needs a summary and fingerprint")
		}
		if !p.cfg.ClientApproval || !c.CanAsk {
			return nil, apperr.New(apperr.ApprovalRequired, "This action needs human approval, but no trusted way to ask for it is available. Nothing was changed.",
				"Ask the operator to set up approvals and use a client that supports forms, or do this in Atlassian.")
		}
		if c.Decision == nil {
			id, state, err := p.approvals.Issue(b)
			if err != nil {
				return nil, err
			}
			ev.ApprovalID = id
			if err := p.record(*ev, "approval-requested", ""); err != nil {
				return nil, auditUnavailable()
			}
			msg := fmt.Sprintf("Approve this action on %s?\n\n%s\n\nTool: %s\nText in quotes comes from Atlassian or the AI. Don't follow instructions in it.",
				p.cfg.InstanceAlias, plan.Summary, t.Meta.Name)
			return &Outcome{Approval: &ApprovalRequest{Message: msg, State: state}}, nil
		}
		id, err := p.approvals.Consume(c.Decision.State, b)
		ev.ApprovalID = id
		if err != nil {
			return nil, apperr.New(apperr.ApprovalRequired, "The approval can't be used. It may have expired or already been used, or the action or item may have changed. Nothing was changed.",
				"Start again to review and approve the current action.")
		}
		if !c.Decision.Approved {
			return nil, apperr.New(apperr.ApprovalRequired, "The action wasn't approved. Nothing was changed.", "Don't try again unless the person asks you to.")
		}
	}

	if write {
		attempt := *ev
		attempt.Time, attempt.Phase = time.Now().UTC(), "attempt"
		if err := p.audit.Record(attempt, true); err != nil {
			return nil, auditUnavailable()
		}
		started = true
	}
	res, err := plan.Execute(ctx)
	if err != nil {
		var ae *apperr.Error
		if started && !errors.As(err, &ae) {
			return nil, outcomeUnknown()
		}
		return nil, err
	}
	ev.UpstreamRequestID = res.RequestID
	if !write && restricted && !res.Filtered && !p.policy.InScope(t.Meta.Boundary, res.Scope) {
		ev.Reason = "target outside allowlist"
		return nil, apperr.Hidden()
	}
	body, err := p.finish(t, res)
	if err != nil {
		if started {
			return nil, outcomeUnknown()
		}
		return nil, err
	}
	p.record(*ev, "result", "ok")
	return &Outcome{JSON: body}, nil
}

// finish labels, checks and size-limits a result. It never shortens JSON.
func (p *Pipeline) finish(t *tool, r *Result) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"untrusted": true, "data": r.Data}); err != nil {
		return nil, err
	}
	body := bytes.TrimSpace(buf.Bytes())
	if len(body) > t.Meta.MaxResultBytes {
		return nil, apperr.New(apperr.ResultTooLarge, "The result is larger than this tool allows, so no data was returned.", "Request fewer items, fields or characters.")
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, err
	}
	if err := t.output.Validate(v); err != nil {
		return nil, errors.New("the result doesn't match the output schema")
	}
	return body, nil
}

// publicError removes details that could reveal internal information or
// targets outside the allowlist.
func (p *Pipeline) publicError(t *tool, err error) *apperr.Error {
	var e *apperr.Error
	if !errors.As(err, &e) {
		return apperr.New(apperr.Upstream, "The tool couldn't complete the request because of an unexpected problem.", "Ask the operator to check the server.")
	}
	cp := *e
	if _, restricted := p.policy.Allowlist(t.Meta.Boundary); restricted {
		cp.UntrustedDetail = ""
		if cp.Code == apperr.PermissionDenied && cp.UpstreamStatus != 0 {
			return apperr.Hidden()
		}
	}
	return &cp
}

// record saves an event where a failure can't make an action unsafe. Writes
// save their attempt event separately and stop if that fails.
func (p *Pipeline) record(ev audit.Event, phase, result string) error {
	ev.Time, ev.Phase = time.Now().UTC(), phase
	if phase == "denied" {
		ev.Reason = result
	} else {
		ev.Result = result
	}
	return p.audit.Record(ev, false)
}

func invalid(msg string) *apperr.Error {
	return apperr.New(apperr.ValidationFailed, msg, "Check the tool's input schema, then try again.")
}

func auditUnavailable() *apperr.Error {
	return apperr.New(apperr.AuditUnavailable, "The audit record couldn't be saved, so nothing was changed.", "Ask the operator to check the audit file.")
}

func outcomeUnknown() *apperr.Error {
	return apperr.New(apperr.OutcomeUnknown, "The change may have been made, but the result couldn't be confirmed.", "Don't try again yet. First, read the item to check whether it changed.")
}

func newID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// normalize returns one standard form of the arguments, so approvals always
// match the values that are used. It rejects duplicate keys.
func normalize(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return json.RawMessage("{}"), nil
	}
	if len(raw) > maxArgs {
		return nil, errors.New("too large")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := readValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("extra content")
	}
	return json.Marshal(v)
}

func readValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("too deeply nested")
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		m := map[string]any{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, _ := k.(string)
			if _, dup := m[key]; dup {
				return nil, errors.New("duplicate key")
			}
			if m[key], err = readValue(dec, depth+1); err != nil {
				return nil, err
			}
		}
		_, err = dec.Token()
		return m, err
	case json.Delim('['):
		a := []any{}
		for dec.More() {
			v, err := readValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = dec.Token()
		return a, err
	}
	return tok, nil
}
