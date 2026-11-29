// Package actlog is the append-only action log: one JSON line per tool call. If it cannot be written, the
// caller must refuse the action. When the file passes MaxBytes it is rotated to actions.jsonl.1 (one kept).
package actlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// MaxBytes is the size at which the log rotates.
const MaxBytes = 10 << 20

var (
	tokenRE  = regexp.MustCompile(`[A-Za-z0-9_\-+/=]{20,}`)
	digitRE  = regexp.MustCompile(`\d`)
	letterRE = regexp.MustCompile(`[A-Za-z]`)
)

// Mask hides token-like substrings (long, mixing letters and digits) before they reach disk.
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
	TS      string `json:"ts"`
	Tool    string `json:"tool"`
	Args    any    `json:"args,omitempty"`
	Outcome string `json:"outcome"` // ok | refused | error
	Error   string `json:"error,omitempty"`
	Result  any    `json:"result,omitempty"`
}

// Log appends to one file.
type Log struct {
	Path string
	mu   sync.Mutex
}

// Open checks that the log file can be written.
func Open(path string) (*Log, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	return &Log{Path: path}, f.Close()
}

// Write appends a record, rotating first if the file is too big.
func (l *Log) Write(r Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	r.TS = time.Now().Format(time.RFC3339Nano)
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode record: %w", err)
	}
	if info, err := os.Stat(l.Path); err == nil && info.Size() > MaxBytes {
		if err := os.Rename(l.Path, l.Path+".1"); err != nil {
			return fmt.Errorf("rotate log: %w", err)
		}
	}
	f, err := os.OpenFile(l.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("write log: %w", err)
	}
	return f.Close()
}
