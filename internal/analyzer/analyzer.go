package analyzer

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/pkgmgr"
	"github.com/monorepo-build/monorepo-build/internal/plugin"
)

type Analyzer struct {
	RootDir string
	Config  *config.Config
	Graph   *graph.Graph
}

type AnalysisResult struct {
	ChangedFiles      []string
	DirectlyAffected  []string
	IndirectlyAffected []string
	AllAffected       []string
	CyclicPackages    []string
}

func New(rootDir string, cfg *config.Config, g *graph.Graph) *Analyzer {
	return &Analyzer{RootDir: rootDir, Config: cfg, Graph: g}
}

func (a *Analyzer) Analyze(from, to string) (*AnalysisResult, error) {
	changedFiles, err := a.gitDiff(from, to)
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}

	directlyAffected := a.mapFilesToPackages(changedFiles)
	cyclicPkgs := a.Graph.CyclicPackages()
	for name := range cyclicPkgs {
		directlyAffected[name] = true
	}

	propagationDepth := a.Config.Build.PropagationDepth
	var directList []string
	for name := range directlyAffected {
		directList = append(directList, name)
	}
	sort.Strings(directList)

	indirect := a.Graph.GetDownstream(directList, propagationDepth)

	allAffected := make(map[string]bool)
	for _, p := range directList {
		allAffected[p] = true
	}
	for _, p := range indirect {
		allAffected[p] = true
	}

	var allList []string
	for p := range allAffected {
		allList = append(allList, p)
	}
	sort.Strings(allList)

	var cyclicList []string
	for name := range cyclicPkgs {
		cyclicList = append(cyclicList, name)
	}
	sort.Strings(cyclicList)

	return &AnalysisResult{
		ChangedFiles:      changedFiles,
		DirectlyAffected:  directList,
		IndirectlyAffected: indirect,
		AllAffected:       allList,
		CyclicPackages:    cyclicList,
	}, nil
}

func (a *Analyzer) gitDiff(from, to string) ([]string, error) {
	if to == "" {
		to = "HEAD"
	}
	args := []string{"diff", "--name-only", "--diff-filter=ACDMRT", from}
	if to != "" && to != from {
		args = append(args, to)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = a.RootDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git diff: %s: %w", stderr.String(), err)
	}

	var files []string
	scanner := bufio.NewScanner(&stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			files = append(files, line)
		}
	}

	renamedFiles, err := a.getRenamedFiles(from, to)
	if err == nil {
		files = append(files, renamedFiles...)
	}

	return uniqueFiles(files), nil
}

func (a *Analyzer) getRenamedFiles(from, to string) ([]string, error) {
	args := []string{"diff", "--name-only", "--diff-filter=R", from}
	if to != "" && to != from {
		args = append(args, to)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = a.RootDir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, err
	}

	var files []string
	scanner := bufio.NewScanner(&stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			files = append(files, line)
		}
	}

	detailsArgs := []string{"diff", "--diff-filter=R", from}
	if to != "" && to != from {
		detailsArgs = append(detailsArgs, to)
	}
	cmd2 := exec.Command("git", detailsArgs...)
	cmd2.Dir = a.RootDir
	var detailOut bytes.Buffer
	cmd2.Stdout = &detailOut
	if err := cmd2.Run(); err != nil {
		return files, nil
	}

	scanner2 := bufio.NewScanner(&detailOut)
	for scanner2.Scan() {
		line := scanner2.Text()
		if strings.HasPrefix(line, "rename from ") {
			files = append(files, strings.TrimPrefix(line, "rename from "))
		} else if strings.HasPrefix(line, "rename to ") {
			files = append(files, strings.TrimPrefix(line, "rename to "))
		}
	}
	return files, nil
}

type pathEntry struct {
	path string
	name string
}

func (a *Analyzer) mapFilesToPackages(files []string) map[string]bool {
	affected := make(map[string]bool)

	var sortedPaths []pathEntry
	for name, pkg := range a.Graph.Packages {
		sortedPaths = append(sortedPaths, pathEntry{path: pkg.Path, name: name})
	}
	sort.Slice(sortedPaths, func(i, j int) bool {
		return len(sortedPaths[i].path) > len(sortedPaths[j].path)
	})

	for _, file := range files {
		if pkg := a.findPackageForFile(file, sortedPaths); pkg != "" {
			affected[pkg] = true
		} else {
			a.handleRootFile(file, affected)
		}
	}

	for _, gf := range a.Config.GlobalFiles {
		for _, file := range files {
			if file == gf.File || a.fileMatchesPattern(file, gf.File) {
				for _, pattern := range gf.Affects {
					if pattern == "all" {
						for name := range a.Graph.Packages {
							affected[name] = true
						}
					} else {
						for name, pkg := range a.Graph.Packages {
							if a.fileMatchesPattern(pkg.Path, pattern) {
								affected[name] = true
							}
						}
					}
				}
			}
		}
	}

	return affected
}

func (a *Analyzer) findPackageForFile(file string, sortedPaths []pathEntry) string {
	normFile := filepath.ToSlash(file)
	for _, entry := range sortedPaths {
		prefix := entry.path + "/"
		if strings.HasPrefix(normFile, prefix) || normFile == entry.path {
			return entry.name
		}
	}
	return ""
}

func (a *Analyzer) handleRootFile(file string, affected map[string]bool) {
	strategy := a.Config.Build.RootFileStrategy
	switch strategy {
	case "affect_all":
		for name := range a.Graph.Packages {
			affected[name] = true
		}
	case "affect_specific":
		for _, pkgName := range a.Config.Build.RootFilePackages {
			if _, exists := a.Graph.Packages[pkgName]; exists {
				affected[pkgName] = true
			}
		}
	case "ignore":
	default:
	}
}

func (a *Analyzer) fileMatchesPattern(file, pattern string) bool {
	if pattern == "*" || pattern == "all" {
		return true
	}
	matched, err := filepath.Match(pattern, file)
	if err != nil {
		return false
	}
	if matched {
		return true
	}
	return strings.HasPrefix(file, strings.TrimSuffix(pattern, "*"))
}

func DiscoverPackages(rootDir string, cfg *config.Config, pluginManager *plugin.Manager) ([]*pkgmgr.Package, error) {
	var allPkgs []*pkgmgr.Package
	seen := make(map[string]bool)

	for _, adapter := range pkgmgr.Adapters() {
		if !adapter.Detect(rootDir) {
			continue
		}
		pkgs, err := adapter.Discover(rootDir, cfg.Packages.Exclude)
		if err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "warning: %s adapter failed: %v\n", adapter.Name(), err)
			continue
		}
		for _, p := range pkgs {
			if !seen[p.Name] {
				seen[p.Name] = true
				allPkgs = append(allPkgs, p)
			}
		}
	}

	if pluginManager != nil {
		pluginAdapters := plugin.NewPluginAdapters(pluginManager.GetAdapterPlugins())
		for _, adapter := range pluginAdapters {
			if !adapter.Detect(rootDir) {
				continue
			}
			pkgs, err := adapter.Discover(rootDir, cfg.Packages.Exclude)
			if err != nil {
				_, _ = fmt.Fprintf(os.Stderr, "warning: plugin %s adapter failed: %v\n", adapter.Name(), err)
				continue
			}
			for _, p := range pkgs {
				if !seen[p.Name] {
					seen[p.Name] = true
					allPkgs = append(allPkgs, p)
				}
			}
		}
	}

	for _, dep := range cfg.ImplicitDeps {
		found := false
		for _, p := range allPkgs {
			if p.Name == dep.From {
				p.Dependencies = append(p.Dependencies, dep.To)
				found = true
			}
		}
		if !found {
			allPkgs = append(allPkgs, &pkgmgr.Package{
				Name:         dep.From,
				Path:         dep.From,
				PkgManager:   "config",
				Dependencies: []string{dep.To},
			})
		}
	}

	return allPkgs, nil
}

func uniqueFiles(files []string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, f := range files {
		if !seen[f] {
			seen[f] = true
			result = append(result, f)
		}
	}
	return result
}
