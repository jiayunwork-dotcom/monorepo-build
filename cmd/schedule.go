package cmd

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/monorepo-build/monorepo-build/internal/analyzer"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/history"
	"github.com/monorepo-build/monorepo-build/internal/scheduler"
)

var scheduleCmd = &Command{
	Name:  "schedule",
	Usage: "monorepo-build schedule [--workers N] [--format text|json] [--speedup pkg:time,...] [--fanout-threshold N]",
	Short: "Analyze and optimize build scheduling for monorepo packages",
}

var scheduleFlags struct {
	workers         int
	format          string
	speedup         string
	fanoutThreshold int
	noBottlenecks   bool
	useHistory      bool
	save            string
	compare         string
}

func init() {
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	fs.IntVar(&scheduleFlags.workers, "workers", 4, "number of parallel workers")
	fs.StringVar(&scheduleFlags.format, "format", "text", "output format: text or json")
	fs.StringVar(&scheduleFlags.speedup, "speedup", "", "what-if speedup analysis: 'pkg:time,pkg2:time2'")
	fs.IntVar(&scheduleFlags.fanoutThreshold, "fanout-threshold", 5, "fan-out threshold for bottleneck detection")
	fs.BoolVar(&scheduleFlags.noBottlenecks, "no-bottlenecks", false, "skip bottleneck detection")
	fs.BoolVar(&scheduleFlags.useHistory, "use-history", false, "use historical build times instead of config")
	fs.StringVar(&scheduleFlags.save, "save", "", "save schedule result to file")
	fs.StringVar(&scheduleFlags.compare, "compare", "", "compare with saved schedule file")
	scheduleCmd.Flags = fs
	scheduleCmd.Run = runSchedule
}

func runSchedule(args []string) error {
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
		fmt.Fprintf(stderr, "\n⚠️  Cyclic dependencies detected:\n")
		for _, cycle := range g.Cycles {
			fmt.Fprintf(stderr, "    %s\n", formatCycle(cycle))
		}
		fmt.Fprintf(stderr, "  Scheduling results may be unreliable.\n\n")
	}

	var sched *scheduler.Scheduler
	if scheduleFlags.useHistory {
		cacheDir := cfg.Cache.LocalPath
		if !filepath.IsAbs(cacheDir) {
			cacheDir = filepath.Join(rootDir, cacheDir)
		}
		historyMgr := history.New(cacheDir)
		historyTimes := historyMgr.GetAllBuildTimes(5)
		if len(historyTimes) == 0 {
			fmt.Fprintf(stderr, "  warning: no valid build history found, falling back to config\n")
			sched = scheduler.New(g, cfg)
		} else {
			sched = scheduler.NewWithHistory(g, cfg, historyTimes)
		}
	} else {
		sched = scheduler.New(g, cfg)
	}

	if scheduleFlags.compare != "" {
		return runCompare(sched, scheduleFlags.compare)
	}

	criticalPaths := sched.CriticalPathAnalysis()

	if scheduleFlags.speedup != "" {
		speedups, err := parseSpeedup(scheduleFlags.speedup)
		if err != nil {
			return err
		}

		whatIfResult, err := sched.WhatIfAnalysis(scheduleFlags.workers, speedups)
		if err != nil {
			return fmt.Errorf("what-if analysis failed: %w", err)
		}

		switch scheduleFlags.format {
		case "json":
			return outputWhatIfJSON(whatIfResult)
		default:
			fmt.Println(whatIfResult.RenderText())
			return nil
		}
	}

	scheduleResult := sched.Schedule(scheduleFlags.workers)

	var bottlenecks []*scheduler.Bottleneck
	if !scheduleFlags.noBottlenecks {
		bottlenecks = sched.DetectBottlenecks(scheduleResult, scheduleFlags.fanoutThreshold)
	}

	if scheduleFlags.save != "" {
		if err := scheduler.SaveSchedule(scheduleResult, criticalPaths, sched.GetBuildTimesSource(), scheduleFlags.save); err != nil {
			return fmt.Errorf("save schedule: %w", err)
		}
		fmt.Printf("  Schedule saved to: %s\n", scheduleFlags.save)
	}

	switch scheduleFlags.format {
	case "json":
		return outputScheduleJSON(criticalPaths, scheduleResult, bottlenecks)
	default:
		return outputScheduleText(criticalPaths, scheduleResult, bottlenecks)
	}
}

func parseSpeedup(speedupStr string) (map[string]int, error) {
	speedups := make(map[string]int)
	parts := strings.Split(speedupStr, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, ":", 2)
		if len(kv) != 2 {
			return nil, fmt.Errorf("invalid speedup format: %s (expected 'pkg:time')", part)
		}
		pkgName := strings.TrimSpace(kv[0])
		timeStr := strings.TrimSpace(kv[1])
		time, err := strconv.Atoi(timeStr)
		if err != nil {
			return nil, fmt.Errorf("invalid build time for %s: %s", pkgName, timeStr)
		}
		if time < 0 {
			return nil, fmt.Errorf("build time cannot be negative: %s=%d", pkgName, time)
		}
		speedups[pkgName] = time
	}
	if len(speedups) == 0 {
		return nil, fmt.Errorf("no valid speedup specifications found")
	}
	return speedups, nil
}

func outputScheduleText(criticalPaths []*scheduler.CriticalPathResult, schedule *scheduler.ScheduleResult, bottlenecks []*scheduler.Bottleneck) error {
	fmt.Println("\n  ────────────────────────────────────────────")
	fmt.Println("  Build Scheduling Analysis")
	fmt.Println("  ────────────────────────────────────────────")

	if len(criticalPaths) > 0 {
		fmt.Println("\n  Critical Path Analysis")
		fmt.Println("  ────────────────────────────────────────────")
		for i, cp := range criticalPaths {
			if i > 0 {
				fmt.Println()
			}
			fmt.Print(cp.RenderText())
		}
	}

	fmt.Print(schedule.RenderASCII())

	if len(bottlenecks) > 0 {
		fmt.Println("\n  Bottleneck Analysis")
		fmt.Println("  ────────────────────────────────────────────")
		for i, b := range bottlenecks {
			if i > 0 {
				fmt.Println()
			}
			fmt.Print(b.RenderText())
		}
		fmt.Println("  ────────────────────────────────────────────")
	}

	fmt.Println()
	return nil
}

func outputScheduleJSON(criticalPaths []*scheduler.CriticalPathResult, schedule *scheduler.ScheduleResult, bottlenecks []*scheduler.Bottleneck) error {
	type jsonCriticalPath struct {
		ComponentID  int            `json:"component_id"`
		Path         []string       `json:"path"`
		TotalTime    int            `json:"total_time"`
		PackageTimes map[string]int `json:"package_times"`
	}

	type jsonBottleneck struct {
		Type         string   `json:"type"`
		Package      string   `json:"package,omitempty"`
		Description  string   `json:"description"`
		Impact       string   `json:"impact"`
		Suggestion   string   `json:"suggestion"`
		AffectedPkgs []string `json:"affected_packages,omitempty"`
	}

	type jsonScheduled struct {
		Name      string `json:"name"`
		StartTime int    `json:"start_time"`
		EndTime   int    `json:"end_time"`
		Worker    int    `json:"worker"`
		BuildTime int    `json:"build_time"`
	}

	type jsonResult struct {
		CriticalPaths  []jsonCriticalPath `json:"critical_paths"`
		Makespan       int                `json:"makespan"`
		CriticalLen    int                `json:"critical_path_length"`
		Efficiency     float64            `json:"efficiency"`
		Workers        int                `json:"workers"`
		Schedule       []jsonScheduled    `json:"schedule"`
		Bottlenecks    []jsonBottleneck   `json:"bottlenecks,omitempty"`
	}

	cpJSON := make([]jsonCriticalPath, len(criticalPaths))
	for i, cp := range criticalPaths {
		cpJSON[i] = jsonCriticalPath{
			ComponentID:  cp.ComponentID,
			Path:         cp.Path,
			TotalTime:    cp.TotalTime,
			PackageTimes: cp.PackageTimes,
		}
	}

	schedJSON := make([]jsonScheduled, len(schedule.Scheduled))
	for i, sp := range schedule.Scheduled {
		schedJSON[i] = jsonScheduled{
			Name:      sp.Name,
			StartTime: sp.StartTime,
			EndTime:   sp.EndTime,
			Worker:    sp.Worker + 1,
			BuildTime: sp.BuildTime,
		}
	}

	bnJSON := make([]jsonBottleneck, len(bottlenecks))
	for i, b := range bottlenecks {
		bnJSON[i] = jsonBottleneck{
			Type:         string(b.Type),
			Package:      b.Package,
			Description:  b.Description,
			Impact:       b.Impact,
			Suggestion:   b.Suggestion,
			AffectedPkgs: b.AffectedPkgs,
		}
	}

	result := jsonResult{
		CriticalPaths: cpJSON,
		Makespan:      schedule.Makespan,
		CriticalLen:   schedule.CriticalPathLen,
		Efficiency:    schedule.Efficiency,
		Workers:       schedule.Workers,
		Schedule:      schedJSON,
		Bottlenecks:   bnJSON,
	}

	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	fmt.Println(string(data))
	return nil
}

func outputWhatIfJSON(result *scheduler.WhatIfResult) error {
	type jsonWhatIf struct {
		OriginalMakespan  int            `json:"original_makespan"`
		OptimizedMakespan int            `json:"optimized_makespan"`
		Reduction         int            `json:"reduction"`
		ReductionPercent  float64        `json:"reduction_percent"`
		OriginalCritical  int            `json:"original_critical_path"`
		OptimizedCritical int            `json:"optimized_critical_path"`
		Speedups          map[string]int `json:"speedups"`
	}

	wi := jsonWhatIf{
		OriginalMakespan:  result.OriginalMakespan,
		OptimizedMakespan: result.OptimizedMakespan,
		Reduction:         result.Reduction,
		ReductionPercent:  result.ReductionPercent,
		OriginalCritical:  result.OriginalCritical,
		OptimizedCritical: result.OptimizedCritical,
		Speedups:          result.Speedups,
	}

	data, err := json.MarshalIndent(wi, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	fmt.Println(string(data))
	return nil
}

func runCompare(sched *scheduler.Scheduler, comparePath string) error {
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

	original, err := scheduler.LoadSchedule(comparePath)
	if err != nil {
		return fmt.Errorf("load saved schedule: %w", err)
	}

	validationErrs := scheduler.ValidateSchedule(original, g)
	if len(validationErrs) > 0 {
		fmt.Fprintf(os.Stderr, "\n  ❌ Saved schedule validation failed:\n")
		for _, e := range validationErrs {
			fmt.Fprintf(os.Stderr, "    - %v\n", e)
		}
		os.Exit(1)
	}

	criticalPaths := sched.CriticalPathAnalysis()
	newSchedule := sched.Schedule(scheduleFlags.workers)

	tmpPath := comparePath + ".tmp.json"
	if err := scheduler.SaveSchedule(newSchedule, criticalPaths, sched.GetBuildTimesSource(), tmpPath); err != nil {
		return fmt.Errorf("save temp schedule: %w", err)
	}
	defer os.Remove(tmpPath)

	newSaved, err := scheduler.LoadSchedule(tmpPath)
	if err != nil {
		return fmt.Errorf("load temp schedule: %w", err)
	}

	compareResult := scheduler.CompareSchedules(original, newSaved)
	fmt.Println(compareResult.RenderText())

	return nil
}

var stderr = os.Stderr
