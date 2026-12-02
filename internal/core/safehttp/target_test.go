package safehttp

import (
	"errors"
	"testing"
)

// A host in a numeric form inet_aton reads is refused before it reaches a proxy, a canonical public one passes.
func TestCheckTargetNumericForms(t *testing.T) {
	for _, host := range []string{"127.1", "10.1", "2130706433", "0x7f.0.0.1", "0177.0.0.1", "169.254.43518", "0xa9.0xfe.0xa9.0xfe", "8.8.8",
		"\uff11\uff12\uff17\uff0e\uff10\uff0e\uff10\uff0e\uff11", "127\u30020\u30020\u30021",
		"\uff11\uff16\uff19\uff0e\uff12\uff15\uff14\uff0e\uff11\uff16\uff19\uff0e\uff12\uff15\uff14", "\u24db\u24de\u24d2\u24d0\u24db\u24d7\u24de\u24e2\u24e3"} {
		if err := checkTarget(t.Context(), host); !errors.Is(err, ErrPrivate) {
			t.Errorf("%s: %v", host, err)
		}
	}

	for _, host := range []string{"8.8.8.8", "cafe.invalid", "1password.invalid"} {
		if err := checkTarget(t.Context(), host); errors.Is(err, ErrPrivate) {
			t.Errorf("%s refused: %v", host, err)
		}
	}
}

// Loopback names are refused whatever the local resolver says of them, the trailing dot and any case too.
func TestCheckTargetLocalhostNames(t *testing.T) {
	for _, host := range []string{"localhost", "localhost.", "LOCALHOST.", "a.localhost", "a.localhost.", "x.y.LocalHost"} {
		if err := checkTarget(t.Context(), host); !errors.Is(err, ErrPrivate) {
			t.Errorf("%s: %v", host, err)
		}
	}

	for _, host := range []string{"localhost.invalid", "notlocalhost.invalid"} {
		if err := checkTarget(t.Context(), host); errors.Is(err, ErrPrivate) {
			t.Errorf("%s refused: %v", host, err)
		}
	}
}
