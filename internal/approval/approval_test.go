package approval

import (
	"reflect"
	"testing"
	"time"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/seal"
)

func TestApprovals(t *testing.T) {
	now := time.Unix(1000, 0)
	m := NewManager(seal.New(), func() time.Time { return now })
	b := Binding{"caller", "instance", "tool", "args", "target"}
	issue := func() string {
		_, s, err := m.Issue(b)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	s := issue()
	if _, err := m.Consume(s, b); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Consume(s, b); err == nil {
		t.Error("an approval was used twice")
	}

	// Changing any field must make the approval invalid and use it up.
	for i := range reflect.TypeFor[Binding]().NumField() {
		s, changed := issue(), b
		reflect.ValueOf(&changed).Elem().Field(i).SetString("other")
		if _, err := m.Consume(s, changed); err == nil {
			t.Errorf("field %d isn't checked", i)
		}
		if _, err := m.Consume(s, b); err == nil {
			t.Errorf("field %d: the approval could be tried again", i)
		}
	}

	s = issue()
	now = now.Add(TTL)
	if _, err := m.Consume(s, b); err == nil {
		t.Error("an expired approval was accepted")
	}
	if _, err := m.Consume(issue(), b); err != nil || len(m.used) != 1 {
		t.Errorf("old approvals weren't removed: %v, %d", err, len(m.used))
	}

	// A signed value made for another purpose must not work as an approval.
	other, _ := m.sealer.Seal("cursor-v1", state{ID: "x", Digest: b.digest(), Expires: now.Add(time.Hour).UnixNano()})
	if _, err := m.Consume(other, b); err == nil {
		t.Error("a cursor was accepted as an approval")
	}
}

func FuzzConsume(f *testing.F) {
	m := NewManager(seal.New(), nil)
	f.Add("")
	f.Add("a.b")
	f.Add("e30.e30")
	f.Fuzz(func(t *testing.T, s string) {
		if _, err := m.Consume(s, Binding{}); err == nil {
			t.Fatal("a forged approval was accepted")
		}
	})
}
