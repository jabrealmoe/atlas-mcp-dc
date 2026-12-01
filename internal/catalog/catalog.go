// Package catalog is the reviewed source of truth for operations and tools.
package catalog

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed operations.json
var operationsJSON []byte

//go:embed tools.json
var toolsJSON []byte

// Operation records the status of one official operation.
type Operation struct {
	Domain    string `json:"domain"`
	Operation string `json:"operation"`
	Status    string `json:"status"` // implemented, composed, deferred or excluded
	Tool      string `json:"tool,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Tier is an access level. Higher tiers include the tools of lower tiers, but
// never grant Atlassian permissions.
type Tier int

// Access levels, from least to most access.
const (
	User Tier = iota
	Delegated
	Admin
	SysAdmin
)

// TierNames lists the access levels in order.
var TierNames = []string{"user", "delegated", "admin", "sysadmin"}

// ParseTier returns the access level with an exact name.
func ParseTier(s string) (Tier, error) {
	if i := slices.Index(TierNames, s); i >= 0 {
		return Tier(i), nil
	}
	return 0, fmt.Errorf("unknown access level %q", s)
}

// Permission describes what Atlassian requires, and the evidence for it.
type Permission struct {
	Kind     string   `json:"kind"`
	Keys     []string `json:"keys"`
	Evidence string   `json:"evidence"`
	// Verified is true only after testing on a live instance.
	Verified bool `json:"verified"`
	// ObjectEnforced means official documentation describes object access.
	ObjectEnforced bool `json:"objectEnforced"`
	// Precheck is mypermissions or unavailable. It is never "passed".
	Precheck string `json:"precheck"`
}

// Tool is the reviewed policy metadata for a tool.
type Tool struct {
	Name        string     `json:"name"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Server      string     `json:"server"`
	Domain      string     `json:"domain"`
	Toolset     string     `json:"toolset"`
	Tier        string     `json:"tier"`
	Operation   string     `json:"operation"`
	Permission  Permission `json:"permission"`
	Effect      string     `json:"effect"` // read, write or destructive
	Impact      string     `json:"impact"` // normal, high or critical
	Idempotent  bool       `json:"idempotent"`
	Auth        struct {
		PAT      string `json:"pat"`
		OAuth3LO string `json:"oauth3lo"`
		OAuth2LO string `json:"oauth2lo"`
	} `json:"auth"`
	WebSudo    string `json:"webSudo"`
	Versions   string `json:"versions"`
	Pagination string `json:"pagination"`
	// Boundary is the kind of allowlist that can limit this tool.
	Boundary           string `json:"boundary"` // project, space, assetSchema or global
	MaxDefinitionBytes int    `json:"maxDefinitionBytes"`
	MaxResultBytes     int    `json:"maxResultBytes"`
	Source             struct {
		Spec        string `json:"spec"`
		OperationID string `json:"operationId"`
	} `json:"source"`
	Verification string `json:"verification"`
}

// Level returns the tool's parsed access level. Load has already checked it.
func (t Tool) Level() Tier { l, _ := ParseTier(t.Tier); return l }

// NeedsApproval reports whether a person must approve each call.
func (t Tool) NeedsApproval() bool { return t.Effect == "destructive" || t.Impact != "normal" }

// Catalog holds validated operations and tools.
type Catalog struct {
	Operations []Operation
	Tools      []Tool
}

// Domains lists the coverage domains in display order.
var Domains = []string{"jira", "agile", "jsm", "assets", "confluence"}

// Expected is the number of official operations in each domain.
var Expected = map[string]int{"jira": 391, "agile": 46, "jsm": 61, "assets": 62, "confluence": 183}

var (
	namePattern  = regexp.MustCompile(`^(jira|jsm|confluence)_[a-z0-9]+(_[a-z0-9]+)+$`)
	serverDomain = map[string][]string{"jira": {"jira", "agile"}, "jsm": {"jsm", "assets"}, "confluence": {"confluence"}}
)

// Load returns the embedded catalog after checking it.
func Load() (*Catalog, error) { return parse(operationsJSON, toolsJSON) }

func parse(ops, tools []byte) (*Catalog, error) {
	var c Catalog
	if err := decode(ops, &c.Operations); err != nil {
		return nil, fmt.Errorf("operations.json: %w", err)
	}
	if err := decode(tools, &c.Tools); err != nil {
		return nil, fmt.Errorf("tools.json: %w", err)
	}
	return &c, c.validate()
}

func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("unexpected content after the JSON value")
	}
	return nil
}

func (c *Catalog) validate() error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	tools := map[string]Tool{}
	for _, t := range c.Tools {
		if _, dup := tools[t.Name]; dup {
			fail("duplicate tool %s", t.Name)
		}
		tools[t.Name] = t
		if err := t.validate(); err != nil {
			fail("%s: %w", t.Name, err)
		}
	}

	seen, counts, used := map[string]bool{}, map[string]int{}, map[string]bool{}
	for _, o := range c.Operations {
		id := o.Domain + " " + o.Operation
		if seen[id] {
			fail("duplicate operation %s", id)
		}
		seen[id] = true
		counts[o.Domain]++
		switch o.Status {
		case "implemented":
			t, ok := tools[o.Tool]
			if !ok || t.Operation != o.Operation || t.Domain != o.Domain {
				fail("%s: tool %q doesn't match this operation", id, o.Tool)
			}
			if used[o.Tool] {
				fail("%s: tool %s is already used by another operation", id, o.Tool)
			}
			used[o.Tool] = true
		case "composed":
			if _, ok := tools[o.Tool]; !ok {
				fail("%s: unknown tool %q", id, o.Tool)
			}
		case "deferred", "excluded":
			if strings.TrimSpace(o.Reason) == "" || o.Tool != "" {
				fail("%s: %s operations need a reason and no tool", id, o.Status)
			}
		default:
			fail("%s: unclassified status %q", id, o.Status)
		}
	}
	for d, n := range counts {
		if Expected[d] != n {
			fail("domain %q has %d operations, expected %d", d, n, Expected[d])
		}
	}
	for _, d := range Domains {
		if counts[d] == 0 {
			fail("domain %q has no operations", d)
		}
	}
	for name := range tools {
		if !used[name] {
			fail("tool %s has no implemented operation", name)
		}
	}
	return errors.Join(errs...)
}

func (t Tool) validate() error {
	oneOf := func(field, v string, allowed ...string) error {
		if !slices.Contains(allowed, v) {
			return fmt.Errorf("invalid %s %q", field, v)
		}
		return nil
	}
	errs := []error{
		oneOf("tier", t.Tier, TierNames...),
		oneOf("effect", t.Effect, "read", "write", "destructive"),
		oneOf("impact", t.Impact, "normal", "high", "critical"),
		oneOf("boundary", t.Boundary, "project", "space", "assetSchema", "global"),
		oneOf("precheck", t.Permission.Precheck, "mypermissions", "unavailable"),
		oneOf("webSudo", t.WebSudo, "required", "not_required", "unverified"),
		oneOf("verification", t.Verification, "spec-derived", "mock-tested", "live-verified"),
		oneOf("domain", t.Domain, serverDomain[t.Server]...),
	}
	for _, a := range []string{t.Auth.PAT, t.Auth.OAuth3LO, t.Auth.OAuth2LO} {
		errs = append(errs, oneOf("auth status", a, "supported", "unsupported", "unverified"))
	}
	if !namePattern.MatchString(t.Name) || len(t.Name) > 64 || !strings.HasPrefix(t.Name, t.Server+"_") {
		errs = append(errs, errors.New("invalid name"))
	}
	if t.Domain == "assets" && !strings.HasPrefix(t.Name, "jsm_assets_") {
		errs = append(errs, errors.New("Assets tools must start with jsm_assets_"))
	}
	if t.Title == "" || t.Description == "" || t.Toolset == "" || t.Source.Spec == "" || t.Source.OperationID == "" || t.Pagination == "" {
		errs = append(errs, errors.New("a required field is empty"))
	}
	if t.Permission.Kind == "" || len(t.Permission.Keys) == 0 || !strings.HasPrefix(t.Permission.Evidence, "https://") {
		errs = append(errs, errors.New("the permission needs a kind, keys and an evidence link"))
	}
	if t.Tier == "user" && !t.Permission.Verified && !t.Permission.ObjectEnforced {
		errs = append(errs, errors.New("an unverified tool without documented object access can't be user level"))
	}
	if t.Tier != "user" && t.Auth.OAuth2LO == "supported" {
		errs = append(errs, errors.New("service accounts can't use tools above user level"))
	}
	if t.Impact == "critical" {
		errs = append(errs, errors.New("critical tools need an approval method that isn't available yet"))
	}
	if t.Effect == "read" && !t.Idempotent {
		errs = append(errs, errors.New("reads must be idempotent"))
	}
	if t.MaxDefinitionBytes <= 0 || t.MaxResultBytes <= 0 {
		errs = append(errs, errors.New("size limits must be positive"))
	}
	if _, err := InRange("1.0", t.Versions); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ForServer returns the tools for a server, sorted by name.
func (c *Catalog) ForServer(server string) []Tool {
	var out []Tool
	for _, t := range c.Tools {
		if t.Server == server {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// InRange reports whether a version satisfies a range such as ">=11.3 <12".
func InRange(version, expr string) (bool, error) {
	v, err := parseVersion(version)
	if err != nil {
		return false, err
	}
	parts := strings.Fields(expr)
	if len(parts) == 0 {
		return false, errors.New("empty version range")
	}
	ok := true
	for _, p := range parts {
		atLeast := strings.HasPrefix(p, ">=")
		if !atLeast && !strings.HasPrefix(p, "<") {
			return false, fmt.Errorf("invalid version range %q", expr)
		}
		limit, err := parseVersion(strings.TrimLeft(p, "<>="))
		if err != nil {
			return false, err
		}
		if c := slices.Compare(v[:], limit[:]); atLeast && c < 0 || !atLeast && c >= 0 {
			ok = false
		}
	}
	return ok, nil
}

func parseVersion(s string) (v [3]int, err error) {
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return v, fmt.Errorf("invalid version %q", s)
	}
	for i, p := range parts {
		if v[i], err = strconv.Atoi(p); err != nil || v[i] < 0 {
			return v, fmt.Errorf("invalid version %q", s)
		}
	}
	return v, nil
}
