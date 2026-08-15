package cmd

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/monorepo-build/monorepo-build/internal/analyzer"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/pkgmgr"
)

var validateCmd = &Command{
	Name:  "validate",
	Usage: "monorepo-build validate [--config <path>]",
	Short: "Validate .monorepo-build.yml configuration file",
}

type ValidationIssue struct {
	Level   string
	Message string
}

var validateFlags struct {
	configPath string
}

func init() {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	validateCmd.Flags = fs
	validateCmd.Run = runValidate
}

func runValidate(args []string) error {
	rootDir := getRootDir()
	cfgPath := resolveConfigPath(rootDir)

	fmt.Printf("\n  Validating config file: %s\n\n", cfgPath)

	var issues []ValidationIssue

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			issues = append(issues, ValidationIssue{
				Level:   "warning",
				Message: fmt.Sprintf("Config file not found: %s (using default configuration)", cfgPath),
			})
			printIssues(issues)
			return nil
		}
		issues = append(issues, ValidationIssue{
			Level:   "error",
			Message: fmt.Sprintf("Failed to read config file: %v", err),
		})
		printIssues(issues)
		os.Exit(1)
	}

	var rawConfig map[string]interface{}
	if err := yaml.Unmarshal(data, &rawConfig); err != nil {
		issues = append(issues, ValidationIssue{
			Level:   "error",
			Message: fmt.Sprintf("YAML syntax error: %v", err),
		})
		printIssues(issues)
		os.Exit(1)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		issues = append(issues, ValidationIssue{
			Level:   "error",
			Message: fmt.Sprintf("Failed to parse config: %v", err),
		})
		printIssues(issues)
		os.Exit(1)
	}

	realPkgs := discoverRealPackages(rootDir, cfg.Packages.Exclude)
	realPkgMap := make(map[string]bool)
	for _, p := range realPkgs {
		realPkgMap[p.Name] = true
	}

	issues = append(issues, validateImplicitDeps(cfg.ImplicitDeps, realPkgMap)...)

	pkgs, err := analyzer.DiscoverPackages(rootDir, cfg, pluginManager)
	if err != nil {
		issues = append(issues, ValidationIssue{
			Level:   "warning",
			Message: fmt.Sprintf("Package discovery warning: %v", err),
		})
	}

	g := graph.New(pkgs)

	issues = append(issues, validateCommandOverrides("build_commands", cfg.BuildCommands.Overrides, g)...)
	issues = append(issues, validateCommandOverrides("test_commands", cfg.TestCommands.Overrides, g)...)
	issues = append(issues, validateCommandOverrides("clean_commands", cfg.CleanCommands.Overrides, g)...)

	issues = append(issues, validateGlobalFiles(rootDir, cfg.GlobalFiles, g)...)

	issues = append(issues, validateRemoteCache(cfg.Cache.Remote)...)

	hasErrors := printIssues(issues)
	if hasErrors {
		os.Exit(1)
	}

	fmt.Println("  ✓ Configuration is valid!")
	return nil
}

func validateCommandOverrides(sectionName string, overrides map[string]string, g *graph.Graph) []ValidationIssue {
	var issues []ValidationIssue
	for key := range overrides {
		if _, exists := g.Packages[key]; !exists {
			found := false
			for _, pkg := range g.Packages {
				if pkg.Path == key {
					found = true
					break
				}
			}
			if !found {
				issues = append(issues, ValidationIssue{
					Level:   "warning",
					Message: fmt.Sprintf("%s: Package or path '%s' not found in dependency graph", sectionName, key),
				})
			}
		}
	}
	return issues
}

func discoverRealPackages(rootDir string, exclude []string) []*pkgmgr.Package {
	var allPkgs []*pkgmgr.Package
	seen := make(map[string]bool)

	for _, adapter := range pkgmgr.Adapters() {
		if !adapter.Detect(rootDir) {
			continue
		}
		pkgs, err := adapter.Discover(rootDir, exclude)
		if err != nil {
			continue
		}
		for _, p := range pkgs {
			if !seen[p.Name] {
				seen[p.Name] = true
				allPkgs = append(allPkgs, p)
			}
		}
	}
	return allPkgs
}

func validateImplicitDeps(deps []config.ImplicitDep, realPkgMap map[string]bool) []ValidationIssue {
	var issues []ValidationIssue
	for i, dep := range deps {
		if !realPkgMap[dep.From] {
			issues = append(issues, ValidationIssue{
				Level:   "error",
				Message: fmt.Sprintf("implicit_dependencies[%d].from: Package '%s' not found", i, dep.From),
			})
		}
		if !realPkgMap[dep.To] {
			issues = append(issues, ValidationIssue{
				Level:   "error",
				Message: fmt.Sprintf("implicit_dependencies[%d].to: Package '%s' not found", i, dep.To),
			})
		}
	}
	return issues
}

func validateGlobalFiles(rootDir string, files []config.GlobalFile, g *graph.Graph) []ValidationIssue {
	var issues []ValidationIssue
	for i, gf := range files {
		fullPath := filepath.Join(rootDir, gf.File)
		if _, err := os.Stat(fullPath); os.IsNotExist(err) {
			if !strings.Contains(gf.File, "*") {
				issues = append(issues, ValidationIssue{
					Level:   "warning",
					Message: fmt.Sprintf("global_files[%d].file: File '%s' does not exist", i, gf.File),
				})
			}
		}
		for j, affected := range gf.Affects {
			if affected == "all" {
				continue
			}
			found := false
			for name, pkg := range g.Packages {
				if name == affected || strings.HasPrefix(pkg.Path, strings.TrimSuffix(affected, "*")) {
					found = true
					break
				}
			}
			if !found && !strings.Contains(affected, "*") {
				issues = append(issues, ValidationIssue{
					Level:   "warning",
					Message: fmt.Sprintf("global_files[%d].affects[%d]: Pattern '%s' does not match any package", i, j, affected),
				})
			}
		}
	}
	return issues
}

func validateRemoteCache(remote config.RemoteCache) []ValidationIssue {
	var issues []ValidationIssue
	if remote.Endpoint != "" {
		if !strings.HasPrefix(remote.Endpoint, "http://") && !strings.HasPrefix(remote.Endpoint, "https://") {
			issues = append(issues, ValidationIssue{
				Level:   "error",
				Message: fmt.Sprintf("cache.remote.endpoint: Must start with http:// or https:// (got: %s)", remote.Endpoint),
			})
		}
	}
	return issues
}

func printIssues(issues []ValidationIssue) bool {
	hasErrors := false
	var errors, warnings []ValidationIssue
	for _, issue := range issues {
		if issue.Level == "error" {
			errors = append(errors, issue)
			hasErrors = true
		} else {
			warnings = append(warnings, issue)
		}
	}

	if len(errors) > 0 {
		fmt.Println("  Errors:")
		for _, e := range errors {
			fmt.Printf("    ❌ %s\n", e.Message)
		}
		fmt.Println()
	}

	if len(warnings) > 0 {
		fmt.Println("  Warnings:")
		for _, w := range warnings {
			fmt.Printf("    ⚠️  %s\n", w.Message)
		}
		fmt.Println()
	}

	return hasErrors
}
