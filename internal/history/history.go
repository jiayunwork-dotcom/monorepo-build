package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/builder"
)

const (
	MaxHistoryRecords = 100
	HistoryFileName   = "build-history.json"
)

type BuildStatus string

const (
	StatusSuccess BuildStatus = "success"
	StatusFailed  BuildStatus = "failed"
	StatusSkipped BuildStatus = "skipped"
	StatusCached  BuildStatus = "cached"
)

type PackageBuildRecord struct {
	Name     string      `json:"name"`
	Duration int         `json:"duration"`
	Status   BuildStatus `json:"status"`
}

type BuildHistoryRecord struct {
	Timestamp  int64                  `json:"timestamp"`
	CommitHash string                 `json:"commit_hash"`
	Packages   []PackageBuildRecord   `json:"packages"`
}

type HistoryManager struct {
	cacheDir string
	mu       sync.Mutex
}

func New(cacheDir string) *HistoryManager {
	return &HistoryManager{
		cacheDir: cacheDir,
	}
}

func (h *HistoryManager) historyFilePath() string {
	return filepath.Join(h.cacheDir, HistoryFileName)
}

func (h *HistoryManager) loadHistory() ([]BuildHistoryRecord, error) {
	path := h.historyFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []BuildHistoryRecord{}, nil
		}
		return nil, fmt.Errorf("read history: %w", err)
	}

	var records []BuildHistoryRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("parse history: %w", err)
	}

	return records, nil
}

func (h *HistoryManager) saveHistory(records []BuildHistoryRecord) error {
	path := h.historyFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create cache dir: %w", err)
	}

	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal history: %w", err)
	}

	return os.WriteFile(path, data, 0644)
}

func (h *HistoryManager) AddRecord(commitHash string, buildResults []*builder.BuildResult) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	records, err := h.loadHistory()
	if err != nil {
		records = []BuildHistoryRecord{}
	}

	pkgRecords := make([]PackageBuildRecord, 0, len(buildResults))
	for _, r := range buildResults {
		if r == nil {
			continue
		}
		status := toHistoryStatus(r.Status)
		duration := 0
		if r.Duration > 0 {
			duration = int(r.Duration.Seconds())
		}
		pkgRecords = append(pkgRecords, PackageBuildRecord{
			Name:     r.Package,
			Duration: duration,
			Status:   status,
		})
	}

	newRecord := BuildHistoryRecord{
		Timestamp:  time.Now().Unix(),
		CommitHash: commitHash,
		Packages:   pkgRecords,
	}

	records = append([]BuildHistoryRecord{newRecord}, records...)

	if len(records) > MaxHistoryRecords {
		records = records[:MaxHistoryRecords]
	}

	return h.saveHistory(records)
}

func toHistoryStatus(status builder.Status) BuildStatus {
	switch status {
	case builder.StatusSuccess:
		return StatusSuccess
	case builder.StatusFailed:
		return StatusFailed
	case builder.StatusSkipped:
		return StatusSkipped
	case builder.StatusCached:
		return StatusCached
	default:
		return StatusFailed
	}
}

func (h *HistoryManager) GetMedianBuildTime(pkgName string, recentCount int) (int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	records, err := h.loadHistory()
	if err != nil {
		return 0, false
	}

	var durations []int
	count := 0
	for _, record := range records {
		if count >= recentCount {
			break
		}
		for _, pkg := range record.Packages {
			if pkg.Name == pkgName && pkg.Status == StatusSuccess {
				durations = append(durations, pkg.Duration)
				count++
				break
			}
		}
	}

	if len(durations) == 0 {
		return 0, false
	}

	sort.Ints(durations)
	n := len(durations)
	var median int
	if n%2 == 0 {
		median = durations[n/2]
	} else {
		median = durations[n/2]
	}

	return median, true
}

func (h *HistoryManager) GetAllBuildTimes(recentCount int) map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()

	records, err := h.loadHistory()
	if err != nil {
		return make(map[string]int)
	}

	pkgDurations := make(map[string][]int)
	countMap := make(map[string]int)

	for _, record := range records {
		for _, pkg := range record.Packages {
			if pkg.Status == StatusSuccess {
				if countMap[pkg.Name] < recentCount {
					pkgDurations[pkg.Name] = append(pkgDurations[pkg.Name], pkg.Duration)
					countMap[pkg.Name]++
				}
			}
		}
	}

	result := make(map[string]int)
	for name, durations := range pkgDurations {
		sort.Ints(durations)
		n := len(durations)
		if n == 0 {
			continue
		}
		var median int
		if n%2 == 0 {
			median = (durations[n/2-1] + durations[n/2]) / 2
		} else {
			median = durations[n/2]
		}
		result[name] = median
	}

	return result
}
