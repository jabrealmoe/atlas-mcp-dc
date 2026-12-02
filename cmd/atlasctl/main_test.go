package main

import (
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	env := []string{"ATLAS_INSTANCE_ALIAS=prod", "ATLAS_BASE_URL=https://jira.example.com", "ATLAS_PRODUCT_VERSION=11.3.14", "ATLAS_TOKEN=secret-value"}
	for args, want := range map[string]string{
		"validate-config jira":                       "readOnly=true",
		"list-tools jira":                            "jira_issue_get",
		"explain-policy jira jira_comment_add":       "read-only mode",
		"explain-policy jira jira_cluster_node_list": "access level",
		"explain-policy jira confluence_page_get":    "different server",
		"explain-policy jira jira_issue_get":         "allowed by server policy",
	} {
		var out strings.Builder
		if err := run(strings.Fields(args), env, &out); err != nil || !strings.Contains(out.String(), want) || strings.Contains(out.String(), "secret") {
			t.Errorf("%s: %v %s", args, err, out.String())
		}
	}
	for _, args := range []string{"", "jira", "list-tools", "list-tools other", "explain-policy jira", "explain-policy jira nope", "delete jira"} {
		if err := run(strings.Fields(args), env, &strings.Builder{}); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
