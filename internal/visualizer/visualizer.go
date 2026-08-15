package visualizer

import (
	"fmt"
	"html"
	"os"
	"sort"
	"strings"

	"github.com/monorepo-build/monorepo-build/internal/graph"
)

type Visualizer struct {
	Graph       *graph.Graph
	Affected    map[string]bool
	CyclicPkgs  map[string]bool
}

func New(g *graph.Graph, affected []string) *Visualizer {
	affSet := make(map[string]bool)
	for _, p := range affected {
		affSet[p] = true
	}
	return &Visualizer{
		Graph:      g,
		Affected:   affSet,
		CyclicPkgs: g.CyclicPackages(),
	}
}

func (v *Visualizer) RenderASCII() string {
	var sb strings.Builder
	sb.WriteString("Dependency Graph (ASCII)\n")
	sb.WriteString("========================\n\n")

	names := v.sortedNames()

	var roots []string
	for _, name := range names {
		if len(v.Graph.RevAdj[name]) == 0 {
			roots = append(roots, name)
		}
	}
	if len(roots) == 0 {
		roots = names
	}

	expanded := make(map[string]bool)
	for i, name := range roots {
		if i > 0 {
			sb.WriteString("\n")
		}
		v.renderASCIITree(&sb, name, "", true, expanded)
	}

	for _, name := range names {
		if !expanded[name] {
			sb.WriteString("\n")
			v.renderASCIITree(&sb, name, "", true, expanded)
		}
	}

	if len(v.Graph.Cycles) > 0 {
		sb.WriteString("\n⚠️  Cyclic dependencies detected:\n")
		for _, cycle := range v.Graph.Cycles {
			sb.WriteString("    " + strings.Join(cycle, " → ") + "\n")
		}
	}

	sb.WriteString("\nLegend: 🔥 = affected, ♻️ = cyclic\n")
	return sb.String()
}

func (v *Visualizer) renderASCIITree(sb *strings.Builder, name, prefix string, isLast bool, expanded map[string]bool) {
	label := name
	if v.Affected[name] {
		label = "🔥 " + name
	} else if v.CyclicPkgs[name] {
		label = "♻️  " + name
	}

	if prefix == "" {
		sb.WriteString(label + "\n")
	} else {
		connector := "├── "
		if isLast {
			connector = "└── "
		}
		sb.WriteString(prefix + connector + label + "\n")
	}

	if expanded[name] {
		return
	}
	expanded[name] = true

	deps := v.Graph.AdjList[name]
	sort.Strings(deps)
	if len(deps) == 0 {
		return
	}

	var childPrefix string
	if prefix == "" {
		childPrefix = "  "
	} else if isLast {
		childPrefix = prefix + "    "
	} else {
		childPrefix = prefix + "│   "
	}

	for i, dep := range deps {
		isDepLast := i == len(deps)-1
		if expanded[dep] {
			depLabel := dep
			if v.Affected[dep] {
				depLabel = "🔥 " + dep
			} else if v.CyclicPkgs[dep] {
				depLabel = "♻️  " + dep
			}
			connector := "├── "
			if isDepLast {
				connector = "└── "
			}
			sb.WriteString(childPrefix + connector + depLabel + " (see above)\n")
		} else {
			v.renderASCIITree(sb, dep, childPrefix, isDepLast, expanded)
		}
	}
}

func (v *Visualizer) RenderDOT() string {
	var sb strings.Builder
	sb.WriteString("digraph monorepo {\n")
	sb.WriteString("  rankdir=LR;\n")
	sb.WriteString("  node [shape=box, style=filled, fontname=\"Arial\"];\n")
	sb.WriteString("  edge [color=\"#666666\"];\n\n")

	names := v.sortedNames()
	for _, name := range names {
		pkg := v.Graph.Packages[name]
		fillColor := "#FFFFFF"
		fontColor := "#333333"
		label := name

		if v.Affected[name] {
			fillColor = "#FF6B6B"
			fontColor = "#FFFFFF"
			label = name + "\\n(affected)"
		} else if v.CyclicPkgs[name] {
			fillColor = "#FFD93D"
			fontColor = "#333333"
			label = name + "\\n(cyclic)"
		}

		mgrLabel := ""
		if pkg != nil {
			mgrLabel = pkg.PkgManager
		}
		if mgrLabel != "" {
			label += "\\n[" + mgrLabel + "]"
		}

		sb.WriteString(fmt.Sprintf("  \"%s\" [fillcolor=\"%s\", fontcolor=\"%s\", label=\"%s\"];\n",
			name, fillColor, fontColor, label))
	}

	sb.WriteString("\n")
	for name, deps := range v.Graph.AdjList {
		for _, dep := range deps {
			edgeAttrs := ""
			if v.Affected[name] || v.Affected[dep] {
				edgeAttrs = " [color=\"#FF6B6B\", penwidth=2]"
			}
			sb.WriteString(fmt.Sprintf("  \"%s\" -> \"%s\"%s;\n", name, dep, edgeAttrs))
		}
	}

	sb.WriteString("}\n")
	return sb.String()
}

func (v *Visualizer) RenderHTML() string {
	nodes := v.buildVisNodes()
	edges := v.buildVisEdges()

	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Monorepo Dependency Graph</title>
<style>
* { margin: 0; padding: 0; box-sizing: border-box; }
body { font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; background: #1a1a2e; color: #eee; overflow: hidden; }
#canvas { width: 100vw; height: 100vh; }
.node { position: absolute; padding: 8px 16px; border-radius: 8px; cursor: pointer; font-size: 13px; font-weight: 500; white-space: nowrap; transition: transform 0.1s; user-select: none; border: 2px solid transparent; }
.node:hover { transform: scale(1.1); z-index: 10; }
.node.affected { background: #ff6b6b; color: #fff; border-color: #ff4757; }
.node.cyclic { background: #ffd93d; color: #333; border-color: #f0c000; }
.node.normal { background: #4ecdc4; color: #fff; border-color: #45b7aa; }
.node.selected { border-color: #fff; box-shadow: 0 0 20px rgba(255,255,255,0.5); }
svg { position: absolute; top: 0; left: 0; width: 100%; height: 100%; pointer-events: none; }
.edge { stroke: #555; stroke-width: 1.5; fill: none; }
.edge.affected { stroke: #ff6b6b; stroke-width: 2.5; }
#tooltip { position: fixed; background: #16213e; border: 1px solid #4ecdc4; border-radius: 8px; padding: 12px; font-size: 13px; max-width: 300px; display: none; z-index: 100; box-shadow: 0 4px 20px rgba(0,0,0,0.5); }
#tooltip h3 { color: #4ecdc4; margin-bottom: 8px; }
#tooltip p { margin: 4px 0; color: #ccc; }
#legend { position: fixed; top: 16px; right: 16px; background: #16213e; border-radius: 8px; padding: 16px; font-size: 13px; z-index: 50; }
#legend h4 { margin-bottom: 8px; color: #4ecdc4; }
#legend div { margin: 4px 0; display: flex; align-items: center; gap: 8px; }
.dot { width: 12px; height: 12px; border-radius: 50%; }
#info { position: fixed; bottom: 16px; left: 16px; background: #16213e; border-radius: 8px; padding: 16px; font-size: 13px; z-index: 50; }
#info h4 { color: #4ecdc4; margin-bottom: 4px; }
</style>
</head>
<body>
<svg id="edges-svg"></svg>
<div id="canvas"></div>
<div id="tooltip"><h3 id="tip-title"></h3><div id="tip-body"></div></div>
<div id="legend">
<h4>Legend</h4>
<div><span class="dot" style="background:#4ecdc4"></span> Normal</div>
<div><span class="dot" style="background:#ff6b6b"></span> Affected</div>
<div><span class="dot" style="background:#ffd93d"></span> Cyclic</div>
</div>
<div id="info">
<h4>Monorepo Dependency Graph</h4>
<p>Nodes: ` + fmt.Sprintf("%d", len(nodes)) + ` | Edges: ` + fmt.Sprintf("%d", len(edges)) + `</p>
<p>Drag nodes to rearrange. Click for details.</p>
</div>
<script>
const nodes = ` + string(mustMarshal(nodes)) + `;
const edges = ` + string(mustMarshal(edges)) + `;
const W = window.innerWidth, H = window.innerHeight;
const nodeEls = {};
const positions = {};
const velocity = {};
` + forceLayoutJS() + `
</script>
</body>
</html>`)
	return sb.String()
}

func (v *Visualizer) buildVisNodes() []map[string]interface{} {
	var nodes []map[string]interface{}
	for _, name := range v.sortedNames() {
		pkg := v.Graph.Packages[name]
		cls := "normal"
		if v.Affected[name] {
			cls = "affected"
		} else if v.CyclicPkgs[name] {
			cls = "cyclic"
		}
		mgr := ""
		if pkg != nil {
			mgr = pkg.PkgManager
		}
		deps := v.Graph.AdjList[name]
		downstreams := v.Graph.RevAdj[name]
		nodes = append(nodes, map[string]interface{}{
			"id":         name,
			"label":      name,
			"cls":        cls,
			"manager":    mgr,
			"deps":       deps,
			"downstream": downstreams,
			"path": func() string {
				if pkg != nil {
					return pkg.Path
				}
				return ""
			}(),
		})
	}
	return nodes
}

func (v *Visualizer) buildVisEdges() []map[string]interface{} {
	var edges []map[string]interface{}
	seen := make(map[string]bool)
	for from, deps := range v.Graph.AdjList {
		for _, to := range deps {
			key := from + "->" + to
			if !seen[key] {
				seen[key] = true
				cls := ""
				if v.Affected[from] || v.Affected[to] {
					cls = "affected"
				}
				edges = append(edges, map[string]interface{}{
					"from": from,
					"to":   to,
					"cls":  cls,
				})
			}
		}
	}
	return edges
}

func (v *Visualizer) sortedNames() []string {
	var names []string
	for name := range v.Graph.Packages {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (v *Visualizer) WriteFile(path, format string) error {
	var content string
	switch format {
	case "ascii":
		content = v.RenderASCII()
	case "dot":
		content = v.RenderDOT()
	case "html":
		content = v.RenderHTML()
	default:
		return fmt.Errorf("unsupported format: %s", format)
	}
	return os.WriteFile(path, []byte(content), 0644)
}

func mustMarshal(v interface{}) []byte {
	var sb strings.Builder
	switch val := v.(type) {
	case []map[string]interface{}:
		sb.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(marshalMap(item))
		}
		sb.WriteByte(']')
	}
	return []byte(sb.String())
}

func marshalMap(m map[string]interface{}) string {
	var sb strings.Builder
	sb.WriteByte('{')
	first := true
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !first {
			sb.WriteByte(',')
		}
		first = false
		sb.WriteString(fmt.Sprintf(`"%s":`, html.EscapeString(k)))
		v := m[k]
		switch val := v.(type) {
		case string:
			sb.WriteString(fmt.Sprintf(`"%s"`, html.EscapeString(val)))
		case []string:
			sb.WriteByte('[')
			for i, s := range val {
				if i > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString(fmt.Sprintf(`"%s"`, html.EscapeString(s)))
			}
			sb.WriteByte(']')
		default:
			sb.WriteString(fmt.Sprintf(`"%v"`, v))
		}
	}
	sb.WriteByte('}')
	return sb.String()
}

func forceLayoutJS() string {
	return `
nodes.forEach((n, i) => {
  const angle = (2 * Math.PI * i) / nodes.length;
  const r = Math.min(W, H) * 0.3;
  positions[n.id] = { x: W/2 + r * Math.cos(angle), y: H/2 + r * Math.sin(angle) };
  velocity[n.id] = { x: 0, y: 0 };
});

const canvas = document.getElementById('canvas');
const svg = document.getElementById('edges-svg');

nodes.forEach(n => {
  const el = document.createElement('div');
  el.className = 'node ' + n.cls;
  el.textContent = n.label;
  el.dataset.id = n.id;
  canvas.appendChild(el);
  nodeEls[n.id] = el;

  let dragging = false, startX, startY;
  el.addEventListener('mousedown', e => {
    dragging = true; startX = e.clientX; startY = e.clientY; e.preventDefault();
  });
  document.addEventListener('mousemove', e => {
    if (!dragging) return;
    positions[n.id].x += e.clientX - startX;
    positions[n.id].y += e.clientY - startY;
    startX = e.clientX; startY = e.clientY;
    render();
  });
  document.addEventListener('mouseup', () => { dragging = false; });

  el.addEventListener('click', () => showTooltip(n));
});

function showTooltip(n) {
  const tip = document.getElementById('tooltip');
  document.getElementById('tip-title').textContent = n.label;
  document.getElementById('tip-body').innerHTML =
    '<p>Manager: ' + (n.manager||'N/A') + '</p>' +
    '<p>Path: ' + (n.path||'N/A') + '</p>' +
    '<p>Dependencies: ' + (n.deps||[]).join(', ') + '</p>' +
    '<p>Downstream: ' + (n.downstream||[]).join(', ') + '</p>';
  tip.style.display = 'block';
  Object.values(nodeEls).forEach(e => e.classList.remove('selected'));
  nodeEls[n.id].classList.add('selected');
}
document.addEventListener('click', e => {
  if (!e.target.closest('.node') && !e.target.closest('#tooltip')) {
    document.getElementById('tooltip').style.display = 'none';
    Object.values(nodeEls).forEach(e => e.classList.remove('selected'));
  }
});

function simulate() {
  for (let iter = 0; iter < 200; iter++) {
    nodes.forEach(n => {
      let fx = 0, fy = 0;
      fx += (W/2 - positions[n.id].x) * 0.01;
      fy += (H/2 - positions[n.id].y) * 0.01;
      nodes.forEach(m => {
        if (n.id === m.id) return;
        const dx = positions[n.id].x - positions[m.id].x;
        const dy = positions[n.id].y - positions[m.id].y;
        const d = Math.max(1, Math.sqrt(dx*dx + dy*dy));
        fx += (dx/d) * 500 / (d*d);
        fy += (dy/d) * 500 / (d*d);
      });
      edges.forEach(e => {
        let other = null;
        if (e.from === n.id) other = e.to;
        else if (e.to === n.id) other = e.from;
        if (!other) return;
        const dx = positions[other].x - positions[n.id].x;
        const dy = positions[other].y - positions[n.id].y;
        const d = Math.sqrt(dx*dx + dy*dy);
        fx += dx * 0.05; fy += dy * 0.05;
      });
      velocity[n.id].x = (velocity[n.id].x + fx) * 0.6;
      velocity[n.id].y = (velocity[n.id].y + fy) * 0.6;
    });
    nodes.forEach(n => {
      positions[n.id].x += velocity[n.id].x;
      positions[n.id].y += velocity[n.id].y;
    });
  }
}
simulate();

function render() {
  nodes.forEach(n => {
    const el = nodeEls[n.id];
    el.style.left = (positions[n.id].x - el.offsetWidth/2) + 'px';
    el.style.top = (positions[n.id].y - el.offsetHeight/2) + 'px';
  });
  let svgContent = '';
  edges.forEach(e => {
    const from = positions[e.from], to = positions[e.to];
    if (!from || !to) return;
    svgContent += '<line class="edge ' + (e.cls||'') + '" x1="'+from.x+'" y1="'+from.y+'" x2="'+to.x+'" y2="'+to.y+'"/>';
  });
  svg.innerHTML = svgContent;
}
render();
`
}
