package policy

import (
	"testing"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/config"
)

func TestCheck(t *testing.T) {
	for name, change := range map[string]func(*config.Config, *catalog.Tool){
		"":                                    func(*config.Config, *catalog.Tool) {},
		"different server":                    func(_ *config.Config, m *catalog.Tool) { m.Server = "jsm" },
		"access level":                        func(_ *config.Config, m *catalog.Tool) { m.Tier = "admin" },
		"toolset not selected":                func(c *config.Config, _ *catalog.Tool) { c.Toolsets = nil },
		"product version not supported":       func(c *config.Config, _ *catalog.Tool) { c.ProductVersion = "12.0" },
		"authentication method not supported": func(_ *config.Config, m *catalog.Tool) { m.Auth.PAT = "unsupported" },
		"critical tools are not available":    func(_ *config.Config, m *catalog.Tool) { m.Impact = "critical" },
		"read-only mode":                      func(c *config.Config, m *catalog.Tool) { c.ReadOnly, m.Effect = true, "write" },
		"destructive actions are off":         func(_ *config.Config, m *catalog.Tool) { m.Effect = "destructive" },
		"tool can't be limited by the allowlist": func(c *config.Config, m *catalog.Tool) {
			c.Projects, m.Boundary = []string{"ABC"}, "global"
		},
		"Assets needs its own allowlist when projects are limited": func(c *config.Config, m *catalog.Tool) {
			c.Projects, m.Domain = []string{"ABC"}, "assets"
		},
		"requests need a project allowlist when Assets schemas are limited": func(c *config.Config, m *catalog.Tool) {
			c.AssetSchemas, m.Domain = []string{"1"}, "jsm"
		},
	} {
		c := &config.Config{Server: "jira", ProductVersion: "11.3.14", Toolsets: []string{"issues"}}
		m := catalog.Tool{Server: "jira", Tier: "user", Toolset: "issues", Versions: ">=11.3 <12", Effect: "read", Impact: "normal", Boundary: "project"}
		change(c, &m)
		if got := New(c).Check(m); got != name {
			t.Errorf("got %q, want %q", got, name)
		}
	}
}

// Destructive tools need both the setting and a loopback server.
func TestDestructiveToolsNeedALoopbackServer(t *testing.T) {
	m := catalog.Tool{Server: "jira", Tier: "user", Toolset: "x", Versions: ">=11", Effect: "destructive"}
	for _, tc := range []struct{ allow, loopback bool }{{true, true}, {true, false}, {false, true}} {
		c := &config.Config{Server: "jira", ProductVersion: "11.3", Toolsets: []string{"x"}, AllowDestructive: tc.allow, Loopback: tc.loopback}
		if got := New(c).Check(m) == ""; got != (tc.allow && tc.loopback) {
			t.Errorf("%+v: allowed=%t", tc, got)
		}
	}
}

func TestScope(t *testing.T) {
	p := New(&config.Config{Projects: []string{"ABC"}, Spaces: []string{}})
	for _, tc := range []struct {
		boundary, target string
		ok               bool
	}{
		{"project", "ABC", true}, {"project", "abc", false}, {"project", "", false}, {"project", "ABCD", false},
		{"space", "DOC", false}, {"assetSchema", "1", true}, {"global", "", true},
	} {
		if got := p.InScope(tc.boundary, tc.target); got != tc.ok {
			t.Errorf("%+v: got %t", tc, got)
		}
	}
}
