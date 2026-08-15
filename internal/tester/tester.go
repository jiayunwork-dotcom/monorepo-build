package tester

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/plugin"
)

type Status string

const (
	StatusPending  Status = "pending"
	StatusQueued   Status = "queued"
	StatusTesting  Status = "testing"
	StatusSuccess  Status = "success"
	StatusFailed   Status = "failed"
	StatusSkipped  Status = "skipped"
)

type TestResult struct {
	Package   string
	Status    Status
	Error     error
	Output    string
	Duration  time.Duration
	Coverage  float64
	ExitCode  int
}

type Tester struct {
	RootDir       string
	Config        *config.Config
	Graph         *graph.Graph
	PluginManager *plugin.Manager
	Results       map[string]*TestResult
	mu            sync.Mutex
	concSem       chan struct{}
	wg            sync.WaitGroup
	outMu         sync.Mutex
	Coverage      bool
}

func New(rootDir string, cfg *config.Config, g *graph.Graph, parallel int, coverage bool, pm *plugin.Manager) *Tester {
	maxConc := parallel
	if maxConc <= 0 {
		maxConc = cfg.Build.MaxConcurrency
	}
	if maxConc <= 0 {
		maxConc = runtime.NumCPU()
	}
	return &Tester{
		RootDir:       rootDir,
		Config:        cfg,
		Graph:         g,
		PluginManager: pm,
		Results:       make(map[string]*TestResult),
		concSem:       make(chan struct{}, maxConc),
		Coverage:      coverage,
	}
}

func (t *Tester) Test(packages []string) []*TestResult {
	start := time.Now()

	order, err := t.Graph.TopologicalSortSubset(packages)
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
		for _, dep := range t.Graph.AdjList[p] {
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

	t.printHeader(packages)

	for _, p := range ready {
		t.wg.Add(1)
		go t.testPackage(p, pkgSet, inDegree, total, &completed)
	}
	t.wg.Wait()

	var results []*TestResult
	for _, p := range order {
		if r, ok := t.Results[p]; ok {
			results = append(results, r)
		}
	}

	if t.PluginManager != nil {
		t.broadcastTestSummary(results, time.Since(start))
	}

	return results
}

func (t *Tester) testPackage(name string, pkgSet map[string]bool, inDegree map[string]int, total int64, completed *int64) {
	defer t.wg.Done()

	t.concSem <- struct{}{}
	defer func() { <-t.concSem }()

	t.mu.Lock()
	t.Results[name] = &TestResult{
		Package: name,
		Status:  StatusTesting,
	}
	t.mu.Unlock()

	t.printProgress(name, StatusTesting, atomic.LoadInt64(completed), total)

	pkg := t.Graph.Packages[name]
	testCmd := t.Config.GetTestCmd(name, pkg.Path)
	if testCmd == "" {
		testCmd = t.defaultTestCmd(pkg.PkgManager, pkg.Path)
	}
	if testCmd == "" {
		t.mu.Lock()
		t.Results[name] = &TestResult{
			Package: name,
			Status:  StatusSkipped,
			Error:   fmt.Errorf("no test command configured"),
		}
		t.mu.Unlock()
		atomic.AddInt64(completed, 1)
		t.printProgress(name, StatusSkipped, *completed, total)
		t.notifyDependents(name, pkgSet, inDegree, total, completed)
		return
	}

	if t.PluginManager != nil {
		preTestPlugins := t.PluginManager.GetHookPlugins(plugin.HookPreTest)
		if len(preTestPlugins) > 0 {
			hookResult, err := plugin.RunPreTestHooks(preTestPlugins, pkg, testCmd, t.RootDir, t.PluginManager.HookPolicy, t.PluginManager.Verbose)
			if err != nil {
				t.mu.Lock()
				t.Results[name] = &TestResult{
					Package:  name,
					Status:   StatusFailed,
					Error:    fmt.Errorf("pre-test hook failed: %w", err),
					ExitCode: 1,
				}
				t.mu.Unlock()
				atomic.AddInt64(completed, 1)
				t.printProgress(name, StatusFailed, *completed, total)
				t.notifyDependents(name, pkgSet, inDegree, total, completed)
				return
			}
			if hookResult.Skip {
				t.mu.Lock()
				t.Results[name] = &TestResult{
					Package: name,
					Status:  StatusSkipped,
					Error:   fmt.Errorf("skipped by pre-test hook"),
				}
				t.mu.Unlock()
				atomic.AddInt64(completed, 1)
				t.printProgress(name, StatusSkipped, *completed, total)
				t.notifyDependents(name, pkgSet, inDegree, total, completed)
				return
			}
			if hookResult.TestCmd != "" {
				testCmd = hookResult.TestCmd
			}
		}
	}

	if t.Coverage {
		testCmd = t.addCoverageFlag(testCmd, pkg.PkgManager)
	}

	start := time.Now()
	output, err, exitCode := t.executeTest(name, pkg.Path, testCmd)
	duration := time.Since(start)

	coverage := 0.0
	if t.Coverage && err == nil {
		coverage = t.extractCoverage(output, pkg.PkgManager)
	}

	t.mu.Lock()
	if err != nil {
		t.Results[name] = &TestResult{
			Package:  name,
			Status:   StatusFailed,
			Error:    err,
			Output:   output,
			Duration: duration,
			Coverage: coverage,
			ExitCode: exitCode,
		}
	} else {
		t.Results[name] = &TestResult{
			Package:  name,
			Status:   StatusSuccess,
			Output:   output,
			Duration: duration,
			Coverage: coverage,
			ExitCode: 0,
		}
	}
	t.mu.Unlock()

	if t.PluginManager != nil {
		postTestPlugins := t.PluginManager.GetHookPlugins(plugin.HookPostTest)
		if len(postTestPlugins) > 0 {
			errStr := ""
			if err != nil {
				errStr = err.Error()
			}
			_ = plugin.RunPostTestHooks(postTestPlugins, pkg, err == nil, duration, errStr, output, exitCode, coverage, t.RootDir)
		}
	}

	status := t.Results[name].Status
	atomic.AddInt64(completed, 1)
	t.printProgress(name, status, *completed, total)
	t.notifyDependents(name, pkgSet, inDegree, total, completed)
}

func (t *Tester) notifyDependents(name string, pkgSet map[string]bool, inDegree map[string]int, total int64, completed *int64) {
	for _, downstream := range t.Graph.RevAdj[name] {
		if !pkgSet[downstream] {
			continue
		}
		t.mu.Lock()
		inDegree[downstream]--
		if inDegree[downstream] == 0 {
			t.wg.Add(1)
			go t.testPackage(downstream, pkgSet, inDegree, total, completed)
		}
		t.mu.Unlock()
	}
}

func (t *Tester) executeTest(name, pkgPath, cmdStr string) (string, error, int) {
	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.Dir = filepath.Join(t.RootDir, pkgPath)
	cmd.Env = os.Environ()

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	var outputBuf safeBuffer
	go func() {
		_, _ = io.Copy(io.MultiWriter(&outputBuf, &testLineWriter{tester: t, pkgName: name}), pr)
	}()

	err := cmd.Run()
	pw.Close()

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}
	return outputBuf.String(), err, exitCode
}

func (t *Tester) defaultTestCmd(pkgManager, pkgPath string) string {
	switch pkgManager {
	case "npm", "pnpm":
		return "npm test"
	case "go":
		return "go test ./..."
	case "cargo":
		return "cargo test"
	default:
		return ""
	}
}

func (t *Tester) addCoverageFlag(cmdStr string, pkgManager string) string {
	switch pkgManager {
	case "go":
		if !strings.Contains(cmdStr, "-cover") {
			return strings.Replace(cmdStr, "go test", "go test -cover", 1)
		}
	case "npm", "pnpm":
		if !strings.Contains(cmdStr, "--coverage") && !strings.Contains(cmdStr, "coverage") {
			return cmdStr + " -- --coverage"
		}
	case "cargo":
		if !strings.Contains(cmdStr, "--llvm-cov") {
			return "cargo llvm-cov " + strings.TrimPrefix(cmdStr, "cargo ")
		}
	}
	return cmdStr
}

func (t *Tester) extractCoverage(output string, pkgManager string) float64 {
	switch pkgManager {
	case "go":
		lines := strings.Split(output, "\n")
		for _, line := range lines {
			if strings.Contains(line, "coverage:") && strings.Contains(line, "%") {
				parts := strings.Split(line, "coverage:")
				if len(parts) > 1 {
					percentStr := strings.TrimSpace(strings.Split(parts[1], "%")[0])
					if val, err := strconv.ParseFloat(percentStr, 64); err == nil {
						return val
					}
				}
			}
		}
	case "npm", "pnpm":
		lines := strings.Split(output, "\n")
		for _, line := range lines {
			if strings.Contains(line, "All files") || strings.Contains(line, "Lines") {
				parts := strings.Fields(line)
				for _, p := range parts {
					if strings.Contains(p, "%") {
						percentStr := strings.TrimSuffix(p, "%")
						if val, err := strconv.ParseFloat(percentStr, 64); err == nil {
							return val
						}
					}
				}
			}
		}
	case "cargo":
		lines := strings.Split(output, "\n")
		for _, line := range lines {
			if strings.Contains(line, "Coverage:") || strings.Contains(line, "%") {
				idx := strings.Index(line, "%")
				if idx > 0 {
					start := idx - 1
					for start > 0 && (line[start] >= '0' && line[start] <= '9' || line[start] == '.') {
						start--
					}
					percentStr := strings.TrimSpace(line[start+1 : idx])
					if val, err := strconv.ParseFloat(percentStr, 64); err == nil {
						return val
					}
				}
			}
		}
	}
	return 0.0
}

func (t *Tester) printHeader(packages []string) {
	fmt.Printf("\n  Testing %d package(s)\n\n", len(packages))
}

func (t *Tester) printProgress(name string, status Status, completed, total int64) {
	statusIcon := map[Status]string{
		StatusPending:  "⏳",
		StatusQueued:   "📋",
		StatusTesting:  "🧪",
		StatusSuccess:  "✅",
		StatusFailed:   "❌",
		StatusSkipped:  "⏭️",
	}
	icon := statusIcon[status]
	if icon == "" {
		icon = "?"
	}
	fmt.Printf("  %s [%d/%d] %s", icon, completed, total, name)
	if status == StatusTesting {
		fmt.Println()
	} else if status == StatusFailed {
		fmt.Println(" (failed)")
	} else if status == StatusSkipped {
		fmt.Println(" (skipped)")
	} else if status == StatusSuccess {
		fmt.Println()
	} else {
		fmt.Println()
	}
}

func (t *Tester) PrintSummary(results []*TestResult) {
	fmt.Println("\n  ────────────────────────────────────────────")
	fmt.Println("  Test Summary")
	fmt.Println("  ────────────────────────────────────────────")

	var success, failed, skipped int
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
		}
	}

	fmt.Printf("  ✅ Passed: %d  ❌ Failed: %d  ⏭️ Skipped: %d\n", success, failed, skipped)
	fmt.Printf("  Total time: %s\n", totalDuration.Round(time.Millisecond))

	if failed > 0 {
		fmt.Println("\n  Failed packages:")
		for _, r := range results {
			if r.Status == StatusFailed {
				fmt.Printf("    ❌ %s (exit code: %d, %v)\n", r.Package, r.ExitCode, r.Duration.Round(time.Millisecond))
			}
		}
	}

	if t.Coverage {
		t.printCoverageTable(results)
	}

	fmt.Println("  ────────────────────────────────────────────")
}

func (t *Tester) printCoverageTable(results []*TestResult) {
	fmt.Println("\n  Coverage Report:")
	fmt.Println("  ────────────────────────────────────────────")
	fmt.Printf("  %-30s %s\n", "Package", "Coverage")
	fmt.Println("  ────────────────────────────────────────────")

	totalCoverage := 0.0
	coveredCount := 0
	for _, r := range results {
		if r.Status == StatusSuccess && r.Coverage > 0 {
			totalCoverage += r.Coverage
			coveredCount++
			fmt.Printf("  %-30s %.1f%%\n", r.Package, r.Coverage)
		} else {
			fmt.Printf("  %-30s N/A\n", r.Package)
		}
	}

	fmt.Println("  ────────────────────────────────────────────")
	if coveredCount > 0 {
		avgCoverage := totalCoverage / float64(coveredCount)
		fmt.Printf("  %-30s %.1f%%\n", "Average", avgCoverage)
	} else {
		fmt.Printf("  %-30s N/A\n", "Average")
	}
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

type testLineWriter struct {
	tester  *Tester
	pkgName string
}

func (w *testLineWriter) Write(p []byte) (int, error) {
	w.tester.outMu.Lock()
	defer w.tester.outMu.Unlock()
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

func (t *Tester) broadcastTestSummary(results []*TestResult, totalDuration time.Duration) {
	hookPlugins := t.PluginManager.GetAllHookPlugins()
	if len(hookPlugins) == 0 {
		return
	}

	var passed, failed, skipped int
	var totalCoverage float64
	coveredCount := 0
	var packages []plugin.TestPackageStatus

	for _, r := range results {
		errStr := ""
		if r.Error != nil {
			errStr = r.Error.Error()
		}

		packages = append(packages, plugin.TestPackageStatus{
			Name:     r.Package,
			Status:   string(r.Status),
			Duration: r.Duration.Nanoseconds(),
			Error:    errStr,
			ExitCode: r.ExitCode,
			Coverage: r.Coverage,
		})

		switch r.Status {
		case StatusSuccess:
			passed++
			if r.Coverage > 0 {
				totalCoverage += r.Coverage
				coveredCount++
			}
		case StatusFailed:
			failed++
		case StatusSkipped:
			skipped++
		}
	}

	avgCoverage := 0.0
	if coveredCount > 0 {
		avgCoverage = totalCoverage / float64(coveredCount)
	}

	params := plugin.TestSummaryParams{
		TotalPackages:   len(results),
		PassedCount:     passed,
		FailedCount:     failed,
		SkippedCount:    skipped,
		TotalDuration:   totalDuration.Nanoseconds(),
		AverageCoverage: avgCoverage,
		Packages:        packages,
	}

	plugin.BroadcastTestSummary(hookPlugins, params)
}
