package cmd

import (
	"flag"
	"fmt"
	"os"

	"github.com/monorepo-build/monorepo-build/internal/analyzer"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/visualizer"
)

var graphCmd = &Command{
	Name:  "graph",
	Usage: "monorepo-build graph [--format ascii|dot|html] [--output <path>]",
	Short: "Visualize the dependency graph",
}

var graphFlags struct {
	format string
	output string
	from   string
	to     string
}

func init() {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)
	fs.StringVar(&graphFlags.format, "format", "ascii", "output format: ascii, dot, html")
	fs.StringVar(&graphFlags.output, "output", "", "output file path (default: stdout)")
	fs.StringVar(&graphFlags.from, "from", "", "base commit for highlighting affected packages")
	fs.StringVar(&graphFlags.to, "to", "HEAD", "target commit")
	graphCmd.Flags = fs
	graphCmd.Run = runGraph
}

func runGraph(args []string) error {
	rootDir := getRootDir()
	cfgPath := resolveConfigPath(rootDir)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	pkgs, err := analyzer.DiscoverPackages(rootDir, cfg, pluginManager)
	if err != nil {
		return fmt.Errorf("discover packages: %w", err)
	}

	g := graph.New(pkgs)

	var affected []string
	if graphFlags.from != "" {
		a := analyzer.New(rootDir, cfg, g)
		result, err := a.Analyze(graphFlags.from, graphFlags.to)
		if err != nil {
			return fmt.Errorf("analyze: %w", err)
		}
		affected = result.AllAffected
	}

	viz := visualizer.New(g, affected)

	if graphFlags.output != "" {
		if err := viz.WriteFile(graphFlags.output, graphFlags.format); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
		fmt.Fprintf(os.Stderr, "  Graph written to %s\n", graphFlags.output)
		return nil
	}

	switch graphFlags.format {
	case "ascii":
		fmt.Println(viz.RenderASCII())
	case "dot":
		fmt.Println(viz.RenderDOT())
	case "html":
		tmpFile := "monorepo-graph.html"
		if err := viz.WriteFile(tmpFile, "html"); err != nil {
			return fmt.Errorf("write html: %w", err)
		}
		fmt.Fprintf(os.Stderr, "  HTML graph written to %s\n", tmpFile)
	default:
		return fmt.Errorf("unsupported format: %s (use: ascii, dot, html)", graphFlags.format)
	}

	return nil
}
