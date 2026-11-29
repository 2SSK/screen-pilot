// Package actlog is the append-only action log: one directory per server session, actions.jsonl plus a JPEG per
// action. If the log cannot be written, the caller must refuse the action.
package actlog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

// Long strings mixing letters and digits (API keys, tokens) are masked before they reach disk.
var (
	tokenRE  = regexp.MustCompile(`[A-Za-z0-9_\-+/=]{20,}`)
	digitRE  = regexp.MustCompile(`\d`)
	letterRE = regexp.MustCompile(`[A-Za-z]`)
)

// Mask hides token-like substrings.
func Mask(s string) string {
	return tokenRE.ReplaceAllStringFunc(s, func(m string) string {
		if digitRE.MatchString(m) && letterRE.MatchString(m) {
			return "[masked]"
		}
		return m
	})
}

// Record is one line of actions.jsonl.
type Record struct {
	Seq        int    `json:"seq"`
	TS         string `json:"ts"`
	Tool       string `json:"tool"`
	Args       any    `json:"args"`
	Outcome    string `json:"outcome"` // ok | refused | error
	Error      string `json:"error,omitempty"`
	Result     any    `json:"result,omitempty"`
	Screenshot string `json:"screenshot,omitempty"`
}

// Log writes one session.
type Log struct {
	Dir string
	mu  sync.Mutex
	f   *os.File
	seq int
}

// Open prunes old sessions and starts a new one under root.
func Open(root string, keepSessions int, keepBytes int64) (*Log, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create log root: %w", err)
	}
	if err := Prune(root, keepSessions-1, keepBytes); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, fmt.Sprintf("%s-%d", time.Now().Format("20060102-150405"), os.Getpid()))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "actions.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	return &Log{Dir: dir, f: f}, nil
}

// Write appends a record and stores the PNG screenshot as JPEG.
func (l *Log) Write(r Record, pngData []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	r.Seq, r.TS = l.seq, time.Now().Format(time.RFC3339Nano)
	if pngData != nil {
		img, err := png.Decode(bytes.NewReader(pngData))
		if err != nil {
			return fmt.Errorf("decode screenshot: %w", err)
		}
		r.Screenshot = fmt.Sprintf("%05d.jpg", l.seq)
		f, err := os.OpenFile(filepath.Join(l.Dir, r.Screenshot), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("create screenshot: %w", err)
		}
		if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 75}); err != nil {
			_ = f.Close()
			return fmt.Errorf("encode screenshot: %w", err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("close screenshot: %w", err)
		}
	}
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode record: %w", err)
	}
	if _, err := l.f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	return nil
}

func sessions(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read log root: %w", err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

func size(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// Prune keeps at most keep sessions and keepBytes in total, deleting the oldest first.
func Prune(root string, keep int, keepBytes int64) error {
	all, err := sessions(root)
	if err != nil {
		return err
	}
	for len(all) > max(keep, 0) {
		if err := os.RemoveAll(all[0]); err != nil {
			return fmt.Errorf("prune: %w", err)
		}
		all = all[1:]
	}
	var total int64
	sizes := make([]int64, len(all))
	for i, d := range all {
		sizes[i] = size(d)
		total += sizes[i]
	}
	for len(all) > 0 && total > keepBytes {
		if err := os.RemoveAll(all[0]); err != nil {
			return fmt.Errorf("prune: %w", err)
		}
		total -= sizes[0]
		all, sizes = all[1:], sizes[1:]
	}
	return nil
}

// Latest returns the newest session directory.
func Latest(root string) (string, bool) {
	all, err := sessions(root)
	if err != nil || len(all) == 0 {
		return "", false
	}
	return all[len(all)-1], true
}
