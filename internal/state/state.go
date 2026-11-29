// Package state holds the human-owned files in $XDG_RUNTIME_DIR/screen-pilot: the attached target and the pause flag.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Target is the window the user attached. Only the CLI writes it.
type Target struct {
	ID         int64  `json:"id"`
	PID        int    `json:"pid"`
	App        string `json:"app"`
	Title      string `json:"title"`
	AttachedAt int64  `json:"attached_at"`
}

// Dir is the private runtime directory.
func Dir() (string, error) {
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	d := filepath.Join(rt, "screen-pilot")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", d, err)
	}
	return d, nil
}

func path(name string) (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, name), nil
}

// LoadTarget returns the attached target, or false if none.
func LoadTarget() (Target, bool, error) {
	p, err := path("target.json")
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
	p, err := path("target.json")
	if err != nil {
		return err
	}
	t.AttachedAt = time.Now().Unix()
	data, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("encode target: %w", err)
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write target: %w", err)
	}
	return os.Rename(tmp, p)
}

// ClearTarget detaches.
func ClearTarget() error {
	p, err := path("target.json")
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove target: %w", err)
	}
	return nil
}

// Paused returns the pause reason, if paused.
func Paused() (string, bool) {
	p, err := path("paused")
	if err != nil {
		return "state dir unavailable", true // fail closed
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	r := strings.TrimSpace(string(data))
	if r == "" {
		r = "paused"
	}
	return r, true
}

// Pause blocks all agent actions until Resume.
func Pause(reason string) error {
	p, err := path("paused")
	if err != nil {
		return err
	}
	return os.WriteFile(p, []byte(reason+"\n"), 0o600)
}

// Resume removes the pause flag and reports whether it was set.
func Resume() (bool, error) {
	p, err := path("paused")
	if err != nil {
		return false, err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// NagPIDFile is where the handover bar's pid is kept so `resume` can close it.
func NagPIDFile() (string, error) { return path("nag.pid") }
