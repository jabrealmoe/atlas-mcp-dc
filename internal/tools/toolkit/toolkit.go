// Package toolkit has small helpers shared by the tools.
package toolkit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/apperr"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/atlassian"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/seal"
)

// Decode reads arguments that have already passed schema validation.
func Decode(raw json.RawMessage, v any) error {
	if err := json.Unmarshal(raw, v); err != nil {
		return apperr.New(apperr.ValidationFailed, "The arguments don't match this tool's input schema.", "Check the tool's input schema, then try again.")
	}
	return nil
}

// Meta finds a tool in the catalog. A missing tool is a programming error
// that stops the server from starting.
func Meta(cat *catalog.Catalog, name string) catalog.Tool {
	for _, t := range cat.Tools {
		if t.Name == name {
			return t
		}
	}
	panic("tool is missing from the catalog: " + name)
}

// Fingerprint returns a hash of values that identify a target's state.
func Fingerprint(parts ...string) string {
	b, _ := json.Marshal(parts) // A slice of strings always encodes.
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Quote safely shows untrusted text in an approval message. If the text is
// shortened, it says so.
func Quote(s string, limit int) string {
	n := len([]rune(s))
	q := fmt.Sprintf("%q", strings.TrimSpace(atlassian.Clean(s, limit)))
	if n > limit {
		q += fmt.Sprintf(" (first %d of %d characters)", limit, n)
	}
	return q
}

// MaxOffset limits how far a paged read can go.
const MaxOffset = 10000

type cursor struct {
	Caller string `json:"c"`
	Query  string `json:"q"`
	Start  int    `json:"s"`
}

// NextCursor returns a signed cursor for one caller and query.
func NextCursor(s *seal.Sealer, caller, query string, start int) (string, error) {
	return s.Seal("cursor-v1", cursor{caller, Fingerprint(query), start})
}

// Start reads a cursor. An empty cursor starts at the beginning.
func Start(s *seal.Sealer, caller, query, value string) (int, error) {
	if value == "" {
		return 0, nil
	}
	var c cursor
	if s.Open("cursor-v1", value, &c) != nil || c.Caller != caller || c.Query != Fingerprint(query) || c.Start <= 0 || c.Start > MaxOffset {
		return 0, apperr.New(apperr.ValidationFailed, "The cursor is invalid, or it belongs to a different search.", "Start again without a cursor, and keep the other arguments the same for each page.")
	}
	return c.Start, nil
}
