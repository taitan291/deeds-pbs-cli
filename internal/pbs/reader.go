package pbs

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/catalog"
)

var versionRe = regexp.MustCompile(`V=\s*([0-9]+\.[0-9]+)`)

func ReadFile(path string) (*Circuit, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

func Parse(data []byte) (*Circuit, error) {
	if len(data) < 64 {
		return nil, fmt.Errorf("file too short (%d bytes)", len(data))
	}
	hdrLen := int(data[0])
	if 1+hdrLen >= len(data) {
		return nil, fmt.Errorf("invalid header string length %d", hdrLen)
	}
	hdrText := string(data[1 : 1+hdrLen])
	m := versionRe.FindStringSubmatch(hdrText)
	if m == nil {
		return nil, fmt.Errorf("unrecognized Deeds-DcS header: %q", hdrText)
	}
	version := m[1]
	isV1043 := version >= "1.040"

	metaStart := 1 + hdrLen
	firstObj := 0x64
	if !isV1043 {
		var err error
		if firstObj, err = locateFirstObject(data, metaStart, version); err != nil {
			return nil, err
		}
	} else if firstObj+2 > len(data) || binary.LittleEndian.Uint16(data[firstObj:firstObj+2]) != MagicObject {
		// V=1.043 metadata is not decoded yet: fall back to the first 0x0FFF marker
		idx := bytes.Index(data[metaStart:], []byte{0xFF, 0x0F})
		if idx < 4 {
			return nil, fmt.Errorf("could not locate first object marker 0x0FFF")
		}
		firstObj = metaStart + idx
	}

	count := int(binary.LittleEndian.Uint32(data[firstObj-4 : firstObj]))
	metaBytes := data[metaStart : firstObj-4]

	cat := catalog.Default()
	c := &Circuit{
		Version:    version,
		HeaderText: hdrText,
		HeaderHex:  hex.EncodeToString(metaBytes),
		Objects:    make([]Object, 0, min(count, len(data)/minRecordSize)),
	}

	layout := recordLayout{sig: isV1043, subLabel: isV1043, subText: hasSubText(version)}
	pos := firstObj
	for i := 0; i < count; i++ {
		o, off, err := parseRecord(data, pos, layout)
		if err != nil {
			return nil, fmt.Errorf("object %d: %w", i, err)
		}

		// Determine end of object trailer
		nxt := len(data)
		if i+1 < count {
			nxt = findNextObject(data, off, layout)
			if nxt == -1 {
				return nil, fmt.Errorf("object %d: could not locate next object marker after 0x%x", i, off)
			}
		}
		o.TypeName = cat.Name(o.TypeID)
		o.TailHex = hex.EncodeToString(data[off:nxt])
		c.Objects = append(c.Objects, o)
		pos = nxt
	}

	return c, nil
}

// minRecordSize is the size of a record without label, pins and trailer.
const minRecordSize = 44

// recordLayout says which version-dependent fields an object record has.
type recordLayout struct {
	sig      bool // 33-byte block after the ID (V=1.043)
	subLabel bool // u32 after the label (V=1.043)
	subText  bool // length-prefixed string after the label (V=1.031-1.037)
}

// parseRecord decodes one object from its 0x0FFF marker up to the pin list
// terminator and returns the offset where its trailer starts.
func parseRecord(data []byte, pos int, l recordLayout) (Object, int, error) {
	var o Object
	off := pos
	// take returns the next n bytes, or nil past the end of the file.
	take := func(n int) []byte {
		if n < 0 || n > len(data)-off {
			return nil
		}
		b := data[off : off+n]
		off += n
		return b
	}
	i32 := func(b []byte) int32 { return int32(binary.LittleEndian.Uint32(b)) }

	b := take(8)
	if b == nil {
		return o, 0, fmt.Errorf("unexpected EOF at 0x%x", pos)
	}
	if magic := binary.LittleEndian.Uint16(b); magic != MagicObject {
		return o, 0, fmt.Errorf("expected magic 0x0fff at 0x%x, got 0x%04x", pos, magic)
	}
	o.TypeID = binary.LittleEndian.Uint16(b[2:])
	o.ID = binary.LittleEndian.Uint32(b[4:])

	if l.sig {
		if b = take(33); b == nil {
			return o, 0, fmt.Errorf("EOF reading V=1.043 signature")
		}
		o.SigV1043 = hex.EncodeToString(b)
	}
	if b = take(4); b == nil {
		return o, 0, fmt.Errorf("EOF reading orient")
	}
	o.Orient = binary.LittleEndian.Uint32(b)
	if IsJunction(o.TypeID) {
		if b = take(4); b == nil {
			return o, 0, fmt.Errorf("EOF reading junction field")
		}
		v := i32(b)
		o.JuncExtra = &v
	}
	if b = take(24); b == nil {
		return o, 0, fmt.Errorf("EOF reading coords")
	}
	o.X1, o.Y1, o.X2, o.Y2, o.U1 = i32(b), i32(b[4:]), i32(b[8:]), i32(b[12:]), i32(b[16:])
	o.PadHex = hex.EncodeToString(b[20:])

	readString := func(what string) (string, error) {
		n := take(4)
		if n == nil {
			return "", fmt.Errorf("EOF reading %s length", what)
		}
		size := binary.LittleEndian.Uint32(n)
		if uint64(size) > uint64(len(data)-off) {
			return "", fmt.Errorf("invalid %s length %d at 0x%x", what, size, off)
		}
		return string(take(int(size))), nil
	}
	var err error
	if o.Label, err = readString("label"); err != nil {
		return o, 0, err
	}
	if l.subLabel {
		if b = take(4); b == nil {
			return o, 0, fmt.Errorf("EOF reading V=1.043 sub_label")
		}
		o.SubLabel = binary.LittleEndian.Uint32(b)
	}
	if l.subText {
		if o.SubText, err = readString("second label"); err != nil {
			return o, 0, err
		}
	}

	o.Pins = make([]PinConn, 0)
	for {
		if b = take(4); b == nil {
			return o, 0, fmt.Errorf("EOF in pin list")
		}
		pin := i32(b)
		if pin == -1 {
			return o, off, nil
		}
		if b = take(8); b == nil {
			return o, 0, fmt.Errorf("EOF reading pin target")
		}
		o.Pins = append(o.Pins, PinConn{
			LocalPin:   pin,
			RemotePin:  b[0],
			Flags:      b[1],
			RemoteType: binary.LittleEndian.Uint16(b[2:]),
			RemoteID:   binary.LittleEndian.Uint32(b[4:]),
		})
	}
}

// findNextObject returns the offset of the next object at or after start, or -1.
// Trailers can hold 0x0FFF themselves (a text note stores a reference to the
// component it belongs to), so a candidate must decode as a whole record.
func findNextObject(data []byte, start int, l recordLayout) int {
	for sp := start; ; {
		idx := bytes.Index(data[sp:], []byte{0xFF, 0x0F})
		if idx == -1 {
			return -1
		}
		cand := sp + idx
		if o, _, err := parseRecord(data, cand, l); err == nil && plausibleRecord(&o) {
			return cand
		}
		sp = cand + 2
	}
}

// plausibleRecord rejects byte runs that decode as a record by chance.
func plausibleRecord(o *Object) bool {
	if o.ID == 0 || !strings.HasSuffix(o.PadHex, "ff") {
		return false
	}
	for _, p := range o.Pins {
		if p.LocalPin < 0 || p.LocalPin >= 1024 || p.RemoteID == 0 {
			return false
		}
	}
	return true
}
