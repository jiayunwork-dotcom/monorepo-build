package cmd

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/plugin"
)

var pluginCmd = &Command{
	Name:  "plugin",
	Usage: "monorepo-build plugin <subcommand>",
	Short: "Manage and inspect plugins",
	Subcommands: map[string]*Command{
		"status": pluginStatusCmd,
	},
}

var pluginStatusCmd = &Command{
	Name:  "status",
	Usage: "monorepo-build plugin status [flags]",
	Short: "Show status of loaded plugins",
	Flags: func() *flag.FlagSet {
		fs := flag.NewFlagSet("status", flag.ContinueOnError)
		fs.StringVar(&pluginStatusFlags.format, "format", "table", "Output format: table or json")
		return fs
	}(),
	Run: runPluginStatus,
}

var pluginStatusFlags struct {
	format string
}

type PluginStatus struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Path         string   `json:"path"`
	Capabilities []string `json:"capabilities"`
	Status       string   `json:"status"`
	LatencyMs    int64    `json:"latency_ms"`
}

func runPluginStatus(args []string) error {
	if pluginManager == nil {
		return fmt.Errorf("plugin manager not initialized")
	}

	plugins := pluginManager.Plugins
	if len(plugins) == 0 {
		fmt.Println("No plugins found.")
		fmt.Println()
		fmt.Println("Searched paths:")
		cfg := pluginManager
		for _, p := range getSearchPathsForDisplay(cfg) {
			fmt.Printf("  - %s\n", p)
		}
		return nil
	}

	var statuses []PluginStatus
	for _, p := range plugins {
		status := "running"
		var latency int64 = -1

		if !p.Unavailable {
			start := time.Now()
			var pingResult plugin.PingResult
			err := p.Client.Call("ping", plugin.PingParams{}, &pingResult)
			latency = time.Since(start).Milliseconds()

			if err != nil {
				var capResult plugin.CapabilitiesResult
				start2 := time.Now()
				err2 := p.Client.Call("capabilities", plugin.CapabilitiesParams{Version: "1.0"}, &capResult)
				latency = time.Since(start2).Milliseconds()
				if err2 != nil {
					status = "unavailable"
					p.MarkUnavailable()
				}
			}
		} else {
			status = "unavailable"
		}

		var caps []string
		for _, cap := range p.Capabilities {
			caps = append(caps, string(cap.Type))
		}

		statuses = append(statuses, PluginStatus{
			Name:         p.Name,
			Version:      p.Version,
			Path:         p.Path,
			Capabilities: caps,
			Status:       status,
			LatencyMs:    latency,
		})
	}

	format := strings.ToLower(pluginStatusFlags.format)
	switch format {
	case "json":
		return printJSON(statuses)
	case "table":
		fallthrough
	default:
		return printTable(statuses)
	}
}

func printTable(statuses []PluginStatus) error {
	fmt.Println("\n  ────────────────────────────────────────────────────────────────────────────────")
	fmt.Println("  Plugin Status")
	fmt.Println("  ────────────────────────────────────────────────────────────────────────────────")
	fmt.Printf("  %-20s %-10s %-12s %-10s %s\n", "NAME", "VERSION", "STATUS", "LATENCY", "CAPABILITIES")
	fmt.Println("  ────────────────────────────────────────────────────────────────────────────────")

	for _, s := range statuses {
		latencyStr := "N/A"
		if s.LatencyMs >= 0 {
			latencyStr = fmt.Sprintf("%dms", s.LatencyMs)
		}
		caps := strings.Join(s.Capabilities, ", ")
		fmt.Printf("  %-20s %-10s %-12s %-10s %s\n", s.Name, s.Version, s.Status, latencyStr, caps)
	}

	fmt.Println("  ────────────────────────────────────────────────────────────────────────────────")
	fmt.Println()
	fmt.Println("  Paths:")
	for _, s := range statuses {
		fmt.Printf("    %s: %s\n", s.Name, s.Path)
	}
	fmt.Println()

	return nil
}

func printJSON(statuses []PluginStatus) error {
	data, err := json.MarshalIndent(statuses, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	fmt.Println(string(data))
	return nil
}

func getSearchPathsForDisplay(pm *plugin.Manager) []string {
	var paths []string

	homeDir, _ := os.UserHomeDir()
	if homeDir != "" {
		paths = append(paths, homeDir+"/.monorepo-build/plugins")
	}

	rootDir := getRootDir()
	paths = append(paths, rootDir+"/.monorepo-build-plugins")

	return paths
}
