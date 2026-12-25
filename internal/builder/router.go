package builder

import (
	"container/heap"
	"fmt"
	"sort"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/catalog"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
)

const gridStep int32 = 2

type pt struct {
	x, y int32
}

type edge struct {
	a, b pt // always normalized: a.x < b.x || (a.x == b.x && a.y < b.y)
}

func makeEdge(p1, p2 pt) edge {
	if p1.x < p2.x || (p1.x == p2.x && p1.y < p2.y) {
		return edge{a: p1, b: p2}
	}
	return edge{a: p2, b: p1}
}

func (e edge) isHoriz() bool { return e.a.y == e.b.y }

type gridRouter struct {
	minX, maxX int32
	minY, maxY int32
	blocked    map[pt]bool      // component body cells
	pinOwner   map[pt]int       // pin cell -> netID (0 if unused pin; blocks other nets)
	edgeOwner  map[edge]int     // grid edge -> netID
	cellHoriz  map[pt]int       // cell has horizontal wire of netID
	cellVert   map[pt]int       // cell has vertical wire of netID
	cellCorner map[pt]int       // cell has corner/junction of netID (no other net may cross)
}

func newGridRouter(comps []*placedComp) *gridRouter {
	r := &gridRouter{
		minX:       0,
		maxX:       120,
		minY:       0,
		maxY:       100,
		blocked:    make(map[pt]bool),
		pinOwner:   make(map[pt]int),
		edgeOwner:  make(map[edge]int),
		cellHoriz:  make(map[pt]int),
		cellVert:   make(map[pt]int),
		cellCorner: make(map[pt]int),
	}

	for _, pc := range comps {
		bb := catalog.BoundingBox(pc.typeID, pc.spec.Orient)
		x0, y0 := snapEven(pc.x+bb.MinX), snapEven(pc.y+bb.MinY)
		x1, y1 := snapEven(pc.x+bb.MaxX), snapEven(pc.y+bb.MaxY)
		if x1+24 > r.maxX {
			r.maxX = x1 + 24
		}
		if y1+24 > r.maxY {
			r.maxY = y1 + 24
		}
		for x := x0; x <= x1; x += gridStep {
			for y := y0; y <= y1; y += gridStep {
				r.blocked[pt{x: x, y: y}] = true
			}
		}
		// Mark all pins as owned by 0 initially (and never blocked by own body)
		seenPin := make(map[int32]bool)
		for _, pd := range pc.pins {
			if seenPin[pd.Pin] {
				continue
			}
			seenPin[pd.Pin] = true
			pp := pt{x: pc.x + pd.DX, y: pc.y + pd.DY}
			delete(r.blocked, pp)
			r.pinOwner[pp] = 0
			if pp.x+20 > r.maxX {
				r.maxX = pp.x + 20
			}
			if pp.y+20 > r.maxY {
				r.maxY = pp.y + 20
			}
		}
	}
	return r
}

func snapEven(v int32) int32 {
	if v%2 != 0 {
		if v > 0 {
			return v - 1
		}
		return v + 1
	}
	return v
}

func (r *gridRouter) expandBoundsFor(p pt) {
	if p.x-12 < r.minX {
		r.minX = snapEven(p.x - 12)
	}
	if p.x+16 > r.maxX {
		r.maxX = snapEven(p.x + 16)
	}
	if p.y-12 < r.minY {
		r.minY = snapEven(p.y - 12)
	}
	if p.y+16 > r.maxY {
		r.maxY = snapEven(p.y + 16)
	}
}

// A* state: (position, incoming direction: 0=start, 1=horiz, 2=vert)
type astarState struct {
	p   pt
	dir uint8
}

type astarNode struct {
	state astarState
	g, f  int
	idx   int
}

type nodeHeap []*astarNode

func (h nodeHeap) Len() int           { return len(h) }
func (h nodeHeap) Less(i, j int) bool { return h[i].f < h[j].f }
func (h nodeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].idx = i; h[j].idx = j }
func (h *nodeHeap) Push(x any)        { n := x.(*astarNode); n.idx = len(*h); *h = append(*h, n) }
func (h *nodeHeap) Pop() any {
	old := *h
	n := old[len(old)-1]
	*h = old[:len(old)-1]
	return n
}

func manhattan(a, b pt) int {
	dx := a.x - b.x
	if dx < 0 {
		dx = -dx
	}
	dy := a.y - b.y
	if dy < 0 {
		dy = -dy
	}
	return int((dx + dy) / gridStep)
}

// routeSegment finds an obstacle-free orthogonal path from start to goal for netID.
func (r *gridRouter) routeSegment(netID int, start, goal pt, netEdges map[edge]bool) ([]pt, error) {
	if start == goal {
		return []pt{start}, nil
	}
	r.expandBoundsFor(start)
	r.expandBoundsFor(goal)

	// Track current degree per vertex in this net so we never create a 4-way junction (max degree 3).
	netDeg := make(map[pt]int)
	for e := range netEdges {
		netDeg[e.a]++
		netDeg[e.b]++
	}

	// If start is a component pin and already has an outgoing wire in this net,
	// force the path to leave start along that same wire so a component pin always has degree 1
	// (never placing a JUNCTION directly on a component pin).
	var forcedStartNext *pt
	if _, isPin := r.pinOwner[start]; isPin {
		for e := range netEdges {
			if e.a == start {
				p := e.b
				forcedStartNext = &p
				break
			}
			if e.b == start {
				p := e.a
				forcedStartNext = &p
				break
			}
		}
	}

	dirs := [4]struct {
		dx, dy int32
		kind   uint8
	}{
		{gridStep, 0, 1},
		{-gridStep, 0, 1},
		{0, gridStep, 2},
		{0, -gridStep, 2},
	}

	gScore := make(map[astarState]int)
	cameFrom := make(map[astarState]astarState)
	startState := astarState{p: start, dir: 0}
	gScore[startState] = 0

	pq := &nodeHeap{}
	heap.Init(pq)
	heap.Push(pq, &astarNode{state: startState, g: 0, f: manhattan(start, goal) * 10})

	for pq.Len() > 0 {
		cur := heap.Pop(pq).(*astarNode)
		if cur.state.p == goal {
			// Reconstruct path
			rev := []pt{goal}
			st := cur.state
			for st != startState {
				st = cameFrom[st]
				rev = append(rev, st.p)
			}
			for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
				rev[i], rev[j] = rev[j], rev[i]
			}
			return rev, nil
		}
		if cur.g > gScore[cur.state] {
			continue
		}

		for _, d := range dirs {
			np := pt{x: cur.state.p.x + d.dx, y: cur.state.p.y + d.dy}
			if cur.state.p == start && forcedStartNext != nil && np != *forcedStartNext {
				continue
			}
			if np.x < r.minX || np.x > r.maxX || np.y < r.minY || np.y > r.maxY {
				continue
			}

			// Check component body obstacles (always allow exact goal)
			if np != goal && r.blocked[np] {
				continue
			}
			// Never route through ANY component pin cell (even of the same net) unless it is the exact goal.
			if _, isPin := r.pinOwner[np]; isPin && np != goal {
				continue
			}

			e := makeEdge(cur.state.p, np)
			if eOwner, used := r.edgeOwner[e]; used && eOwner != netID {
				// Parallel overlap with another net is strictly forbidden
				continue
			}
			// Never create a 4-way junction in the same net (keep all junctions as verified 3-way T-junctions)
			if !netEdges[e] && (netDeg[cur.state.p] >= 3 || netDeg[np] >= 3) {
				continue
			}

			// Do not turn or cross on top of another net's corner/junction
			if cOwner, hasCorner := r.cellCorner[np]; hasCorner && cOwner != netID && np != goal {
				continue
			}

			// Check parallel cell occupancy at np (prevents touching parallel wire of another net)
			if np != goal {
				if d.kind == 1 {
					if hOwner, ok := r.cellHoriz[np]; ok && hOwner != netID {
						continue
					}
				} else {
					if vOwner, ok := r.cellVert[np]; ok && vOwner != netID {
						continue
					}
				}
			}

			// Compute step cost
			stepCost := 10
			if eOwner, used := r.edgeOwner[e]; used && eOwner == netID {
				// Sharing own net's existing wire encourages clean T-junction fanout
				stepCost = 1
			} else {
				// Orthogonal crossing penalty
				if d.kind == 1 {
					if vOwner, ok := r.cellVert[np]; ok && vOwner != netID {
						stepCost += 25
					}
				} else {
					if hOwner, ok := r.cellHoriz[np]; ok && hOwner != netID {
						stepCost += 25
					}
				}
			}
			if cur.state.dir != 0 && cur.state.dir != d.kind {
				stepCost += 6 // turn penalty for cleaner straight lines
			}

			ns := astarState{p: np, dir: d.kind}
			ng := cur.g + stepCost
			if oldG, seen := gScore[ns]; !seen || ng < oldG {
				gScore[ns] = ng
				cameFrom[ns] = cur.state
				heap.Push(pq, &astarNode{state: ns, g: ng, f: ng + manhattan(np, goal)*10})
			}
		}
	}

	return nil, fmt.Errorf("no obstacle-free route found from (%d,%d) to (%d,%d)", start.x, start.y, goal.x, goal.y)
}

func (r *gridRouter) commitPath(netID int, path []pt, netEdges map[edge]bool) {
	for i := 0; i+1 < len(path); i++ {
		a, b := path[i], path[i+1]
		e := makeEdge(a, b)
		r.edgeOwner[e] = netID
		netEdges[e] = true
		if e.isHoriz() {
			r.cellHoriz[a] = netID
			r.cellHoriz[b] = netID
		} else {
			r.cellVert[a] = netID
			r.cellVert[b] = netID
		}
		if i > 0 {
			prevHoriz := path[i-1].y == a.y
			curHoriz := a.y == b.y
			if prevHoriz != curHoriz {
				r.cellCorner[a] = netID
			}
		}
	}
}

// expandOrthogonal expands a sequence of control points into step-by-step gridStep points.
// If two consecutive points differ in both X and Y, a horizontal-then-vertical elbow (b.x, a.y) is inserted.
func expandOrthogonal(stops []pt) []pt {
	if len(stops) == 0 {
		return nil
	}
	out := []pt{stops[0]}
	appendLine := func(a, b pt) {
		cur := a
		for cur != b {
			if cur.x < b.x {
				cur.x += gridStep
			} else if cur.x > b.x {
				cur.x -= gridStep
			} else if cur.y < b.y {
				cur.y += gridStep
			} else if cur.y > b.y {
				cur.y -= gridStep
			}
			out = append(out, cur)
		}
	}
	for i := 0; i+1 < len(stops); i++ {
		a, b := stops[i], stops[i+1]
		if a == b {
			continue
		}
		if a.x != b.x && a.y != b.y {
			elbow := pt{x: b.x, y: a.y}
			appendLine(a, elbow)
			appendLine(elbow, b)
		} else {
			appendLine(a, b)
		}
	}
	return out
}

// commitExactPolyline commits a user-specified polyline directly without A* search.
func (r *gridRouter) commitExactPolyline(netID int, stops []pt, netEdges map[edge]bool) {
	pts := expandOrthogonal(stops)
	for _, p := range pts {
		r.expandBoundsFor(p)
	}
	r.commitPath(netID, pts, netEdges)
}

// materializeNet converts a net's grid edges into merged WIRE (0x0380) segments and JUNCTION (0x0390) objects.
func materializeNet(
	c *pbs.Circuit,
	allocID func() uint32,
	netEdges map[edge]bool,
	pinAt map[pt][]endpointRef,
	linkObjs func(aIdx int, aPin int32, aIsIn bool, bIdx int, bPin int32, bIsIn bool),
) {
	if len(netEdges) == 0 {
		return
	}

	// Build adjacency map
	adj := make(map[pt][]pt)
	for e := range netEdges {
		adj[e.a] = append(adj[e.a], e.b)
		adj[e.b] = append(adj[e.b], e.a)
	}

	// Identify key vertices: component pins, degree != 2, or L-corners
	isKey := make(map[pt]bool)
	for v, nbrs := range adj {
		if len(pinAt[v]) > 0 || len(nbrs) != 2 {
			isKey[v] = true
			continue
		}
		// degree == 2: key if corner (not collinear)
		n0, n1 := nbrs[0], nbrs[1]
		if !((n0.x == v.x && n1.x == v.x) || (n0.y == v.y && n1.y == v.y)) {
			isKey[v] = true
		}
	}

	// Sort key vertices for deterministic output
	keys := make([]pt, 0, len(isKey))
	for v := range isKey {
		keys = append(keys, v)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].x != keys[j].x {
			return keys[i].x < keys[j].x
		}
		return keys[i].y < keys[j].y
	})

	visitedEdge := make(map[edge]bool)
	atVertex := make(map[pt][]endpointRef)
	for v, pins := range pinAt {
		atVertex[v] = append(atVertex[v], pins...)
	}

	addWire := func(a, b pt) (int, int32, int32) {
		var ori uint32
		x1, y1, x2, y2 := a.x, a.y, b.x, b.y
		pinA, pinB := int32(1), int32(2)
		if y1 == y2 {
			ori = 4
			if x1 > x2 {
				x1, x2 = x2, x1
				pinA, pinB = 2, 1
			}
		} else {
			ori = 5
			if y1 > y2 {
				y1, y2 = y2, y1
				pinA, pinB = 2, 1
			}
		}
		idx := len(c.Objects)
		c.Objects = append(c.Objects, pbs.Object{
			TypeID:   pbs.TypeWire,
			TypeName: "Wire (1bit)",
			ID:       allocID(),
			Orient:   ori,
			X1:       x1,
			Y1:       y1,
			X2:       x2,
			Y2:       y2,
			U1:       1,
			PadHex:   "0000ffff",
			Pins:     []pbs.PinConn{},
		})
		return idx, pinA, pinB
	}

	// Trace maximal straight segments between key vertices
	for _, start := range keys {
		for _, nxt := range adj[start] {
			e := makeEdge(start, nxt)
			if visitedEdge[e] {
				continue
			}
			visitedEdge[e] = true
			prev, cur := start, nxt
			for !isKey[cur] {
				var nextV pt
				for _, cand := range adj[cur] {
					if cand != prev {
						nextV = cand
						break
					}
				}
				visitedEdge[makeEdge(cur, nextV)] = true
				prev, cur = cur, nextV
			}
			wIdx, pStart, pEnd := addWire(start, cur)
			atVertex[start] = append(atVertex[start], endpointRef{objIdx: wIdx, pin: pStart, isIn: false})
			atVertex[cur] = append(atVertex[cur], endpointRef{objIdx: wIdx, pin: pEnd, isIn: false})
		}
	}

	// Link endpoints at each key vertex
	for _, v := range keys {
		refs := atVertex[v]
		if len(refs) == 2 {
			linkObjs(refs[0].objIdx, refs[0].pin, refs[0].isIn, refs[1].objIdx, refs[1].pin, refs[1].isIn)
		} else if len(refs) >= 3 {
			ex := int32(7)
			jIdx := len(c.Objects)
			c.Objects = append(c.Objects, pbs.Object{
				TypeID:    pbs.TypeJunction,
				TypeName:  "Junction (1bit)",
				ID:        allocID(),
				Orient:    uint32(len(refs)),
				JuncExtra: &ex,
				X1:        v.x,
				Y1:        v.y,
				X2:        -1,
				Y2:        -1,
				U1:        -1,
				PadHex:    "0000ffff",
				Pins:      []pbs.PinConn{},
			})
			for k, ref := range refs {
				linkObjs(jIdx, int32(k+1), false, ref.objIdx, ref.pin, ref.isIn)
			}
		}
	}
}
