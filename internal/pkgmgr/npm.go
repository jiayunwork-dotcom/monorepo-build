package pkgmgr

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type npmAdapter struct{}

func (a *npmAdapter) Name() string { return "npm" }

func (a *npmAdapter) Detect(root string) bool {
	pkgJSON := filepath.Join(root, "package.json")
	data, err := os.ReadFile(pkgJSON)
	if err != nil {
		return false
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	_, hasWorkspaces := raw["workspaces"]
	return hasWorkspaces
}

func (a *npmAdapter) Discover(root string, excludePaths []string) ([]*Package, error) {
	pkgJSON := filepath.Join(root, "package.json")
	data, err := os.ReadFile(pkgJSON)
	if err != nil {
		return nil, fmt.Errorf("npm: read package.json: %w", err)
	}
	var raw struct {
		Workspaces interface{} `json:"workspaces"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("npm: parse package.json: %w", err)
	}

	patterns := resolveWorkspaces(raw.Workspaces)
	pkgPaths, err := expandGlobPatternsWithFilter(root, patterns, "package.json")
	if err != nil {
		return nil, fmt.Errorf("npm: expand workspaces: %w", err)
	}

	pkgPaths = filterExcluded(pkgPaths, excludePaths)
	var pkgs []*Package
	for _, pp := range pkgPaths {
		pkg, err := parseNodePackage(root, pp, "npm")
		if err != nil {
			continue
		}
		pkgs = append(pkgs, pkg)
	}
	return pkgs, nil
}

func resolveWorkspaces(ws interface{}) []string {
	switch v := ws.(type) {
	case []interface{}:
		var patterns []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				patterns = append(patterns, s)
			}
		}
		return patterns
	case map[string]interface{}:
		if packages, ok := v["packages"]; ok {
			return resolveWorkspaces(packages)
		}
		return nil
	default:
		return nil
	}
}

type nodePackageJSON struct {
	Name            string            `json:"name"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	PeerDependencies map[string]string `json:"peerDependencies"`
}

func parseNodePackage(root, pkgPath, mgr string) (*Package, error) {
	pkgFile := filepath.Join(root, pkgPath, "package.json")
	data, err := os.ReadFile(pkgFile)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", pkgFile, err)
	}
	var pkgJSON nodePackageJSON
	if err := json.Unmarshal(data, &pkgJSON); err != nil {
		return nil, fmt.Errorf("parse %s: %w", pkgFile, err)
	}
	if pkgJSON.Name == "" {
		pkgJSON.Name = pkgPath
	}

	deps := make(map[string]bool)
	for name := range pkgJSON.Dependencies {
		deps[name] = true
	}
	for name := range pkgJSON.DevDependencies {
		deps[name] = true
	}
	for name := range pkgJSON.PeerDependencies {
		deps[name] = true
	}

	var depList []string
	for d := range deps {
		depList = append(depList, d)
	}
	return &Package{
		Name:         pkgJSON.Name,
		Path:         pkgPath,
		PkgManager:   mgr,
		Dependencies: depList,
	}, nil
}

func expandGlobPatterns(root string, patterns []string) ([]string, error) {
	return expandGlobPatternsWithFilter(root, patterns, "")
}

func expandGlobPatternsWithFilter(root string, patterns []string, requiredFile string) ([]string, error) {
	var results []string
	seen := make(map[string]bool)
	for _, pattern := range patterns {
		matches, err := doublestarGlob(root, pattern)
		if err != nil {
			return nil, err
		}
		for _, m := range matches {
			rel, err := filepath.Rel(root, m)
			if err != nil {
				continue
			}
			if requiredFile != "" {
				checkPath := filepath.Join(m, requiredFile)
				if _, err := os.Stat(checkPath); err != nil {
					continue
				}
			}
			rel = filepath.ToSlash(rel)
			if !seen[rel] {
				seen[rel] = true
				results = append(results, rel)
			}
		}
	}
	return results, nil
}

func doublestarGlob(root, pattern string) ([]string, error) {
	pattern = filepath.FromSlash(pattern)
	var results []string
	parts := strings.Split(pattern, string(filepath.Separator))
	err := walkGlob(root, parts, 0, &results)
	return results, err
}

func walkGlob(dir string, parts []string, idx int, results *[]string) error {
	if idx >= len(parts) {
		info, err := os.Stat(dir)
		if err != nil {
			return nil
		}
		if info.IsDir() {
			*results = append(*results, dir)
		}
		return nil
	}
	part := parts[idx]
	if part == "**" {
		*results = append(*results, dir)
		return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if !d.IsDir() {
				return nil
			}
			if idx+1 < len(parts) {
				return walkGlob(path, parts, idx+1, results)
			}
			*results = append(*results, path)
			return nil
		})
	}

	matches, err := filepath.Glob(filepath.Join(dir, part))
	if err != nil {
		return nil
	}
	for _, m := range matches {
		if idx+1 >= len(parts) {
			info, err := os.Stat(m)
			if err == nil && info.IsDir() {
				*results = append(*results, m)
			}
			continue
		}
		if err := walkGlob(m, parts, idx+1, results); err != nil {
			return err
		}
	}
	return nil
}

func filterExcluded(paths []string, excludePaths []string) []string {
	if len(excludePaths) == 0 {
		return paths
	}
	var filtered []string
	for _, p := range paths {
		excluded := false
		for _, ex := range excludePaths {
			if strings.HasPrefix(p, ex) || matchGlob(p, ex) {
				excluded = true
				break
			}
		}
		if !excluded {
			filtered = append(filtered, p)
		}
	}
	return filtered
}

func matchGlob(s, pattern string) bool {
	matched, _ := filepath.Match(pattern, filepath.Base(s))
	return matched
}
