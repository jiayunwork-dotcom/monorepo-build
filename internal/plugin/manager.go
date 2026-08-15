package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/config"
)

type HookPolicy = config.HookPolicy

const (
	HookPolicyFirstSkip = config.HookPolicyFirstSkip
	HookPolicyAllAgree  = config.HookPolicyAllAgree
	HookPolicyMajority  = config.HookPolicyMajority
)

type Plugin struct {
	Name         string
	Path         string
	Version      string
	Description  string
	Capabilities []CapabilityInfo
	Client       *RPCClient
	Enabled      bool
	Timeout      time.Duration
	Unavailable  bool
	mu           sync.Mutex
}

type Manager struct {
	Plugins        []*Plugin
	Verbose        bool
	DefaultTimeout time.Duration
	HookPolicy     HookPolicy
	rootDir        string
	homeDir        string
}

func NewManager(rootDir string, verbose bool) *Manager {
	homeDir, _ := os.UserHomeDir()
	return &Manager{
		Verbose:        verbose,
		DefaultTimeout: 30 * time.Second,
		rootDir:        rootDir,
		homeDir:        homeDir,
	}
}

func (m *Manager) Discover(cfg *config.PluginManagerConfig) error {
	if cfg != nil {
		m.HookPolicy = cfg.HookPolicy
	}
	if m.HookPolicy == "" {
		m.HookPolicy = HookPolicyFirstSkip
	}

	searchPaths := m.getSearchPaths(cfg)
	seen := make(map[string]bool)

	for _, path := range searchPaths {
		if err := m.scanPath(path, seen, cfg); err != nil {
			if m.Verbose {
				fmt.Fprintf(LogWriter, "[plugin] warning: scanning %s: %v\n", path, err)
			}
		}
	}

	return nil
}

func (m *Manager) getSearchPaths(cfg *config.PluginManagerConfig) []string {
	var paths []string

	if cfg != nil {
		for _, p := range cfg.Paths {
			if !filepath.IsAbs(p) {
				p = filepath.Join(m.rootDir, p)
			}
			paths = append(paths, p)
		}
	}

	if m.homeDir != "" {
		paths = append(paths, filepath.Join(m.homeDir, ".monorepo-build", "plugins"))
	}

	paths = append(paths, filepath.Join(m.rootDir, ".monorepo-build-plugins"))

	return paths
}

func (m *Manager) scanPath(dir string, seen map[string]bool, cfg *config.PluginManagerConfig) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		if !strings.HasPrefix(name, PluginPrefix) {
			continue
		}

		fullPath := filepath.Join(dir, name)

		if seen[fullPath] {
			continue
		}
		seen[fullPath] = true

		info, err := entry.Info()
		if err != nil {
			continue
		}

		if !isExecutable(info) {
			fmt.Fprintf(os.Stderr, "  warning: plugin %s is not executable, skipping\n", name)
			continue
		}

		pluginName := strings.TrimPrefix(name, PluginPrefix)

		pluginCfg := m.getPluginConfig(pluginName, cfg)

		timeout := m.DefaultTimeout
		enabled := true

		if pluginCfg != nil {
			if !pluginCfg.Enabled {
				if m.Verbose {
					fmt.Fprintf(LogWriter, "[plugin] plugin %s is disabled, skipping\n", pluginName)
				}
				continue
			}
			enabled = pluginCfg.Enabled
			if pluginCfg.Timeout > 0 {
				timeout = pluginCfg.Timeout
			}
		}

		plugin, err := m.loadPlugin(fullPath, pluginName, timeout, enabled)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  warning: failed to load plugin %s: %v\n", name, err)
			continue
		}

		m.Plugins = append(m.Plugins, plugin)

		if m.Verbose {
			fmt.Fprintf(LogWriter, "[plugin] loaded plugin %s (v%s)\n", plugin.Name, plugin.Version)
			for _, cap := range plugin.Capabilities {
				fmt.Fprintf(LogWriter, "[plugin]   - capability: %s\n", cap.Type)
			}
		}
	}

	return nil
}

func (m *Manager) getPluginConfig(name string, cfg *config.PluginManagerConfig) *config.PluginManagerConfigEntry {
	if cfg == nil {
		return nil
	}
	for _, pc := range cfg.PluginCfgs {
		if pc.Name == name {
			return &pc
		}
	}
	return nil
}

func (m *Manager) loadPlugin(path, name string, timeout time.Duration, enabled bool) (*Plugin, error) {
	client, err := NewRPCClient(path, timeout, m.Verbose)
	if err != nil {
		return nil, fmt.Errorf("create client: %w", err)
	}

	var result CapabilitiesResult
	if err := client.Call("capabilities", CapabilitiesParams{Version: "1.0"}, &result); err != nil {
		client.Close()
		return nil, fmt.Errorf("get capabilities: %w", err)
	}

	return &Plugin{
		Name:         name,
		Path:         path,
		Version:      result.Version,
		Description: result.Description,
		Capabilities: result.Capabilities,
		Client:       client,
		Enabled:      enabled,
		Timeout:    timeout,
	}, nil
}

func isExecutable(info os.FileInfo) bool {
	mode := info.Mode()
	return mode&0111 != 0
}

func (m *Manager) GetAdapterPlugins() []*Plugin {
	var result []*Plugin
	for _, p := range m.Plugins {
		if p.Unavailable {
			continue
		}
		for _, cap := range p.Capabilities {
			if cap.Type == CapAdapter {
				result = append(result, p)
				break
			}
		}
	}
	return result
}

func (m *Manager) GetHookPlugins(hookType HookType) []*Plugin {
	var result []*Plugin
	for _, p := range m.Plugins {
		if p.Unavailable {
			continue
		}
		for _, cap := range p.Capabilities {
			if cap.Type == CapHook {
				for _, h := range cap.Hooks {
					if h == hookType {
						result = append(result, p)
						break
					}
				}
			}
		}
	}
	return result
}

func (m *Manager) GetAllHookPlugins() []*Plugin {
	var result []*Plugin
	for _, p := range m.Plugins {
		if p.Unavailable {
			continue
		}
		for _, cap := range p.Capabilities {
			if cap.Type == CapHook {
				result = append(result, p)
				break
			}
		}
	}
	return result
}

func (m *Manager) GetCommandPlugins() []*Plugin {
	var result []*Plugin
	for _, p := range m.Plugins {
		if p.Unavailable {
			continue
		}
		for _, cap := range p.Capabilities {
			if cap.Type == CapCommand {
				result = append(result, p)
				break
			}
		}
	}
	return result
}

func (m *Manager) GetCommands() []CommandInfo {
	var result []CommandInfo
	for _, p := range m.GetCommandPlugins() {
		for _, cap := range p.Capabilities {
			if cap.Type == CapCommand {
				result = append(result, cap.Commands...)
			}
		}
	}
	return result
}

func (p *Plugin) MarkUnavailable() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Unavailable = true
	if p.Client != nil {
		p.Client.Close()
	}
}

func (m *Manager) Close() {
	for _, p := range m.Plugins {
		if p.Client != nil {
			p.Client.Close()
		}
	}
}
