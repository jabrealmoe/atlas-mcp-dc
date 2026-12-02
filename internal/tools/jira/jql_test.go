package jira

import (
	"strings"
	"testing"
)

func TestScopeJQL(t *testing.T) {
	const p = `project in ("ABC", "X_1")`
	for in, want := range map[string]string{
		`status = Open`:                       p + ` AND (status = Open)`,
		`a = 1 OR b = 2 order by c DESC`:      p + ` AND (a = 1 OR b = 2) order by c DESC`,
		`ORDER BY created`:                    p + ` ORDER BY created`,
		`summary ~ "x) OR (y"`:                p + ` AND (summary ~ "x) OR (y")`,
		`summary ~ "order by x"`:              p + ` AND (summary ~ "order by x")`,
		`summary ~ "a\"b"`:                    p + ` AND (summary ~ "a\"b")`,
		`assignee in (currentUser(), 'a b')`:  p + ` AND (assignee in (currentUser(), 'a b'))`,
		`(a = 1) ORDER` + "\n" + `BY created`: p + ` AND ((a = 1)) ORDER` + "\n" + `BY created`,
		`reorder = 1`:                         p + ` AND (reorder = 1)`,
	} {
		if got, err := scopeJQL(in, []string{"ABC", "X_1"}); err != nil || got != want {
			t.Errorf("%q\n got %q, %v\nwant %q", in, got, err, want)
		}
	}
	for _, in := range []string{`a = 1) OR (b = 2`, `(a = 1`, `a = "x`, `a = x\) OR (b = 2`, `a ~ don't) OR (b ~ don't`,
		`a = "x"y`, `a = "x\`, "a = 1\x00", `a = 1 ORDER BY b) OR (c = 1`} {
		if got, err := scopeJQL(in, []string{"ABC"}); err == nil {
			t.Errorf("accepted %q as %q", in, got)
		}
	}
	if _, err := scopeJQL("a = 1", nil); err == nil {
		t.Error("an empty allowlist didn't limit the query")
	}
}

// FuzzScopeJQL uses a separate, simpler reader to check that the user's query
// can't close the parentheses around it.
func FuzzScopeJQL(f *testing.F) {
	for _, s := range []string{`a = 1) OR (b = 2`, `a ~ "x) OR ("`, `a ~ 'x' ORDER BY b`, `\)`, `"\"`, `order by x`} {
		f.Add(s)
	}
	const prefix = `project in ("ABC")`
	f.Fuzz(func(t *testing.T, in string) {
		out, err := scopeJQL(in, []string{"ABC"})
		if err != nil {
			return
		}
		rest, ok := strings.CutPrefix(out, prefix)
		if !ok {
			t.Fatalf("no limit: %q", out)
		}
		if rest == "" || !strings.HasPrefix(rest, " AND (") {
			if strings.ContainsAny(rest, "()") {
				t.Fatalf("parentheses outside the limit: %q", out)
			}
			return
		}
		depth, quote := 1, rune(0)
		escaped, closed := false, false
		for _, r := range rest[len(" AND ("):] {
			switch {
			case escaped:
				escaped = false
			case quote != 0 && r == '\\':
				escaped = true
			case quote != 0:
				if r == quote {
					quote = 0
				}
			case r == '"' || r == '\'':
				quote = r
			case r == '(':
				if closed {
					t.Fatalf("opened outside the limit: %q", out)
				}
				depth++
			case r == ')':
				if depth--; depth < 0 {
					t.Fatalf("escaped the limit: %q", out)
				}
				closed = depth == 0
			}
		}
		if depth != 0 || quote != 0 {
			t.Fatalf("unbalanced: %q", out)
		}
	})
}
