package plugin

import (
	"fmt"
	"os"

	"github.com/monorepo-build/monorepo-build/internal/pkgmgr"
)

type PluginAdapter struct {
	plugin *Plugin
}

func (a *PluginAdapter) Name() string {
	return a.plugin.Name
}

func (a *PluginAdapter) Detect(root string) bool {
	var result AdapterDetectResult
	params := AdapterDetectParams{
		RootDir: root,
	}

	if err := safeCall(a.plugin, "adapter/detect", params, &result); err != nil {
		fmt.Fprintf(os.Stderr, "  warning: adapter detect failed for plugin %s: %v\n", a.plugin.Name, err)
		return false
	}

	return result.Detected
}

func (a *PluginAdapter) Discover(root string, excludePaths []string) ([]*pkgmgr.Package, error) {
	var result AdapterDiscoverResult
	params := AdapterDiscoverParams{
		RootDir:      root,
		ExcludePaths: excludePaths,
	}

	if err := safeCall(a.plugin, "adapter/discover", params, &result); err != nil {
		fmt.Fprintf(os.Stderr, "  warning: adapter discover failed for plugin %s: %v\n", a.plugin.Name, err)
		return nil, err
	}

	var pkgs []*pkgmgr.Package
	for _, p := range result.Packages {
		pkgs = append(pkgs, &pkgmgr.Package{
			Name:         p.Name,
			Path:         p.Path,
			PkgManager:   p.PkgManager,
			Dependencies: p.Dependencies,
		})
	}

	return pkgs, nil
}

func NewPluginAdapters(plugins []*Plugin) []pkgmgr.Adapter {
	var adapters []pkgmgr.Adapter
	for _, p := range plugins {
		adapters = append(adapters, &PluginAdapter{plugin: p})
	}
	return adapters
}

func DiscoverPackagesWithPlugins(root string, excludePaths []string, plugins []*Plugin) ([]*pkgmgr.Package, error) {
	var allPkgs []*pkgmgr.Package

	pluginAdapters := NewPluginAdapters(plugins)
	for _, adapter := range pluginAdapters {
		if adapter.Detect(root) {
			pkgs, err := adapter.Discover(root, excludePaths)
			if err != nil {
				continue
			}
			allPkgs = append(allPkgs, pkgs...)
		}
	}

	return allPkgs, nil
}
