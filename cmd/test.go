package cmd

import (
	"flag"
	"fmt"
	"os"

	"github.com/monorepo-build/monorepo-build/internal/analyzer"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/tester"
)

var testCmd = &Command{
	Name:  "test",
	Usage: "monorepo-build test --from <commit> [--to <commit>] [flags]",
	Short: "Test only packages affected by changes",
}

var testFlags struct {
	from      string
	to        string
	parallel  int
	skipDeps  bool
	dryRun    bool
	coverage  bool
}

func init() {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.StringVar(&testFlags.from, "from", "", "base commit (required)")
	fs.StringVar(&testFlags.to, "to", "HEAD", "target commit (default: HEAD)")
	fs.IntVar(&testFlags.parallel, "parallel", 0, "number of parallel test workers (default: CPU count)")
	fs.BoolVar(&testFlags.skipDeps, "skip-deps", false, "only test directly affected packages, skip indirect dependencies")
	fs.BoolVar(&testFlags.dryRun, "dry-run", false, "show what would be tested without executing")
	fs.BoolVar(&testFlags.coverage, "coverage", false, "collect and report test coverage")
	testCmd.Flags = fs
	testCmd.Run = runTest
}

func runTest(args []string) error {
	if testFlags.from == "" {
		return fmt.Errorf("--from flag is required")
	}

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

	if len(g.Cycles) > 0 {
		fmt.Fprintf(os.Stderr, "\n⚠️  Cyclic dependencies detected:\n")
		for _, cycle := range g.Cycles {
			fmt.Fprintf(os.Stderr, "    %s\n", formatCycle(cycle))
		}
		fmt.Fprintf(os.Stderr, "  These packages will always be tested.\n\n")
	}

	a := analyzer.New(rootDir, cfg, g)
	result, err := a.Analyze(testFlags.from, testFlags.to)
	if err != nil {
		return fmt.Errorf("analyze: %w", err)
	}

	var testTargets []string
	if testFlags.skipDeps {
		testTargets = result.DirectlyAffected
	} else {
		testTargets = result.AllAffected
	}

	if len(testTargets) == 0 {
		fmt.Println("\n  No packages affected by changes. Nothing to test.")
		return nil
	}

	if testFlags.dryRun {
		fmt.Println("\n  Dry Run - Packages that would be tested:")
		order, err := g.TopologicalSortSubset(testTargets)
		if err != nil {
			order = testTargets
		}
		for i, name := range order {
			pkg := g.Packages[name]
			testCmdStr := cfg.GetTestCmd(name, pkg.Path)
			if testCmdStr == "" {
				pkgMgr := ""
				if pkg != nil {
					pkgMgr = pkg.PkgManager
				}
				switch pkgMgr {
				case "npm", "pnpm":
					testCmdStr = "npm test"
				case "go":
					testCmdStr = "go test ./..."
				case "cargo":
					testCmdStr = "cargo test"
				default:
					testCmdStr = "(no test command)"
				}
			}
			fmt.Printf("  %d. %s\n", i+1, name)
			fmt.Printf("     Command: %s\n", testCmdStr)
			fmt.Printf("     Path: %s\n", func() string {
				if pkg != nil {
					return pkg.Path
				}
				return "?"
			}())
		}
		return nil
	}

	t := tester.New(rootDir, cfg, g, testFlags.parallel, testFlags.coverage, pluginManager)
	results := t.Test(testTargets)
	t.PrintSummary(results)

	hasFailed := false
	for _, r := range results {
		if r.Status == tester.StatusFailed {
			hasFailed = true
		}
	}
	if hasFailed {
		os.Exit(1)
	}
	return nil
}


