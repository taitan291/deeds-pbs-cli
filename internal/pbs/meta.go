package pbs

import (
	"encoding/binary"
	"fmt"
)

// metaLayout describes the version-dependent block between the header text and
// the object count:
//
//	fixed    u32 x len(fixed) (one of them is 4-8, meaning unknown)
//	files    count u32, then {name string, date float64, size u32, data} for embedded FSMs
//	files    the same list for embedded circuit blocks (nested .pbs files)
//	unknown  u32 x midWords
//	name     string (timing diagram settings)
//	signals  count u32, then signalSize bytes each, starting with 0x0FFF + type + id
//	unknown  u32
//
// Strings are a u32 length followed by the bytes.
type metaLayout struct {
	fixed      []uint32 // values written for a new file
	midWords   int
	signalSize int
}

// layoutFor picks the layout by version. Genuine files confirm 1.023-1.028,
// 1.031-1.033, 1.037 and 1.043; the exact version of each switch is unknown.
func layoutFor(version string) metaLayout {
	switch {
	case version < "1.030":
		return metaLayout{fixed: []uint32{0, 5}, midWords: 0, signalSize: 20}
	case version < "1.035":
		return metaLayout{fixed: []uint32{0, 0, 0, 5}, midWords: 1, signalSize: 77}
	case version < "1.040":
		// The one genuine V=1.037 file embeds nothing, so where fixed ends is
		// inferred from its neighbours, which both have one word in the middle.
		return metaLayout{fixed: []uint32{0, 0, 0, 5, 20, 0}, midWords: 1, signalSize: 77}
	default:
		// Words 3 and 4 differ per circuit in genuine files.
		return metaLayout{fixed: []uint32{0, 0, 2, 0, 0, 0, 5, 20, 1, 0}, midWords: 1, signalSize: 77}
	}
}

// defaultMeta returns metadata with every list and string empty.
func defaultMeta(l metaLayout) []byte {
	words := make([]uint32, len(l.fixed)+2+l.midWords+3)
	copy(words, l.fixed)
	buf := make([]byte, 0, 4*len(words))
	for _, w := range words {
		buf = binary.LittleEndian.AppendUint32(buf, w)
	}
	return buf
}

// locateFirstObject walks the metadata and returns the offset of the first
// object, which directly follows the u32 object count. Signal entries also start
// with 0x0FFF, so searching for the marker would mistake them for objects.
func locateFirstObject(data []byte, metaStart int, version string) (int, error) {
	l := layoutFor(version)
	r := metaReader{data: data, off: metaStart}

	r.skip(4 * len(l.fixed))
	for list := 0; list < 2; list++ {
		for n := r.u32(); n > 0 && r.err == nil; n-- {
			r.skip(int(r.u32())) // name
			r.skip(8)            // date
			r.skip(int(r.u32())) // embedded file
		}
	}
	r.skip(4 * l.midWords)
	r.skip(int(r.u32())) // timing settings name
	for n := r.u32(); n > 0 && r.err == nil; n-- {
		start := r.off
		r.skip(l.signalSize)
		if r.err == nil && binary.LittleEndian.Uint16(data[start:]) != MagicObject {
			return 0, fmt.Errorf("V=%s metadata: expected signal entry at 0x%x", version, start)
		}
	}
	r.skip(4) // unknown
	count := r.u32()
	if r.err != nil {
		return 0, fmt.Errorf("V=%s metadata: %w", version, r.err)
	}
	if count > 0 && (r.off+2 > len(data) || binary.LittleEndian.Uint16(data[r.off:]) != MagicObject) {
		return 0, fmt.Errorf("V=%s metadata: expected first object at 0x%x", version, r.off)
	}
	return r.off, nil
}

// metaReader advances through data and keeps the first out-of-range error.
type metaReader struct {
	data []byte
	off  int
	err  error
}

func (r *metaReader) skip(n int) {
	if r.err != nil {
		return
	}
	if n < 0 || n > len(r.data)-r.off {
		r.err = fmt.Errorf("unexpected EOF at 0x%x", r.off)
		return
	}
	r.off += n
}

func (r *metaReader) u32() uint32 {
	start := r.off
	r.skip(4)
	if r.err != nil {
		return 0
	}
	return binary.LittleEndian.Uint32(r.data[start:])
}
