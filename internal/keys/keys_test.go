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
		keys []string
	}{
		{"enter", nil, []string{"Return"}},
		{"ctrl+s", []string{"ctrl"}, []string{"s"}},
		{"Ctrl+Shift+T", []string{"ctrl", "shift"}, []string{"T"}},
		{"alt+f4", []string{"alt"}, []string{"F4"}},
		{"super+Return", []string{"super"}, []string{"Return"}},
		{"ctrl+ctrl+a", []string{"ctrl"}, []string{"a"}},
		{"é", nil, []string{"é"}},
		{"page_down", nil, []string{"Page_Down"}},
		{"Page_Up", nil, []string{"Page_Up"}},
		{"page-down", nil, []string{"Page_Down"}},
		{"pgdn", nil, []string{"Page_Down"}},
		{"arrow_up", nil, []string{"Up"}},
		{"ctrl+-", []string{"ctrl"}, []string{"-"}},
		{"w+d", nil, []string{"w", "d"}},
		{"shift+w+w+d", []string{"shift"}, []string{"w", "d"}},
		{"c+left", nil, []string{"c", "Left"}},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			c, err := Parse(tc.in)
			if err != nil || !slices.Equal(c.Mods, tc.mods) || !slices.Equal(c.Keys, tc.keys) {
				t.Fatalf("Parse(%q) = %+v, %v", tc.in, c, err)
			}
		})
	}
	for _, bad := range []string{"", "ctrl+", "hyper+a", "ctrl+notakey", "f13", "w+notakey+d", "ctrl+shift"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestArgv(t *testing.T) {
	c, _ := Parse("ctrl+shift+t")
	want := []string{"wtype", "-s", "80", "-M", "ctrl", "-M", "shift", "-P", "t", "-s", "60", "-p", "t", "-m", "shift", "-m", "ctrl"}
	if got := ChordArgv(c, false, 60); !slices.Equal(got, want) {
		t.Fatalf("wtype argv = %v", got)
	}
	if got := ChordArgv(c, true, 60); got[0] != "xdotool" || !slices.Equal(got[len(got)-6:],
		[]string{"keydown", "ctrl+shift+t", "sleep", "0.060", "keyup", "ctrl+shift+t"}) {
		t.Fatalf("xdotool argv = %v", got)
	}
	s, _ := Parse("super+a")
	if got := ChordArgv(s, false, 60); got[4] != "logo" {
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

func TestSeveralKeysAreHeldTogether(t *testing.T) {
	c, _ := Parse("w+d")
	if got := ChordArgv(c, true, 500); !slices.Equal(got[len(got)-6:], []string{"keydown", "w+d", "sleep", "0.500", "keyup", "w+d"}) {
		t.Fatalf("xdotool = %v", got)
	}
	if got := ChordArgv(c, false, 500); !slices.Equal(got[3:], []string{"-P", "w", "-P", "d", "-s", "500", "-p", "d", "-p", "w"}) {
		t.Fatalf("wtype = %v", got)
	}
}
