package pkgmgr

type Package struct {
	Name         string
	Path         string
	PkgManager   string
	Dependencies []string
}

type Adapter interface {
	Name() string
	Detect(root string) bool
	Discover(root string, excludePaths []string) ([]*Package, error)
}

var adapters []Adapter

func Register(a Adapter) {
	adapters = append(adapters, a)
}

func Adapters() []Adapter {
	return adapters
}

func init() {
	Register(&npmAdapter{})
	Register(&pnpmAdapter{})
	Register(&goModAdapter{})
	Register(&cargoAdapter{})
}
