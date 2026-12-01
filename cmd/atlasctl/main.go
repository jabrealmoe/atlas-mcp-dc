// Command atlasctl checks local settings. It never contacts Atlassian, reads
// the token file or changes anything.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/config"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/policy"
)

const usage = `usage: atlasctl <command> <jira|jsm|confluence> [tool]

  validate-config  check the ATLAS_ settings
  list-tools       show the tools these settings allow
  explain-policy   show why one tool is allowed or not`

func main() {
	if err := run(os.Args[1:], os.Environ(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "atlasctl:", err)
		os.Exit(1)
	}
}

func run(args, environ []string, out io.Writer) error {
	if len(args) < 2 || (args[0] == "explain-policy") != (len(args) == 3) {
		return fmt.Errorf("%s", usage)
	}
	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	cfg, err := config.Load(args[1], environ, cat)
	if err != nil {
		return fmt.Errorf("invalid settings:\n%w", err)
	}
	p := policy.New(cfg)
	switch args[0] {
	case "validate-config":
		fmt.Fprintln(out, "Settings are valid:", cfg)
		return nil
	case "list-tools":
		for _, t := range cat.ForServer(args[1]) {
			if p.Check(t) == "" {
				fmt.Fprintf(out, "%-30s %-10s %s\n", t.Name, t.Tier, t.Effect)
			}
		}
		return nil
	case "explain-policy":
		for _, t := range cat.Tools {
			if t.Name != args[2] {
				continue
			}
			reason := p.Check(t)
			if reason == "" {
				reason = "allowed by server policy; Atlassian still checks permissions for each call"
			} else {
				reason = "not allowed: " + reason
			}
			fmt.Fprintf(out, "%s: %s\n", t.Name, reason)
			return nil
		}
		return fmt.Errorf("unknown tool")
	}
	return fmt.Errorf("%s", usage)
}
