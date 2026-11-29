package keys

import (
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		mods []string
		key  string
	}{
		{"enter", nil, "Return"},
		{"ctrl+s", []string{"ctrl"}, "s"},
		{"Ctrl+Shift+T", []string{"ctrl", "shift"}, "T"},
		{"alt+f4", []string{"alt"}, "F4"},
		{"super+Return", []string{"super"}, "Return"},
		{"ctrl+ctrl+a", []string{"ctrl"}, "a"},
		{"é", nil, "é"},
		{"page_down", nil, "Page_Down"},
		{"Page_Up", nil, "Page_Up"},
		{"page-down", nil, "Page_Down"},
		{"pgdn", nil, "Page_Down"},
		{"arrow_up", nil, "Up"},
		{"ctrl+-", []string{"ctrl"}, "-"},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			c, err := Parse(tc.in)
			if err != nil || !slices.Equal(c.Mods, tc.mods) || c.Key != tc.key {
				t.Fatalf("Parse(%q) = %+v, %v", tc.in, c, err)
			}
		})
	}
	for _, bad := range []string{"", "ctrl+", "hyper+a", "ctrl+notakey", "f13"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestArgv(t *testing.T) {
	c, _ := Parse("ctrl+shift+t")
	want := []string{"wtype", "-s", "80", "-M", "ctrl", "-M", "shift", "-k", "t", "-m", "shift", "-m", "ctrl"}
	if got := ChordArgv(c, false, 0); !slices.Equal(got, want) {
		t.Fatalf("wtype argv = %v", got)
	}
	if got := ChordArgv(c, true, 0); got[0] != "xdotool" || got[len(got)-1] != "ctrl+shift+t" {
		t.Fatalf("xdotool argv = %v", got)
	}
	s, _ := Parse("super+a")
	if got := ChordArgv(s, false, 0); got[4] != "logo" {
		t.Fatalf("super should map to logo: %v", got)
	}
	if a, err := TextArgv("hi", true); err != nil || a[0] != "xdotool" || a[len(a)-1] != "hi" || a[len(a)-2] != "--" {
		t.Fatalf("xdotool text = %v %v", a, err)
	}
	for _, bad := range []string{"", strings.Repeat("x", MaxText+1), "\xff"} {
		if _, err := TextArgv(bad, false); err == nil {
			t.Errorf("TextArgv(%q) should fail", bad[:min(len(bad), 5)])
		}
	}
}

func TestHoldArgv(t *testing.T) {
	c, _ := Parse("w")
	if got := ChordArgv(c, true, 1500); !slices.Equal(got[len(got)-6:], []string{"keydown", "w", "sleep", "1.500", "keyup", "w"}) {
		t.Fatalf("xdotool hold = %v", got)
	}
	if got := ChordArgv(c, false, 1500); !slices.Equal(got[3:], []string{"-P", "w", "-s", "1500", "-p", "w"}) {
		t.Fatalf("wtype hold = %v", got)
	}
}
