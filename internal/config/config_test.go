package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
)

func load(t *testing.T, server string, extra ...string) (*Config, error) {
	t.Helper()
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return Load(server, append([]string{"ATLAS_INSTANCE_ALIAS=prod", "ATLAS_BASE_URL=https://jira.example.com/jira/",
		"ATLAS_PRODUCT_VERSION=11.3.14", "ATLAS_TOKEN=secret-value", "PATH=/bin"}, extra...), cat)
}

func TestSafeDefaults(t *testing.T) {
	c, err := load(t, "jira")
	if err != nil {
		t.Fatal(err)
	}
	if c.Level != catalog.User || !c.ReadOnly || c.AllowDestructive || c.ClientApproval || c.Loopback || c.BaseURL.Path != "/jira" {
		t.Fatalf("unsafe defaults: %v", c)
	}
	if s := fmt.Sprintf("%v %+v %#v %s", *c, *c, *c, c); strings.Contains(s, "secret") {
		t.Fatalf("printed the token: %s", s)
	}
}

func TestUnsafeSettingsAreRejected(t *testing.T) {
	for _, s := range []string{
		"ATLAS_TYPO=secret-value", "ATLAS_READ_ONLY=no", "ATLAS_READ_ONLY=", "ATLAS_READ_ONLY=false", "ATLAS_ALLOW_DESTRUCTIVE=true",
		"ATLAS_READ_ONLY=false ATLAS_AUDIT_FILE=/a ATLAS_ALLOW_DESTRUCTIVE=true", "ATLAS_READ_ONLY=false ATLAS_AUDIT_FILE=relative",
		"ATLAS_ACCESS_LEVEL=admin", "ATLAS_ACCESS_LEVEL=sysadmin", "ATLAS_ACCESS_LEVEL=sysadmin ATLAS_ENABLE_ADMIN=true",
		"ATLAS_ENABLE_ADMIN=true", "ATLAS_ACCESS_LEVEL=Admin", "ATLAS_ACCESS_LEVEL=",
		"ATLAS_PROJECT_ALLOWLIST=", "ATLAS_PROJECT_ALLOWLIST=,", "ATLAS_PROJECT_ALLOWLIST=ABC,", "ATLAS_PROJECT_ALLOWLIST=ABC,*",
		"ATLAS_PROJECT_ALLOWLIST=abc", `ATLAS_PROJECT_ALLOWLIST=A")`, "ATLAS_SPACE_ALLOWLIST=DOC", "ATLAS_ASSET_SCHEMA_ALLOWLIST=1",
		"ATLAS_TOOLSETS=", "ATLAS_TOOLSETS=nope", "ATLAS_TOOLSETS=content", "ATLAS_TOOL_MODE=full", "ATLAS_TRANSPORT=http",
		"ATLAS_AUTH_MODE=basic", "ATLAS_APP_PACKS=x", "ATLAS_CRITICAL_TOOLS=x", "ATLAS_APPROVAL_MODE=yes", "ATLAS_LOG_LEVEL=all",
		"ATLAS_TOKEN_FILE=/x", "ATLAS_TOKEN=", "ATLAS_INSTANCE_ALIAS=Bad!", "ATLAS_PRODUCT_VERSION=11",
		"ATLAS_BASE_URL=http://jira.example.com", "ATLAS_BASE_URL=http://127.0.0.1", "ATLAS_BASE_URL=ftp://x", "ATLAS_BASE_URL=",
		"ATLAS_BASE_URL=http://localhost ATLAS_ALLOW_LOOPBACK_HTTP=true", "ATLAS_BASE_URL=http://10.0.0.1 ATLAS_ALLOW_LOOPBACK_HTTP=true",
		"ATLAS_BASE_URL=https://u:secret-value@jira.example.com", "ATLAS_BASE_URL=https://x.example/?a=1",
		"ATLAS_BASE_URL=https://x.example/a/../b", "ATLAS_BASE_URL=https://x.example/%2e", "ATLAS_BASE_URL=https://x.example/#a",
	} {
		if _, err := load(t, "jira", strings.Fields(s)...); err == nil {
			t.Errorf("accepted %q", s)
		} else if strings.Contains(err.Error(), "secret-value") {
			t.Errorf("the error shows a value: %v", err)
		}
	}
	if _, err := load(t, "other"); err == nil {
		t.Error("accepted an unknown server")
	}
}

func TestAllowlists(t *testing.T) {
	for in, want := range map[string]string{"ABC": "[ABC]", " ABC , X_1 ": "[ABC X_1]"} {
		c, err := load(t, "jira", "ATLAS_PROJECT_ALLOWLIST="+in)
		if err != nil || fmt.Sprint(c.Projects) != want {
			t.Errorf("%q: %v", in, err)
		}
	}
	if c, err := load(t, "jira", "ATLAS_PROJECT_ALLOWLIST=*"); err != nil || c.Projects != nil {
		t.Error("* on its own should mean no limit")
	}
}

func TestTokenFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if tok, err := (&Config{tokenFile: write("ok", "abc\n", 0o600)}).Token(); err != nil || tok != "abc" {
		t.Fatalf("%q %v", tok, err)
	}
	for _, p := range []string{write("open", "abc", 0o644), write("empty", "\n", 0o600), write("newline", "a\nX: y", 0o600),
		write("large", strings.Repeat("a", 9000), 0o600), dir, filepath.Join(dir, "missing")} {
		if _, err := (&Config{tokenFile: p}).Token(); err == nil || strings.Contains(err.Error(), dir) {
			t.Errorf("%s: %v", filepath.Base(p), err)
		}
	}
}
