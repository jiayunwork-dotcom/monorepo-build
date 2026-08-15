package pkgmgr

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type pnpmAdapter struct{}

func (a *pnpmAdapter) Name() string { return "pnpm" }

func (a *pnpmAdapter) Detect(root string) bool {
	_, err := os.Stat(filepath.Join(root, "pnpm-workspace.yaml"))
	return err == nil
}

func (a *pnpmAdapter) Discover(root string, excludePaths []string) ([]*Package, error) {
	wsFile := filepath.Join(root, "pnpm-workspace.yaml")
	data, err := os.ReadFile(wsFile)
	if err != nil {
		return nil, fmt.Errorf("pnpm: read pnpm-workspace.yaml: %w", err)
	}
	var ws struct {
		Packages []string `yaml:"packages"`
	}
	if err := yaml.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("pnpm: parse pnpm-workspace.yaml: %w", err)
	}

	pkgPaths, err := expandGlobPatternsWithFilter(root, ws.Packages, "package.json")
	if err != nil {
		return nil, fmt.Errorf("pnpm: expand workspace patterns: %w", err)
	}

	pkgPaths = filterExcluded(pkgPaths, excludePaths)
	var pkgs []*Package
	for _, pp := range pkgPaths {
		pkgFile := filepath.Join(root, pp, "package.json")
		if _, err := os.Stat(pkgFile); err != nil {
			continue
		}
		pkg, err := parseNodePackage(root, pp, "pnpm")
		if err != nil {
			continue
		}
		pkgs = append(pkgs, pkg)
	}
	return pkgs, nil
}
