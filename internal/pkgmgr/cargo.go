package pkgmgr

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type cargoAdapter struct{}

func (a *cargoAdapter) Name() string { return "cargo" }

func (a *cargoAdapter) Detect(root string) bool {
	data, err := os.ReadFile(filepath.Join(root, "Cargo.toml"))
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "[workspace]")
}

func (a *cargoAdapter) Discover(root string, excludePaths []string) ([]*Package, error) {
	cargoToml := filepath.Join(root, "Cargo.toml")
	tomlData, err := parseTOML(cargoToml)
	if err != nil {
		return nil, fmt.Errorf("cargo: parse Cargo.toml: %w", err)
	}

	membersRaw := tomlData.Get("workspace", "members")
	var members []string
	switch v := membersRaw.(type) {
	case []string:
		members = v
	case []interface{}:
		for _, item := range v {
			if s, ok := item.(string); ok {
				members = append(members, s)
			}
		}
	}

	pkgPaths, err := expandGlobPatternsWithFilter(root, members, "Cargo.toml")
	if err != nil {
		return nil, fmt.Errorf("cargo: expand members: %w", err)
	}
	pkgPaths = filterExcluded(pkgPaths, excludePaths)

	cratePathMap := make(map[string]string)
	for _, pp := range pkgPaths {
		name := parseCrateName(root, pp)
		if name != "" {
			cratePathMap[name] = pp
		}
	}

	var pkgs []*Package
	for _, pp := range pkgPaths {
		name := parseCrateName(root, pp)
		if name == "" {
			continue
		}
		deps := parseCargoDeps(root, pp, cratePathMap)
		pkgs = append(pkgs, &Package{
			Name:         name,
			Path:         pp,
			PkgManager:   "cargo",
			Dependencies: deps,
		})
	}
	return pkgs, nil
}

func parseCrateName(root, cratePath string) string {
	cargoToml := filepath.Join(root, cratePath, "Cargo.toml")
	tomlData, err := parseTOML(cargoToml)
	if err != nil {
		return ""
	}
	name, _ := tomlData.Get("package", "name").(string)
	return name
}

func parseCargoDeps(root, cratePath string, cratePathMap map[string]string) []string {
	cargoToml := filepath.Join(root, cratePath, "Cargo.toml")
	tomlData, err := parseTOML(cargoToml)
	if err != nil {
		return nil
	}

	var deps []string
	depSections := []string{"dependencies", "dev-dependencies", "build-dependencies"}
	for _, section := range depSections {
		depMap := tomlData.GetSection(section)
		for depName, depVal := range depMap {
			if _, exists := cratePathMap[depName]; !exists {
				continue
			}
			switch v := depVal.(type) {
			case string:
				deps = append(deps, depName)
			case map[string]interface{}:
				if pathVal, ok := v["path"]; ok {
					if pathStr, ok := pathVal.(string); ok {
						if isCargoPathInternal(pathStr, root, cratePath, cratePathMap) {
							deps = append(deps, depName)
						}
					}
				} else {
					deps = append(deps, depName)
				}
			}
		}
	}
	return deps
}

func isCargoPathInternal(relPath, root string, cratePath string, cratePathMap map[string]string) bool {
	resolved := filepath.Join(root, cratePath, relPath)
	absResolved, _ := filepath.Abs(resolved)
	for _, cp := range cratePathMap {
		absCP, _ := filepath.Abs(filepath.Join(root, cp))
		if absResolved == absCP {
			return true
		}
	}
	return false
}

type tomlMap struct {
	sections map[string]map[string]interface{}
	root     map[string]interface{}
}

func parseTOML(path string) (*tomlMap, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	tm := &tomlMap{
		sections: make(map[string]map[string]interface{}),
		root:     make(map[string]interface{}),
	}

	var currentMap map[string]interface{} = tm.root

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			continue
		}

		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sectionName := strings.TrimSpace(line[1 : len(line)-1])
			parts := strings.Split(sectionName, ".")
			if len(parts) == 1 {
				tm.sections[sectionName] = make(map[string]interface{})
				currentMap = tm.sections[sectionName]
			} else if len(parts) == 2 {
				parent := parts[0]
				child := parts[1]
				if _, ok := tm.sections[parent]; !ok {
					tm.sections[parent] = make(map[string]interface{})
				}
				childMap := make(map[string]interface{})
				tm.sections[parent][child] = childMap
				tm.sections[sectionName] = childMap
				currentMap = childMap
			}
			continue
		}

		idx := strings.Index(line, "=")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		currentMap[key] = parseTOMLValue(val)
	}

	return tm, nil
}

func parseTOMLValue(val string) interface{} {
	val = strings.TrimSpace(val)

	if val == "true" {
		return true
	}
	if val == "false" {
		return false
	}

	if strings.HasPrefix(val, `"`) && strings.HasSuffix(val, `"`) {
		return val[1 : len(val)-1]
	}

	if strings.HasPrefix(val, `'`) && strings.HasSuffix(val, `'`) {
		return val[1 : len(val)-1]
	}

	if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
		inner := strings.TrimSpace(val[1 : len(val)-1])
		if inner == "" {
			return []string{}
		}
		var items []string
		for _, item := range strings.Split(inner, ",") {
			item = strings.TrimSpace(item)
			item = strings.Trim(item, `"`)
			item = strings.Trim(item, `'`)
			if item != "" {
				items = append(items, item)
			}
		}
		return items
	}

	if strings.HasPrefix(val, "{") && strings.HasSuffix(val, "}") {
		inner := strings.TrimSpace(val[1 : len(val)-1])
		return parseTOMLInlineTable(inner)
	}

	return val
}

func parseTOMLInlineTable(inner string) map[string]interface{} {
	result := make(map[string]interface{})
	if inner == "" {
		return result
	}

	depth := 0
	start := 0
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if ch == '{' || ch == '[' {
			depth++
		} else if ch == '}' || ch == ']' {
			depth--
		} else if ch == ',' && depth == 0 {
			pair := strings.TrimSpace(inner[start:i])
			start = i + 1
			parseTOMLKeyValue(pair, result)
		}
	}
	if start < len(inner) {
		pair := strings.TrimSpace(inner[start:])
		parseTOMLKeyValue(pair, result)
	}
	return result
}

func parseTOMLKeyValue(pair string, result map[string]interface{}) {
	idx := strings.Index(pair, "=")
	if idx < 0 {
		return
	}
	key := strings.TrimSpace(pair[:idx])
	val := strings.TrimSpace(pair[idx+1:])
	result[key] = parseTOMLValue(val)
}

func (tm *tomlMap) Get(keys ...string) interface{} {
	if len(keys) == 0 {
		return nil
	}
	if len(keys) == 1 {
		if v, ok := tm.root[keys[0]]; ok {
			return v
		}
		if s, ok := tm.sections[keys[0]]; ok {
			return s
		}
		return nil
	}

	if s, ok := tm.sections[keys[0]]; ok {
		if len(keys) == 2 {
			if v, ok := s[keys[1]]; ok {
				return v
			}
		}
	}
	return nil
}

func (tm *tomlMap) GetSection(name string) map[string]interface{} {
	if s, ok := tm.sections[name]; ok {
		return s
	}
	return make(map[string]interface{})
}
