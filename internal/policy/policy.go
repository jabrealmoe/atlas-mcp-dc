// Package policy decides which tools and targets the operator allows. Tool
// lists and tool calls both use it.
package policy

import (
	"slices"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/config"
)

// Policy is fixed when the server starts.
type Policy struct{ cfg *config.Config }

// New returns the policy for a validated configuration.
func New(c *config.Config) *Policy { return &Policy{cfg: c} }

// Check returns an empty string if a tool is allowed. Otherwise, it returns
// a reason for operators and audit logs, which clients must never see.
func (p *Policy) Check(t catalog.Tool) string {
	c := p.cfg
	inRange, err := catalog.InRange(c.ProductVersion, t.Versions)
	switch {
	case t.Server != c.Server:
		return "different server"
	case t.Level() > c.Level:
		return "access level"
	case !slices.Contains(c.Toolsets, t.Toolset):
		return "toolset not selected"
	case err != nil || !inRange:
		return "product version not supported"
	case t.Auth.PAT == "unsupported":
		return "authentication method not supported"
	case t.Impact == "critical":
		return "critical tools are not available"
	case t.Effect != "read" && c.ReadOnly:
		return "read-only mode"
	case t.Effect == "destructive" && (!c.AllowDestructive || !c.Loopback):
		return "destructive actions are off"
	case t.Boundary == "global" && (c.Projects != nil || c.Spaces != nil || c.AssetSchemas != nil):
		return "tool can't be limited by the allowlist"
	case t.Domain == "assets" && c.Projects != nil && c.AssetSchemas == nil:
		return "Assets needs its own allowlist when projects are limited"
	case t.Domain == "jsm" && c.AssetSchemas != nil && c.Projects == nil:
		return "requests need a project allowlist when Assets schemas are limited"
	}
	return ""
}

// Allowlist returns the values allowed for a boundary. Restricted is false
// when there is no limit.
func (p *Policy) Allowlist(boundary string) (allowed []string, restricted bool) {
	switch boundary {
	case "project":
		allowed = p.cfg.Projects
	case "space":
		allowed = p.cfg.Spaces
	case "assetSchema":
		allowed = p.cfg.AssetSchemas
	}
	return allowed, allowed != nil
}

// InScope reports whether a resolved target is allowed. An unknown target is
// never allowed when there is a limit.
func (p *Policy) InScope(boundary, target string) bool {
	allowed, restricted := p.Allowlist(boundary)
	return !restricted || target != "" && slices.Contains(allowed, target)
}
