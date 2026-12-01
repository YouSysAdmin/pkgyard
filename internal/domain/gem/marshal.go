package gem

import (
	"bytes"
	"compress/zlib"
	"maps"
	"slices"
	"strings"
)

// Ruby's Marshal 4.8, the little of it a Gem::Specification is written with: what gem install reads from
// quick/Marshal.4.8/<gem>.gemspec.rz and loads with Gem::SafeMarshal. Strings are UTF-8, no object is linked twice,
// every symbol is written out.
type marshal struct{ b bytes.Buffer }

func (m *marshal) fixnum(n int) {
	switch {
	case n == 0:
		m.b.WriteByte(0)
	case n > 0 && n < 123:
		m.b.WriteByte(byte(n + 5))
	case n < 0 && n > -124:
		m.b.WriteByte(byte(n - 5))
	default:
		var raw []byte
		for v := n; ; v >>= 8 {
			raw = append(raw, byte(v))
			if (n >= 0 && v>>8 == 0) || (n < 0 && v>>8 == -1) {
				break
			}
		}

		if n >= 0 {
			m.b.WriteByte(byte(len(raw)))
		} else {
			m.b.WriteByte(byte(-len(raw)))
		}

		m.b.Write(raw)
	}
}

func (m *marshal) bytes(s string) {
	m.fixnum(len(s))
	m.b.WriteString(s)
}

func (m *marshal) symbol(s string) {
	m.b.WriteByte(':')
	m.bytes(s)
}

func (m *marshal) int(n int) {
	m.b.WriteByte('i')
	m.fixnum(n)
}

func (m *marshal) nil() { m.b.WriteByte('0') }

func (m *marshal) bool(v bool) {
	if v {
		m.b.WriteByte('T')
	} else {
		m.b.WriteByte('F')
	}
}

// str is a UTF-8 String, its encoding the one instance variable.
func (m *marshal) str(s string) {
	m.b.WriteString(`I"`)
	m.bytes(s)
	m.fixnum(1)
	m.symbol("E")
	m.bool(true)
}

// optStr is a String, or nil for none.
func (m *marshal) optStr(s string) {
	if s == "" {
		m.nil()

		return
	}

	m.str(s)
}

func (m *marshal) array(n int) {
	m.b.WriteByte('[')
	m.fixnum(n)
}

func (m *marshal) strings(list []string) {
	m.array(len(list))
	for _, s := range list {
		m.str(s)
	}
}

// userMarshal is an object of a class with marshal_dump, its data written next.
func (m *marshal) userMarshal(class string) {
	m.b.WriteByte('U')
	m.symbol(class)
}

// object is a plain object of class with n instance variables, each a symbol then its value.
func (m *marshal) object(class string, n int) {
	m.b.WriteByte('o')
	m.symbol(class)
	m.fixnum(n)
}

func (m *marshal) version(v string) {
	m.userMarshal("Gem::Version")
	m.array(1)
	m.str(v)
}

// requirement is a Gem::Requirement of "op version" each, >= 0 for none.
func (m *marshal) requirement(reqs []string) {
	if len(reqs) == 0 {
		reqs = []string{">= 0"}
	}

	m.userMarshal("Gem::Requirement")
	m.array(1)
	m.array(len(reqs))
	for _, r := range reqs {
		op, v, ok := strings.Cut(r, " ")
		if !ok {
			op, v = "=", r
		}

		m.array(2)
		m.str(op)
		m.version(v)
	}
}

func (m *marshal) dependency(d Dep) {
	m.object("Gem::Dependency", 4)
	m.symbol("@name")
	m.str(d.Name)
	m.symbol("@requirement")
	m.requirement(d.Requirements)
	m.symbol("@type")
	m.symbol("runtime")
	m.symbol("@prerelease")
	m.bool(false)
}

// specification is what Gem::Specification#_dump writes, the 19 fields _load reads back. The date is left nil,
// which _load reads as today.
func specification(s *Spec) []byte {
	var in marshal
	in.b.Write([]byte{4, 8})
	in.array(19)
	in.str(orDefault(s.RubygemsVersion, "3.0.0"))
	in.int(4)
	in.str(s.Name)
	in.version(s.Version)
	in.nil()
	in.str(s.Summary)
	in.requirement(s.RequiredRuby)
	in.requirement(s.RequiredRubygems)
	in.str(s.Platform)
	in.array(len(s.Deps))
	for _, d := range s.Deps {
		in.dependency(d)
	}

	in.str("")
	switch len(s.Email) {
	case 0:
		in.nil()
	case 1:
		in.str(s.Email[0])
	default:
		in.strings(s.Email)
	}

	in.strings(s.Authors)
	in.optStr(s.Description)
	in.optStr(s.Homepage)
	in.bool(true)
	in.str(s.Platform)
	in.strings(s.Licenses)
	in.b.WriteByte('{')
	in.fixnum(len(s.Metadata))
	for _, k := range slices.Sorted(maps.Keys(s.Metadata)) {
		in.str(k)
		in.str(s.Metadata[k])
	}

	var out marshal
	out.b.Write([]byte{4, 8})
	out.b.WriteByte('u')
	out.symbol("Gem::Specification")
	out.bytes(in.b.String())

	return out.b.Bytes()
}

// quickSpec is a gem's quick/Marshal.4.8 file: its specification deflated.
func quickSpec(s *Spec) ([]byte, error) {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	if _, err := z.Write(specification(s)); err != nil {
		return nil, err
	}

	if err := z.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}

	return s
}
