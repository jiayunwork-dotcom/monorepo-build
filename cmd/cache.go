package cmd

import (
	"flag"
	"fmt"

	"github.com/monorepo-build/monorepo-build/internal/cache"
	"github.com/monorepo-build/monorepo-build/internal/config"
)

var cacheCmd = &Command{
	Name:  "cache",
	Usage: "monorepo-build cache <subcommand>",
	Short: "Manage build cache",
}

var cacheSubcommands = map[string]*Command{
	"clean": {
		Name:  "clean",
		Usage: "monorepo-build cache clean",
		Short: "Clean all local cache entries",
		Run:   runCacheClean,
	},
	"status": {
		Name:  "status",
		Usage: "monorepo-build cache status",
		Short: "Show cache status and statistics",
		Run:   runCacheStatus,
	},
}

func init() {
	cacheCmd.Subcommands = cacheSubcommands
	cacheCmd.Flags = flag.NewFlagSet("cache", flag.ContinueOnError)
}

func runCacheClean(args []string) error {
	rootDir := getRootDir()
	cfgPath := resolveConfigPath(rootDir)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	c := cache.New(rootDir, cfg.Cache)
	if err := c.Clean(); err != nil {
		return fmt.Errorf("clean cache: %w", err)
	}

	fmt.Println("  Cache cleaned successfully.")
	return nil
}

func runCacheStatus(args []string) error {
	rootDir := getRootDir()
	cfgPath := resolveConfigPath(rootDir)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	c := cache.New(rootDir, cfg.Cache)
	status, err := c.Status()
	if err != nil {
		return fmt.Errorf("cache status: %w", err)
	}

	fmt.Println("\n  Build Cache Status")
	fmt.Println("  ════════════════════════════════════════")
	fmt.Printf("  Local path: %s\n", status["local_path"])
	fmt.Printf("  Initialized: %v\n", status["initialized"])
	if initialized, ok := status["initialized"].(bool); ok && initialized {
		if size, ok := status["total_size"].(int64); ok {
			fmt.Printf("  Total size: %s\n", formatBytes(size))
		}
		if count, ok := status["entry_count"].(int); ok {
			fmt.Printf("  Cached entries: %d\n", count)
		}
		if maxSize := cfg.MaxCacheSizeBytes(); maxSize > 0 {
			fmt.Printf("  Max size: %s\n", formatBytes(maxSize))
		}
	}

	if remote, ok := status["remote"].(map[string]interface{}); ok {
		fmt.Println("\n  Remote Cache:")
		fmt.Printf("    Endpoint: %s\n", remote["endpoint"])
		fmt.Printf("    Bucket: %s\n", remote["bucket"])
	} else if cfg.Cache.Remote.Endpoint != "" {
		fmt.Println("\n  Remote Cache:")
		fmt.Printf("    Endpoint: %s (not connected)\n", cfg.Cache.Remote.Endpoint)
		fmt.Printf("    Bucket: %s\n", cfg.Cache.Remote.Bucket)
	}

	fmt.Println()
	return nil
}

func formatBytes(b int64) string {
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
	)
	switch {
	case b >= GB:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(GB))
	case b >= MB:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(MB))
	case b >= KB:
		return fmt.Sprintf("%.2f KB", float64(b)/float64(KB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
