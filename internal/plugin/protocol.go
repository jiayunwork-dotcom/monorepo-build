package plugin



const (
	PluginPrefix = "monorepo-build-plugin-"
)

type Capability string

const (
	CapAdapter Capability = "adapter"
	CapHook    Capability = "hook"
	CapCommand Capability = "command"
)

type HookType string

const (
	HookPreBuild  HookType = "pre-build"
	HookPostBuild HookType = "post-build"
	HookPreTest   HookType = "pre-test"
	HookPostTest  HookType = "post-test"
)

type JSONRPCRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
	ID      int64       `json:"id"`
}

type JSONRPCResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	Result  interface{} `json:"result,omitempty"`
	Error   *JSONRPCError `json:"error,omitempty"`
	ID      int64       `json:"id"`
}

type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

type CapabilitiesParams struct {
	Version string `json:"version"`
}

type CapabilitiesResult struct {
	Name        string       `json:"name"`
	Version     string       `json:"version"`
	Description string       `json:"description"`
	Capabilities []CapabilityInfo `json:"capabilities"`
}

type CapabilityInfo struct {
	Type        Capability   `json:"type"`
	Hooks       []HookType   `json:"hooks,omitempty"`
	Commands    []CommandInfo `json:"commands,omitempty"`
}

type CommandInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Usage       string `json:"usage,omitempty"`
}

type AdapterDetectParams struct {
	RootDir string `json:"root_dir"`
}

type AdapterDetectResult struct {
	Detected bool `json:"detected"`
}

type AdapterDiscoverParams struct {
	RootDir      string   `json:"root_dir"`
	ExcludePaths []string `json:"exclude_paths"`
}

type PackageInfo struct {
	Name         string   `json:"name"`
	Path         string   `json:"path"`
	Dependencies []string `json:"dependencies"`
	PkgManager   string   `json:"pkg_manager"`
}

type AdapterDiscoverResult struct {
	Packages []PackageInfo `json:"packages"`
}

type HookPreBuildParams struct {
	Package     PackageInfo `json:"package"`
	BuildCmd    string      `json:"build_cmd"`
	RootDir     string      `json:"root_dir"`
}

type HookPreBuildResult struct {
	Skip     bool   `json:"skip"`
	BuildCmd string `json:"build_cmd,omitempty"`
}

type HookPostBuildParams struct {
	Package  PackageInfo `json:"package"`
	Success  bool        `json:"success"`
	Duration int64       `json:"duration_ns"`
	Error    string      `json:"error,omitempty"`
	Output   string      `json:"output,omitempty"`
	RootDir  string      `json:"root_dir"`
}

type HookPostBuildResult struct{}

type HookPreTestParams struct {
	Package   PackageInfo `json:"package"`
	TestCmd   string      `json:"test_cmd"`
	RootDir   string      `json:"root_dir"`
}

type HookPreTestResult struct {
	Skip    bool   `json:"skip"`
	TestCmd string `json:"test_cmd,omitempty"`
}

type HookPostTestParams struct {
	Package  PackageInfo `json:"package"`
	Success  bool        `json:"success"`
	Duration int64       `json:"duration_ns"`
	Error    string      `json:"error,omitempty"`
	Output   string      `json:"output,omitempty"`
	ExitCode int         `json:"exit_code"`
	Coverage float64     `json:"coverage"`
	RootDir  string      `json:"root_dir"`
}

type HookPostTestResult struct{}

type CommandExecuteParams struct {
	Command   string        `json:"command"`
	Args      []string      `json:"args"`
	RootDir   string        `json:"root_dir"`
	Config    interface{}   `json:"config"`
	Packages  []PackageInfo `json:"packages"`
	GraphData GraphData     `json:"graph"`
}

type GraphData struct {
	AdjList map[string][]string `json:"adj_list"`
	RevAdj  map[string][]string `json:"rev_adj"`
}

type CommandExecuteResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output,omitempty"`
	Error    string `json:"error,omitempty"`
}

type PingParams struct{}

type PingResult struct {
	Message string `json:"message"`
}

type BuildPackageStatus struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Duration int64  `json:"duration_ns"`
	Error    string `json:"error,omitempty"`
}

type BuildSummaryParams struct {
	TotalPackages int                `json:"total_packages"`
	SuccessCount  int                `json:"success_count"`
	FailedCount   int                `json:"failed_count"`
	SkippedCount  int                `json:"skipped_count"`
	CachedCount   int                `json:"cached_count"`
	TotalDuration int64              `json:"total_duration_ns"`
	Packages      []BuildPackageStatus `json:"packages"`
}

type BuildSummaryResult struct{}

type TestPackageStatus struct {
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	Duration int64   `json:"duration_ns"`
	Error    string  `json:"error,omitempty"`
	ExitCode int     `json:"exit_code"`
	Coverage float64 `json:"coverage"`
}

type TestSummaryParams struct {
	TotalPackages  int               `json:"total_packages"`
	PassedCount    int               `json:"passed_count"`
	FailedCount    int               `json:"failed_count"`
	SkippedCount   int               `json:"skipped_count"`
	TotalDuration  int64             `json:"total_duration_ns"`
	AverageCoverage float64          `json:"average_coverage"`
	Packages       []TestPackageStatus `json:"packages"`
}

type TestSummaryResult struct{}
