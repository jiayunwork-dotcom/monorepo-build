package cmd

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/monorepo-build/monorepo-build/internal/analyzer"
	"github.com/monorepo-build/monorepo-build/internal/config"
	"github.com/monorepo-build/monorepo-build/internal/graph"
	"github.com/monorepo-build/monorepo-build/internal/plugin"
)

type Command struct {
	Name        string
	Usage       string
	Short       string
	Flags       *flag.FlagSet
	Run         func(args []string) error
	Subcommands map[string]*Command
}

var RootCmd = &Command{
	Name:  "monorepo-build",
	Usage: "monorepo-build [global-flags] <command> [args]",
	Short: "Monorepo dependency graph analysis and selective build tool",
}

var globalFlags struct {
	configPath string
	rootDir    string
	verbose    bool
}

var pluginManager *plugin.Manager

func init() {
	fs := flag.NewFlagSet("global", flag.ContinueOnError)
	fs.StringVar(&globalFlags.configPath, "config", ".monorepo-build.yml", "config file path")
	fs.StringVar(&globalFlags.rootDir, "root", "", "repository root directory (default: auto-detect)")
	fs.BoolVar(&globalFlags.verbose, "verbose", false, "verbose output")
	RootCmd.Flags = fs
	RootCmd.Subcommands = map[string]*Command{
		"analyze":  analyzeCmd,
		"build":    buildCmd,
		"graph":    graphCmd,
		"cache":    cacheCmd,
		"test":     testCmd,
		"validate": validateCmd,
		"plugin":   pluginCmd,
		"schedule": scheduleCmd,
	}
}

func Execute() {
	args := os.Args[1:]

	if RootCmd.Flags != nil {
		if err := RootCmd.Flags.Parse(args); err != nil {
			fmt.Fprintf(os.Stderr, "Error: parse global flags: %v\n", err)
			os.Exit(1)
		}
		args = RootCmd.Flags.Args()
	}

	rootDir := getRootDir()
	cfgPath := resolveConfigPath(rootDir)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: load config: %v\n", err)
		os.Exit(1)
	}

	if globalFlags.verbose {
		plugin.LogWriter = os.Stderr
	}
	pluginManager = plugin.NewManager(rootDir, globalFlags.verbose)
	pluginManager.Discover(cfg.Plugins.ToPluginManagerConfig())
	defer pluginManager.Close()

	if err := RootCmd.executeParsed(args); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func (c *Command) executeParsed(args []string) error {
	remaining := args
	if c == RootCmd {
		if len(remaining) == 0 {
			if c.Run != nil {
				return c.Run(remaining)
			}
			if c.Subcommands != nil {
				c.printHelp()
				return nil
			}
			c.printHelp()
			return nil
		}

		if remaining[0] == "help" {
			c.printHelp()
			return nil
		}

		if c.Subcommands != nil {
			if sub, ok := c.Subcommands[remaining[0]]; ok {
				return sub.execute(remaining[1:])
			}
		}

		if pluginManager != nil {
			if pluginCmd := plugin.FindPluginForCommand(pluginManager.GetCommandPlugins(), remaining[0]); pluginCmd != nil {
				return executePluginCommand(remaining[0], remaining[1:])
			}
		}

		if c.Run != nil {
			return c.Run(remaining)
		}

		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", remaining[0])
		c.printHelp()
		return fmt.Errorf("unknown command: %s", remaining[0])
	}
	return c.execute(args)
}

func (c *Command) execute(args []string) error {
	var remaining []string
	if c.Flags != nil {
		if err := c.Flags.Parse(args); err != nil {
			return err
		}
		remaining = c.Flags.Args()
	} else {
		remaining = args
	}

	if len(remaining) == 0 {
		if c.Run != nil {
			return c.Run(remaining)
		}
		if c.Subcommands != nil {
			c.printHelp()
			return nil
		}
		c.printHelp()
		return nil
	}

	if remaining[0] == "help" {
		c.printHelp()
		return nil
	}

	if c.Subcommands != nil {
		if sub, ok := c.Subcommands[remaining[0]]; ok {
			return sub.execute(remaining[1:])
		}
	}

	if pluginManager != nil {
		if pluginCmd := plugin.FindPluginForCommand(pluginManager.GetCommandPlugins(), remaining[0]); pluginCmd != nil {
			return executePluginCommand(remaining[0], remaining[1:])
		}
	}

	if c.Run != nil {
		return c.Run(remaining)
	}

	fmt.Fprintf(os.Stderr, "Unknown command: %s\n", remaining[0])
	c.printHelp()
	return fmt.Errorf("unknown command: %s", remaining[0])
}

func executePluginCommand(commandName string, args []string) error {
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

	pluginCmd := plugin.FindPluginForCommand(pluginManager.GetCommandPlugins(), commandName)
	if pluginCmd == nil {
		return fmt.Errorf("command not found: %s", commandName)
	}

	exitCode, err := plugin.ExecuteCommand(pluginCmd, commandName, args, rootDir, cfg, g)
	if err != nil {
		return err
	}

	if exitCode != 0 {
		os.Exit(exitCode)
	}

	return nil
}

func (c *Command) printHelp() {
	fmt.Printf("\n  %s - %s\n\n", c.Name, c.Short)
	fmt.Printf("  Usage: %s\n\n", c.Usage)
	if c.Subcommands != nil {
		fmt.Println("  Commands:")
		for name, sub := range c.Subcommands {
			fmt.Printf("    %-12s %s\n", name, sub.Short)
		}
		if pluginManager != nil {
			pluginCommands := pluginManager.GetCommands()
			if len(pluginCommands) > 0 {
				fmt.Println()
				fmt.Println("  Plugin Commands:")
				for _, cmd := range pluginCommands {
					fmt.Printf("    %-12s %s\n", cmd.Name, cmd.Description)
				}
			}
		}
		fmt.Println()
	}
	if c.Flags != nil {
		fmt.Println("  Flags:")
		c.Flags.PrintDefaults()
		fmt.Println()
	}
}

func getRootDir() string {
	if globalFlags.rootDir != "" {
		return globalFlags.rootDir
	}
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}

func resolveConfigPath(rootDir string) string {
	if !filepath.IsAbs(globalFlags.configPath) {
		return filepath.Join(rootDir, globalFlags.configPath)
	}
	return globalFlags.configPath
}
