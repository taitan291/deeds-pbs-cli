package validate

import (
	"fmt"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
)

type Issue struct {
	Severity string `json:"severity"` // "error" or "warning"
	ObjectID uint32 `json:"object_id"`
	Message  string `json:"message"`
}

// Check verifies structural integrity of a Circuit (unique IDs, bidirectional pin links, wire orientation).
func Check(c *pbs.Circuit) []Issue {
	var issues []Issue
	byID := make(map[uint32]*pbs.Object, len(c.Objects))

	for i := range c.Objects {
		o := &c.Objects[i]
		if _, dup := byID[o.ID]; dup {
			issues = append(issues, Issue{
				Severity: "error",
				ObjectID: o.ID,
				Message:  fmt.Sprintf("duplicate object ID 0x%04x", o.ID),
			})
		}
		byID[o.ID] = o

		if o.TypeID == pbs.TypeWire || o.TypeID == pbs.TypeBusWire {
			if o.Orient == 4 && (o.Y1 != o.Y2 || o.X1 > o.X2) {
				issues = append(issues, Issue{
					Severity: "error",
					ObjectID: o.ID,
					Message:  fmt.Sprintf("horizontal wire (orient=4) has non-normalized coords (%d,%d)-(%d,%d)", o.X1, o.Y1, o.X2, o.Y2),
				})
			}
			if o.Orient == 5 && (o.X1 != o.X2 || o.Y1 > o.Y2) {
				issues = append(issues, Issue{
					Severity: "error",
					ObjectID: o.ID,
					Message:  fmt.Sprintf("vertical wire (orient=5) has non-normalized coords (%d,%d)-(%d,%d)", o.X1, o.Y1, o.X2, o.Y2),
				})
			}
		}
	}

	// Verify bidirectional pin pointers
	for _, o := range c.Objects {
		for _, p := range o.Pins {
			remote, ok := byID[p.RemoteID]
			if !ok {
				issues = append(issues, Issue{
					Severity: "error",
					ObjectID: o.ID,
					Message:  fmt.Sprintf("pin %d references missing object 0x%04x", p.LocalPin, p.RemoteID),
				})
				continue
			}
			if remote.TypeID != p.RemoteType {
				issues = append(issues, Issue{
					Severity: "error",
					ObjectID: o.ID,
					Message:  fmt.Sprintf("pin %d expects remote 0x%04x type 0x%04x, actual 0x%04x", p.LocalPin, p.RemoteID, p.RemoteType, remote.TypeID),
				})
			}
			foundBack := false
			for _, rp := range remote.Pins {
				if rp.LocalPin == int32(p.RemotePin) && rp.RemoteID == o.ID && int32(rp.RemotePin) == p.LocalPin {
					foundBack = true
					break
				}
			}
			if !foundBack {
				issues = append(issues, Issue{
					Severity: "error",
					ObjectID: o.ID,
					Message:  fmt.Sprintf("pin %d -> 0x%04x.pin%d missing reverse link", p.LocalPin, p.RemoteID, p.RemotePin),
				})
			}
		}
		// Files saved by Deeds-DcS contain 3-way and 4-way junctions, attached to wires or directly to component pins.
		if o.TypeID == pbs.TypeJunction && o.Orient > 4 {
			issues = append(issues, Issue{
				Severity: "error",
				ObjectID: o.ID,
				Message:  fmt.Sprintf("junction has %d connections; at most 4 are possible", o.Orient),
			})
		}
	}

	return issues
}
