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
	// FilesDropped receives the paths of files dropped on the page (nil:
	// none wanted). It runs on the window's thread and must not block.
	FilesDropped func(paths []string)
	// Ready receives the window's native open dialog once the window
	// exists, and nil when it closes (nil Ready: not wanted).
	Ready func(pick Picker)
}

// Picker shows the window's native open dialog: files, or directories
// when folder is set, several at once. A cancel returns no paths.
type Picker func(folder bool) ([]string, error)

// Bridge is a console that takes what only the window gives: the paths
// of dropped files and the native dialog (webui.Server, whose Cook page
// attaches them by path).
type Bridge interface {
	FilesDropped(paths []string)
	SetPicker(pick func(folder bool) ([]string, error))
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
// has no window, Run first lets a shell that can offer to install its
// webview do so (MyGo on Windows), then serves the console as `aliceloop
// serve` does, in the browser on DefaultPort, and says so on out.
func Run(ctx context.Context, c Console, shell Shell, out io.Writer) error {
	if err := shell.Available(); err != nil {
		if o, ok := shell.(webViewOfferer); !ok || !o.OfferWebView(ctx, err) {
			fmt.Fprintf(out, "AliceLoop: no desktop window here (%v); serving the console in the browser instead.\n", err)
			return serve(ctx, c, fallbackPort, true, out)
		}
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
	w := ConsoleWindow(l.URL)
	if b, ok := c.(Bridge); ok {
		w.FilesDropped = b.FilesDropped
		w.Ready = func(pick Picker) { b.SetPicker(pick) }
		defer b.SetPicker(nil)
	}
	if err := shell.Show(win, w); err != nil {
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
