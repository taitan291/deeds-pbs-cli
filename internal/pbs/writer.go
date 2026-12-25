package pbs

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
)

func WriteFile(path string, c *Circuit) error {
	data, err := Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// Marshal serializes a Circuit back to binary .pbs format (supports V=1.026 and V=1.043).
func Marshal(c *Circuit) ([]byte, error) {
	var buf bytes.Buffer

	hdrText := c.HeaderText
	if hdrText == "" {
		ver := c.Version
		if ver == "" {
			ver = "1.026"
		}
		hdrText = fmt.Sprintf("d-DcS Circuit File (V= %s)\r\n", ver)
	}
	if len(hdrText) > 255 {
		return nil, fmt.Errorf("header text too long: %d", len(hdrText))
	}
	buf.WriteByte(byte(len(hdrText)))
	buf.WriteString(hdrText)

	isV1043 := c.IsV1043()
	if c.HeaderHex != "" {
		meta, err := hex.DecodeString(c.HeaderHex)
		if err != nil {
			return nil, fmt.Errorf("invalid header_meta_hex: %w", err)
		}
		buf.Write(meta)
	} else if !isV1043 {
		// Default V=1.026 metadata: [0, 5, 0, 0, 0, 0, 0] (28 bytes)
		var meta [7]uint32
		meta[1] = 5
		_ = binary.Write(&buf, binary.LittleEndian, meta)
	} else {
		// Default V=1.043 metadata (64 bytes)
		meta := make([]byte, 64)
		buf.Write(meta)
	}

	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(c.Objects)))

	for i, o := range c.Objects {
		_ = binary.Write(&buf, binary.LittleEndian, MagicObject)
		_ = binary.Write(&buf, binary.LittleEndian, o.TypeID)
		_ = binary.Write(&buf, binary.LittleEndian, o.ID)

		if isV1043 {
			sig := make([]byte, 33)
			if o.SigV1043 != "" {
				b, err := hex.DecodeString(o.SigV1043)
				if err != nil || len(b) != 33 {
					return nil, fmt.Errorf("object %d: sig_v1043_hex must be 33 bytes", i)
				}
				sig = b
			}
			buf.Write(sig)
		}

		_ = binary.Write(&buf, binary.LittleEndian, o.Orient)

		if o.TypeID == TypeJunction {
			ex := int32(7)
			if o.JuncExtra != nil {
				ex = *o.JuncExtra
			}
			_ = binary.Write(&buf, binary.LittleEndian, ex)
		}

		_ = binary.Write(&buf, binary.LittleEndian, o.X1)
		_ = binary.Write(&buf, binary.LittleEndian, o.Y1)
		_ = binary.Write(&buf, binary.LittleEndian, o.X2)
		_ = binary.Write(&buf, binary.LittleEndian, o.Y2)
		_ = binary.Write(&buf, binary.LittleEndian, o.U1)

		pad := []byte{0x00, 0x00, 0xFF, 0xFF}
		if o.PadHex != "" {
			b, err := hex.DecodeString(o.PadHex)
			if err != nil || len(b) != 4 {
				return nil, fmt.Errorf("object %d: pad_hex must be 4 bytes", i)
			}
			pad = b
		}
		buf.Write(pad)

		if err := writeString(&buf, o.Label, o.LabelHex); err != nil {
			return nil, fmt.Errorf("object %d: label_hex: %w", i, err)
		}

		if hasSubText(c.Version) {
			if err := writeString(&buf, o.SubText, o.SubHex); err != nil {
				return nil, fmt.Errorf("object %d: sub_text_hex: %w", i, err)
			}
		}

		for _, p := range o.Pins {
			_ = binary.Write(&buf, binary.LittleEndian, p.LocalPin)
			buf.WriteByte(p.RemotePin)
			buf.WriteByte(p.Flags)
			_ = binary.Write(&buf, binary.LittleEndian, p.RemoteType)
			_ = binary.Write(&buf, binary.LittleEndian, p.RemoteID)
		}
		_ = binary.Write(&buf, binary.LittleEndian, int32(-1))

		if o.TailHex != "" {
			tail, err := hex.DecodeString(o.TailHex)
			if err != nil {
				return nil, fmt.Errorf("object %d: invalid tail_hex: %w", i, err)
			}
			buf.Write(tail)
		} else {
			buf.Write(defaultTailV1026(o.TypeID))
		}
	}

	return buf.Bytes(), nil
}

// writeString writes a u32 length and the bytes of rawHex, or of s if rawHex is empty.
func writeString(buf *bytes.Buffer, s, rawHex string) error {
	b := []byte(s)
	if rawHex != "" {
		var err error
		if b, err = hex.DecodeString(rawHex); err != nil {
			return err
		}
	}
	_ = binary.Write(buf, binary.LittleEndian, uint32(len(b)))
	buf.Write(b)
	return nil
}

// defaultTailV1026 returns a valid V=1.026 trailer for newly synthesized objects.
func defaultTailV1026(typeID uint16) []byte {
	if typeID == TypeInputSw {
		// Verified V=1.026 Input Switch default stimulus trailer ("Default")
		var buf bytes.Buffer
		_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(7))
		buf.WriteString("Default")
		_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
		_ = binary.Write(&buf, binary.LittleEndian, int32(-1))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(2))
		// Minimal default timing sequence bytes (matches Example_ExorFunction.pbs Input A)
		buf.Write([]byte{0x00, 0x30, 0x0b, 0x00, 0x00, 0xb0, 0x0c, 0x00, 0x00, 0x00, 0x00, 0x00})
		return buf.Bytes()
	}
	if typeID == 0x03D0 { // Constant '0'
		return []byte{
			0x00, 0x00, 0x00, 0x00,
			0x00, 0x00, 0x00, 0x00,
			0x00, 0x00, 0x00, 0x00,
		}
	}
	if typeID == 0x03C0 { // Constant '1'
		return []byte{
			0x01, 0x00, 0x00, 0x00,
			0x00, 0x00, 0x00, 0x00,
			0x00, 0x00, 0x00, 0x00,
		}
	}
	// Standard 12-byte V=1.026 trailer: -1, 0, 0
	return []byte{
		0xFF, 0xFF, 0xFF, 0xFF,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
	}
}
