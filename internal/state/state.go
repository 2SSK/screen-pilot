// Package state holds the attached target in $XDG_RUNTIME_DIR/screen-pilot/target.json. Only the CLI writes it;
// removing it (`screen-pilot detach`) stops every agent action.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Target is the window the user attached: a sway container, or an X window in a sandbox display.
type Target struct {
	ID         int64  `json:"id"` // sway container id, or the X window id in a sandbox
	PID        int    `json:"pid"`
	App        string `json:"app"`
	Title      string `json:"title"`
	Display    string `json:"display,omitempty"`    // sandbox X display (":12"); empty for a desktop window
	ServerPID  int    `json:"server_pid,omitempty"` // the sandbox X server, stopped by `detach --kill`
	AttachedAt int64  `json:"attached_at"`
}

func path() (string, error) {
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	d := filepath.Join(rt, "screen-pilot")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", d, err)
	}
	return filepath.Join(d, "target.json"), nil
}

// LoadTarget returns the attached target, or false if none.
func LoadTarget() (Target, bool, error) {
	p, err := path()
	if err != nil {
		return Target{}, false, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Target{}, false, nil
	}
	if err != nil {
		return Target{}, false, fmt.Errorf("read target: %w", err)
	}
	var t Target
	if err := json.Unmarshal(data, &t); err != nil {
		return Target{}, false, fmt.Errorf("parse target: %w", err)
	}
	return t, true, nil
}

// SaveTarget writes the target atomically.
func SaveTarget(t Target) error {
	p, err := path()
	if err != nil {
		return err
	}
	t.AttachedAt = time.Now().Unix()
	data, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("encode target: %w", err)
	}
	if err := os.WriteFile(p+".tmp", data, 0o600); err != nil {
		return fmt.Errorf("write target: %w", err)
	}
	return os.Rename(p+".tmp", p)
}

// ClearTarget detaches.
func ClearTarget() error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove target: %w", err)
	}
	return nil
}
