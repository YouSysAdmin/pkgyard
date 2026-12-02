package rpm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// rawHeader is a header of the entries given over store, in the file's layout.
func rawHeader(store []byte, entries [][4]uint32) []byte {
	var b bytes.Buffer
	b.Write(headerMagic)
	b.Write([]byte{0, 0, 0, 0})
	_ = binary.Write(&b, binary.BigEndian, uint32(len(entries)))
	_ = binary.Write(&b, binary.BigEndian, uint32(len(store)))
	for _, e := range entries {
		_ = binary.Write(&b, binary.BigEndian, e)
	}

	b.Write(store)

	return b.Bytes()
}

// Tags pointing at one range of the store do not multiply it: the header is refused, not decoded once per tag.
func TestParseRefusesAliasedArrays(t *testing.T) {
	store := []byte("hello\x001.0\x001\x00x86_64\x00hello-1.0-1.src.rpm\x00")
	zeros := len(store)
	store = append(store, make([]byte, 4096)...)
	entries := [][4]uint32{
		{tagName, typeString, 0, 1}, {tagVersion, typeString, 6, 1}, {tagRelease, typeString, 10, 1},
		{tagArch, typeString, 12, 1}, {tagSourceRPM, typeString, 19, 1},
	}
	for _, d := range deps {
		entries = append(entries, [4]uint32{d.name, typeStringArray, uint32(zeros), 0xffffffff})
	}

	var file bytes.Buffer
	lead := make([]byte, 96)
	copy(lead, "\xed\xab\xee\xdb")
	file.Write(lead)
	file.Write(rawHeader(nil, nil))
	file.Write(rawHeader(store, entries))

	if _, err := (Format{}).Parse(&file); !errors.Is(err, pkgformat.ErrNotPackage) || !strings.Contains(err.Error(), "more than its store") {
		t.Errorf("aliased dependency arrays: %v", err)
	}
}

// rpmFile is a package of one main header over store with the entries given.
func rpmFile(store []byte, entries [][4]uint32) *bytes.Buffer {
	var file bytes.Buffer
	lead := make([]byte, 96)
	copy(lead, "\xed\xab\xee\xdb")
	file.Write(lead)
	file.Write(rawHeader(nil, nil))
	file.Write(rawHeader(store, entries))

	return &file
}

// The basics every test header carries, at the start of its store.
var basics = []byte("hello\x001.0\x001\x00x86_64\x00hello-1.0-1.src.rpm\x00")

func basicEntries() [][4]uint32 {
	return [][4]uint32{
		{tagName, typeString, 0, 1}, {tagVersion, typeString, 6, 1}, {tagRelease, typeString, 10, 1},
		{tagArch, typeString, 12, 1}, {tagSourceRPM, typeString, 19, 1},
	}
}

// One long directory named by every file does not make every path a copy of it past the paths' byte budget.
func TestParseRefusesDirectoryFanOut(t *testing.T) {
	const dirLen, files = 16384, 8192
	store := append([]byte{}, basics...)
	dir := len(store)
	store = append(append(store, bytes.Repeat([]byte("d"), dirLen)...), 0)
	names := len(store)
	store = append(store, bytes.Repeat([]byte("b\x00"), files)...)
	idx := len(store)
	store = append(store, make([]byte, files)...)
	entries := append(basicEntries(),
		[4]uint32{tagDirNames, typeStringArray, uint32(dir), 1},
		[4]uint32{tagBaseNames, typeStringArray, uint32(names), files},
		[4]uint32{tagDirIndexes, typeInt8, uint32(idx), files})

	if _, err := (Format{}).Parse(rpmFile(store, entries)); !errors.Is(err, pkgformat.ErrNotPackage) {
		t.Errorf("%d files under a %d byte directory: %v", files, dirLen, err)
	}
}

// Single strings pointing at one long run do not each copy it: they decode to more than the store holds.
func TestParseRefusesAliasedStrings(t *testing.T) {
	store := append([]byte{}, basics...)
	run := len(store)
	store = append(append(store, bytes.Repeat([]byte("a"), 8192)...), 0)
	entries := basicEntries()
	for _, tag := range []uint32{tagDescription, tagVendor, tagLicense, tagPackager, tagGroup, tagURL, tagBuildHost, tagSummary} {
		entries = append(entries, [4]uint32{tag, typeString, uint32(run), 1})
	}

	if _, err := (Format{}).Parse(rpmFile(store, entries)); !errors.Is(err, pkgformat.ErrNotPackage) {
		t.Errorf("aliased single strings: %v", err)
	}
}

// Integer arrays pointing at one range of the store are charged like strings, not decoded once per tag.
func TestParseRefusesAliasedInts(t *testing.T) {
	const n = 4096
	store := append([]byte{}, basics...)
	run := len(store)
	store = append(store, make([]byte, n)...)
	entries := basicEntries()
	for _, d := range deps {
		entries = append(entries, [4]uint32{d.flags, typeInt8, uint32(run), n})
	}

	if _, err := (Format{}).Parse(rpmFile(store, entries)); !errors.Is(err, pkgformat.ErrNotPackage) {
		t.Errorf("aliased integer arrays: %v", err)
	}
}
