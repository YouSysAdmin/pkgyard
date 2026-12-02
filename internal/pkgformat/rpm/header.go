package rpm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// The tag types of a header entry.
const (
	typeInt8        = 2
	typeInt16       = 3
	typeInt32       = 4
	typeInt64       = 5
	typeString      = 6
	typeBin         = 7
	typeStringArray = 8
	typeI18NString  = 9
)

// Bounds a header may not pass, so a crafted file cannot ask for gigabytes.
const (
	maxEntries = 1 << 16
	maxStore   = 64 << 20

	// maxDecoded bounds the strings and integers a header's tags decode to in all, far past the files and
	// dependencies of any real package. Each becomes a value of up to tens of bytes, so the store's size alone would
	// not bound the memory.
	maxDecoded = 1 << 21
)

var headerMagic = []byte{0x8e, 0xad, 0xe8, 0x01}

// header is one rpm header: its entries by tag and the data store they point into. Size is how many bytes it took
// in the file, its intro, entries and store.
type header struct {
	entries map[uint32]entry
	store   []byte
	size    int64

	// raw is the header as the file holds it, what a signature of it covers.
	raw []byte

	// decoded marks the tags already read, decodedValues and decodedBytes what their first reads took. A tag's
	// values each hold their own bytes of the store, so tags that decode to more bytes than the store has are
	// sharing one range, and over is set: a crafted file cannot multiply its store by pointing many tags at it.
	decoded       map[uint32]bool
	decodedValues int
	decodedBytes  int
	over          bool
}

type entry struct {
	typ    uint32
	offset uint32
	count  uint32
}

// readHeader reads a header from r.
func readHeader(r io.Reader) (*header, error) {
	intro := make([]byte, 16)
	if _, err := io.ReadFull(r, intro); err != nil {
		return nil, errors.New("header cut short")
	}

	if string(intro[:4]) != string(headerMagic) {
		return nil, errors.New("no header magic")
	}

	n, size := binary.BigEndian.Uint32(intro[8:12]), binary.BigEndian.Uint32(intro[12:16])
	if n > maxEntries || size > maxStore {
		return nil, fmt.Errorf("header of %d entries and %d bytes is too large", n, size)
	}

	index := make([]byte, 16*int(n))
	if _, err := io.ReadFull(r, index); err != nil {
		return nil, errors.New("header index cut short")
	}

	// Read as it arrives rather than allocated up front, so a header that claims a large store and is cut short
	// costs what it holds.
	store, err := io.ReadAll(io.LimitReader(r, int64(size)))
	if err != nil || len(store) != int(size) {
		return nil, errors.New("header store cut short")
	}

	h := &header{entries: make(map[uint32]entry, n), store: store, size: 16 + int64(len(index)) + int64(size)}
	h.raw = append(append(append(make([]byte, 0, h.size), intro...), index...), store...)

	for i := range int(n) {
		e := index[i*16 : i*16+16]
		tag := binary.BigEndian.Uint32(e[0:4])
		h.entries[tag] = entry{typ: binary.BigEndian.Uint32(e[4:8]), offset: binary.BigEndian.Uint32(e[8:12]),
			count: binary.BigEndian.Uint32(e[12:16])}
	}

	return h, nil
}

// strings reads a string, string array or i18n string tag, nil when the header has none.
func (h *header) strings(tag uint32) []string {
	e, ok := h.entries[tag]
	if !ok || (e.typ != typeString && e.typ != typeStringArray && e.typ != typeI18NString) {
		return nil
	}

	count := e.count
	if e.typ == typeString {
		count = 1
	}

	seen := h.decoded[tag]
	out := make([]string, 0, min(count, 1<<16))
	pos := int(e.offset)
	for range count {
		if pos < 0 || pos >= len(h.store) {
			break
		}

		end := pos
		for end < len(h.store) && h.store[end] != 0 {
			end++
		}

		if !seen && !h.charge(1, end-pos+1) {
			return nil
		}

		out = append(out, string(h.store[pos:end]))
		pos = end + 1
	}

	h.markDecoded(tag)

	return out
}

// charge counts values and store bytes a first read of a tag decodes, and sets over once they pass the bounds.
func (h *header) charge(values, bytes int) bool {
	h.decodedValues += values
	h.decodedBytes += bytes
	if h.decodedValues > maxDecoded || h.decodedBytes > len(h.store) {
		h.over = true

		return false
	}

	return true
}

func (h *header) markDecoded(tag uint32) {
	if h.decoded == nil {
		h.decoded = map[uint32]bool{}
	}

	h.decoded[tag] = true
}

// str is the first string of a tag, empty for none. An i18n string's first is its C locale one.
func (h *header) str(tag uint32) string {
	if l := h.strings(tag); len(l) > 0 {
		return l[0]
	}

	return ""
}

// ints reads an integer tag of any width, nil when the header has none.
func (h *header) ints(tag uint32) []int64 {
	e, ok := h.entries[tag]
	if !ok {
		return nil
	}

	width := intWidth(e.typ)
	if width == 0 {
		return nil
	}

	start := int(e.offset)
	if start < 0 || int64(start)+int64(width)*int64(e.count) > int64(len(h.store)) {
		return nil
	}

	// Charged like strings, so tags sharing one range cannot each allocate eight bytes per value of it.
	if !h.decoded[tag] {
		if !h.charge(int(e.count), width*int(e.count)) {
			return nil
		}

		h.markDecoded(tag)
	}

	out := make([]int64, e.count)
	for i := range out {
		b := h.store[start+i*width:]
		switch width {
		case 1:
			out[i] = int64(b[0])
		case 2:
			out[i] = int64(binary.BigEndian.Uint16(b))
		case 4:
			out[i] = int64(binary.BigEndian.Uint32(b))
		default:
			out[i] = int64(binary.BigEndian.Uint64(b))
		}
	}

	return out
}

// intWidth is the bytes one value of an integer type takes, 0 for a type that is not an integer.
func intWidth(typ uint32) int {
	switch typ {
	case typeInt8:
		return 1
	case typeInt16:
		return 2
	case typeInt32:
		return 4
	case typeInt64:
		return 8
	default:
		return 0
	}
}

// int is the first value of an integer tag, and whether the header has it.
func (h *header) int(tag uint32) (int64, bool) {
	if l := h.ints(tag); len(l) > 0 {
		return l[0], true
	}

	return 0, false
}
