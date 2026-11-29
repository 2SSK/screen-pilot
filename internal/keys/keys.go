// Package keys turns text and key chords into wtype (Wayland) or xdotool (Xwayland) argv. No shell involved.
//
// wtype's per-string keymap garbles text in Xwayland, so X11 windows use xdotool. Both start with a short sleep so
// the first key is not lost while the virtual device is announced; on Xwayland a lone Shift press primes XTEST.
package keys

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxText is the longest text accepted in one call.
const MaxText = 2000

// Chord is a set of modifiers and one X keysym.
type Chord struct {
	Mods []string // ctrl, alt, shift, super
	Key  string
}

var mods = map[string]string{"ctrl": "ctrl", "control": "ctrl", "alt": "alt", "shift": "shift",
	"super": "super", "win": "super", "meta": "super", "cmd": "super"}

var names = map[string]string{"enter": "Return", "return": "Return", "esc": "Escape", "escape": "Escape",
	"tab": "Tab", "backspace": "BackSpace", "delete": "Delete", "del": "Delete", "insert": "Insert",
	"space": "space", "up": "Up", "down": "Down", "left": "Left", "right": "Right", "home": "Home",
	"end": "End", "pageup": "Page_Up", "pagedown": "Page_Down", "pgup": "Page_Up", "pgdn": "Page_Down",
	"arrowup": "Up", "arrowdown": "Down", "arrowleft": "Left", "arrowright": "Right", "plus": "plus", "minus": "minus"}

// keyNames lists the accepted names for error messages.
var keyNames = func() string {
	ks := make([]string, 0, len(names))
	for k := range names {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return strings.Join(ks, ", ")
}()

// Parse reads chords like "ctrl+shift+t", "enter", "alt+f4".
func Parse(s string) (Chord, error) {
	parts := strings.Split(s, "+")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
		if parts[i] == "" {
			return Chord{}, fmt.Errorf("bad key chord %q; use e.g. 'ctrl+s', 'enter', 'alt+f4'", s)
		}
	}
	var c Chord
	seen := map[string]bool{}
	for _, m := range parts[:len(parts)-1] {
		v, ok := mods[strings.ToLower(m)]
		if !ok {
			return Chord{}, fmt.Errorf("unknown modifier %q in %q", m, s)
		}
		if !seen[v] {
			seen[v] = true
			c.Mods = append(c.Mods, v)
		}
	}
	key := parts[len(parts)-1]
	low := strings.ToLower(key)
	if len(low) > 1 { // page_down, Page-Down and pagedown are the same key
		low = strings.NewReplacer("_", "", "-", "").Replace(low)
	}
	switch {
	case names[low] != "":
		c.Key = names[low]
	case len(low) >= 2 && low[0] == 'f' && isFKey(low[1:]):
		c.Key = "F" + low[1:]
	case utf8.RuneCountInString(key) == 1:
		c.Key = key
	default:
		return Chord{}, fmt.Errorf("unknown key %q; use one character, f1..f12 or one of: %s", key, keyNames)
	}
	return c, nil
}

func isFKey(n string) bool {
	switch n {
	case "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12":
		return true
	}
	return false
}

var xprime = []string{"xdotool", "sleep", "0.05", "key", "shift", "sleep", "0.05"}

// TextArgv types text into the focused window.
func TextArgv(text string, xwayland bool) ([]string, error) {
	if n := utf8.RuneCountInString(text); n == 0 || n > MaxText {
		return nil, fmt.Errorf("text must be 1..%d characters", MaxText)
	}
	if !utf8.ValidString(text) {
		return nil, fmt.Errorf("text is not valid UTF-8")
	}
	if xwayland {
		return append(append([]string{}, xprime...), "type", "--delay", "12", "--", text), nil
	}
	return []string{"wtype", "-s", "80", "--", text}, nil
}

// MaxHoldMS caps how long a key may be held.
const MaxHoldMS = 5000

// ChordArgv presses a chord in the focused window; holdMS > 0 holds it down that long (walking in games).
func ChordArgv(c Chord, xwayland bool, holdMS int) []string {
	combo := strings.Join(append(append([]string{}, c.Mods...), c.Key), "+")
	secs := fmt.Sprintf("%.3f", float64(holdMS)/1000)
	if xwayland {
		if holdMS > 0 {
			return append(append([]string{}, xprime...), "keydown", combo, "sleep", secs, "keyup", combo)
		}
		return append(append([]string{}, xprime...), "key", "--", combo)
	}
	argv := []string{"wtype", "-s", "80"}
	wm := make([]string, len(c.Mods))
	for i, m := range c.Mods {
		if m == "super" {
			m = "logo"
		}
		wm[i] = m
	}
	for _, m := range wm {
		argv = append(argv, "-M", m)
	}
	if holdMS > 0 {
		argv = append(argv, "-P", c.Key, "-s", fmt.Sprint(holdMS), "-p", c.Key)
	} else {
		argv = append(argv, "-k", c.Key)
	}
	for i := len(wm) - 1; i >= 0; i-- {
		argv = append(argv, "-m", wm[i])
	}
	return argv
}
