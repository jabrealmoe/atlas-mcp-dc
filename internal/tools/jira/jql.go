package jira

import (
	"strings"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
)

// scopeJQL limits a query to specific projects. It rejects anything it can't
// safely place inside parentheses. Search results are also filtered, so this
// isn't the only protection. The project keys have already been checked.
func scopeJQL(query string, projects []string) (string, error) {
	where, order, ok := splitJQL(query)
	if !ok || len(projects) == 0 {
		return "", apperr.New(apperr.ValidationFailed, "This JQL can't be safely limited to the allowed projects.",
			"Check the quotes and parentheses, and don't use backslashes outside quotes.")
	}
	out := `project in ("` + strings.Join(projects, `", "`) + `")`
	if where != "" {
		out += " AND (" + where + ")"
	}
	if order != "" {
		out += " " + order
	}
	return out, nil
}

// splitJQL separates ORDER BY from the rest of the query. Quotes can only
// start and end between terms, so this code and Jira can't read a quote
// inside a word differently.
func splitJQL(q string) (where, order string, ok bool) {
	const before, after = " \t\r\n(,=~!<>", " \t\r\n),=~!<>"
	var quote byte
	depth, orderAt := 0, -1
	for i := 0; i < len(q); i++ {
		c := q[i]
		if c < ' ' && c != '\t' && c != '\n' && c != '\r' || c == 0x7f {
			return "", "", false
		}
		if quote != 0 {
			switch c {
			case '\\':
				i++
				if i >= len(q) || q[i] < ' ' {
					return "", "", false
				}
			case quote:
				quote = 0
				if i+1 < len(q) && !strings.ContainsRune(after, rune(q[i+1])) {
					return "", "", false
				}
			}
			continue
		}
		switch {
		case c == '\\':
			return "", "", false
		case c == '"' || c == '\'':
			if i > 0 && !strings.ContainsRune(before, rune(q[i-1])) {
				return "", "", false
			}
			quote = c
		case c == '(' || c == ')':
			if orderAt >= 0 {
				return "", "", false
			}
			if c == '(' {
				depth++
			} else if depth--; depth < 0 {
				return "", "", false
			}
		case orderAt < 0 && depth == 0 && isOrderBy(q, i):
			orderAt = i
		}
	}
	if quote != 0 || depth != 0 {
		return "", "", false
	}
	if orderAt < 0 {
		return strings.TrimSpace(q), "", true
	}
	return strings.TrimSpace(q[:orderAt]), strings.TrimSpace(q[orderAt:]), true
}

func isOrderBy(q string, i int) bool {
	if i > 0 && !strings.ContainsRune(" \t\r\n)\"'", rune(q[i-1])) || len(q) < i+5 || !strings.EqualFold(q[i:i+5], "order") {
		return false
	}
	rest := strings.TrimLeft(q[i+5:], " \t\r\n")
	return len(rest) < len(q[i+5:]) && len(rest) > 2 && strings.EqualFold(rest[:2], "by") && strings.ContainsRune(" \t\r\n", rune(rest[2]))
}
