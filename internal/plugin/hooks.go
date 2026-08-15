package plugin

import (
	"fmt"
	"os"
	"time"

	"github.com/monorepo-build/monorepo-build/internal/pkgmgr"
)

type hookVote struct {
	pluginName string
	skip       bool
}

func evaluateSkipPolicy(votes []hookVote, policy HookPolicy, verbose bool) bool {
	skipCount := 0
	for _, v := range votes {
		if v.skip {
			skipCount++
		}
	}

	var result bool
	switch policy {
	case HookPolicyAllAgree:
		result = skipCount == len(votes) && len(votes) > 0
	case HookPolicyMajority:
		result = skipCount > len(votes)/2
	default:
		result = skipCount > 0
	}

	if verbose {
		fmt.Fprintf(LogWriter, "[plugin] hook policy: %s, votes: skip=%d total=%d, result: skip=%v\n",
			policy, skipCount, len(votes), result)
		for _, v := range votes {
			fmt.Fprintf(LogWriter, "[plugin]   - %s: skip=%v\n", v.pluginName, v.skip)
		}
	}

	return result
}

type BuildHookResult struct {
	Skip     bool
	BuildCmd string
}

type TestHookResult struct {
	Skip    bool
	TestCmd string
}

func RunPreBuildHooks(plugins []*Plugin, pkg *pkgmgr.Package, buildCmd, rootDir string, policy HookPolicy, verbose bool) (*BuildHookResult, error) {
	result := &BuildHookResult{
		BuildCmd: buildCmd,
	}

	pkgInfo := PackageInfo{
		Name:         pkg.Name,
		Path:         pkg.Path,
		Dependencies: pkg.Dependencies,
		PkgManager:   pkg.PkgManager,
	}

	var votes []hookVote

	for _, p := range plugins {
		var hookResult HookPreBuildResult
		params := HookPreBuildParams{
			Package:  pkgInfo,
			BuildCmd: result.BuildCmd,
			RootDir:  rootDir,
		}

		if err := safeCall(p, "hook/pre-build", params, &hookResult); err != nil {
			fmt.Fprintf(os.Stderr, "  error: pre-build hook failed for plugin %s: %v\n", p.Name, err)
			return nil, err
		}

		votes = append(votes, hookVote{pluginName: p.Name, skip: hookResult.Skip})

		if hookResult.BuildCmd != "" {
			result.BuildCmd = hookResult.BuildCmd
		}
	}

	result.Skip = evaluateSkipPolicy(votes, policy, verbose)

	return result, nil
}

func RunPostBuildHooks(plugins []*Plugin, pkg *pkgmgr.Package, success bool, duration time.Duration, errStr, output, rootDir string) error {
	pkgInfo := PackageInfo{
		Name:         pkg.Name,
		Path:         pkg.Path,
		Dependencies: pkg.Dependencies,
		PkgManager:   pkg.PkgManager,
	}

	for _, p := range plugins {
		params := HookPostBuildParams{
			Package:  pkgInfo,
			Success:  success,
			Duration: duration.Nanoseconds(),
			Error:    errStr,
			Output:   output,
			RootDir:  rootDir,
		}

		var result HookPostBuildResult
		if err := safeCall(p, "hook/post-build", params, &result); err != nil {
			fmt.Fprintf(os.Stderr, "  error: post-build hook failed for plugin %s: %v\n", p.Name, err)
			return err
		}
	}

	return nil
}

func RunPreTestHooks(plugins []*Plugin, pkg *pkgmgr.Package, testCmd, rootDir string, policy HookPolicy, verbose bool) (*TestHookResult, error) {
	result := &TestHookResult{
		TestCmd: testCmd,
	}

	pkgInfo := PackageInfo{
		Name:         pkg.Name,
		Path:         pkg.Path,
		Dependencies: pkg.Dependencies,
		PkgManager:   pkg.PkgManager,
	}

	var votes []hookVote

	for _, p := range plugins {
		var hookResult HookPreTestResult
		params := HookPreTestParams{
			Package: pkgInfo,
			TestCmd: result.TestCmd,
			RootDir: rootDir,
		}

		if err := safeCall(p, "hook/pre-test", params, &hookResult); err != nil {
			fmt.Fprintf(os.Stderr, "  error: pre-test hook failed for plugin %s: %v\n", p.Name, err)
			return nil, err
		}

		votes = append(votes, hookVote{pluginName: p.Name, skip: hookResult.Skip})

		if hookResult.TestCmd != "" {
			result.TestCmd = hookResult.TestCmd
		}
	}

	result.Skip = evaluateSkipPolicy(votes, policy, verbose)

	return result, nil
}

func RunPostTestHooks(plugins []*Plugin, pkg *pkgmgr.Package, success bool, duration time.Duration, errStr, output string, exitCode int, coverage float64, rootDir string) error {
	pkgInfo := PackageInfo{
		Name:         pkg.Name,
		Path:         pkg.Path,
		Dependencies: pkg.Dependencies,
		PkgManager:   pkg.PkgManager,
	}

	for _, p := range plugins {
		params := HookPostTestParams{
			Package:  pkgInfo,
			Success:  success,
			Duration: duration.Nanoseconds(),
			Error:    errStr,
			Output:   output,
			ExitCode: exitCode,
			Coverage: coverage,
			RootDir:  rootDir,
		}

		var result HookPostTestResult
		if err := safeCall(p, "hook/post-test", params, &result); err != nil {
			fmt.Fprintf(os.Stderr, "  error: post-test hook failed for plugin %s: %v\n", p.Name, err)
			return err
		}
	}

	return nil
}

func safeCall(p *Plugin, method string, params interface{}, result interface{}) error {
	if p.Unavailable {
		return fmt.Errorf("plugin %s is unavailable", p.Name)
	}

	err := p.Client.Call(method, params, result)
	if err != nil {
		p.MarkUnavailable()
		return err
	}
	return nil
}

func BroadcastBuildSummary(plugins []*Plugin, params BuildSummaryParams) {
	for _, p := range plugins {
		if p.Unavailable {
			continue
		}
		go func(plugin *Plugin) {
			var result BuildSummaryResult
			_ = plugin.Client.Call("event/build-summary", params, &result)
		}(p)
	}
}

func BroadcastTestSummary(plugins []*Plugin, params TestSummaryParams) {
	for _, p := range plugins {
		if p.Unavailable {
			continue
		}
		go func(plugin *Plugin) {
			var result TestSummaryResult
			_ = plugin.Client.Call("event/test-summary", params, &result)
		}(p)
	}
}
