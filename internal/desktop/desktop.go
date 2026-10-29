package desktop

import (
	"context"
	"fmt"
	"io"
)

// Window is the one console window.
type Window struct {
	Title               string
	URL                 string
	Width, Height       int
	MinWidth, MinHeight int
}

// Shell opens native windows. MyGo is the real one; tests use a fake.
type Shell interface {
	// Available says why no window can open here (no webview runtime, no
	// display), or nil.
	Available() error
	// Show opens w and returns once the person closed it or ctx ended. It
	// runs on the main goroutine, which the native toolkits need. An error
	// means the window could not be shown.
	Show(ctx context.Context, w Window) error
}

// fallbackPort is where Run serves the console without a window; tests
// take a free port instead.
var fallbackPort = DefaultPort

// ConsoleWindow is the window Run opens at url.
func ConsoleWindow(url string) Window {
	return Window{Title: "AliceLoop", URL: url, Width: 1280, Height: 820, MinWidth: 900, MinHeight: 600}
}

// Run is `aliceloop` alone: the console on a free loopback port, shown in
// one native window; closing the window stops the console. Where shell
// has no window, Run serves the console as `aliceloop serve` does, in the
// browser on DefaultPort, and says so on out.
func Run(ctx context.Context, c Console, shell Shell, out io.Writer) error {
	if err := shell.Available(); err != nil {
		fmt.Fprintf(out, "AliceLoop: no desktop window here (%v); serving the console in the browser instead.\n", err)
		return serve(ctx, c, fallbackPort, true, out)
	}
	l, err := listen(c.Handler(), 0)
	if err != nil {
		c.Close()
		return err
	}
	defer l.close(c)

	// A server that fails closes the window.
	win, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-l.done:
			cancel()
		case <-win.Done():
		}
	}()
	if err := shell.Show(win, ConsoleWindow(l.URL)); err != nil {
		fmt.Fprintf(out, "AliceLoop: the desktop window failed (%v); the console is at %s in the browser instead.\n", err, l.URL)
		browse(l.URL)
		return l.wait(ctx)
	}
	select {
	case <-l.done:
		return l.err
	default:
		return ctx.Err()
	}
}
