package pbs_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/validate"
)

// fileBuilder writes .pbs bytes by hand, independently of pbs.Marshal.
type fileBuilder struct{ bytes.Buffer }

func (b *fileBuilder) u32(vs ...uint32) {
	for _, v := range vs {
		_ = binary.Write(b, binary.LittleEndian, v)
	}
}

func (b *fileBuilder) str(s string) {
	b.u32(uint32(len(s)))
	b.WriteString(s)
}

func (b *fileBuilder) marker(typeID uint16, id uint32) {
	_ = binary.Write(b, binary.LittleEndian, []uint16{pbs.MagicObject, typeID})
	b.u32(id)
}

func (b *fileBuilder) embeddedFile(name, data string) {
	b.str(name)
	_ = binary.Write(b, binary.LittleEndian, float64(43408.5))
	b.str(data)
}

const none = 0xFFFFFFFF

type link struct {
	pin        uint32
	remotePin  uint8
	remoteType uint16
	remoteID   uint32
}

func (b *fileBuilder) object(sig []byte, typeID uint16, id uint32, label string, subText *string, trailer []uint32, links ...link) {
	b.marker(typeID, id)
	b.Write(sig)
	b.u32(uint32(len(links))) // orient: number of connections for junctions
	if pbs.IsJunction(typeID) {
		b.u32(7)
	}
	b.u32(8, 16, none, none, none, 0xFFFF0000)
	b.str(label)
	if subText != nil {
		b.str(*subText)
	}
	for _, l := range links {
		b.u32(l.pin)
		b.Write([]byte{l.remotePin, 0})
		_ = binary.Write(b, binary.LittleEndian, l.remoteType)
		b.u32(l.remoteID)
	}
	b.u32(none)
	b.u32(trailer...)
}

type sample struct {
	version    string
	fixed      []uint32
	mid        []uint32
	signalSize int
	subText    bool
}

var samples = []sample{
	{"1.023", []uint32{0, 5}, nil, 20, false},
	{"1.028", []uint32{0, 4}, nil, 20, false},
	{"1.031", []uint32{0, 0, 0, 5}, []uint32{0}, 77, true},
	{"1.033", []uint32{0, 0, 0, 8}, []uint32{0}, 77, true},
	{"1.037", []uint32{0, 0, 0, 7, 20, 0}, []uint32{0}, 77, true},
	{"1.043", []uint32{0, 0, 2, 0x2CCE8116, 0x80A1C3C7, 0, 5, 20, 1, 0}, []uint32{0}, 77, true},
}

// build returns a file with full metadata and a bus junction linked to n components.
func (s sample) build(n int) []byte {
	b := &fileBuilder{}
	header := fmt.Sprintf("d-DcS Circuit File (V= %s)\r\n", s.version)
	b.WriteByte(byte(len(header)))
	b.WriteString(header)
	b.u32(s.fixed...)
	b.u32(1)
	b.embeddedFile("Fsm", "\xff\x0fFSM data")
	b.u32(1)
	b.embeddedFile("Block", "nested circuit")
	b.u32(s.mid...)
	b.str("TestSequence")
	b.u32(2)
	for i := range 2 {
		start := b.Len()
		b.marker(0x03B0, uint32(0x10*(i+1)))
		b.Write(make([]byte, s.signalSize-(b.Len()-start)-4))
		b.u32(1)
	}
	b.u32(0, uint32(n+1))

	var sub *string
	if s.subText {
		text := "Block"
		sub = &text
	}
	var sig []byte
	if s.version == "1.043" {
		sig = bytes.Repeat([]byte{0x5A}, 33)
	}
	links := make([]link, n)
	for i := range links {
		// The label is the CP932 bytes Deeds-DcS writes for a Japanese "output".
		id := uint32(0x10 * (i + 1))
		links[i] = link{uint32(i + 1), 0, 0x03E0, id}
		// The trailer refers to another object, as a text note does: marker, type and ID.
		b.object(sig, 0x03E0, id, "\x8fo\x97\xcd", sub, []uint32{none, 0, 0, 0x4003_0FFF, 0x940, 0, 0},
			link{0, uint8(i + 1), pbs.TypeBusJunct, 0x1000})
	}
	b.object(sig, pbs.TypeBusJunct, 0x1000, "", sub, []uint32{none, 0, 0}, links...)
	return b.Bytes()
}

func TestVersionsRoundTrip(t *testing.T) {
	for _, s := range samples {
		for _, n := range []int{3, 4} { // 3-way and 4-way junction on component pins
			t.Run(fmt.Sprintf("%s/%d-way", s.version, n), func(t *testing.T) {
				raw := s.build(n)
				c := checkRoundTrip(t, raw)
				if len(c.Objects) != n+1 {
					t.Fatalf("got %d objects, want %d", len(c.Objects), n+1)
				}
				j := c.Objects[n]
				if j.TypeID != pbs.TypeBusJunct || j.JuncExtra == nil || *j.JuncExtra != 7 || len(j.Pins) != n {
					t.Errorf("bus junction misread: %+v", j)
				}
				if s.subText && j.SubText != "Block" {
					t.Errorf("got second label %q, want %q", j.SubText, "Block")
				}
			})
		}
	}
}

func TestDefaultMetadataReadsBack(t *testing.T) {
	for _, s := range samples {
		raw, err := pbs.Marshal(&pbs.Circuit{Version: s.version})
		if err != nil {
			t.Fatal(err)
		}
		if c, err := pbs.Parse(raw); err != nil || len(c.Objects) != 0 {
			t.Errorf("V=%s: empty circuit: %v", s.version, err)
		}
	}
}

func TestTruncatedFileIsAnError(t *testing.T) {
	for _, s := range samples {
		raw := s.build(3)
		for n := range len(raw) - 12 { // the last trailer has no known length
			if _, err := pbs.Parse(raw[:n:n]); err == nil {
				t.Fatalf("V=%s: no error for %d of %d bytes", s.version, n, len(raw))
			}
		}
	}
}

// TestGenuineFiles checks files saved by Deeds-DcS, which are not in the
// repository. Set DEEDS_PBS_SAMPLES to a directory of .pbs files to run it.
func TestGenuineFiles(t *testing.T) {
	dir := os.Getenv("DEEDS_PBS_SAMPLES")
	if dir == "" {
		t.Skip("DEEDS_PBS_SAMPLES is not set")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.pbs"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no .pbs files in %s (%v)", dir, err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			checkRoundTrip(t, raw)
		})
	}
}

// checkRoundTrip parses raw, validates it, and writes it back through the raw JSON form.
func checkRoundTrip(t *testing.T, raw []byte) *pbs.Circuit {
	t.Helper()
	c, err := pbs.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if issues := validate.Check(c); len(issues) > 0 {
		t.Errorf("validate: %+v", issues)
	}
	dump, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back pbs.Circuit
	if err := json.Unmarshal(dump, &back); err != nil {
		t.Fatal(err)
	}
	out, err := pbs.Marshal(&back)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Equal(out, raw) {
		t.Errorf("round trip changed the file (%d -> %d bytes)", len(raw), len(out))
	}
	return c
}
