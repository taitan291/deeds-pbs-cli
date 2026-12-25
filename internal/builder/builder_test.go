package builder_test

import (
	"bytes"
	"testing"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/builder"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/catalog"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/sim"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/validate"
)

func i32(v int32) *int32 { return &v }

func TestBuildValidateRoundTripSimHalfAdder(t *testing.T) {
	spec := &builder.CircuitSpec{
		Components: []builder.ComponentSpec{
			{Name: "A", Type: "INPUT", Label: "A", X: i32(8), Y: i32(16)},
			{Name: "B", Type: "INPUT", Label: "B", X: i32(8), Y: i32(40)},
			{Name: "U_XOR", Type: "XOR2"},
			{Name: "U_AND", Type: "AND2"},
			{Name: "S", Type: "OUTPUT", Label: "S"},
			{Name: "C", Type: "OUTPUT", Label: "C"},
		},
		Connections: []builder.ConnectionSpec{
			{From: "A.out", To: "U_XOR.in0"},
			{From: "B.out", To: "U_XOR.in1"},
			{From: "A.out", To: "U_AND.in0"},
			{From: "B.out", To: "U_AND.in1"},
			{From: "U_XOR.out", To: "S.in"},
			{From: "U_AND.out", To: "C.in"},
		},
	}

	c, err := builder.Build(spec)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if issues := validate.Check(c); len(issues) > 0 {
		t.Fatalf("validate failed on built circuit: %+v", issues)
	}

	// Binary .pbs round-trip check: Marshal -> Parse -> Marshal
	raw1, err := pbs.Marshal(c)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	parsed, err := pbs.Parse(raw1)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if issues := validate.Check(parsed); len(issues) > 0 {
		t.Fatalf("validate failed after round-trip: %+v", issues)
	}
	raw2, err := pbs.Marshal(parsed)
	if err != nil {
		t.Fatalf("second Marshal failed: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("round-trip binary mismatch (len %d vs %d)", len(raw1), len(raw2))
	}

	// Combinational truth table verification
	_, _, rows, err := sim.TruthTable(parsed)
	if err != nil {
		t.Fatalf("TruthTable failed: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("expected 4 truth table rows, got %d", len(rows))
	}
	for _, r := range rows {
		a, b := r.Inputs["A"], r.Inputs["B"]
		wantS, wantC := a^b, a&b
		if r.Outputs["S"] != wantS || r.Outputs["C"] != wantC {
			t.Errorf("A=%d B=%d: got S=%d C=%d, want S=%d C=%d",
				a, b, r.Outputs["S"], r.Outputs["C"], wantS, wantC)
		}
	}
}

func TestBuildRailsAndOpenEndedPathStubs(t *testing.T) {
	// Downward switches + PLA-style vertical rails (one via `rails`, one via `path` with open-ended stub)
	spec := &builder.CircuitSpec{
		Components: []builder.ComponentSpec{
			{Name: "A", Type: "INPUT", Label: "A", X: i32(12), Y: i32(8), Orient: 3},
			{Name: "B", Type: "INPUT", Label: "B", X: i32(32), Y: i32(8), Orient: 3},
			{Name: "G_AND", Type: "AND2", X: i32(60), Y: i32(48)},
			{Name: "G_OR", Type: "OR2", X: i32(60), Y: i32(72)},
			{Name: "Y_AND", Type: "OUTPUT", Label: "Y_AND", X: i32(96), Y: i32(48)},
			{Name: "Y_OR", Type: "OUTPUT", Label: "Y_OR", X: i32(96), Y: i32(72)},
		},
		Rails: []builder.RailSpec{
			{Source: "B.out", X: 36},
		},
		Connections: []builder.ConnectionSpec{
			// Fold-back path creates an aligned open-ended PLA stub down to Y=90
			{From: "A.out", To: "G_AND.in0", Path: [][2]int32{{16, 90}, {16, 42}}},
			{From: "A.out", To: "G_OR.in0", Path: [][2]int32{{16, 66}}},
			{From: "B.out", To: "G_AND.in1"},
			{From: "B.out", To: "G_OR.in1"},
			{From: "G_AND.out", To: "Y_AND.in"},
			{From: "G_OR.out", To: "Y_OR.in"},
		},
	}

	c, err := builder.Build(spec)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if issues := validate.Check(c); len(issues) > 0 {
		t.Fatalf("validate failed: %+v", issues)
	}
	for _, o := range c.Objects {
		if o.TypeID == pbs.TypeJunction && o.Orient != 3 {
			t.Errorf("expected only 3-way junctions, got orient=%d on 0x%04x", o.Orient, o.ID)
		}
	}

	_, _, rows, err := sim.TruthTable(c)
	if err != nil {
		t.Fatalf("TruthTable failed: %v", err)
	}
	for _, r := range rows {
		a, b := r.Inputs["A"], r.Inputs["B"]
		if r.Outputs["Y_AND"] != (a&b) || r.Outputs["Y_OR"] != (a|b) {
			t.Errorf("A=%d B=%d: got Y_AND=%d Y_OR=%d", a, b, r.Outputs["Y_AND"], r.Outputs["Y_OR"])
		}
	}
}

func TestRotateAndUnrotateOffset(t *testing.T) {
	dx, dy := int32(14), int32(-4)
	for ori := uint32(0); ori < 4; ori++ {
		rx, ry := catalog.RotateOffset(dx, dy, ori)
		ux, uy := catalog.UnrotateOffset(rx, ry, ori)
		if ux != dx || uy != dy {
			t.Errorf("orient=%d: round-trip got (%d,%d), want (%d,%d)", ori, ux, uy, dx, dy)
		}
	}
}

func TestBuildFourWayJunctionFromPaths(t *testing.T) {
	spec := &builder.CircuitSpec{
		Components: []builder.ComponentSpec{
			{Name: "A", Type: "INPUT", X: i32(8), Y: i32(44)},
			{Name: "Y1", Type: "OUTPUT", X: i32(80), Y: i32(24)},
			{Name: "Y2", Type: "OUTPUT", X: i32(80), Y: i32(44)},
			{Name: "Y3", Type: "OUTPUT", X: i32(80), Y: i32(64)},
		},
		Connections: []builder.ConnectionSpec{
			{From: "A.out", To: "Y1.in", Path: [][2]int32{{50, 40}, {50, 20}}},
			{From: "A.out", To: "Y2.in", Path: [][2]int32{{50, 40}}},
			{From: "A.out", To: "Y3.in", Path: [][2]int32{{50, 40}, {50, 60}}},
		},
	}
	c, err := builder.Build(spec)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if issues := validate.Check(c); len(issues) > 0 {
		t.Fatalf("validate failed: %+v", issues)
	}
	for _, o := range c.Objects {
		if o.TypeID == pbs.TypeJunction && (o.Orient != 4 || *o.JuncExtra != 7) {
			t.Errorf("got orient=%d junc_extra=%d, want 4 and 7", o.Orient, *o.JuncExtra)
		}
	}
}
