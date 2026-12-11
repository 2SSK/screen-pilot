package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/2SSK/screen-pilot/internal/state"
)

// vncArgv streams the sandbox's screen to localhost, watch only: the viewer's keyboard and mouse never reach the app,
// so only the agent drives it. It exits when the viewer disconnects.
func vncArgv(ctlSock, name string, port int) []string {
	return []string{"wayvnc", "--disable-input", "--exit-on-disconnect", "--socket", ctlSock, "--name", "screen-pilot: " + name,
		"127.0.0.1", strconv.Itoa(port)}
}

// freeVNCPort returns a free localhost port in the VNC range 5900..5999.
func freeVNCPort() (int, error) {
	for p := 5900; p < 6000; p++ {
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err == nil {
			_ = l.Close()
			return p, nil
		}
	}
	return 0, errors.New("no free VNC port in 5900..5999")
}

// Stream starts a watch-only VNC server for the sandbox and returns its address once it accepts connections, and a
// function that stops it. It needs wayvnc.
func Stream(ctx context.Context, sb state.Sandbox, name string) (addr string, stop func(), err error) {
	port, err := freeVNCPort()
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Dir(sb.Sock)
	argv := vncArgv(filepath.Join(dir, "vnc-"+strconv.Itoa(port)+".sock"), name, port)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = toolEnv(os.Environ(), sb.Wayland, sb.X, sb.Sock)
	log, err := os.Create(filepath.Join(dir, "vnc.log"))
	if err != nil {
		return "", nil, fmt.Errorf("vnc log: %w", err)
	}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		_ = log.Close()
		return "", nil, fmt.Errorf("start wayvnc (install it: pacman -S wayvnc): %w", err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); _ = log.Close(); close(done) }()
	stop = func() {
		_ = cmd.Process.Kill()
		<-done
	}
	addr = "127.0.0.1:" + strconv.Itoa(port)
	if err := poll(ctx, 5*time.Second, func() bool {
		select {
		case <-done:
			return false
		default:
		}
		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	}); err != nil {
		stop()
		return "", nil, fmt.Errorf("wayvnc did not start (see %s): %w", log.Name(), err)
	}
	return addr, stop, nil
}
