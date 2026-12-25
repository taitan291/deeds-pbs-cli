package pbs_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
)

var metaSamples = []struct {
	version    string
	fixed, mid []uint32
	signalSize int
}{
	{"1.023", []uint32{0, 5}, nil, 20},
	{"1.028", []uint32{0, 4}, nil, 20},
	{"1.031", []uint32{0, 0, 0, 5}, []uint32{0}, 77},
	{"1.033", []uint32{0, 0, 0, 8}, []uint32{0}, 77},
	{"1.037", []uint32{0, 0, 0, 7, 20, 0}, []uint32{0}, 77},
	{"1.043", []uint32{0, 0, 2, 0x2CCE8116, 0x80A1C3C7, 0, 5, 20, 1, 0}, []uint32{0}, 77},
}

// Signal entries and embedded files contain the 0x0FFF object marker, so the
// reader must walk the metadata instead of searching for it.
func TestMetadataWithSignalsAndEmbeddedFiles(t *testing.T) {
	for _, s := range metaSamples {
		t.Run(s.version, func(t *testing.T) {
			var meta bytes.Buffer
			u32 := func(vs ...uint32) { _ = binary.Write(&meta, binary.LittleEndian, vs) }
			str := func(v string) { u32(uint32(len(v))); meta.WriteString(v) }
			embedded := func(name, data string) {
				u32(1)
				str(name)
				_ = binary.Write(&meta, binary.LittleEndian, float64(43408.5))
				str(data)
			}
			u32(s.fixed...)
			embedded("Fsm", "\xff\x0fFSM data")
			embedded("Block", "nested circuit")
			u32(s.mid...)
			str("TestSequence")
			u32(2)
			for id := byte(0x10); id <= 0x20; id += 0x10 {
				entry := make([]byte, s.signalSize)
				copy(entry, []byte{0xFF, 0x0F, 0xB0, 0x03, id})
				meta.Write(entry)
			}
			u32(0)

			header := fmt.Sprintf("d-DcS Circuit File (V= %s)\r\n", s.version)
			raw := append([]byte{byte(len(header))}, header...)
			raw = append(raw, meta.Bytes()...)
			raw = append(raw, 0, 0, 0, 0) // object count

			c, err := pbs.Parse(raw)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if len(c.Objects) != 0 {
				t.Errorf("got %d objects, want 0", len(c.Objects))
			}
			if c.HeaderHex != hex.EncodeToString(meta.Bytes()) {
				t.Error("metadata was not kept as is")
			}
			out, err := pbs.Marshal(c)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if !bytes.Equal(out, raw) {
				t.Error("round trip changed the file")
			}
		})
	}
}

func TestDefaultMetadataReadsBack(t *testing.T) {
	for _, s := range metaSamples {
		raw, err := pbs.Marshal(&pbs.Circuit{Version: s.version})
		if err != nil {
			t.Fatal(err)
		}
		if c, err := pbs.Parse(raw); err != nil || len(c.Objects) != 0 {
			t.Errorf("V=%s: empty circuit: %v", s.version, err)
		}
	}
}
