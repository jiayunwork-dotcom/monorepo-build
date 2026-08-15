package cmd

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/analyzer"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/visualizer"
)

var analyzeCmd = &Command{
	Name:  "analyze",
	Usage: "monorepo-build analyze --from <commit> [--to <commit>]",
	Short: "Analyze which packages are affected by changes",
}

var analyzeFlags struct {
	from string
	to   string
	fmt_ string
}

func init() {
	fs := flag.NewFlagSet("analyze", flag.ContinueOnError)
	fs.StringVar(&analyzeFlags.from, "from", "", "base commit (required)")
	fs.StringVar(&analyzeFlags.to, "to", "HEAD", "target commit (default: HEAD)")
	fs.StringVar(&analyzeFlags.fmt_, "format", "text", "output format: text, json")
	analyzeCmd.Flags = fs
	analyzeCmd.Run = runAnalyze
}

func runAnalyze(args []string) error {
	if analyzeFlags.from == "" {
		return fmt.Errorf("--from flag is required")
	}

	rootDir := getRootDir()
	cfgPath := resolveConfigPath(rootDir)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	start := time.Now()
	pkgs, err := analyzer.DiscoverPackages(rootDir, cfg, pluginManager)
	if err != nil {
		return fmt.Errorf("discover packages: %w", err)
	}

	g := graph.New(pkgs)

	if len(g.Cycles) > 0 {
		fmt.Fprintf(os.Stderr, "\n⚠️  Cyclic dependencies detected:\n")
		for _, cycle := range g.Cycles {
			fmt.Fprintf(os.Stderr, "    %s\n", formatCycle(cycle))
		}
		fmt.Fprintf(os.Stderr, "  These packages will always be built.\n\n")
	}

	a := analyzer.New(rootDir, cfg, g)
	result, err := a.Analyze(analyzeFlags.from, analyzeFlags.to)
	if err != nil {
		return fmt.Errorf("analyze: %w", err)
	}
	elapsed := time.Since(start)

	if analyzeFlags.fmt_ == "json" {
		return printAnalyzeJSON(result, elapsed)
	}
	return printAnalyzeText(result, g, elapsed)
}

func printAnalyzeText(result *analyzer.AnalysisResult, g *graph.Graph, elapsed time.Duration) error {
	fmt.Println("\n  Change Impact Analysis")
	fmt.Println("  ════════════════════════════════════════")
	fmt.Printf("  Analysis completed in %s\n\n", elapsed.Round(time.Millisecond))

	fmt.Printf("  Changed files: %d\n", len(result.ChangedFiles))
	if len(result.ChangedFiles) > 0 && len(result.ChangedFiles) <= 20 {
		for _, f := range result.ChangedFiles {
			fmt.Printf("    • %s\n", f)
		}
	} else if len(result.ChangedFiles) > 20 {
		for _, f := range result.ChangedFiles[:15] {
			fmt.Printf("    • %s\n", f)
		}
		fmt.Printf("    ... and %d more\n", len(result.ChangedFiles)-15)
	}

	fmt.Printf("\n  Directly affected packages: %d\n", len(result.DirectlyAffected))
	for _, p := range result.DirectlyAffected {
		fmt.Printf("    🔥 %s\n", p)
	}

	if len(result.IndirectlyAffected) > 0 {
		fmt.Printf("\n  Indirectly affected packages: %d\n", len(result.IndirectlyAffected))
		for _, p := range result.IndirectlyAffected {
			fmt.Printf("    ↗️  %s\n", p)
		}
	}

	fmt.Printf("\n  Total affected packages: %d / %d\n", len(result.AllAffected), len(g.Packages))

	if len(result.CyclicPackages) > 0 {
		fmt.Printf("\n  Cyclic packages (always built): %d\n", len(result.CyclicPackages))
		for _, p := range result.CyclicPackages {
			fmt.Printf("    ♻️  %s\n", p)
		}
	}

	fmt.Println("\n  Dependency Graph (ASCII):")
	viz := visualizer.New(g, result.AllAffected)
	fmt.Println(viz.RenderASCII())

	return nil
}

func printAnalyzeJSON(result *analyzer.AnalysisResult, elapsed time.Duration) error {
	fmt.Printf(`{
  "changed_files": %d,
  "directly_affected": [`, len(result.ChangedFiles))
	for i, p := range result.DirectlyAffected {
		if i > 0 {
			fmt.Print(", ")
		}
		fmt.Printf("\n    \"%s\"", p)
	}
	fmt.Printf("\n  ],\n  \"indirectly_affected\": [")
	for i, p := range result.IndirectlyAffected {
		if i > 0 {
			fmt.Print(", ")
		}
		fmt.Printf("\n    \"%s\"", p)
	}
	fmt.Printf("\n  ],\n  \"all_affected\": [")
	for i, p := range result.AllAffected {
		if i > 0 {
			fmt.Print(", ")
		}
		fmt.Printf("\n    \"%s\"", p)
	}
	fmt.Printf("\n  ],\n  \"cyclic_packages\": [")
	for i, p := range result.CyclicPackages {
		if i > 0 {
			fmt.Print(", ")
		}
		fmt.Printf("\n    \"%s\"", p)
	}
	fmt.Printf("\n  ],\n  \"analysis_time_ms\": %d\n}\n", elapsed.Milliseconds())
	return nil
}

func formatCycle(cycle []string) string {
	return fmt.Sprintf("%s (length: %d)", fmt.Sprintf("%v", cycle), len(cycle))
}
