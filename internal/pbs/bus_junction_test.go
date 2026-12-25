package pbs_test

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/netlist"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
)

// A bus junction as Deeds-DcS writes it (V=1.026): like 0x0390, it has an int32
// between orient and the coordinates.
const busJunctionRecord = "ff0f 900c d0030000 03000000 07000000 18000000 12000000" +
	"ffffffff ffffffff ffffffff 0000ffff 00000000" +
	"01000000 0104800c 10000000 02000000 0104800c 20000000 03000000 0104800c 30000000" +
	"ffffffff ffffffff 00000000 00000000"

func TestBusJunctionRecord(t *testing.T) {
	record, err := hex.DecodeString(strings.ReplaceAll(busJunctionRecord, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	raw.WriteString("\x1fd-DcS Circuit File (V= 1.026)\r\n")
	raw.Write(make([]byte, 28))
	raw.Write([]byte{1, 0, 0, 0})
	raw.Write(record)

	c, err := pbs.Parse(raw.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	o := c.Objects[0]
	if o.X1 != 24 || o.Y1 != 18 || o.JuncExtra == nil || *o.JuncExtra != 7 || len(o.Pins) != 3 {
		t.Errorf("bus junction misread: %+v", o)
	}
	out, err := pbs.Marshal(c)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Equal(out, raw.Bytes()) {
		t.Error("round trip changed the file")
	}
	if g := netlist.Extract(c); len(g.Components) != 0 {
		t.Errorf("bus junction listed as a component: %+v", g.Components)
	}
}
