package record

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/2SSK/screen-pilot/internal/run"
)

func TestMaskHasRoundedCorners(t *testing.T) {
	m := Mask(200, 100, 20)
	if got := m.GrayAt(0, 0).Y; got != 0 {
		t.Errorf("corner alpha = %d, want 0", got)
	}
	if got := m.GrayAt(100, 50).Y; got != 255 {
		t.Errorf("centre alpha = %d, want 255", got)
	}
	if got := m.GrayAt(100, 0).Y; got < 128 {
		t.Errorf("top edge alpha = %d, want mostly opaque", got)
	}
}

func TestShadowFallsUnderTheWindowOnly(t *testing.T) {
	win := image.Rect(50, 50, 250, 150)
	s := Shadow(300, 220, win, 12)
	if a := s.NRGBAAt(150, 155).A; a == 0 {
		t.Error("no shadow just below the window")
	}
	if a := s.NRGBAAt(2, 2).A; a != 0 {
		t.Errorf("shadow far from the window: alpha %d", a)
	}
	if c := s.NRGBAAt(150, 155); c.R != 0 || c.G != 0 || c.B != 0 {
		t.Errorf("shadow must be black, got %v", c)
	}
}

func TestGradientRunsTopToBottom(t *testing.T) {
	g := Gradient(10, 100)
	top, bottom := g.NRGBAAt(5, 0), g.NRGBAAt(5, 99)
	if top == bottom || top.B < bottom.B || top.R > bottom.R {
		t.Errorf("want blue top, pink bottom: top %v bottom %v", top, bottom)
	}
}

func TestLayoutScalesWithWindow(t *testing.T) {
	p1, r1 := Layout(960, 600)
	p2, r2 := Layout(1920, 1200)
	if p1 <= 0 || r1 <= 0 || p2 <= p1 || r2 <= r1 {
		t.Errorf("Layout: small %d/%d, large %d/%d", p1, r1, p2, r2)
	}
}

func TestConcatListTimesEveryFrame(t *testing.T) {
	got := ConcatList([]Frame{{"/a/1.jpg", 100 * time.Millisecond}, {"/a/2.jpg", 250 * time.Millisecond}})
	want := "ffconcat version 1.0\nfile '/a/1.jpg'\nduration 0.100\nfile '/a/2.jpg'\nduration 0.250\nfile '/a/2.jpg'\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestComposeArgv(t *testing.T) {
	for _, tc := range []struct {
		out, want string
	}{
		{"demo.gif", "paletteuse"},
		{"demo.mp4", "libx264"},
	} {
		argv, err := ComposeArgv("/w", Options{Out: tc.out, Speed: 2, BG: "/w/bg.png"}, 2000, 1300, 40, 1500*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(argv, " ")
		for _, s := range []string{tc.want, "alphamerge", "overlay=40:40:shortest=1", "setpts=PTS/2", "/w/bg.png", "crop=2000:1300", "-t 1.500"} {
			if !strings.Contains(all, s) {
				t.Errorf("%s: %q missing in %v", tc.out, s, argv)
			}
		}
		if argv[0] != "ffmpeg" || argv[len(argv)-1] != tc.out {
			t.Errorf("%s: argv = %v", tc.out, argv)
		}
	}
	if _, err := ComposeArgv("/w", Options{Out: "demo.avi", Speed: 1}, 10, 10, 1, time.Second); err == nil {
		t.Error("want an error for .avi")
	}
	if _, err := ComposeArgv("/w", Options{Out: "demo.gif", Speed: 0}, 10, 10, 1, time.Second); err == nil {
		t.Error("want an error for speed 0")
	}
}

// fakeGrim returns a tiny JPEG per call and counts calls.
type fakeGrim struct {
	calls int
	argv  []string
	jpg   []byte
}

func (f *fakeGrim) Run(_ context.Context, argv []string, _ time.Duration) (run.Result, error) {
	f.calls++
	f.argv = argv
	return run.Result{Stdout: f.jpg}, nil
}

func tinyJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.White)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestGrabStopsAndTimesFrames(t *testing.T) {
	f := &fakeGrim{jpg: tinyJPEG(t, 8, 6)}
	dir := t.TempDir()
	g := Grabber{R: f, Geom: "10,20 8x6", Dir: dir, FPS: 50, Max: time.Minute, Stop: func() bool { return f.calls >= 3 }}
	frames, size, err := g.Grab(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 3 || size != image.Pt(8, 6) {
		t.Fatalf("frames %d size %v", len(frames), size)
	}
	for _, fr := range frames {
		if fr.Dur <= 0 {
			t.Errorf("frame %s has no duration", fr.File)
		}
		if _, err := os.Stat(fr.File); err != nil {
			t.Error(err)
		}
	}
	if !slices.Contains(f.argv, "10,20 8x6") || !slices.Contains(f.argv, "-c") {
		t.Errorf("grim argv = %v", f.argv)
	}
	if filepath.Dir(frames[0].File) != dir {
		t.Errorf("frames written to %s", frames[0].File)
	}
}

func TestGrabStopsAtMax(t *testing.T) {
	f := &fakeGrim{jpg: tinyJPEG(t, 4, 4)}
	g := Grabber{R: f, Geom: "0,0 4x4", Dir: t.TempDir(), FPS: 100, Max: 50 * time.Millisecond, Stop: func() bool { return false }}
	frames, _, err := g.Grab(context.Background())
	if err != nil || len(frames) == 0 || len(frames) > 10 {
		t.Fatalf("frames %d, err %v", len(frames), err)
	}
}

func TestGrabEndsOnCancelWithFrames(t *testing.T) {
	f := &fakeGrim{jpg: tinyJPEG(t, 4, 4)}
	ctx, cancel := context.WithCancel(context.Background())
	g := Grabber{R: f, Geom: "0,0 4x4", Dir: t.TempDir(), FPS: 100, Max: time.Minute,
		Stop: func() bool {
			if f.calls >= 2 {
				cancel()
			}
			return false
		}}
	frames, _, err := g.Grab(ctx)
	if err != nil || len(frames) < 2 {
		t.Fatalf("Ctrl+C must keep what was recorded: frames %d, err %v", len(frames), err)
	}
}

func TestGrabNeedsAFrame(t *testing.T) {
	f := &fakeGrim{jpg: tinyJPEG(t, 4, 4)}
	g := Grabber{R: f, Geom: "0,0 4x4", Dir: t.TempDir(), FPS: 10, Max: time.Minute, Stop: func() bool { return true }}
	if _, _, err := g.Grab(context.Background()); err == nil {
		t.Fatal("want an error when nothing was recorded")
	}
}

func TestRecordMakesStyledGIFAndMP4(t *testing.T) {
	for _, b := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("missing %s", b)
		}
	}
	host := run.Exec{Env: run.HostEnv()}
	for _, out := range []string{"demo.gif", "demo.mp4"} {
		t.Run(out, func(t *testing.T) {
			f := &fakeGrim{jpg: tinyJPEG(t, 64, 48)}
			dst := filepath.Join(t.TempDir(), out)
			g := Grabber{R: f, Geom: "0,0 64x48", Dir: t.TempDir(), FPS: 50, Max: time.Minute, Stop: func() bool { return f.calls >= 5 }}
			if err := Record(context.Background(), g, Options{Out: dst, Speed: 2}, host); err != nil {
				t.Fatal(err)
			}
			res, err := host.Run(context.Background(), []string{"ffprobe", "-v", "error", "-select_streams", "v:0",
				"-show_entries", "stream=width,height", "-of", "csv=p=0", dst}, 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			pad, _ := Layout(64, 48)
			if got, want := strings.TrimSpace(string(res.Stdout)), fmt.Sprintf("%d,%d", 64+2*pad, 48+2*pad); got != want {
				t.Fatalf("size %s, want %s (window plus padding)", got, want)
			}
		})
	}
}
