package holotable

import (
	"sort"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

// treeNode is one path segment of the channel tree. A node is a channel when
// a channel has exactly its path; it may also have children, so `m` and
// `m/dotfiles` can both be channels. Collapsed is the fold state a later step
// toggles; flatten already honours it.
type treeNode struct {
	Name      string
	Path      string
	Channel   bool
	Unread    int64
	Collapsed bool
	Children  []*treeNode
}

// buildTree nests every segment of every channel path. Siblings are sorted by
// name at each level, so a node's children always sit directly below it.
func buildTree(channels []bus.Channel) []*treeNode {
	root := &treeNode{}
	for _, ch := range channels {
		n := root
		segs := strings.Split(ch.Path, "/")
		for i, seg := range segs {
			var next *treeNode
			for _, c := range n.Children {
				if c.Name == seg {
					next = c
					break
				}
			}
			if next == nil {
				next = &treeNode{Name: seg, Path: strings.Join(segs[:i+1], "/")}
				n.Children = append(n.Children, next)
			}
			n = next
		}
		n.Channel, n.Unread = true, ch.Unread
	}
	sortTree(root.Children)
	return root.Children
}

func sortTree(nodes []*treeNode) {
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	for _, n := range nodes {
		sortTree(n.Children)
	}
}

// treeRow is one visible tree line at its depth.
type treeRow struct {
	depth int
	node  *treeNode
}

// flatten lists the visible rows depth first; a collapsed node hides its children.
func flatten(nodes []*treeNode, depth int, out []treeRow) []treeRow {
	for _, n := range nodes {
		out = append(out, treeRow{depth, n})
		if !n.Collapsed {
			out = flatten(n.Children, depth+1, out)
		}
	}
	return out
}
