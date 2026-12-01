package npm

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// Errors of a publish body that splitSource refuses.
var (
	errMetaTooLarge   = errors.New("the publish body without its tarball is larger than it may be")
	errBodyTooLarge   = errors.New("the publish body is larger than limits.upload")
	errTwoAttachments = errors.New("npm publish sends one tarball")
	errBadData        = errors.New("the tarball's data holds an escape base64 never has")
	errTooDeep        = errors.New("the publish body nests deeper than npm publish ever does")
)

// maxDepth bounds the objects and arrays open at once, far past any manifest, so a body of brackets cannot grow the
// stack by a frame a byte.
const maxDepth = 256

// frame is one open object or array of the body, with the key an object is at.
type frame struct {
	object    bool
	expectKey bool
	key       []byte
}

// splitSource reads an npm publish body and answers the base64 text of its tarball, _attachments.<file>.data,
// as it streams past, while the rest of the body, the data emptied, is kept in Meta for the JSON decoder. So the
// tarball goes to disk as it arrives, never whole in memory, and only the small rest of the body is held.
//
// It tracks just enough of JSON to know where it is: strings, their escapes, the objects and arrays open and the key
// of each. A body it misreads is still read in full by the decoder after it, which refuses what is not JSON.
type splitSource struct {
	r         *bufio.Reader
	total     int64
	limit     int64
	metaLimit int

	Meta bytes.Buffer

	stack      []frame
	inString   bool
	escaped    bool
	stringKey  bool
	cur        []byte
	diverting  bool
	attachment int
}

// keyLimit is how much of a key is kept to compare, longer than every key the path is matched on.
const keyLimit = 64

func newSplitSource(r io.Reader, limit int64, metaLimit int) *splitSource {
	return &splitSource{r: bufio.NewReaderSize(r, 64<<10), limit: limit, metaLimit: metaLimit}
}

// Read answers the next bytes of the tarball's base64 text, io.EOF once the whole body is read.
func (s *splitSource) Read(p []byte) (int, error) {
	for {
		if s.diverting {
			return s.readData(p)
		}

		b, err := s.r.ReadByte()
		if err != nil {
			return 0, err
		}

		if s.total++; s.total > s.limit {
			return 0, errBodyTooLarge
		}

		if err := s.meta(b); err != nil {
			return 0, err
		}
	}
}

// readData copies the data string's bytes up to its closing quote, then goes back to the rest of the body.
func (s *splitSource) readData(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		b, err := s.r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}

			return n, err
		}

		if s.total++; s.total > s.limit {
			return n, errBodyTooLarge
		}

		switch {
		case s.escaped:
			// Base64 has no character JSON must escape, a writer may still escape the slash.
			if b != '/' {
				return n, errBadData
			}

			s.escaped = false
			p[n] = b
			n++
		case b == '\\':
			s.escaped = true
		case b == '"':
			s.diverting = false
			s.Meta.WriteByte('"')

			return n, nil
		default:
			p[n] = b
			n++
		}
	}

	return n, nil
}

// meta takes one byte of the body outside the data string.
func (s *splitSource) meta(b byte) error {
	if s.Meta.Len() >= s.metaLimit {
		return errMetaTooLarge
	}

	s.Meta.WriteByte(b)
	if s.inString {
		switch {
		case s.escaped:
			s.escaped = false
		case b == '\\':
			s.escaped = true
		case b == '"':
			s.inString = false
			if s.stringKey {
				s.stack[len(s.stack)-1].key = s.cur
			}
		default:
			if len(s.cur) < keyLimit {
				s.cur = append(s.cur, b)
			}
		}

		return nil
	}

	switch b {
	case '"':
		top := s.top()
		s.stringKey = top != nil && top.object && top.expectKey
		if !s.stringKey && s.atData() {
			if s.attachment++; s.attachment > 1 {
				return errTwoAttachments
			}

			s.diverting = true

			return nil
		}

		s.inString, s.cur = true, nil
	case '{', '[':
		if len(s.stack) >= maxDepth {
			return errTooDeep
		}

		s.stack = append(s.stack, frame{object: b == '{', expectKey: b == '{'})
	case '}', ']':
		if len(s.stack) > 0 {
			s.stack = s.stack[:len(s.stack)-1]
		}
	case ',':
		if top := s.top(); top != nil && top.object {
			top.expectKey, top.key = true, nil
		}
	case ':':
		if top := s.top(); top != nil && top.object {
			top.expectKey = false
		}
	}

	return nil
}

func (s *splitSource) top() *frame {
	if len(s.stack) == 0 {
		return nil
	}

	return &s.stack[len(s.stack)-1]
}

// atData reports a value at _attachments.<file>.data, the one string diverted.
func (s *splitSource) atData() bool {
	return len(s.stack) == 3 && s.stack[0].object && string(s.stack[0].key) == "_attachments" &&
		s.stack[1].object && s.stack[2].object && string(s.stack[2].key) == "data"
}
