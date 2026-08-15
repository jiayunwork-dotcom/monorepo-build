package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGetMedianBuildTime_EvenCount(t *testing.T) {
	dir := t.TempDir()
	records := []BuildHistoryRecord{
		{Packages: []PackageBuildRecord{{Name: "pkg", Duration: 10, Status: StatusSuccess}}},
		{Packages: []PackageBuildRecord{{Name: "pkg", Duration: 30, Status: StatusSuccess}}},
	}
	data, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, HistoryFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := New(dir).GetMedianBuildTime("pkg", 10)
	if !ok {
		t.Fatal("GetMedianBuildTime ok=false")
	}
	if got != 20 {
		t.Fatalf("median of 10 and 30 = %d, want 20", got)
	}
}
