package run

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestExec(t *testing.T) {
	e := Exec{Env: []string{"PATH=/usr/bin:/bin", "FOO=bar"}}
	ctx := context.Background()
	tests := []struct {
		name    string
		argv    []string
		wantErr error
		code    int
		out     string
	}{
		{"ok with explicit env only", []string{"sh", "-c", "printf %s \"$FOO$HOME\""}, nil, 0, "bar"},
		{"exit code", []string{"sh", "-c", "exit 3"}, nil, 3, ""},
		{"missing", []string{"no-such-binary-xyz"}, ErrMissing, 0, ""},
		{"forbidden tool", []string{"/usr/bin/ydotool", "click"}, ErrForbidden, 0, ""},
		{"forbidden device", []string{"cat", "/dev/uinput"}, ErrForbidden, 0, ""},
		{"timeout", []string{"sleep", "2"}, ErrTimeout, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := e.Run(ctx, tc.argv, 300*time.Millisecond)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && (res.Code != tc.code || string(res.Stdout) != tc.out) {
				t.Fatalf("res = %+v", res)
			}
		})
	}
}
