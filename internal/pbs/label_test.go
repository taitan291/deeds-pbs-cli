package pbs_test

import (
	"encoding/json"
	"testing"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
)

func TestLabelSurvivesJSON(t *testing.T) {
	for name, tc := range map[string]struct{ label, wantHex string }{
		"ASCII": {"A", ""},
		"UTF-8": {"入力", ""},
		"CP932": {"\x93\xfc\x97\xcd", "93fc97cd"}, // "入力" as saved by Deeds-DcS
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := pbs.Marshal(&pbs.Circuit{
				Version: "1.026",
				Objects: []pbs.Object{{TypeID: pbs.TypeOutput1Bit, ID: 0x10, Label: tc.label}},
			})
			if err != nil {
				t.Fatal(err)
			}
			c, err := pbs.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Objects[0].LabelHex; got != tc.wantHex {
				t.Errorf("label_hex = %q, want %q", got, tc.wantHex)
			}

			dump, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			var back pbs.Circuit
			if err := json.Unmarshal(dump, &back); err != nil {
				t.Fatal(err)
			}
			packed, err := pbs.Marshal(&back)
			if err != nil {
				t.Fatal(err)
			}
			if string(packed) != string(raw) {
				t.Error("dump and pack changed the file")
			}
		})
	}
}
