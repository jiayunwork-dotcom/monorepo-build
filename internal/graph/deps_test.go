package graph

import (
	"testing"

	"github.com/monorepo-build/monorepo-build/internal/pkgmgr"
)

func TestGetTransitiveDeps_TransitiveChain(t *testing.T) {
	g := New([]*pkgmgr.Package{
		{Name: "a", Dependencies: []string{"b"}},
		{Name: "b", Dependencies: []string{"c"}},
		{Name: "c"},
	})
	got := g.GetTransitiveDeps("a")
	hasB, hasC := false, false
	for _, n := range got {
		if n == "b" {
			hasB = true
		}
		if n == "c" {
			hasC = true
		}
	}
	if !hasB || !hasC {
		t.Fatalf("GetTransitiveDeps(a)=%v, want b and c", got)
	}
}
