package pbs

import "fmt"

const (
	MagicObject uint16 = 0x0FFF

	TypeWire       uint16 = 0x0380
	TypeJunction   uint16 = 0x0390
	TypeBusWire    uint16 = 0x0C80
	TypeBusJunct   uint16 = 0x0C90
	TypeBusTap     uint16 = 0x0CB0
	TypeBusSplit   uint16 = 0x0CC0
	TypeInputSw    uint16 = 0x03B0
	TypeOutput1Bit uint16 = 0x03E0
)

// IsJunction reports whether typeID is a 1-bit or bus junction. Both carry an
// extra int32 after orient, and their orient holds the number of connections.
func IsJunction(typeID uint16) bool {
	return typeID == TypeJunction || typeID == TypeBusJunct
}

// PinConn represents one 12-byte connection entry in an object's pin list.
type PinConn struct {
	LocalPin   int32  `json:"local_pin"`
	RemotePin  uint8  `json:"remote_pin"`
	Flags      uint8  `json:"flags"` // 0x04 when pointing to a component's input pin, 0x00 otherwise
	RemoteType uint16 `json:"remote_type"`
	RemoteID   uint32 `json:"remote_id"`
}

// Object represents a single 0x0FFF-delimited record in a .pbs file.
type Object struct {
	TypeID    uint16 `json:"type_id"`
	TypeName  string `json:"type_name,omitempty"`
	ID        uint32 `json:"id"`
	SigV1043  string `json:"sig_v1043_hex,omitempty"` // 33-byte block present in V=1.043
	Orient    uint32 `json:"orient"`
	JuncExtra *int32 `json:"junc_extra,omitempty"` // extra int32 for 0x0390 / 0x0C90 junctions (7 in genuine files)
	X1        int32  `json:"x1"`
	Y1        int32  `json:"y1"`
	X2        int32  `json:"x2"`
	Y2        int32  `json:"y2"`
	U1        int32  `json:"u1"`                // wire bit-width, or bus (low16=width, high16=start), or -1
	PadHex    string `json:"pad_hex,omitempty"` // 4 bytes, usually "0000ffff" (or "0000fdff" for badged bus)
	Label     string `json:"label"`
	SubText   string `json:"sub_text,omitempty"` // second string after label since V=1.031 (embedded FSM / block name)

	// Raw bytes of Label and SubText, set only when they are not valid UTF-8:
	// Deeds-DcS saves Japanese labels as CP932. They win over the string when
	// writing, so remove them from the JSON to change such a label.
	LabelHex   string `json:"label_hex,omitempty"`
	SubTextHex string `json:"sub_text_hex,omitempty"`

	Pins    []PinConn `json:"pins"`
	TailHex string    `json:"tail_hex"` // raw bytes after pin terminator (-1)
}

// Circuit represents a parsed .pbs file (layouts checked against genuine V=1.023-1.037 and V=1.043 files).
type Circuit struct {
	Version    string   `json:"version"`         // e.g. "1.026" or "1.043"
	HeaderText string   `json:"header_text"`     // e.g. "d-DcS Circuit File (V= 1.026)\r\n"
	HeaderHex  string   `json:"header_meta_hex"` // bytes between HeaderText and object count
	Objects    []Object `json:"objects"`
}

func (c *Circuit) IsV1043() bool {
	return c.Version >= "1.040"
}

// hasSubText reports whether objects carry a length-prefixed second string after the label.
func (c *Circuit) hasSubText() bool {
	return hasSubText(c.Version)
}

func hasSubText(version string) bool {
	return version >= "1.030"
}

func (c *Circuit) ByID() map[uint32]*Object {
	m := make(map[uint32]*Object, len(c.Objects))
	for i := range c.Objects {
		m[c.Objects[i].ID] = &c.Objects[i]
	}
	return m
}

func (o *Object) BusRange() (start uint16, width uint16, ok bool) {
	if o.TypeID != TypeBusWire {
		return 0, 0, false
	}
	u := uint32(o.U1)
	return uint16(u >> 16), uint16(u & 0xFFFF), true
}

func (o *Object) TapBit() (bit uint16, ok bool) {
	if o.TypeID != TypeBusTap {
		return 0, false
	}
	u := uint32(o.U1)
	return uint16(u >> 16), true
}

func (o *Object) String() string {
	return fmt.Sprintf("0x%04x(id=0x%04x, label=%q, pos=(%d,%d))", o.TypeID, o.ID, o.Label, o.X1, o.Y1)
}
