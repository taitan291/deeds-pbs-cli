package pbs

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"unicode/utf8"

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
	var firstObj int
	if isV1043 {
		firstObj = 0x64
	} else {
		firstObj = 0x40
	}
	// Fallback: locate first 0x0FFF if header size differs across minor versions
	if firstObj+2 > len(data) || binary.LittleEndian.Uint16(data[firstObj:firstObj+2]) != MagicObject {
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
		Objects:    make([]Object, 0, count),
	}

	pos := firstObj
	for i := 0; i < count; i++ {
		if pos+8 > len(data) {
			return nil, fmt.Errorf("unexpected EOF at object %d (offset 0x%x)", i, pos)
		}
		magic := binary.LittleEndian.Uint16(data[pos : pos+2])
		if magic != MagicObject {
			return nil, fmt.Errorf("object %d at 0x%x: expected magic 0x0fff, got 0x%04x", i, pos, magic)
		}
		typeID := binary.LittleEndian.Uint16(data[pos+2 : pos+4])
		objID := binary.LittleEndian.Uint32(data[pos+4 : pos+8])
		off := pos + 8

		var sigHex string
		if isV1043 {
			if off+33 > len(data) {
				return nil, fmt.Errorf("object %d: EOF reading V=1.043 signature", i)
			}
			sigHex = hex.EncodeToString(data[off : off+33])
			off += 33
		}

		orient := binary.LittleEndian.Uint32(data[off : off+4])
		off += 4

		var juncExtra *int32
		if typeID == TypeJunction {
			v := int32(binary.LittleEndian.Uint32(data[off : off+4]))
			juncExtra = &v
			off += 4
		}

		if off+28 > len(data) {
			return nil, fmt.Errorf("object %d: EOF reading coords/label", i)
		}
		x1 := int32(binary.LittleEndian.Uint32(data[off : off+4]))
		y1 := int32(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		x2 := int32(binary.LittleEndian.Uint32(data[off+8 : off+12]))
		y2 := int32(binary.LittleEndian.Uint32(data[off+12 : off+16]))
		u1 := int32(binary.LittleEndian.Uint32(data[off+16 : off+20]))
		padHex := hex.EncodeToString(data[off+20 : off+24])
		sLen := int(binary.LittleEndian.Uint32(data[off+24 : off+28]))
		off += 28

		if sLen < 0 || off+sLen > len(data) {
			return nil, fmt.Errorf("object %d: invalid label length %d at 0x%x", i, sLen, off)
		}
		label := string(data[off : off+sLen])
		off += sLen

		var subText string
		if hasSubText(version) {
			if off+4 > len(data) {
				return nil, fmt.Errorf("object %d: EOF reading second label", i)
			}
			n := int(binary.LittleEndian.Uint32(data[off : off+4]))
			off += 4
			if n < 0 || n > len(data)-off {
				return nil, fmt.Errorf("object %d: invalid second label length %d at 0x%x", i, n, off)
			}
			subText = string(data[off : off+n])
			off += n
		}

		pins := make([]PinConn, 0)
		for {
			if off+4 > len(data) {
				return nil, fmt.Errorf("object %d: EOF in pin list", i)
			}
			pidx := int32(binary.LittleEndian.Uint32(data[off : off+4]))
			off += 4
			if pidx == -1 {
				break
			}
			if off+8 > len(data) {
				return nil, fmt.Errorf("object %d: EOF reading pin target", i)
			}
			pins = append(pins, PinConn{
				LocalPin:   pidx,
				RemotePin:  data[off],
				Flags:      data[off+1],
				RemoteType: binary.LittleEndian.Uint16(data[off+2 : off+4]),
				RemoteID:   binary.LittleEndian.Uint32(data[off+4 : off+8]),
			})
			off += 8
		}

		// Determine end of object trailer
		nxt := len(data)
		if i+1 < count {
			nxt = findNextObject(data, off)
			if nxt == -1 {
				return nil, fmt.Errorf("object %d: could not locate next object marker after 0x%x", i, off)
			}
		}
		tailHex := hex.EncodeToString(data[off:nxt])

		c.Objects = append(c.Objects, Object{
			TypeID:    typeID,
			TypeName:  cat.Name(typeID),
			ID:        objID,
			SigV1043:  sigHex,
			Orient:    orient,
			JuncExtra: juncExtra,
			X1:        x1,
			Y1:        y1,
			X2:        x2,
			Y2:        y2,
			U1:        u1,
			PadHex:    padHex,
			Label:     label,
			LabelHex:  hexIfNotUTF8(label),
			SubText:   subText,
			SubHex:    hexIfNotUTF8(subText),
			Pins:      pins,
			TailHex:   tailHex,
		})
		pos = nxt
	}

	return c, nil
}

// hexIfNotUTF8 returns the bytes of s as hex when JSON could not hold them, or "".
func hexIfNotUTF8(s string) string {
	if utf8.ValidString(s) {
		return ""
	}
	return hex.EncodeToString([]byte(s))
}

// findNextObject finds the next 0x0FFF record boundary while avoiding false hits inside
// 00 00 ff ff 0f 00 00 00 (15-char label length following pad).
func findNextObject(data []byte, start int) int {
	sp := start
	for {
		idx := bytes.Index(data[sp:], []byte{0xFF, 0x0F})
		if idx == -1 {
			return -1
		}
		cand := sp + idx
		if cand+8 <= len(data) {
			oid := binary.LittleEndian.Uint32(data[cand+4 : cand+8])
			if oid != 0 && (oid&0xF) == 0 && oid < 0x100000 {
				return cand
			}
		}
		sp = cand + 2
	}
}
