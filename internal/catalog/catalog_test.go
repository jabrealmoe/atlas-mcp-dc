package catalog

import (
	"encoding/json"
	"testing"
)

func TestCatalogIsComplete(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Operations) != 743 || len(c.Tools) != 13 {
		t.Fatalf("%d operations, %d tools", len(c.Operations), len(c.Tools))
	}
	levels := map[string]bool{}
	for _, tool := range c.Tools {
		levels[tool.Tier] = true
		if tool.Permission.Verified || tool.Verification == "live-verified" {
			t.Errorf("%s says it was tested on a live instance, but none has been tested", tool.Name)
		}
	}
	if len(levels) != len(TierNames) {
		t.Errorf("some access levels have no tools: %v", levels)
	}
}

func TestInvalidCatalogsAreRejected(t *testing.T) {
	for name, change := range map[string]func(*Catalog){
		"unclassified":         func(c *Catalog) { c.Operations[0].Status = "" },
		"no reason":            func(c *Catalog) { c.Operations[0] = Operation{"agile", c.Operations[0].Operation, "deferred", "", " "} },
		"missing operation":    func(c *Catalog) { c.Operations = c.Operations[1:] },
		"duplicate operation":  func(c *Catalog) { c.Operations[1] = c.Operations[0] },
		"duplicate tool":       func(c *Catalog) { c.Tools[1] = c.Tools[0] },
		"wrong server":         func(c *Catalog) { c.Tools[0].Server = "confluence" },
		"unknown level":        func(c *Catalog) { c.Tools[0].Tier = "root" },
		"unproven user access": func(c *Catalog) { c.Tools[0].Permission.ObjectEnforced = false },
		"no evidence":          func(c *Catalog) { c.Tools[0].Permission.Evidence = "" },
		"critical":             func(c *Catalog) { c.Tools[0].Impact = "critical" },
		"admin with 2LO": func(c *Catalog) {
			for i := range c.Tools {
				if c.Tools[i].Tier == "admin" {
					c.Tools[i].Auth.OAuth2LO = "supported"
				}
			}
		},
		"no size limit": func(c *Catalog) { c.Tools[0].MaxResultBytes = 0 },
		"bad versions":  func(c *Catalog) { c.Tools[0].Versions = "latest" },
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			change(c)
			ops, _ := json.Marshal(c.Operations)
			tools, _ := json.Marshal(c.Tools)
			if _, err := parse(ops, tools); err == nil {
				t.Fatal("accepted an invalid catalog")
			}
		})
	}
	if _, err := parse([]byte(`[{"domain":"jira","extra":1}]`), toolsJSON); err == nil {
		t.Error("accepted an unknown field")
	}
}

func TestVersionRanges(t *testing.T) {
	for _, tc := range []struct {
		v, r string
		ok   bool
	}{
		{"11.3", ">=11.3 <12", true}, {"11.3.14", ">=11.3 <12", true}, {"11.10", ">=11.3 <12", true},
		{"11.2.9", ">=11.3 <12", false}, {"12.0", ">=11.3 <12", false},
	} {
		if ok, err := InRange(tc.v, tc.r); ok != tc.ok || err != nil {
			t.Errorf("%s in %s: %t, %v", tc.v, tc.r, ok, err)
		}
	}
	for _, r := range []string{"", "11", ">11", ">=x", ">=1.2.3.4"} {
		if _, err := InRange("11.3", r); err == nil {
			t.Errorf("accepted %q", r)
		}
	}
}
