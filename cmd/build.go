package cmd

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/monorepo-build/monorepo-build/internal/analyzer"
	"github.com/monorepo-build/monorepo-build/internal/builder"
	"github.com/monorepo-build/monorepo-build/internal/cache"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/history"
)

var buildCmd = &Command{
	Name:  "build",
	Usage: "monorepo-build build --from <commit> [--to <commit>]",
	Short: "Build only packages affected by changes",
}

var buildFlags struct {
	from    string
	to      string
	noCache  bool
	dryRun  bool
}

func init() {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.StringVar(&buildFlags.from, "from", "", "base commit (required)")
	fs.StringVar(&buildFlags.to, "to", "HEAD", "target commit (default: HEAD)")
	fs.BoolVar(&buildFlags.noCache, "no-cache", false, "disable build cache")
	fs.BoolVar(&buildFlags.dryRun, "dry-run", false, "show what would be built without executing")
	buildCmd.Flags = fs
	buildCmd.Run = runBuild
}

func runBuild(args []string) error {
	if buildFlags.from == "" {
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
		fmt.Fprintf(os.Stderr, "  These packages will always be built.\n\n")
	}

	a := analyzer.New(rootDir, cfg, g)
	result, err := a.Analyze(buildFlags.from, buildFlags.to)
	if err != nil {
		return fmt.Errorf("analyze: %w", err)
	}

	if len(result.AllAffected) == 0 {
		fmt.Println("\n  No packages affected by changes. Nothing to build.")
		return nil
	}

	if buildFlags.dryRun {
		fmt.Println("\n  Dry Run - Packages that would be built:")
		order, err := g.TopologicalSortSubset(result.AllAffected)
		if err != nil {
			order = result.AllAffected
		}
		for i, name := range order {
			pkg := g.Packages[name]
			buildCmdStr := cfg.GetBuildCmd(name, pkg.Path)
			if buildCmdStr == "" {
				pkgMgr := ""
				if pkg != nil {
					pkgMgr = pkg.PkgManager
				}
				switch pkgMgr {
				case "npm", "pnpm":
					buildCmdStr = "npm run build"
				case "go":
					buildCmdStr = "go build ./..."
				case "cargo":
					buildCmdStr = "cargo build"
				default:
					buildCmdStr = "(no build command)"
				}
			}
			fmt.Printf("  %d. %s\n", i+1, name)
			fmt.Printf("     Command: %s\n", buildCmdStr)
			fmt.Printf("     Path: %s\n", func() string {
				if pkg != nil {
					return pkg.Path
				}
				return "?"
			}())
		}
		return nil
	}

	var buildCache *cache.Cache
	if !buildFlags.noCache {
		buildCache = cache.New(rootDir, cfg.Cache)
	}

	b := builder.New(rootDir, cfg, g, buildCache, pluginManager)
	results := b.Build(result.AllAffected)
	b.PrintSummary(results)

	commitHash := getCommitHash(rootDir, buildFlags.to)
	cacheDir := cfg.Cache.LocalPath
	if !strings.HasPrefix(cacheDir, "/") {
		cacheDir = rootDir + "/" + cacheDir
	}
	historyMgr := history.New(cacheDir)
	if err := historyMgr.AddRecord(commitHash, results); err != nil {
		fmt.Fprintf(os.Stderr, "  warning: failed to save build history: %v\n", err)
	}

	for _, r := range results {
		if r.Status == builder.StatusFailed {
			os.Exit(1)
		}
	}
	return nil
}

func getCommitHash(rootDir, ref string) string {
	cmd := exec.Command("git", "rev-parse", ref)
	cmd.Dir = rootDir
	output, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(output))
}
