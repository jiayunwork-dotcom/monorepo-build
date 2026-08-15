package config

import "testing"

func TestMaxCacheSizeBytes_Megabytes(t *testing.T) {
	c := &Config{Cache: CacheConfig{MaxSize: "10MB"}}
	got := c.MaxCacheSizeBytes()
	want := int64(10 * 1024 * 1024)
	if got != want {
		t.Fatalf("MaxCacheSizeBytes(10MB)=%d, want %d", got, want)
	}
}
