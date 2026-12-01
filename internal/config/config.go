// Package config reads and validates operator settings. Nothing sent by a
// model or MCP client can change them.
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
)

// Config holds validated settings for one server and one Atlassian instance.
type Config struct {
	Server           string
	InstanceAlias    string
	BaseURL          *url.URL
	Loopback         bool
	ProductVersion   string
	CAFile           string
	Level            catalog.Tier
	ReadOnly         bool
	AllowDestructive bool
	ClientApproval   bool
	Toolsets         []string
	// A nil allowlist means there is no limit beyond the account's permissions.
	Projects, Spaces, AssetSchemas []string
	AuditFile                      string
	LogLevel                       string

	token     string
	tokenFile string
}

// String leaves out the credential and its location.
func (c Config) String() string {
	return fmt.Sprintf("server=%s instance=%s level=%s readOnly=%t", c.Server, c.InstanceAlias, catalog.TierNames[c.Level], c.ReadOnly)
}

// GoString prevents %#v from printing the credential.
func (c Config) GoString() string { return c.String() }

var known = []string{
	"ATLAS_INSTANCE_ALIAS", "ATLAS_BASE_URL", "ATLAS_PRODUCT_VERSION", "ATLAS_AUTH_MODE", "ATLAS_TOKEN", "ATLAS_TOKEN_FILE",
	"ATLAS_CA_FILE", "ATLAS_ACCESS_LEVEL", "ATLAS_READ_ONLY", "ATLAS_ALLOW_DESTRUCTIVE", "ATLAS_ENABLE_ADMIN",
	"ATLAS_ENABLE_SYSADMIN", "ATLAS_CRITICAL_TOOLS", "ATLAS_TOOL_MODE", "ATLAS_TOOLSETS", "ATLAS_PROJECT_ALLOWLIST",
	"ATLAS_SPACE_ALLOWLIST", "ATLAS_ASSET_SCHEMA_ALLOWLIST", "ATLAS_APP_PACKS", "ATLAS_TRANSPORT", "ATLAS_LOG_LEVEL",
	"ATLAS_APPROVAL_MODE", "ATLAS_AUDIT_FILE", "ATLAS_ALLOW_LOOPBACK_HTTP",
}

// DefaultToolsets keeps the initial tool list small.
var DefaultToolsets = map[string][]string{
	"jira": {"issues", "agile"}, "jsm": {"requests"}, "confluence": {"content"},
}

var (
	aliasPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	versionPattern = regexp.MustCompile(`^\d+\.\d+(\.\d+)?$`)
	projectPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,254}$`)
	spacePattern   = regexp.MustCompile(`^~?[A-Za-z0-9._-]{1,254}$`)
	schemaPattern  = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
)

// Load validates settings in environ, which has the form KEY=value. Errors
// name the setting and never include its value.
func Load(server string, environ []string, cat *catalog.Catalog) (*Config, error) {
	env := map[string]string{}
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "ATLAS_") {
			continue
		}
		if !slices.Contains(known, k) {
			fail("%s is not a known setting", k)
		}
		env[k] = v
	}
	flag := func(k string, def bool) bool {
		switch v, set := env[k]; {
		case !set:
			return def
		case v == "true":
			return true
		case v == "false":
			return false
		}
		fail("%s must be true or false", k)
		return def
	}
	only := func(k, def, allowed, note string) {
		if v, set := env[k]; set && v != allowed {
			fail("%s must be %q in this release%s", k, def, note)
		}
	}

	c := &Config{Server: server, InstanceAlias: env["ATLAS_INSTANCE_ALIAS"], ProductVersion: env["ATLAS_PRODUCT_VERSION"],
		CAFile: env["ATLAS_CA_FILE"], AuditFile: env["ATLAS_AUDIT_FILE"], LogLevel: "info",
		token: env["ATLAS_TOKEN"], tokenFile: env["ATLAS_TOKEN_FILE"]}
	if !aliasPattern.MatchString(c.InstanceAlias) {
		fail("ATLAS_INSTANCE_ALIAS is required: use up to 32 lowercase letters, digits or hyphens")
	}
	if !versionPattern.MatchString(c.ProductVersion) {
		fail("ATLAS_PRODUCT_VERSION is required, for example 11.3.14")
	}
	loopbackHTTP := flag("ATLAS_ALLOW_LOOPBACK_HTTP", false)
	if u, err := parseBaseURL(env["ATLAS_BASE_URL"], loopbackHTTP); err != nil {
		fail("ATLAS_BASE_URL %w", err)
	} else {
		c.BaseURL, c.Loopback = u, isLoopback(u.Hostname())
	}

	only("ATLAS_AUTH_MODE", "pat", "pat", "")
	only("ATLAS_TRANSPORT", "stdio", "stdio", "")
	only("ATLAS_TOOL_MODE", "toolsets", "toolsets", "")
	for _, k := range []string{"ATLAS_APP_PACKS", "ATLAS_CRITICAL_TOOLS"} {
		if env[k] != "" {
			fail("%s is not available in this release", k)
		}
	}
	if (c.token == "") == (c.tokenFile == "") {
		fail("set either ATLAS_TOKEN or ATLAS_TOKEN_FILE, but not both")
	}

	if v, set := env["ATLAS_ACCESS_LEVEL"]; set {
		l, err := catalog.ParseTier(v)
		if err != nil {
			fail("ATLAS_ACCESS_LEVEL must be user, delegated, admin or sysadmin")
		}
		c.Level = l
	}
	admin, sysadmin := flag("ATLAS_ENABLE_ADMIN", false), flag("ATLAS_ENABLE_SYSADMIN", false)
	if c.Level == catalog.Admin && !admin {
		fail("admin access also requires ATLAS_ENABLE_ADMIN=true")
	}
	if c.Level == catalog.SysAdmin && !sysadmin {
		fail("sysadmin access also requires ATLAS_ENABLE_SYSADMIN=true")
	}
	if admin && c.Level != catalog.Admin || sysadmin && c.Level != catalog.SysAdmin {
		fail("ATLAS_ENABLE_ADMIN and ATLAS_ENABLE_SYSADMIN must match ATLAS_ACCESS_LEVEL")
	}

	c.ReadOnly = flag("ATLAS_READ_ONLY", true)
	c.AllowDestructive = flag("ATLAS_ALLOW_DESTRUCTIVE", false)
	if c.AllowDestructive && c.ReadOnly {
		fail("ATLAS_ALLOW_DESTRUCTIVE=true also requires ATLAS_READ_ONLY=false")
	}
	if c.AllowDestructive && !c.Loopback {
		fail("ATLAS_ALLOW_DESTRUCTIVE=true works only with loopback test servers in this release")
	}
	if !c.ReadOnly && c.AuditFile == "" {
		fail("ATLAS_READ_ONLY=false also requires ATLAS_AUDIT_FILE")
	}
	if c.AuditFile != "" && !filepath.IsAbs(c.AuditFile) {
		fail("ATLAS_AUDIT_FILE must be an absolute path")
	}
	switch v, set := env["ATLAS_APPROVAL_MODE"]; {
	case !set || v == "none":
	case v == "client":
		c.ClientApproval = true
	default:
		fail("ATLAS_APPROVAL_MODE must be none or client")
	}
	if v, set := env["ATLAS_LOG_LEVEL"]; set {
		if !slices.Contains([]string{"debug", "info", "warn", "error"}, v) {
			fail("ATLAS_LOG_LEVEL must be debug, info, warn or error")
		}
		c.LogLevel = v
	}

	var available []string
	for _, t := range cat.ForServer(server) {
		available = append(available, t.Toolset)
	}
	if len(available) == 0 {
		fail("unknown server %q", server)
	}
	c.Toolsets = DefaultToolsets[server]
	if v, set := env["ATLAS_TOOLSETS"]; set {
		c.Toolsets = nil
		for _, s := range strings.Split(v, ",") {
			s = strings.TrimSpace(s)
			if !slices.Contains(available, s) {
				fail("ATLAS_TOOLSETS is empty or names an unknown toolset for this server")
				break
			}
			c.Toolsets = append(c.Toolsets, s)
		}
	}

	allow := func(k string, p *regexp.Regexp, servers ...string) []string {
		v, set := env[k]
		if !set {
			return nil
		}
		if !slices.Contains(servers, server) {
			fail("%s doesn't apply to the %s server", k, server)
			return []string{}
		}
		if strings.TrimSpace(v) == "*" {
			return nil
		}
		out := []string{}
		for _, s := range strings.Split(v, ",") {
			s = strings.TrimSpace(s)
			if !p.MatchString(s) {
				fail("%s is empty or has an invalid entry; use a comma-separated list, or * on its own for no limit", k)
				return []string{}
			}
			out = append(out, s)
		}
		return out
	}
	c.Projects = allow("ATLAS_PROJECT_ALLOWLIST", projectPattern, "jira", "jsm")
	c.Spaces = allow("ATLAS_SPACE_ALLOWLIST", spacePattern, "confluence")
	c.AssetSchemas = allow("ATLAS_ASSET_SCHEMA_ALLOWLIST", schemaPattern, "jsm")

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

func parseBaseURL(raw string, allowLoopbackHTTP bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("must be a full URL")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "%\\#") {
		return nil, errors.New("can't include credentials, a query, a fragment or encoded characters")
	}
	if strings.Contains(u.Path, "//") || slices.ContainsFunc(strings.Split(u.Path, "/"), func(s string) bool { return s == "." || s == ".." }) {
		return nil, errors.New("has an invalid path")
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && allowLoopbackHTTP && isLoopback(u.Hostname()):
	default:
		return nil, errors.New("must use https")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

// isLoopback accepts only literal loopback addresses, because a name can
// resolve to a different address later.
func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Token returns the credential. A token file must be a regular file that
// other users on the computer can't read.
func (c *Config) Token() (string, error) {
	t := c.token
	if c.tokenFile != "" {
		f, err := os.Open(c.tokenFile)
		if err != nil {
			return "", errors.New("ATLAS_TOKEN_FILE can't be opened")
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return "", errors.New("ATLAS_TOKEN_FILE must be a regular file")
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o027 != 0 {
			return "", errors.New("ATLAS_TOKEN_FILE permissions are too open; use 0600 or 0640")
		}
		b, err := io.ReadAll(io.LimitReader(f, 8193))
		if err != nil || len(b) > 8192 {
			return "", errors.New("ATLAS_TOKEN_FILE can't be read, or is too large")
		}
		t = strings.TrimRight(string(b), "\r\n")
	}
	if t == "" || strings.ContainsFunc(t, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errors.New("the Atlassian token is empty or has invalid characters")
	}
	return t, nil
}
