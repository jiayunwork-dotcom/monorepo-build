package plugin

import (
	"fmt"
	"os"

	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
)

func ExecuteCommand(plugin *Plugin, commandName string, args []string, rootDir string, cfg *config.Config, g *graph.Graph) (int, error) {
	pkgs := make([]PackageInfo, 0, len(g.Packages))
	for _, pkg := range g.Packages {
		pkgs = append(pkgs, PackageInfo{
			Name:         pkg.Name,
			Path:         pkg.Path,
			Dependencies: pkg.Dependencies,
			PkgManager:   pkg.PkgManager,
		})
	}

	graphData := GraphData{
		AdjList: g.AdjList,
		RevAdj:  g.RevAdj,
	}

	params := CommandExecuteParams{
		Command:   commandName,
		Args:      args,
		RootDir:   rootDir,
		Config:    cfg,
		Packages:  pkgs,
		GraphData: graphData,
	}

	var result CommandExecuteResult
	if err := safeCall(plugin, "command/execute", params, &result); err != nil {
		fmt.Fprintf(os.Stderr, "  error: command %s failed: %v\n", commandName, err)
		return 1, err
	}

	if result.Output != "" {
		fmt.Print(result.Output)
	}

	return result.ExitCode, nil
}

func FindPluginForCommand(plugins []*Plugin, commandName string) *Plugin {
	for _, p := range plugins {
		for _, cap := range p.Capabilities {
			if cap.Type == CapCommand {
				for _, cmd := range cap.Commands {
					if cmd.Name == commandName {
						return p
					}
				}
			}
		}
	}
	return nil
}

func ExecuteCustomCommand(commandName string, args []string, rootDir string, cfg *config.Config, g *graph.Graph, m *Manager) error {
	plugin := FindPluginForCommand(m.GetCommandPlugins(), commandName)
	if plugin == nil {
		return fmt.Errorf("command not found: %s", commandName)
	}

	exitCode, err := ExecuteCommand(plugin, commandName, args, rootDir, cfg, g)
	if err != nil {
		return err
	}

	if exitCode != 0 {
		os.Exit(exitCode)
	}

	return nil
}
