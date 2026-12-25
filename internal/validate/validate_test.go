package validate_test

import (
	"testing"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/validate"
)

// junctionCircuit links one junction directly to the pins of n outputs.
func junctionCircuit(n int) *pbs.Circuit {
	const junctionID = 0x1000
	j := pbs.Object{TypeID: pbs.TypeJunction, ID: junctionID, Orient: uint32(n)}
	c := &pbs.Circuit{Version: "1.026"}
	for i := 1; i <= n; i++ {
		id := uint32(0x10 * i)
		j.Pins = append(j.Pins, pbs.PinConn{LocalPin: int32(i), RemotePin: 1, RemoteType: pbs.TypeOutput1Bit, RemoteID: id})
		c.Objects = append(c.Objects, pbs.Object{
			TypeID: pbs.TypeOutput1Bit,
			ID:     id,
			Pins:   []pbs.PinConn{{LocalPin: 1, RemotePin: uint8(i), RemoteType: pbs.TypeJunction, RemoteID: junctionID}},
		})
	}
	c.Objects = append(c.Objects, j)
	return c
}

func TestJunctionDegree(t *testing.T) {
	for n, wantIssues := range map[int]int{3: 0, 4: 0, 5: 1} {
		if issues := validate.Check(junctionCircuit(n)); len(issues) != wantIssues {
			t.Errorf("%d-way junction: got %d issues, want %d: %+v", n, len(issues), wantIssues, issues)
		}
	}
}
