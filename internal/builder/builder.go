package builder

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/cache"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/plugin"
)

type Status string

const (
	StatusPending   Status = "pending"
	StatusQueued    Status = "queued"
	StatusBuilding  Status = "building"
	StatusSuccess   Status = "success"
	StatusFailed    Status = "failed"
	StatusSkipped   Status = "skipped"
	StatusCached    Status = "cached"
)

type BuildResult struct {
	Package string
	Status  Status
	Error   error
	Output  string
	Duration time.Duration
}

type Builder struct {
	RootDir       string
	Config        *config.Config
	Graph         *graph.Graph
	Cache         *cache.Cache
	PluginManager *plugin.Manager
	Results       map[string]*BuildResult
	mu            sync.Mutex
	failed        map[string]bool
	concSem       chan struct{}
	wg            sync.WaitGroup
	outMu         sync.Mutex
}

func New(rootDir string, cfg *config.Config, g *graph.Graph, c *cache.Cache, pm *plugin.Manager) *Builder {
	maxConc := cfg.Build.MaxConcurrency
	if maxConc <= 0 {
		maxConc = runtime.NumCPU()
	}
	return &Builder{
		RootDir:       rootDir,
		Config:        cfg,
		Graph:         g,
		Cache:         c,
		PluginManager: pm,
		Results:       make(map[string]*BuildResult),
		failed:        make(map[string]bool),
		concSem:       make(chan struct{}, maxConc),
	}
}

func (b *Builder) Build(packages []string) []*BuildResult {
	start := time.Now()

	order, err := b.Graph.TopologicalSortSubset(packages)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "warning: topological sort issue: %v\n", err)
		order = packages
	}

	inDegree := make(map[string]int)
	pkgSet := make(map[string]bool)
	for _, p := range packages {
		pkgSet[p] = true
		inDegree[p] = 0
	}
	for _, p := range packages {
		for _, dep := range b.Graph.AdjList[p] {
			if pkgSet[dep] {
				inDegree[p]++
			}
		}
	}

	var ready []string
	for _, p := range order {
		if inDegree[p] == 0 {
			ready = append(ready, p)
		}
	}

	total := int64(len(packages))
	var completed int64

	b.printHeader(packages)

	for _, p := range ready {
		b.wg.Add(1)
		go b.buildPackage(p, pkgSet, inDegree, total, &completed)
	}
	b.wg.Wait()

	var results []*BuildResult
	for _, p := range order {
		if r, ok := b.Results[p]; ok {
			results = append(results, r)
		}
	}

	if b.PluginManager != nil {
		b.broadcastBuildSummary(results, time.Since(start))
	}

	return results
}

func (b *Builder) buildPackage(name string, pkgSet map[string]bool, inDegree map[string]int, total int64, completed *int64) {
	defer b.wg.Done()

	b.concSem <- struct{}{}
	defer func() { <-b.concSem }()

	b.mu.Lock()
	for _, dep := range b.Graph.AdjList[name] {
		if pkgSet[dep] && b.failed[dep] {
			skipErr := fmt.Errorf("skipped: dependency %s failed", dep)
			b.Results[name] = &BuildResult{
				Package: name,
				Status:  StatusSkipped,
				Error:   skipErr,
			}
			b.failed[name] = true
			b.mu.Unlock()
			atomic.AddInt64(completed, 1)
			b.printProgress(name, StatusSkipped, *completed, total, skipErr.Error())
			b.notifyDependents(name, pkgSet, inDegree, total, completed)
			return
		}
	}
	b.mu.Unlock()

	b.mu.Lock()
	b.Results[name] = &BuildResult{
		Package: name,
		Status:  StatusBuilding,
	}
	b.mu.Unlock()

	b.printProgress(name, StatusBuilding, atomic.LoadInt64(completed), total)

	pkg := b.Graph.Packages[name]
	buildCmd := b.Config.GetBuildCmd(name, pkg.Path)
	if buildCmd == "" {
		buildCmd = b.defaultBuildCmd(pkg.PkgManager, pkg.Path)
	}
	if buildCmd == "" {
		skipErr := fmt.Errorf("skipped: no build command configured")
		b.mu.Lock()
		b.Results[name] = &BuildResult{
			Package: name,
			Status:  StatusSkipped,
			Error:   skipErr,
		}
		b.mu.Unlock()
		atomic.AddInt64(completed, 1)
		b.printProgress(name, StatusSkipped, *completed, total, skipErr.Error())
		b.notifyDependents(name, pkgSet, inDegree, total, completed)
		return
	}

	if b.PluginManager != nil {
		preBuildPlugins := b.PluginManager.GetHookPlugins(plugin.HookPreBuild)
		if len(preBuildPlugins) > 0 {
			hookResult, err := plugin.RunPreBuildHooks(preBuildPlugins, pkg, buildCmd, b.RootDir, b.PluginManager.HookPolicy, b.PluginManager.Verbose)
			if err != nil {
				b.mu.Lock()
				b.Results[name] = &BuildResult{
					Package: name,
					Status:  StatusFailed,
					Error:   fmt.Errorf("pre-build hook failed: %w", err),
				}
				b.failed[name] = true
				b.mu.Unlock()
				atomic.AddInt64(completed, 1)
				b.printProgress(name, StatusFailed, *completed, total)
				b.notifyDependents(name, pkgSet, inDegree, total, completed)
				return
			}
			if hookResult.Skip {
				skipErr := fmt.Errorf("skipped by pre-build hook")
				b.mu.Lock()
				b.Results[name] = &BuildResult{
					Package: name,
					Status:  StatusSkipped,
					Error:   skipErr,
				}
				b.mu.Unlock()
				atomic.AddInt64(completed, 1)
				b.printProgress(name, StatusSkipped, *completed, total, skipErr.Error())
				b.notifyDependents(name, pkgSet, inDegree, total, completed)
				return
			}
			if hookResult.BuildCmd != "" {
				buildCmd = hookResult.BuildCmd
			}
		}
	}

	pkgHash, hashErr := config.ComputeHash(b.RootDir, pkg.Path, b.Config.Cache.EnvVars)
	if hashErr == nil && b.Cache != nil {
		if cached, err := b.Cache.Lookup(name, pkgHash); err == nil && cached {
			b.mu.Lock()
			b.Results[name] = &BuildResult{
				Package: name,
				Status:  StatusCached,
				Duration: 0,
			}
			b.mu.Unlock()
			atomic.AddInt64(completed, 1)
			b.printProgress(name, StatusCached, *completed, total)
			b.notifyDependents(name, pkgSet, inDegree, total, completed)
			return
		}
	}

	start := time.Now()
	output, err := b.executeBuild(name, pkg.Path, buildCmd)
	duration := time.Since(start)

	b.mu.Lock()
	if err != nil {
		b.Results[name] = &BuildResult{
			Package: name,
			Status:  StatusFailed,
			Error:   err,
			Output:  output,
			Duration: duration,
		}
		b.failed[name] = true
	} else {
		b.Results[name] = &BuildResult{
			Package: name,
			Status:  StatusSuccess,
			Output:  output,
			Duration: duration,
		}
		if hashErr == nil && b.Cache != nil {
			_ = b.Cache.Store(name, pkgHash, pkg.Path)
		}
	}
	b.mu.Unlock()

	if b.PluginManager != nil {
		postBuildPlugins := b.PluginManager.GetHookPlugins(plugin.HookPostBuild)
		if len(postBuildPlugins) > 0 {
			errStr := ""
			if err != nil {
				errStr = err.Error()
			}
			_ = plugin.RunPostBuildHooks(postBuildPlugins, pkg, err == nil, duration, errStr, output, b.RootDir)
		}
	}

	status := b.Results[name].Status
	atomic.AddInt64(completed, 1)
	b.printProgress(name, status, *completed, total)
	b.notifyDependents(name, pkgSet, inDegree, total, completed)
}

func (b *Builder) notifyDependents(name string, pkgSet map[string]bool, inDegree map[string]int, total int64, completed *int64) {
	for _, downstream := range b.Graph.RevAdj[name] {
		if !pkgSet[downstream] {
			continue
		}
		b.mu.Lock()
		inDegree[downstream]--
		if inDegree[downstream] == 0 {
			b.wg.Add(1)
			go b.buildPackage(downstream, pkgSet, inDegree, total, completed)
		}
		b.mu.Unlock()
	}
}

func (b *Builder) executeBuild(name, pkgPath, cmdStr string) (string, error) {
	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.Dir = filepath.Join(b.RootDir, pkgPath)
	cmd.Env = os.Environ()

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	var outputBuf safeBuffer
	go func() {
		_, _ = io.Copy(io.MultiWriter(&outputBuf, &buildLineWriter{builder: b, pkgName: name}), pr)
	}()

	err := cmd.Run()
	pw.Close()
	return outputBuf.String(), err
}

func (b *Builder) defaultBuildCmd(pkgManager, pkgPath string) string {
	switch pkgManager {
	case "npm", "pnpm":
		return "npm run build"
	case "go":
		return "go build ./..."
	case "cargo":
		return "cargo build"
	default:
		return ""
	}
}

func (b *Builder) printHeader(packages []string) {
	fmt.Printf("\n  Building %d package(s)\n\n", len(packages))
}

func (b *Builder) printProgress(name string, status Status, completed, total int64, reason ...string) {
	statusIcon := map[Status]string{
		StatusPending:  "⏳",
		StatusQueued:   "📋",
		StatusBuilding: "🔨",
		StatusSuccess:  "✅",
		StatusFailed:   "❌",
		StatusSkipped:  "⏭️",
		StatusCached:   "💾",
	}
	icon := statusIcon[status]
	if icon == "" {
		icon = "?"
	}
	fmt.Printf("  %s [%d/%d] %s", icon, completed, total, name)
	if status == StatusBuilding {
		fmt.Println()
	} else if status == StatusFailed {
		fmt.Println(" (failed)")
	} else if status == StatusSkipped {
		skipReason := "skipped"
		if len(reason) > 0 && reason[0] != "" {
			skipReason = reason[0]
		}
		fmt.Printf(" (%s)\n", skipReason)
	} else if status == StatusCached {
		fmt.Println(" (cached)")
	} else if status == StatusSuccess {
		fmt.Println()
	} else {
		fmt.Println()
	}
}

func (b *Builder) PrintSummary(results []*BuildResult) {
	fmt.Println("\n  ────────────────────────────────────────────")
	fmt.Println("  Build Summary")
	fmt.Println("  ────────────────────────────────────────────")

	var success, failed, skipped, cached int
	var totalDuration time.Duration
	for _, r := range results {
		totalDuration += r.Duration
		switch r.Status {
		case StatusSuccess:
			success++
		case StatusFailed:
			failed++
		case StatusSkipped:
			skipped++
		case StatusCached:
			cached++
		}
	}

	fmt.Printf("  ✅ Success: %d  💾 Cached: %d  ❌ Failed: %d  ⏭️ Skipped: %d\n", success, cached, failed, skipped)
	fmt.Printf("  Total time: %s\n", totalDuration.Round(time.Millisecond))

	if failed > 0 {
		fmt.Println("\n  Failed packages:")
		for _, r := range results {
			if r.Status == StatusFailed {
				fmt.Printf("    ❌ %s (%v)\n", r.Package, r.Duration.Round(time.Millisecond))
				if r.Error != nil {
					fmt.Printf("       Error: %v\n", r.Error)
				}
			}
		}
	}
	fmt.Println("  ────────────────────────────────────────────")
}

type safeBuffer struct {
	buf []byte
	mu  sync.Mutex
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	return len(p), nil
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.buf)
}

type buildLineWriter struct {
	builder *Builder
	pkgName string
}

func (w *buildLineWriter) Write(p []byte) (int, error) {
	w.builder.outMu.Lock()
	defer w.builder.outMu.Unlock()
	lines := splitLines(p)
	for _, line := range lines {
		if line != "" {
			fmt.Printf("    [%s] %s\n", w.pkgName, line)
		}
	}
	return len(p), nil
}

func splitLines(data []byte) []string {
	var lines []string
	start := 0
	for i, b := range data {
		if b == '\n' {
			line := string(data[start:i])
			lines = append(lines, line)
			start = i + 1
		}
	}
	if start < len(data) {
		lines = append(lines, string(data[start:]))
	}
	return lines
}

func (b *Builder) broadcastBuildSummary(results []*BuildResult, totalDuration time.Duration) {
	hookPlugins := b.PluginManager.GetAllHookPlugins()
	if len(hookPlugins) == 0 {
		return
	}

	var success, failed, skipped, cached int
	var packages []plugin.BuildPackageStatus

	for _, r := range results {
		errStr := ""
		if r.Error != nil {
			errStr = r.Error.Error()
		}

		packages = append(packages, plugin.BuildPackageStatus{
			Name:     r.Package,
			Status:   string(r.Status),
			Duration: r.Duration.Nanoseconds(),
			Error:    errStr,
		})

		switch r.Status {
		case StatusSuccess:
			success++
		case StatusFailed:
			failed++
		case StatusSkipped:
			skipped++
		case StatusCached:
			cached++
		}
	}

	params := plugin.BuildSummaryParams{
		TotalPackages: len(results),
		SuccessCount:  success,
		FailedCount:   failed,
		SkippedCount:  skipped,
		CachedCount:   cached,
		TotalDuration: totalDuration.Nanoseconds(),
		Packages:      packages,
	}

	plugin.BroadcastBuildSummary(hookPlugins, params)
}
