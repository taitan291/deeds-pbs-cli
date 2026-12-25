package netlist

import (
	"fmt"
	"sort"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
)

type Terminal struct {
	ObjectID uint32 `json:"object_id"`
	TypeID   uint16 `json:"type_id"`
	TypeName string `json:"type_name"`
	Label    string `json:"label,omitempty"`
	Pin      int32  `json:"pin"`
}

type Net struct {
	ID        int        `json:"net_id"`
	Terminals []Terminal `json:"terminals"`
}

type Graph struct {
	Version    string       `json:"version"`
	Components []pbs.Object `json:"components"`
	Nets       []Net        `json:"nets"`
}

func isRoutingObj(typeID uint16) bool {
	return typeID == pbs.TypeWire || typeID == pbs.TypeBusWire || pbs.IsJunction(typeID)
}

type nodePin struct {
	oid uint32
	pin int32
}

// Extract traces all wire/junction/bus chains to build a logical netlist graph.
func Extract(c *pbs.Circuit) *Graph {
	byID := c.ByID()
	visited := make(map[nodePin]bool)
	nets := make([]Net, 0)
	comps := make([]pbs.Object, 0)

	for _, o := range c.Objects {
		if !isRoutingObj(o.TypeID) {
			comps = append(comps, o)
		}
	}

	netID := 1
	for _, o := range comps {
		for _, p := range o.Pins {
			start := nodePin{oid: o.ID, pin: p.LocalPin}
			if visited[start] {
				continue
			}
			// BFS across wires & junctions
			queue := []nodePin{start}
			visited[start] = true
			terms := make([]Terminal, 0)

			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				curObj, ok := byID[cur.oid]
				if !ok {
					continue
				}
				if !isRoutingObj(curObj.TypeID) {
					terms = append(terms, Terminal{
						ObjectID: curObj.ID,
						TypeID:   curObj.TypeID,
						TypeName: curObj.TypeName,
						Label:    curObj.Label,
						Pin:      cur.pin,
					})
				}
				for _, conn := range curObj.Pins {
					if !isRoutingObj(curObj.TypeID) && conn.LocalPin != cur.pin {
						continue
					}
					nxt := nodePin{oid: conn.RemoteID, pin: int32(conn.RemotePin)}
					if !visited[nxt] {
						visited[nxt] = true
						queue = append(queue, nxt)
					}
				}
			}

			if len(terms) > 0 {
				sort.Slice(terms, func(i, j int) bool {
					if terms[i].ObjectID != terms[j].ObjectID {
						return terms[i].ObjectID < terms[j].ObjectID
					}
					return terms[i].Pin < terms[j].Pin
				})
				nets = append(nets, Net{ID: netID, Terminals: terms})
				netID++
			}
		}
	}

	return &Graph{
		Version:    c.Version,
		Components: comps,
		Nets:       nets,
	}
}

func FormatTerminal(t Terminal) string {
	if t.Label != "" {
		return fmt.Sprintf("%s(%s:0x%04x).pin%d", t.TypeName, t.Label, t.ObjectID, t.Pin)
	}
	return fmt.Sprintf("%s(0x%04x).pin%d", t.TypeName, t.ObjectID, t.Pin)
}
