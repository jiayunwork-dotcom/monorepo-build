package scheduler

import "testing"

func TestCompareSchedules_SameMakespanNotFaster(t *testing.T) {
	a := &SavedSchedule{Makespan: 40}
	b := &SavedSchedule{Makespan: 40}
	got := CompareSchedules(a, b)
	if got.IsFaster {
		t.Fatal("same makespan IsFaster=true, want false")
	}
}
