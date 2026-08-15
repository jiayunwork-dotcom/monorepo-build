package pkgmgr

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type goModAdapter struct{}

func (a *goModAdapter) Name() string { return "go" }

func (a *goModAdapter) Detect(root string) bool {
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
		return true
	}
	found := false
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if name == ".git" || name == "node_modules" || name == "vendor" || name == ".monorepo-cache" {
			return filepath.SkipDir
		}
		if name == "go.mod" {
			found = true
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
			found = true
			return filepath.SkipDir
		}
		return nil
	})
	return found
}

func (a *goModAdapter) Discover(root string, excludePaths []string) ([]*Package, error) {
	var allMods []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if name == ".git" || name == "node_modules" || name == "vendor" || name == ".monorepo-cache" {
			return filepath.SkipDir
		}
		if isExcludedDir(path, root, excludePaths) {
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
			rel, _ := filepath.Rel(root, path)
			allMods = append(allMods, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("go: walk for go.mod: %w", err)
	}

	modulePathMap := make(map[string]string)
	for _, mp := range allMods {
		modName := parseGoModuleName(root, mp)
		if modName != "" {
			modulePathMap[modName] = mp
		}
	}

	var pkgs []*Package
	for _, mp := range allMods {
		modName := parseGoModuleName(root, mp)
		if modName == "" {
			continue
		}
		deps := parseGoModDeps(root, mp, modulePathMap)
		pkgs = append(pkgs, &Package{
			Name:         modName,
			Path:         mp,
			PkgManager:   "go",
			Dependencies: deps,
		})
	}
	return pkgs, nil
}

func parseGoModuleName(root, modPath string) string {
	gomod := filepath.Join(root, modPath, "go.mod")
	f, err := os.Open(gomod)
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return ""
}

func parseGoModDeps(root, modPath string, modulePathMap map[string]string) []string {
	gomod := filepath.Join(root, modPath, "go.mod")
	f, err := os.Open(gomod)
	if err != nil {
		return nil
	}
	defer f.Close()

	var deps []string
	inRequire := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "require (") {
			inRequire = true
			continue
		}
		if line == ")" {
			inRequire = false
			continue
		}
		if inRequire {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				modName := parts[0]
				if _, isInternal := modulePathMap[modName]; isInternal {
					deps = append(deps, modName)
				}
			}
		} else if strings.HasPrefix(line, "require ") {
			parts := strings.Fields(line)
			if len(parts) >= 3 {
				modName := parts[1]
				if _, isInternal := modulePathMap[modName]; isInternal {
					deps = append(deps, modName)
				}
			}
		}
	}
	return deps
}

func isExcludedDir(path, root string, excludePaths []string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, ex := range excludePaths {
		if strings.HasPrefix(rel, ex) {
			return true
		}
	}
	return false
}
