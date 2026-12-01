// Command specsync downloads, verifies and compares the pinned Atlassian specs.
package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/jabrealmoe/atlas-mcp-dc/internal/catalog"
	"github.com/jabrealmoe/atlas-mcp-dc/internal/specs"
)

const (
	lockPath = "specs/sources.lock.json"
	cacheDir = "specs/cache"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "specsync:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: specsync fetch | inventory | keys | check-catalog | compare <source-id> <source-id>")
	}
	lock, err := specs.LoadLock(lockPath)
	if err != nil {
		return err
	}
	switch args[0] {
	case "fetch":
		client := specs.NewHTTPClient()
		for _, s := range lock.Sources {
			if err := specs.Fetch(context.Background(), client, s, cacheDir); err != nil {
				return err
			}
			fmt.Printf("verified %s\n", s.ID)
		}
		return nil
	case "inventory":
		ops, err := specs.Inventory(lock, cacheDir)
		if err != nil {
			return err
		}
		counts := map[string]int{}
		for _, o := range ops {
			counts[o.Domain]++
		}
		for _, d := range []string{"jira", "agile", "jsm", "assets", "confluence"} {
			fmt.Printf("%-11s %d\n", d, counts[d])
		}
		fmt.Printf("%-11s %d\n", "total", len(ops))
		return nil
	case "keys":
		ops, err := specs.Inventory(lock, cacheDir)
		if err != nil {
			return err
		}
		for _, o := range ops {
			fmt.Printf("%s\t%s\t%s\n", o.Domain, o.Key, o.Tag)
		}
		return nil
	case "check-catalog":
		return checkCatalog(lock)
	case "compare":
		if len(args) != 3 {
			return fmt.Errorf("usage: specsync compare <source-id> <source-id>")
		}
		return compare(lock, args[1], args[2])
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func compare(lock *specs.Lock, idA, idB string) error {
	var src [2]specs.Source
	var doc [2][]byte
	for i, id := range []string{idA, idB} {
		n := slices.IndexFunc(lock.Sources, func(s specs.Source) bool { return s.ID == id })
		if n < 0 {
			return fmt.Errorf("unknown source %q", id)
		}
		src[i] = lock.Sources[n]
		b, err := specs.Load(src[i], cacheDir)
		if err != nil {
			return err
		}
		doc[i] = b
	}
	d, err := specs.Compare(src[0], doc[0], src[1], doc[1])
	if err != nil {
		return err
	}
	for _, r := range []struct {
		name  string
		items []string
	}{
		{"operations added", d.Added}, {"operations removed", d.Removed}, {"operations changed", d.Changed},
		{"schemas added", d.SchemasAdded}, {"schemas removed", d.SchemasRemoved}, {"schemas changed", d.SchemasChanged},
	} {
		fmt.Printf("%-19s %d", r.name, len(r.items))
		if len(r.items) > 0 {
			fmt.Printf("  %s", strings.Join(r.items, ", "))
		}
		fmt.Println()
	}
	return nil
}

// checkCatalog compares our catalog with the pinned specs in both directions.
func checkCatalog(lock *specs.Lock) error {
	ops, err := specs.Inventory(lock, cacheDir)
	if err != nil {
		return err
	}
	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	official := map[string]specs.Operation{}
	for _, o := range ops {
		official[o.Domain+" "+o.Key] = o
	}
	for _, o := range cat.Operations {
		if _, ok := official[o.Domain+" "+o.Operation]; !ok {
			return fmt.Errorf("%s isn't in the pinned specs", o.Operation)
		}
	}
	if len(cat.Operations) != len(official) {
		return fmt.Errorf("the catalog has %d operations, but the specs have %d", len(cat.Operations), len(official))
	}
	for _, t := range cat.Tools {
		o := official[t.Domain+" "+t.Operation]
		if o.OperationID != t.Source.OperationID || o.SpecID != t.Source.Spec {
			return fmt.Errorf("%s: the specs list %s in %s", t.Name, o.OperationID, o.SpecID)
		}
	}
	fmt.Printf("catalog matches the specs: %d operations, %d tools\n", len(cat.Operations), len(cat.Tools))
	return nil
}
