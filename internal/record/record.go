// Package record films the attached window with grim and turns the frames into a GIF or MP4 with ffmpeg: the window
// gets rounded corners and a soft shadow on a padded background (a gradient, or an image you choose).
//
// Frames come from grim, like screenshots, so recording works the same on your desktop and in a headless sandbox
// (screen recorders capture monitors and cannot see a sandbox). Each frame keeps its real duration, so playback speed
// is true even when a grab is slow.
package record

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/2SSK/screen-pilot/internal/run"
)

// FPS is the capture rate; one grim grab of a full-size window takes ~70 ms.
const FPS = 12

// MaxDuration caps a recording: frames are kept on disk until it ends (~2-3 MB a second).
const MaxDuration = 5 * time.Minute

// Frame is one captured image and how long it stays on screen.
type Frame struct {
	File string
	Dur  time.Duration
}

// Options says what to make.
type Options struct {
	Out   string  // .gif or .mp4
	Speed float64 // 2 plays twice as fast
	BG    string  // background image; empty for the built-in gradient
}

// Layout returns the padding around the window and its corner radius, in pixels, for a window of w×h.
func Layout(w, h int) (pad, radius int) {
	long := max(w, h)
	return max(long/24, 8), max(long/120, 4)
}

// sdRoundRect is the signed distance from (x, y) to a rounded rectangle: negative inside, positive outside.
func sdRoundRect(x, y float64, r image.Rectangle, radius float64) float64 {
	cx, cy := float64(r.Min.X+r.Max.X)/2, float64(r.Min.Y+r.Max.Y)/2
	hx, hy := float64(r.Dx())/2-radius, float64(r.Dy())/2-radius
	qx, qy := math.Abs(x-cx)-hx, math.Abs(y-cy)-hy
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - radius
}

// Mask is the window's alpha: opaque inside a rounded rectangle, anti-aliased at the edge. Only the four corner
// squares need the distance test; everything else is opaque.
func Mask(w, h, radius int) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = 255
	}
	r := m.Bounds()
	c := min(radius+1, w, h)
	for _, x0 := range []int{0, max(w-c, 0)} {
		for _, y0 := range []int{0, max(h-c, 0)} {
			for y := y0; y < y0+c; y++ {
				for x := x0; x < x0+c; x++ {
					a := math.Min(math.Max(0.5-sdRoundRect(float64(x)+0.5, float64(y)+0.5, r, float64(radius)), 0), 1)
					m.Pix[y*m.Stride+x] = uint8(math.Round(a * 255))
				}
			}
		}
	}
	return m
}

// Shadow is a soft black shadow of the window at win, dropped slightly down, on a transparent cw×ch canvas. Only the
// window's area grown by the blur is computed; the rest stays transparent.
func Shadow(cw, ch int, win image.Rectangle, radius int) *image.NRGBA {
	s := image.NewNRGBA(image.Rect(0, 0, cw, ch))
	blur := math.Max(float64(max(win.Dx(), win.Dy()))/40, 4) // stays inside the padding (1/24)
	r := win.Add(image.Pt(0, int(blur/2)))
	area := r.Inset(-int(math.Ceil(blur))).Intersect(s.Bounds())
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			d := sdRoundRect(float64(x)+0.5, float64(y)+0.5, r, float64(radius))
			t := math.Min(math.Max((d+blur)/(2*blur), 0), 1) // 0 deep inside, 1 at the outer edge of the blur
			s.Pix[y*s.Stride+x*4+3] = uint8(math.Round(0.45 * (1 - t*t*(3-2*t)) * 255))
		}
	}
	return s
}

// Gradient is the default background: periwinkle blue at the top to soft pink at the bottom.
func Gradient(cw, ch int) *image.NRGBA {
	top, bottom := [3]float64{0x8f, 0xa6, 0xf2}, [3]float64{0xf0, 0xa8, 0xc8}
	g := image.NewNRGBA(image.Rect(0, 0, cw, ch))
	for y := range ch {
		t := float64(y) / float64(max(ch-1, 1))
		row := g.Pix[y*g.Stride : y*g.Stride+cw*4]
		for i := range 3 {
			row[i] = uint8(math.Round(top[i] + (bottom[i]-top[i])*t))
		}
		row[3] = 255
		for x := 4; x < len(row); x *= 2 { // fill the row by doubling the first pixel
			copy(row[x:], row[:x])
		}
	}
	return g
}

// ConcatList is an ffmpeg concat script that shows each frame for its duration. The last file is listed twice so
// its duration counts.
func ConcatList(frames []Frame) string {
	var b strings.Builder
	b.WriteString("ffconcat version 1.0\n")
	for _, f := range frames {
		fmt.Fprintf(&b, "file '%s'\nduration %.3f\n", f.File, f.Dur.Seconds())
	}
	if len(frames) > 0 {
		fmt.Fprintf(&b, "file '%s'\n", frames[len(frames)-1].File)
	}
	return b.String()
}

// ComposeArgv builds the ffmpeg command that puts the frames (dir/frames.txt, masked by dir/mask.png) on the
// background with dir/shadow.png, on a cw×ch canvas with the window at (pad, pad). The still images loop for dur,
// the length of the recording, so every input ends together.
func ComposeArgv(dir string, o Options, cw, ch, pad int, dur time.Duration) ([]string, error) {
	if o.Speed <= 0 {
		return nil, errors.New("speed must be more than 0")
	}
	speed := fmt.Sprintf("setpts=PTS/%g", o.Speed)
	base := fmt.Sprintf("[2:v]scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d[bg];[bg][3:v]overlay=0:0[b];"+
		"[0:v]format=rgba[f];[f][1:v]alphamerge[w];[b][w]overlay=%d:%d:shortest=1,%s", cw, ch, cw, ch, pad, pad, speed)
	t := fmt.Sprintf("%.3f", dur.Seconds())
	argv := []string{"ffmpeg", "-v", "error", "-y",
		"-f", "concat", "-safe", "0", "-i", filepath.Join(dir, "frames.txt"),
		"-loop", "1", "-t", t, "-i", filepath.Join(dir, "mask.png"),
		"-loop", "1", "-t", t, "-i", o.BG,
		"-loop", "1", "-t", t, "-i", filepath.Join(dir, "shadow.png")}
	switch strings.ToLower(filepath.Ext(o.Out)) {
	case ".gif":
		fc := base + ",fps=10,scale='min(1280,iw)':-1:flags=lanczos,split[a][c];[a]palettegen=max_colors=128:stats_mode=diff[p];" +
			"[c][p]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle[out]"
		argv = append(argv, "-filter_complex", fc, "-map", "[out]", "-loop", "0")
	case ".mp4":
		fc := base + ",fps=30,scale=trunc(iw/2)*2:trunc(ih/2)*2,format=yuv420p[out]"
		argv = append(argv, "-filter_complex", fc, "-map", "[out]", "-c:v", "libx264", "-crf", "20", "-preset", "medium",
			"-movflags", "+faststart")
	default:
		return nil, fmt.Errorf("output must end in .gif or .mp4, not %q", o.Out)
	}
	return append(argv, o.Out), nil
}

// Grabber captures one screen area with grim until Stop says so, ctx ends, or Max passes.
type Grabber struct {
	R    run.Runner // where grim runs: your desktop, or a sandbox's display
	Geom string     // grim -g geometry, fixed for the whole recording
	Dir  string
	FPS  int
	Max  time.Duration
	Stop func() bool
}

// Grab records frames into Dir and returns them with the frame size. Ending with ctx (Ctrl+C) keeps what was recorded.
func (g Grabber) Grab(ctx context.Context) ([]Frame, image.Point, error) {
	interval := time.Second / time.Duration(g.FPS)
	start := time.Now()
	var frames []Frame
	var size image.Point
	var last time.Time
	for i := 0; ctx.Err() == nil && !g.Stop() && time.Since(start) < g.Max; i++ {
		res, err := g.R.Run(ctx, []string{"grim", "-c", "-g", g.Geom, "-t", "jpeg", "-q", "90", "-"}, 4*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return nil, size, fmt.Errorf("grab frame: %w", err)
		}
		if res.Code != 0 {
			return nil, size, fmt.Errorf("grim: %s", strings.TrimSpace(string(res.Stderr)))
		}
		now := time.Now()
		if i == 0 {
			cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Stdout))
			if err != nil {
				return nil, size, fmt.Errorf("grim gave no image: %w", err)
			}
			size = image.Pt(cfg.Width, cfg.Height)
		}
		file := filepath.Join(g.Dir, fmt.Sprintf("%06d.jpg", i))
		if err := os.WriteFile(file, res.Stdout, 0o600); err != nil {
			return nil, size, fmt.Errorf("save frame: %w", err)
		}
		if len(frames) > 0 {
			frames[len(frames)-1].Dur = now.Sub(last)
		}
		frames = append(frames, Frame{File: file, Dur: interval})
		last = now
		select {
		case <-ctx.Done():
		case <-time.After(interval - time.Since(now)):
		}
	}
	if len(frames) == 0 {
		return nil, size, errors.New("nothing was recorded")
	}
	return frames, size, nil
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed} // scratch files, read once by ffmpeg
	if err := enc.Encode(f, img); err != nil {
		_ = f.Close()
		return fmt.Errorf("encode %s: %w", path, err)
	}
	return f.Close()
}

// Record grabs frames with g, then has ffmpeg (run by compose) make o.Out. Ctrl+C ends the recording, not the
// encoding. g.Dir is a scratch directory that Record fills and the caller removes.
func Record(ctx context.Context, g Grabber, o Options, compose run.Runner) error {
	frames, size, err := g.Grab(ctx)
	if err != nil {
		return err
	}
	pad, radius := Layout(size.X, size.Y)
	cw, ch := size.X+2*pad, size.Y+2*pad
	win := image.Rect(pad, pad, pad+size.X, pad+size.Y)
	if err := writePNG(filepath.Join(g.Dir, "mask.png"), Mask(size.X, size.Y, radius)); err != nil {
		return err
	}
	if err := writePNG(filepath.Join(g.Dir, "shadow.png"), Shadow(cw, ch, win, radius)); err != nil {
		return err
	}
	if o.BG == "" {
		o.BG = filepath.Join(g.Dir, "bg.png")
		if err := writePNG(o.BG, Gradient(cw, ch)); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(g.Dir, "frames.txt"), []byte(ConcatList(frames)), 0o600); err != nil {
		return fmt.Errorf("write frame list: %w", err)
	}
	var dur time.Duration
	for _, f := range frames {
		dur += f.Dur
	}
	argv, err := ComposeArgv(g.Dir, o, cw, ch, pad, dur)
	if err != nil {
		return err
	}
	res, err := compose.Run(context.WithoutCancel(ctx), argv, 30*time.Minute)
	if err != nil {
		return fmt.Errorf("ffmpeg: %w", err)
	}
	if res.Code != 0 {
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}
