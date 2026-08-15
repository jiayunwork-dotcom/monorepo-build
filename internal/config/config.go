package config

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Packages      PackagesConfig    `yaml:"packages"`
	Build         BuildConfig       `yaml:"build"`
	Cache         CacheConfig       `yaml:"cache"`
	ImplicitDeps  []ImplicitDep     `yaml:"implicit_dependencies"`
	GlobalFiles   []GlobalFile      `yaml:"global_files"`
	BuildCommands CommandConfig     `yaml:"build_commands"`
	TestCommands  CommandConfig     `yaml:"test_commands"`
	CleanCommands CommandConfig     `yaml:"clean_commands"`
	Plugins       PluginsConfig     `yaml:"plugins"`
	BuildTimes    map[string]int    `yaml:"build_times"`
}

type HookPolicy string

const (
	HookPolicyFirstSkip HookPolicy = "first-skip"
	HookPolicyAllAgree  HookPolicy = "all-agree"
	HookPolicyMajority  HookPolicy = "majority"
)

type PluginsConfig struct {
	Paths     []string            `yaml:"paths"`
	Configs   []PluginConfigEntry `yaml:"configs"`
	HookPolicy HookPolicy          `yaml:"hook_policy"`
}

type PluginConfigEntry struct {
	Name    string        `yaml:"name"`
	Enabled bool          `yaml:"enabled"`
	Timeout time.Duration `yaml:"timeout"`
}

type PluginManagerConfig struct {
	Paths      []string
	PluginCfgs []PluginManagerConfigEntry
	HookPolicy  HookPolicy
}

type PluginManagerConfigEntry struct {
	Name    string
	Enabled bool
	Timeout time.Duration
}

func (c *PluginsConfig) ToPluginManagerConfig() *PluginManagerConfig {
	cfgs := make([]PluginManagerConfigEntry, len(c.Configs))
	for i, cfg := range c.Configs {
		cfgs[i] = PluginManagerConfigEntry{
			Name:    cfg.Name,
			Enabled: cfg.Enabled,
			Timeout: cfg.Timeout,
		}
	}
	hookPolicy := c.HookPolicy
	if hookPolicy == "" {
		hookPolicy = HookPolicyFirstSkip
	}
	return &PluginManagerConfig{
		Paths:      c.Paths,
		PluginCfgs: cfgs,
		HookPolicy:  hookPolicy,
	}
}

type PackagesConfig struct {
	Discover []string `yaml:"discover"`
	Exclude  []string `yaml:"exclude"`
}

type BuildConfig struct {
	MaxConcurrency   int    `yaml:"max_concurrency"`
	PropagationDepth int    `yaml:"propagation_depth"`
	RootFileStrategy string `yaml:"root_file_strategy"`
	RootFilePackages []string `yaml:"root_file_packages"`
}

type CacheConfig struct {
	LocalPath string      `yaml:"local_path"`
	Remote    RemoteCache `yaml:"remote"`
	MaxSize   string      `yaml:"max_size"`
	EnvVars   []string    `yaml:"env_vars"`
}

type RemoteCache struct {
	Endpoint  string        `yaml:"endpoint"`
	Bucket    string        `yaml:"bucket"`
	Prefix    string        `yaml:"prefix"`
	AccessKey string        `yaml:"access_key"`
	SecretKey string        `yaml:"secret_key"`
	Region    string        `yaml:"region"`
	Timeout   time.Duration `yaml:"timeout"`
}

type ImplicitDep struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

type GlobalFile struct {
	File    string   `yaml:"file"`
	Affects []string `yaml:"affects"`
}

type CommandConfig struct {
	Default   string            `yaml:"default"`
	Overrides map[string]string `yaml:"overrides"`
}

func DefaultConfig() *Config {
	return &Config{
		Packages: PackagesConfig{
			Discover: []string{},
			Exclude:  []string{},
		},
		Build: BuildConfig{
			MaxConcurrency:   0,
			PropagationDepth: 0,
			RootFileStrategy: "affect_all",
			RootFilePackages: []string{},
		},
		Cache: CacheConfig{
			LocalPath: ".monorepo-cache",
			Remote: RemoteCache{
				Timeout: 30 * time.Second,
			},
			MaxSize: "5GB",
			EnvVars: []string{},
		},
		BuildCommands: CommandConfig{
			Default:   "",
			Overrides: make(map[string]string),
		},
		TestCommands: CommandConfig{
			Default:   "",
			Overrides: make(map[string]string),
		},
		CleanCommands: CommandConfig{
			Default:   "",
			Overrides: make(map[string]string),
		},
		Plugins: PluginsConfig{
			Paths:     []string{},
			Configs:   []PluginConfigEntry{},
			HookPolicy: HookPolicyFirstSkip,
		},
		BuildTimes: make(map[string]int),
	}
}

func Load(path string) (*Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.expandEnvVars()
	return cfg, nil
}

func (c *Config) expandEnvVars() {
	c.Cache.Remote.AccessKey = expandEnv(c.Cache.Remote.AccessKey)
	c.Cache.Remote.SecretKey = expandEnv(c.Cache.Remote.SecretKey)
	c.Cache.Remote.Endpoint = expandEnv(c.Cache.Remote.Endpoint)
	c.Cache.Remote.Bucket = expandEnv(c.Cache.Remote.Bucket)
}

func expandEnv(s string) string {
	if strings.HasPrefix(s, "${") && strings.HasSuffix(s, "}") {
		return os.Getenv(s[2 : len(s)-1])
	}
	return s
}

func (c *Config) GetBuildCmd(pkgName, pkgPath string) string {
	if cmd, ok := c.BuildCommands.Overrides[pkgName]; ok {
		return cmd
	}
	if cmd, ok := c.BuildCommands.Overrides[pkgPath]; ok {
		return cmd
	}
	return c.BuildCommands.Default
}

func (c *Config) GetTestCmd(pkgName, pkgPath string) string {
	if cmd, ok := c.TestCommands.Overrides[pkgName]; ok {
		return cmd
	}
	if cmd, ok := c.TestCommands.Overrides[pkgPath]; ok {
		return cmd
	}
	return c.TestCommands.Default
}

func (c *Config) GetCleanCmd(pkgName, pkgPath string) string {
	if cmd, ok := c.CleanCommands.Overrides[pkgName]; ok {
		return cmd
	}
	if cmd, ok := c.CleanCommands.Overrides[pkgPath]; ok {
		return cmd
	}
	return c.CleanCommands.Default
}

func (c *Config) GetBuildTime(pkgName string) int {
	if t, ok := c.BuildTimes[pkgName]; ok {
		return t
	}
	return 10
}

func (c *Config) MaxCacheSizeBytes() int64 {
	s := c.Cache.MaxSize
	if s == "" {
		return 5 * 1024 * 1024 * 1024
	}
	s = strings.ToUpper(s)
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "GB"):
		mult = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "GB")
	case strings.HasSuffix(s, "MB"):
		mult = 1024
		s = strings.TrimSuffix(s, "MB")
	case strings.HasSuffix(s, "KB"):
		mult = 1024
		s = strings.TrimSuffix(s, "KB")
	case strings.HasSuffix(s, "B"):
		s = strings.TrimSuffix(s, "B")
	}
	var val int64
	fmt.Sscanf(s, "%d", &val)
	return val * mult
}

func ComputeHash(rootDir, pkgPath string, envVars []string) (string, error) {
	h := sha256.New()
	fullPath := filepath.Join(rootDir, pkgPath)
	err := filepath.Walk(fullPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			name := info.Name()
			if name == ".git" || name == "node_modules" || name == "dist" || name == "build" || name == "target" || name == ".monorepo-cache" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(fullPath, path)
		if err != nil {
			return nil
		}
		h.Write([]byte(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		h.Write(data)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hash files: %w", err)
	}
	for _, ev := range envVars {
		h.Write([]byte(ev))
		h.Write([]byte(os.Getenv(ev)))
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
