package graph

import (
	"fmt"
	"sort"

	"github.com/monorepo-build/monorepo-build/internal/pkgmgr"
)

type Graph struct {
	Packages map[string]*pkgmgr.Package
	AdjList  map[string][]string
	RevAdj   map[string][]string
	Cycles   [][]string
}

func New(packages []*pkgmgr.Package) *Graph {
	g := &Graph{
		Packages: make(map[string]*pkgmgr.Package),
		AdjList:  make(map[string][]string),
		RevAdj:   make(map[string][]string),
	}

	for _, pkg := range packages {
		g.Packages[pkg.Name] = pkg
	}

	nameSet := make(map[string]bool)
	for name := range g.Packages {
		nameSet[name] = true
	}

	for _, pkg := range packages {
		for _, dep := range pkg.Dependencies {
			if nameSet[dep] && dep != pkg.Name {
				g.AdjList[pkg.Name] = append(g.AdjList[pkg.Name], dep)
				g.RevAdj[dep] = append(g.RevAdj[dep], pkg.Name)
			}
		}
	}

	for name := range g.AdjList {
		g.AdjList[name] = unique(g.AdjList[name])
	}
	for name := range g.RevAdj {
		g.RevAdj[name] = unique(g.RevAdj[name])
	}

	g.Cycles = g.detectCycles()
	return g
}

func (g *Graph) detectCycles() [][]string {
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := make(map[string]int)
	parent := make(map[string]string)
	var cycles [][]string
	names := sortedKeys(g.Packages)

	var dfs func(node string)
	dfs = func(node string) {
		color[node] = gray
		for _, neighbor := range g.AdjList[node] {
			if color[neighbor] == gray {
				cycle := []string{neighbor}
				cur := node
				for cur != neighbor {
					cycle = append(cycle, cur)
					cur = parent[cur]
				}
				cycle = append(cycle, neighbor)
				for i, j := 0, len(cycle)-1; i < j; i, j = i+1, j-1 {
					cycle[i], cycle[j] = cycle[j], cycle[i]
				}
				cycles = append(cycles, cycle)
			} else if color[neighbor] == white {
				parent[neighbor] = node
				dfs(neighbor)
			}
		}
		color[node] = black
	}

	for _, name := range names {
		if color[name] == white {
			dfs(name)
		}
	}
	return cycles
}

func (g *Graph) CyclicPackages() map[string]bool {
	cyclic := make(map[string]bool)
	for _, cycle := range g.Cycles {
		for _, name := range cycle {
			cyclic[name] = true
		}
	}
	return cyclic
}

func (g *Graph) TopologicalSort() ([]string, error) {
	inDegree := make(map[string]int)
	for name := range g.Packages {
		inDegree[name] = 0
	}
	for _, deps := range g.AdjList {
		for _, dep := range deps {
			inDegree[dep]++
		}
	}

	var queue []string
	for name, deg := range inDegree {
		if deg == 0 {
			queue = append(queue, name)
		}
	}
	sort.Strings(queue)

	var order []string
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		order = append(order, node)

		nextBatch := []string{}
		for _, dep := range g.AdjList[node] {
			inDegree[dep]--
			if inDegree[dep] == 0 {
				nextBatch = append(nextBatch, dep)
			}
		}
		sort.Strings(nextBatch)
		queue = append(queue, nextBatch...)
	}

	if len(order) != len(g.Packages) {
		return order, fmt.Errorf("graph has cycles; %d packages could not be sorted", len(g.Packages)-len(order))
	}
	return order, nil
}

func (g *Graph) TopologicalSortSubset(names []string) ([]string, error) {
	subset := make(map[string]bool)
	for _, n := range names {
		subset[n] = true
	}

	inDegree := make(map[string]int)
	subAdj := make(map[string][]string)
	for _, name := range names {
		inDegree[name] = 0
		subAdj[name] = nil
	}
	for _, name := range names {
		for _, dep := range g.AdjList[name] {
			if subset[dep] {
				subAdj[name] = append(subAdj[name], dep)
				inDegree[dep]++
			}
		}
	}

	var queue []string
	for name, deg := range inDegree {
		if deg == 0 {
			queue = append(queue, name)
		}
	}
	sort.Strings(queue)

	var order []string
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		order = append(order, node)

		var nextBatch []string
		for _, dep := range subAdj[node] {
			inDegree[dep]--
			if inDegree[dep] == 0 {
				nextBatch = append(nextBatch, dep)
			}
		}
		sort.Strings(nextBatch)
		queue = append(queue, nextBatch...)
	}

	if len(order) != len(names) {
		remaining := make(map[string]bool)
		for _, n := range names {
			remaining[n] = true
		}
		for _, n := range order {
			delete(remaining, n)
		}
		for n := range remaining {
			order = append(order, n)
		}
	}
	return order, nil
}

func (g *Graph) GetDownstream(packages []string, maxDepth int) []string {
	visited := make(map[string]int)
	var bfs func(nodes []string, depth int)
	bfs = func(nodes []string, depth int) {
		if maxDepth > 0 && depth > maxDepth {
			return
		}
		var next []string
		for _, n := range nodes {
			for _, downstream := range g.RevAdj[n] {
				if _, seen := visited[downstream]; !seen {
					visited[downstream] = depth
					next = append(next, downstream)
				}
			}
		}
		if len(next) > 0 {
			bfs(next, depth+1)
		}
	}

	directSet := make(map[string]bool)
	for _, p := range packages {
		directSet[p] = true
	}
	bfs(packages, 1)

	var result []string
	for name := range visited {
		if !directSet[name] {
			result = append(result, name)
		}
	}
	sort.Strings(result)
	return result
}

func (g *Graph) GetTransitiveDeps(name string) []string {
	visited := make(map[string]bool)
	var walk func(n string)
	walk = func(n string) {
		for _, dep := range g.AdjList[n] {
			if !visited[dep] {
				visited[dep] = true
			}
		}
	}
	walk(name)
	var result []string
	for d := range visited {
		result = append(result, d)
	}
	sort.Strings(result)
	return result
}

func unique(s []string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			result = append(result, v)
		}
	}
	return result
}

func sortedKeys(m map[string]*pkgmgr.Package) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
