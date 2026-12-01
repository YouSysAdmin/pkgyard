package envflag

import "testing"

func TestOnOff(t *testing.T) {
	const name = "PKGYARD_TEST_SWITCH"
	for v, want := range map[string][2]bool{
		"":      {false, false},
		"1":     {true, false},
		"TRUE":  {true, false},
		" on ":  {true, false},
		"Yes":   {true, false},
		"0":     {false, true},
		"OFF":   {false, true},
		"false": {false, true},
		"no":    {false, true},
		"maybe": {false, false},
	} {
		t.Setenv(name, v)
		if On(name) != want[0] || Off(name) != want[1] {
			t.Errorf("%q: On %v Off %v", v, On(name), Off(name))
		}
	}
}

func TestValidName(t *testing.T) {
	for s, want := range map[string]bool{"HTTPS_PROXY": true, "_x1": true, "a": true, "": false, "1A": false, "A-B": false, "A B": false, "Ж": false} {
		if ValidName(s) != want {
			t.Errorf("ValidName(%q) != %v", s, want)
		}
	}
}
