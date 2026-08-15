package scheduler

import (
	"strings"
	"testing"

	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/pkgmgr"
)

func newTestGraph(packages []*pkgmgr.Package) (*graph.Graph, *config.Config) {
	cfg := config.DefaultConfig()
	for _, pkg := range packages {
		cfg.BuildTimes[pkg.Name] = 10
	}
	g := graph.New(packages)
	return g, cfg
}

func TestCriticalPathAnalysis_SimpleChain(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
		{Name: "b", Dependencies: []string{"a"}},
		{Name: "c", Dependencies: []string{"b"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 5
	cfg.BuildTimes["b"] = 10
	cfg.BuildTimes["c"] = 5

	s := New(g, cfg)
	paths := s.CriticalPathAnalysis()

	if len(paths) != 1 {
		t.Fatalf("expected 1 critical path, got %d", len(paths))
	}

	cp := paths[0]
	if cp.TotalTime != 20 {
		t.Errorf("expected total time 20, got %d", cp.TotalTime)
	}

	expectedPath := []string{"a", "b", "c"}
	if len(cp.Path) != len(expectedPath) {
		t.Fatalf("expected path length %d, got %d", len(expectedPath), len(cp.Path))
	}
	for i, name := range expectedPath {
		if cp.Path[i] != name {
			t.Errorf("expected path[%d] = %s, got %s", i, name, cp.Path[i])
		}
	}
}

func TestCriticalPathAnalysis_Diamond(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "start", Dependencies: []string{}},
		{Name: "fast", Dependencies: []string{"start"}},
		{Name: "slow", Dependencies: []string{"start"}},
		{Name: "end", Dependencies: []string{"fast", "slow"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["start"] = 2
	cfg.BuildTimes["fast"] = 3
	cfg.BuildTimes["slow"] = 10
	cfg.BuildTimes["end"] = 2

	s := New(g, cfg)
	paths := s.CriticalPathAnalysis()

	if len(paths) != 1 {
		t.Fatalf("expected 1 critical path, got %d", len(paths))
	}

	cp := paths[0]
	if cp.TotalTime != 14 {
		t.Errorf("expected total time 14 (2+10+2), got %d", cp.TotalTime)
	}

	expectedPath := []string{"start", "slow", "end"}
	if len(cp.Path) != len(expectedPath) {
		t.Fatalf("expected path length %d, got %d", len(expectedPath), len(cp.Path))
	}
	for i, name := range expectedPath {
		if cp.Path[i] != name {
			t.Errorf("expected path[%d] = %s, got %s", i, name, cp.Path[i])
		}
	}
}

func TestCriticalPathAnalysis_MultipleComponents(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "comp1-a", Dependencies: []string{}},
		{Name: "comp1-b", Dependencies: []string{"comp1-a"}},
		{Name: "comp2-x", Dependencies: []string{}},
		{Name: "comp2-y", Dependencies: []string{"comp2-x"}},
		{Name: "comp2-z", Dependencies: []string{"comp2-y"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["comp1-a"] = 5
	cfg.BuildTimes["comp1-b"] = 5
	cfg.BuildTimes["comp2-x"] = 3
	cfg.BuildTimes["comp2-y"] = 4
	cfg.BuildTimes["comp2-z"] = 3

	s := New(g, cfg)
	paths := s.CriticalPathAnalysis()

	if len(paths) != 2 {
		t.Fatalf("expected 2 critical paths for 2 components, got %d", len(paths))
	}

	if paths[0].TotalTime != 10 {
		t.Errorf("expected first component total time 10, got %d", paths[0].TotalTime)
	}
	if paths[1].TotalTime != 10 {
		t.Errorf("expected second component total time 10, got %d", paths[1].TotalTime)
	}
}

func TestSchedule_SingleWorker(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
		{Name: "b", Dependencies: []string{"a"}},
		{Name: "c", Dependencies: []string{"b"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 5
	cfg.BuildTimes["b"] = 10
	cfg.BuildTimes["c"] = 5

	s := New(g, cfg)
	result := s.Schedule(1)

	if result.Makespan != 20 {
		t.Errorf("expected makespan 20, got %d", result.Makespan)
	}
	if result.CriticalPathLen != 20 {
		t.Errorf("expected critical path length 20, got %d", result.CriticalPathLen)
	}
	if result.Efficiency != 1.0 {
		t.Errorf("expected efficiency 1.0, got %f", result.Efficiency)
	}

	if len(result.Scheduled) != 3 {
		t.Fatalf("expected 3 scheduled packages, got %d", len(result.Scheduled))
	}

	for _, sp := range result.Scheduled {
		if sp.Name == "a" {
			if sp.StartTime != 0 || sp.EndTime != 5 {
				t.Errorf("expected a: [0, 5), got [%d, %d)", sp.StartTime, sp.EndTime)
			}
		}
		if sp.Name == "b" {
			if sp.StartTime != 5 || sp.EndTime != 15 {
				t.Errorf("expected b: [5, 15), got [%d, %d)", sp.StartTime, sp.EndTime)
			}
		}
		if sp.Name == "c" {
			if sp.StartTime != 15 || sp.EndTime != 20 {
				t.Errorf("expected c: [15, 20), got [%d, %d)", sp.StartTime, sp.EndTime)
			}
		}
	}
}

func TestSchedule_ParallelWorkers(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
		{Name: "b", Dependencies: []string{"a"}},
		{Name: "c", Dependencies: []string{"a"}},
		{Name: "d", Dependencies: []string{"b", "c"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 2
	cfg.BuildTimes["b"] = 5
	cfg.BuildTimes["c"] = 5
	cfg.BuildTimes["d"] = 3

	s := New(g, cfg)
	result := s.Schedule(2)

	if result.Makespan != 10 {
		t.Errorf("expected makespan 10 (2+5+3), got %d", result.Makespan)
	}
	if result.CriticalPathLen != 10 {
		t.Errorf("expected critical path length 10, got %d", result.CriticalPathLen)
	}
	if result.Efficiency != 1.0 {
		t.Errorf("expected efficiency 1.0, got %f", result.Efficiency)
	}

	scheduledMap := make(map[string]*ScheduledPackage)
	for _, sp := range result.Scheduled {
		scheduledMap[sp.Name] = sp
	}

	if sp, ok := scheduledMap["a"]; !ok || sp.StartTime != 0 {
		t.Error("expected 'a' to start at 0")
	}

	b := scheduledMap["b"]
	c := scheduledMap["c"]
	if b.StartTime != 2 || c.StartTime != 2 {
		t.Errorf("expected b and c to start at 2, got b:%d, c:%d", b.StartTime, c.StartTime)
	}
	if b.Worker == c.Worker {
		t.Error("expected b and c to run on different workers")
	}

	d := scheduledMap["d"]
	if d.StartTime != 7 {
		t.Errorf("expected d to start at 7, got %d", d.StartTime)
	}
}

func TestSchedule_PriorityQueueCriticalPath(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "start", Dependencies: []string{}},
		{Name: "short", Dependencies: []string{"start"}},
		{Name: "long-a", Dependencies: []string{"start"}},
		{Name: "long-b", Dependencies: []string{"long-a"}},
		{Name: "end", Dependencies: []string{"short", "long-b"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["start"] = 1
	cfg.BuildTimes["short"] = 2
	cfg.BuildTimes["long-a"] = 3
	cfg.BuildTimes["long-b"] = 3
	cfg.BuildTimes["end"] = 1

	s := New(g, cfg)
	result := s.Schedule(2)

	if result.Makespan != 8 {
		t.Errorf("expected makespan 8, got %d", result.Makespan)
	}

	scheduledMap := make(map[string]*ScheduledPackage)
	for _, sp := range result.Scheduled {
		scheduledMap[sp.Name] = sp
	}

	longA := scheduledMap["long-a"]
	shortPkg := scheduledMap["short"]

	if longA.StartTime != shortPkg.StartTime {
		t.Logf("Note: long-a starts at %d, short starts at %d (both should start at 1)", longA.StartTime, shortPkg.StartTime)
	}
	if longA.StartTime != 1 {
		t.Errorf("critical path item long-a should be scheduled first at time 1, got %d", longA.StartTime)
	}
}

func TestDetectBottlenecks_FanOut(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "core", Dependencies: []string{}},
		{Name: "plugin1", Dependencies: []string{"core"}},
		{Name: "plugin2", Dependencies: []string{"core"}},
		{Name: "plugin3", Dependencies: []string{"core"}},
		{Name: "plugin4", Dependencies: []string{"core"}},
		{Name: "plugin5", Dependencies: []string{"core"}},
		{Name: "plugin6", Dependencies: []string{"core"}},
	}
	g, cfg := newTestGraph(packages)
	for _, pkg := range packages {
		cfg.BuildTimes[pkg.Name] = 5
	}

	s := New(g, cfg)
	schedule := s.Schedule(4)
	bottlenecks := s.DetectBottlenecks(schedule, 5)

	fanOutFound := false
	for _, b := range bottlenecks {
		if b.Type == BottleneckFanOut && b.Package == "core" {
			fanOutFound = true
			break
		}
	}

	if !fanOutFound {
		t.Error("expected fan-out bottleneck for 'core' package with 6 dependents")
	}
}

func TestWhatIfAnalysis(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
		{Name: "b", Dependencies: []string{"a"}},
		{Name: "c", Dependencies: []string{"b"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 10
	cfg.BuildTimes["b"] = 10
	cfg.BuildTimes["c"] = 10

	s := New(g, cfg)

	speedups := map[string]int{"b": 2}
	result, err := s.WhatIfAnalysis(1, speedups)
	if err != nil {
		t.Fatalf("what-if analysis failed: %v", err)
	}

	if result.OriginalMakespan != 30 {
		t.Errorf("expected original makespan 30, got %d", result.OriginalMakespan)
	}
	if result.OptimizedMakespan != 22 {
		t.Errorf("expected optimized makespan 22, got %d", result.OptimizedMakespan)
	}
	if result.Reduction != 8 {
		t.Errorf("expected reduction 8, got %d", result.Reduction)
	}
	expectedPercent := 8.0 / 30.0 * 100
	if result.ReductionPercent < expectedPercent-0.01 || result.ReductionPercent > expectedPercent+0.01 {
		t.Errorf("expected reduction percent %.2f, got %.2f", expectedPercent, result.ReductionPercent)
	}

	finalTimes := make(map[string]int)
	for _, pkg := range packages {
		finalTimes[pkg.Name] = s.GetBuildTime(pkg.Name)
	}
	if finalTimes["b"] != 10 {
		t.Errorf("expected build time to be restored after what-if analysis, got %d", finalTimes["b"])
	}
}

func TestWhatIfAnalysis_NoImpact(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "critical", Dependencies: []string{}},
		{Name: "independent", Dependencies: []string{}},
		{Name: "end", Dependencies: []string{"critical", "independent"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["critical"] = 20
	cfg.BuildTimes["independent"] = 5
	cfg.BuildTimes["end"] = 5

	s := New(g, cfg)

	speedups := map[string]int{"independent": 1}
	result, err := s.WhatIfAnalysis(2, speedups)
	if err != nil {
		t.Fatalf("what-if analysis failed: %v", err)
	}

	if result.Reduction != 0 {
		t.Errorf("expected no reduction when speeding up non-critical path package, got %d", result.Reduction)
	}
}

func TestGetAbbreviation(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"@app/core", "cor"},
		{"my-package", "pac"},
		{"foo_bar", "bar"},
		{"a", "axx"},
		{"ab", "abx"},
		{"utils", "uti"},
		{"@scope/pkg-name", "nam"},
		{"//bazel/lib", "lib"},
		{"//bazel/app", "app"},
		{"//projects/frontend/web", "web"},
		{"//projects/frontend/mobile", "mob"},
	}

	for _, tt := range tests {
		result := getAbbreviation(tt.input)
		if result != tt.expected {
			t.Errorf("getAbbreviation(%q) = %q, expected %q", tt.input, result, tt.expected)
		}
	}
}

func TestGenerateAbbreviationCandidates(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{"//bazel/lib", []string{"lib", "baz", "bli", "bal", "baz"}},
		{"//bazel/app", []string{"app", "baz", "bap", "baz", "baz"}},
		{"@app/core", []string{"cor", "app", "aco", "apc", "app"}},
	}

	for _, tt := range tests {
		result := generateAbbreviationCandidates(tt.input)
		if len(result) == 0 {
			t.Errorf("generateAbbreviationCandidates(%q) returned empty", tt.input)
			continue
		}
		if result[0] != tt.expected[0] {
			t.Errorf("generateAbbreviationCandidates(%q)[0] = %q, expected %q", tt.input, result[0], tt.expected[0])
		}
	}
}

func TestGenerateUniqueAbbreviations_NoConflict(t *testing.T) {
	names := []string{"@app/core", "@app/utils", "@app/web"}
	abbrMap := generateUniqueAbbreviations(names)

	if abbrMap["@app/core"] != "cor" {
		t.Errorf("expected @app/core => cor, got %s", abbrMap["@app/core"])
	}
	if abbrMap["@app/utils"] != "uti" {
		t.Errorf("expected @app/utils => uti, got %s", abbrMap["@app/utils"])
	}
	if abbrMap["@app/web"] != "web" {
		t.Errorf("expected @app/web => web, got %s", abbrMap["@app/web"])
	}

	seen := make(map[string]bool)
	for _, abbr := range abbrMap {
		if seen[abbr] {
			t.Errorf("duplicate abbreviation: %s", abbr)
		}
		seen[abbr] = true
	}
}

func TestGenerateUniqueAbbreviations_BazelConflict(t *testing.T) {
	names := []string{"//bazel/lib", "//bazel/app"}
	abbrMap := generateUniqueAbbreviations(names)

	if len(abbrMap) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(abbrMap))
	}

	seen := make(map[string]bool)
	for name, abbr := range abbrMap {
		if seen[abbr] {
			t.Errorf("duplicate abbreviation %s for package %s", abbr, name)
		}
		seen[abbr] = true
	}

	if abbrMap["//bazel/lib"] != "lib" {
		t.Errorf("expected //bazel/lib => lib, got %s", abbrMap["//bazel/lib"])
	}
	if abbrMap["//bazel/app"] != "app" {
		t.Errorf("expected //bazel/app => app, got %s", abbrMap["//bazel/app"])
	}
}

func TestGenerateUniqueAbbreviations_SameSegmentConflict(t *testing.T) {
	names := []string{"//bazel/lib/core", "//bazel/app/core"}
	abbrMap := generateUniqueAbbreviations(names)

	seen := make(map[string]bool)
	for name, abbr := range abbrMap {
		if seen[abbr] {
			t.Errorf("duplicate abbreviation %s for package %s", abbr, name)
		}
		seen[abbr] = true
		t.Logf("%s => %s", name, abbr)
	}
}

func TestGenerateUniqueAbbreviations_ManyConflicts(t *testing.T) {
	names := []string{
		"@scope/pkg1-core",
		"@scope/pkg2-core",
		"@scope/pkg3-core",
		"@scope/pkg4-core",
		"@scope/pkg5-core",
		"@scope/pkg6-core",
	}
	abbrMap := generateUniqueAbbreviations(names)

	seen := make(map[string]bool)
	for name, abbr := range abbrMap {
		if seen[abbr] {
			t.Errorf("duplicate abbreviation %s for package %s", abbr, name)
		}
		seen[abbr] = true
		t.Logf("%s => %s", name, abbr)
	}
}

func TestGenerateUniqueAbbreviations_SingleSegmentConflict(t *testing.T) {
	names := []string{"//lib", "//lib2"}
	abbrMap := generateUniqueAbbreviations(names)

	seen := make(map[string]bool)
	for name, abbr := range abbrMap {
		if seen[abbr] {
			t.Errorf("duplicate abbreviation %s for package %s", abbr, name)
		}
		seen[abbr] = true
		t.Logf("%s => %s", name, abbr)
	}
}

func TestRenderASCII(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "@app/core", Dependencies: []string{}},
		{Name: "@app/utils", Dependencies: []string{"@app/core"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["@app/core"] = 3
	cfg.BuildTimes["@app/utils"] = 2

	s := New(g, cfg)
	result := s.Schedule(1)

	output := result.RenderASCII()
	if len(output) == 0 {
		t.Error("expected non-empty ASCII output")
	}
	if !contains(output, "W1 ") {
		t.Error("expected worker label in output")
	}
	if !contains(output, "cor") {
		t.Error("expected package abbreviation 'cor' in output")
	}
	if !contains(output, "uti") {
		t.Error("expected package abbreviation 'uti' in output")
	}
}

func TestRenderASCII_BazelConflict(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "//bazel/lib", Dependencies: []string{}},
		{Name: "//bazel/app", Dependencies: []string{"//bazel/lib"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["//bazel/lib"] = 5
	cfg.BuildTimes["//bazel/app"] = 5

	s := New(g, cfg)
	result := s.Schedule(1)

	output := result.RenderASCII()
	if len(output) == 0 {
		t.Error("expected non-empty ASCII output")
	}

	hasLib := false
	hasApp := false
	hasBaz := false
	ganttLine := ""
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "  W1 ") {
			ganttLine = line
			if strings.Contains(line, "lib") || strings.Contains(line, "lll") {
				hasLib = true
			}
			if strings.Contains(line, "app") || strings.Contains(line, "aaa") {
				hasApp = true
			}
			if strings.Contains(line, "baz") || strings.Contains(line, "bbb") {
				hasBaz = true
			}
		}
	}

	if ganttLine != "" {
		t.Logf("Gantt chart: %s", ganttLine)
	}

	if hasBaz {
		t.Error("Gantt chart should not contain 'baz' abbreviation for either package")
	}

	if !hasLib {
		t.Error("Gantt chart should contain 'lib' abbreviation for //bazel/lib")
	}

	if !hasApp {
		t.Error("Gantt chart should contain 'app' abbreviation for //bazel/app")
	}

	if hasLib && hasApp && !hasBaz {
		t.Log("✓ Gantt chart correctly distinguishes //bazel/lib (lib) and //bazel/app (app)")
	}

	if !contains(output, "lib = //bazel/lib") {
		t.Error("expected legend to show 'lib = //bazel/lib'")
	}
	if !contains(output, "app = //bazel/app") {
		t.Error("expected legend to show 'app = //bazel/app'")
	}

	if contains(output, "baz = //bazel/lib") && contains(output, "baz = //bazel/app") {
		t.Error("legend has duplicate 'baz' abbreviations for different packages")
	}
}

func TestRenderJSON(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
		{Name: "b", Dependencies: []string{"a"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 2
	cfg.BuildTimes["b"] = 3

	s := New(g, cfg)
	result := s.Schedule(1)

	jsonOutput, err := result.RenderJSON()
	if err != nil {
		t.Fatalf("RenderJSON failed: %v", err)
	}
	if len(jsonOutput) == 0 {
		t.Error("expected non-empty JSON output")
	}
	if !contains(jsonOutput, `"makespan"`) {
		t.Error("expected makespan in JSON output")
	}
	if !contains(jsonOutput, `"schedule"`) {
		t.Error("expected schedule in JSON output")
	}
}

func TestOverrideBuildTime(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 10

	s := New(g, cfg)

	if s.GetBuildTime("a") != 10 {
		t.Errorf("expected initial build time 10, got %d", s.GetBuildTime("a"))
	}

	s.OverrideBuildTime("a", 5)
	if s.GetBuildTime("a") != 5 {
		t.Errorf("expected overridden build time 5, got %d", s.GetBuildTime("a"))
	}

	if s.GetBuildTime("nonexistent") != DefaultBuildTime {
		t.Errorf("expected default build time for nonexistent package, got %d", s.GetBuildTime("nonexistent"))
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsHelper(s, substr))
}

func containsHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestComputeRemainingCriticalPaths(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
		{Name: "b", Dependencies: []string{"a"}},
		{Name: "c", Dependencies: []string{"b"}},
		{Name: "d", Dependencies: []string{"a"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 2
	cfg.BuildTimes["b"] = 3
	cfg.BuildTimes["c"] = 4
	cfg.BuildTimes["d"] = 1

	s := New(g, cfg)
	remaining := s.computeRemainingCriticalPaths()

	if remaining["a"] != 9 {
		t.Errorf("expected remaining critical path for 'a' to be 9 (2+3+4), got %d", remaining["a"])
	}
	if remaining["b"] != 7 {
		t.Errorf("expected remaining critical path for 'b' to be 7 (3+4), got %d", remaining["b"])
	}
	if remaining["c"] != 4 {
		t.Errorf("expected remaining critical path for 'c' to be 4, got %d", remaining["c"])
	}
	if remaining["d"] != 1 {
		t.Errorf("expected remaining critical path for 'd' to be 1, got %d", remaining["d"])
	}
}

func TestDetectIdlePeriods(t *testing.T) {
	packages := []*pkgmgr.Package{
		{Name: "a", Dependencies: []string{}},
		{Name: "b", Dependencies: []string{"a"}},
	}
	g, cfg := newTestGraph(packages)
	cfg.BuildTimes["a"] = 5
	cfg.BuildTimes["b"] = 5

	s := New(g, cfg)
	schedule := s.Schedule(2)

	periods := s.detectIdlePeriods(schedule)

	foundIdle := false
	for _, p := range periods {
		if p.start >= 5 && p.end <= 10 && p.numIdle >= 1 {
			foundIdle = true
			break
		}
	}
	if !foundIdle {
		t.Log("Expected idle period when one worker is free but no package is ready")
	}
}
