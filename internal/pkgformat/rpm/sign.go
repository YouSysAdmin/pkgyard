package rpm

import (
	"bufio"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

var _ pkgformat.PackageSigner = Format{}

// The signature header tags read and written.
const (
	sigTagRegion      = 62
	sigTagDSAHeader   = 267
	sigTagRSAHeader   = 268
	sigTagSHA256      = 273
	sigTagOpenPGP     = 278
	sigTagPGP         = 1002
	sigTagGPG         = 1005
	sigTagReserved    = 1008
	regionTrailerSize = 16
)

// ContentDigest is the sha256 of the lead, the main header and the payload, what a signature leaves as it is.
func (Format) ContentDigest(r io.Reader) (string, error) {
	br := bufio.NewReader(r)
	lead := make([]byte, 96)
	if _, err := io.ReadFull(br, lead); err != nil || string(lead[:4]) != "\xed\xab\xee\xdb" {
		return "", pkgformat.NotPackage(Name, "no rpm lead")
	}

	sig, err := readHeader(br)
	if err != nil {
		return "", pkgformat.NotPackage(Name, "signature %v", err)
	}

	if _, err := br.Discard(int((8 - sig.size%8) % 8)); err != nil {
		return "", pkgformat.NotPackage(Name, "signature padding cut short")
	}

	h := sha256.New()
	h.Write(lead)
	if _, err := io.Copy(h, br); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// signatureTags are the signatures a package may carry. A new signature replaces them all, and the space rpmsign
// keeps for signing in place, which the header is rebuilt without.
var signatureTags = []uint32{sigTagDSAHeader, sigTagRSAHeader, sigTagOpenPGP, sigTagPGP, sigTagGPG, sigTagReserved}

// SignPackage writes the package with an OpenPGP signature of its main header in place of any it had: the header
// signature rpm 4.14 and later checks, which covers the payload through the digest the header holds. The lead,
// the main header and the payload are copied as they are, the signature header is built again.
func (Format) SignPackage(r io.Reader, w io.Writer, signer pkgformat.Signer) error {
	br := bufio.NewReader(r)
	lead := make([]byte, 96)
	if _, err := io.ReadFull(br, lead); err != nil || string(lead[:4]) != "\xed\xab\xee\xdb" {
		return pkgformat.NotPackage(Name, "no rpm lead")
	}

	sig, err := readHeader(br)
	if err != nil {
		return pkgformat.NotPackage(Name, "signature %v", err)
	}

	if _, err := br.Discard(int((8 - sig.size%8) % 8)); err != nil {
		return pkgformat.NotPackage(Name, "signature padding cut short")
	}

	main, err := readHeader(br)
	if err != nil {
		return pkgformat.NotPackage(Name, "header %v", err)
	}

	signature, err := signer.DetachSignBinary(main.raw)
	if err != nil {
		return fmt.Errorf("signing the header: %w", err)
	}

	add := map[uint32]rawEntry{sigTagRSAHeader: {typ: typeBin, count: uint32(len(signature)), data: signature}}
	if _, ok := sig.entries[sigTagSHA256]; !ok {
		sum := sha256.Sum256(main.raw)
		add[sigTagSHA256] = rawEntry{typ: typeString, count: 1, data: append([]byte(hex.EncodeToString(sum[:])), 0)}
	}

	rebuilt, err := rebuildSignature(sig, add)
	if err != nil {
		return err
	}

	pad := make([]byte, (8-len(rebuilt)%8)%8)
	for _, part := range [][]byte{lead, rebuilt, pad, main.raw} {
		if _, err := w.Write(part); err != nil {
			return err
		}
	}

	_, err = io.Copy(w, br)

	return err
}

// rawEntry is a header entry with its data as bytes.
type rawEntry struct {
	tag   uint32
	typ   uint32
	count uint32
	data  []byte
}

// rebuildSignature writes a signature header of sig's entries, without its signatures and with add: the region
// entry first, the others by tag, each one's data aligned to its type, the region trailer last.
func rebuildSignature(sig *header, add map[uint32]rawEntry) ([]byte, error) {
	var list []rawEntry
	for tag, e := range sig.entries {
		if tag == sigTagRegion || slices.Contains(signatureTags, tag) {
			continue
		}

		if _, replaced := add[tag]; replaced {
			continue
		}

		data, err := sig.data(e)
		if err != nil {
			return nil, fmt.Errorf("signature tag %d: %w", tag, err)
		}

		list = append(list, rawEntry{tag: tag, typ: e.typ, count: e.count, data: data})
	}

	for tag, e := range add {
		e.tag = tag
		list = append(list, e)
	}

	slices.SortFunc(list, func(a, b rawEntry) int { return cmp.Compare(a.tag, b.tag) })

	n := len(list) + 1
	index := make([]byte, 0, 16*n)
	var store []byte
	for _, e := range list {
		for len(store)%alignment(e.typ) != 0 {
			store = append(store, 0)
		}

		index = appendEntry(index, e.tag, e.typ, int32(len(store)), e.count)
		store = append(store, e.data...)
	}

	// The region trailer names how many entries the region covers, as a negative offset, every one here.
	trailer := appendEntry(nil, sigTagRegion, typeBin, -int32(16*n), regionTrailerSize)
	region := appendEntry(nil, sigTagRegion, typeBin, int32(len(store)), regionTrailerSize)
	store = append(store, trailer...)

	out := append([]byte{}, headerMagic...)
	out = append(out, 0, 0, 0, 0)
	out = binary.BigEndian.AppendUint32(out, uint32(n))
	out = binary.BigEndian.AppendUint32(out, uint32(len(store)))
	out = append(out, region...)
	out = append(out, index...)

	return append(out, store...), nil
}

func appendEntry(b []byte, tag, typ uint32, offset int32, count uint32) []byte {
	b = binary.BigEndian.AppendUint32(b, tag)
	b = binary.BigEndian.AppendUint32(b, typ)
	b = binary.BigEndian.AppendUint32(b, uint32(offset))

	return binary.BigEndian.AppendUint32(b, count)
}

func alignment(typ uint32) int {
	switch typ {
	case typeInt16:
		return 2
	case typeInt32:
		return 4
	case typeInt64:
		return 8
	default:
		return 1
	}
}

// data is the bytes an entry's value takes in the store.
func (h *header) data(e entry) ([]byte, error) {
	start := int(e.offset)
	if start < 0 || start > len(h.store) {
		return nil, errors.New("offset outside the store")
	}

	end := start
	switch e.typ {
	case typeString, typeStringArray, typeI18NString:
		count := e.count
		if e.typ == typeString {
			count = 1
		}

		for range count {
			for end < len(h.store) && h.store[end] != 0 {
				end++
			}

			if end >= len(h.store) {
				return nil, errors.New("string runs past the store")
			}

			end++
		}
	default:
		end = start + alignment(e.typ)*int(e.count)
	}

	if end > len(h.store) {
		return nil, errors.New("value runs past the store")
	}

	return h.store[start:end], nil
}

// signed reports whether the signature header carries a signature.
func signed(sig *header) bool {
	for _, tag := range signatureTags {
		if _, ok := sig.entries[tag]; ok && tag != sigTagReserved {
			return true
		}
	}

	return false
}

// HeaderSignature is the header signature a package carries, nil for none.
func HeaderSignature(r io.Reader) ([]byte, error) {
	br := bufio.NewReader(r)
	if _, err := br.Discard(96); err != nil {
		return nil, pkgformat.NotPackage(Name, "no rpm lead")
	}

	sig, err := readHeader(br)
	if err != nil {
		return nil, pkgformat.NotPackage(Name, "signature %v", err)
	}

	e, ok := sig.entries[sigTagRSAHeader]
	if !ok {
		return nil, nil
	}

	return sig.data(e)
}
