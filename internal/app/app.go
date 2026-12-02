// Package app sets up and runs a server.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/approval"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/audit"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/config"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/mcpserver"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/pipeline"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/policy"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/seal"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/assets"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/confluence"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/jira"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/tools/jsm"
)

// Version is set when a release is built.
var Version = "0.1.0-dev"

// Definitions returns the tool code for a server.
func Definitions(server string, env *pipeline.Env, cat *catalog.Catalog) []pipeline.Definition {
	switch server {
	case "jira":
		return jira.Definitions(env, cat)
	case "jsm":
		return append(jsm.Definitions(env, cat), assets.Definitions(env, cat)...)
	case "confluence":
		return confluence.Definitions(env, cat)
	}
	return nil
}

// Build connects the parts of a server. It doesn't contact Atlassian.
func Build(cfg *config.Config, cat *catalog.Catalog, client *atlassian.Client, account string, rec audit.Recorder) (*pipeline.Pipeline, error) {
	sealer := seal.New()
	env := &pipeline.Env{Client: client, Policy: policy.New(cfg), Sealer: sealer, Caller: audit.CallerID(cfg.InstanceAlias, account)}
	return pipeline.New(cfg, env, approval.NewManager(sealer, nil), rec, cat, Definitions(cfg.Server, env, cat))
}

// Main runs a server over stdio and exits.
func Main(server string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := Run(ctx, server, os.Environ(), os.Stderr, &mcp.StdioTransport{})
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "atlas-%s: %v\n", server, err)
		os.Exit(1)
	}
}

// Run starts a server. It won't start until Atlassian identifies the account.
// Stdout is only for MCP messages, so logs go to stderr.
func Run(ctx context.Context, server string, environ []string, stderr io.Writer, transport mcp.Transport) error {
	cat, err := catalog.Load()
	if err != nil {
		return fmt.Errorf("invalid catalog: %w", err)
	}
	cfg, err := config.Load(server, environ, cat)
	if err != nil {
		return fmt.Errorf("invalid settings:\n%w", err)
	}
	token, err := cfg.Token()
	if err != nil {
		return err
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))

	client, err := atlassian.New(atlassian.Options{BaseURL: cfg.BaseURL, Token: token, CAFile: cfg.CAFile, Loopback: cfg.Loopback})
	if err != nil {
		return err
	}
	rec := audit.NewStream(stderr)
	if cfg.AuditFile != "" {
		if rec, err = audit.OpenFile(cfg.AuditFile); err != nil {
			return err
		}
	}
	defer rec.Close()

	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	account, err := atlassian.Account(startup, client, server)
	cancel()
	if err != nil {
		return fmt.Errorf("couldn't confirm the Atlassian account: %w", err)
	}
	p, err := Build(cfg, cat, client, account, rec)
	if err != nil {
		return err
	}
	logger.Info("server started", "server", server, "instance", cfg.InstanceAlias,
		"level", catalog.TierNames[cfg.Level], "readOnly", cfg.ReadOnly, "tools", len(p.List()))
	// Don't give the SDK this logger. Its logs may include tool arguments.
	if err := mcpserver.New(server, Version, p, nil).Run(ctx, transport); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("server stopped: %w", err)
	}
	return nil
}
