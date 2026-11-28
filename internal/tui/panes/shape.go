package panes

// Shape is a tab's pane tree without its geometry: what a saved layout
// keeps. A leaf has Pane; a split has A and B, Vertical (side by side) and
// Ratio, the share of the split's free cells given to A.
type Shape struct {
	Pane     *Pane
	Vertical bool
	Ratio    float64
	A, B     *Shape
}

// Shape is the layout's tree as it is now.
func (l *Layout) Shape() *Shape {
	var walk func(n *node) *Shape
	walk = func(n *node) *Shape {
		if n == nil {
			return nil
		}
		if n.pane != nil {
			return &Shape{Pane: n.pane}
		}
		return &Shape{Vertical: n.vertical, Ratio: n.ratio, A: walk(n.a), B: walk(n.b)}
	}
	return walk(l.root)
}

// FromShape builds a layout from a shape. Every leaf needs a pane and every
// split both halves; a ratio outside (0, 1) is an even split. focus is the
// focused pane when it is a leaf of the shape, else the first leaf.
func FromShape(s *Shape, focus *Pane) (*Layout, bool) {
	var leaves []*Pane
	var build func(s *Shape, parent *node) *node
	ok := true
	build = func(s *Shape, parent *node) *node {
		n := &node{parent: parent}
		switch {
		case s == nil:
			ok = false
		case s.Pane != nil:
			n.pane = s.Pane
			leaves = append(leaves, s.Pane)
		case s.A == nil || s.B == nil:
			ok = false
		default:
			n.vertical, n.ratio = s.Vertical, s.Ratio
			if !(n.ratio > 0 && n.ratio < 1) {
				n.ratio = 0.5
			}
			n.a, n.b = build(s.A, n), build(s.B, n)
		}
		return n
	}
	root := build(s, nil)
	if !ok || len(leaves) == 0 {
		return nil, false
	}
	l := &Layout{root: root, focus: leaves[0]}
	for _, p := range leaves {
		if p == focus {
			l.focus = p
		}
	}
	return l, true
}
