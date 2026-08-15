package cache

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/monorepo-build/monorepo-build/internal/config"
)

func TestLookup_FindsLocalStore(t *testing.T) {
	root := t.TempDir()
	pkgDir := filepath.Join(root, "mypkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "out.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := New(root, config.CacheConfig{LocalPath: filepath.Join(root, ".cache")})
	if err := c.Store("mypkg", "abc123", "mypkg"); err != nil {
		t.Fatal(err)
	}
	found, err := c.Lookup("mypkg", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("Lookup after Store = false, want true")
	}
}
