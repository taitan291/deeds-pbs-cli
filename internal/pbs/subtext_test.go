package pbs_test

import (
	"bytes"
	"testing"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
)

// Since V=1.031 the label is followed by a second string, such as the name of
// the embedded FSM or circuit block that the object shows.
func TestSecondLabel(t *testing.T) {
	const labels = "\x03\x00\x00\x00LIN" + "\x05\x00\x00\x00Block"
	for _, version := range []string{"1.031", "1.033", "1.037", "1.043"} {
		raw, err := pbs.Marshal(&pbs.Circuit{
			Version: version,
			Objects: []pbs.Object{{TypeID: 0x0370, ID: 0x10, Label: "LIN", SubText: "Block"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte(labels)) {
			t.Errorf("V=%s: second label not written after the label", version)
		}
		c, err := pbs.Parse(raw)
		if err != nil {
			t.Errorf("V=%s: %v", version, err)
			continue
		}
		if o := c.Objects[0]; o.Label != "LIN" || o.SubText != "Block" {
			t.Errorf("V=%s: got labels %q and %q", version, o.Label, o.SubText)
		}
	}
}
