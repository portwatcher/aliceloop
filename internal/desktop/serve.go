// Package desktop starts the console for a person: in a native window
// (Run, what `aliceloop` alone does) or in the system browser (Serve, what
// `aliceloop serve` does). Either way the console is the same loopback
// webui server; the window is only a webview pointed at it, so the
// console's loopback and same-origin rules apply unchanged.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
)

// DefaultPort is the browser console's port, `aliceloop serve`'s default.
const DefaultPort = 7788

// Console is the server the window or browser shows: webui.Server.
type Console interface {
	Handler() http.Handler
	// Close stops the console's runs and builds and waits for them.
	Close()
}

// listener is the console served on a loopback port.
type listener struct {
	URL  string
	srv  *http.Server
	done chan struct{}
	err  error // why the server stopped, set before done closes
}

// listen serves h on 127.0.0.1:port; port 0 takes a free one.
func listen(h http.Handler, port int) (*listener, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	l := &listener{
		URL:  "http://" + ln.Addr().String(),
		srv:  &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second},
		done: make(chan struct{}),
	}
	go func() {
		err := l.srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		l.err = err
		close(l.done)
	}()
	return l, nil
}

// wait blocks until ctx ends or the server fails.
func (l *listener) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.done:
		return l.err
	}
}

// close ends the console's runs and builds first, so their event streams
// close and the HTTP shutdown does not wait on them, then the server.
func (l *listener) close(c Console) {
	c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := l.srv.Shutdown(ctx); err != nil {
		l.srv.Close()
	}
}

// browse opens the browser; tests replace it.
var browse = OpenBrowser

// Serve is `aliceloop serve`: the console on 127.0.0.1:port, opened in the
// system browser when browser is set, until ctx ends or the server fails.
func Serve(ctx context.Context, c Console, port int, browser bool, out io.Writer) error {
	if port < 1 || port > 65535 {
		c.Close()
		return fmt.Errorf("port must be 1–65535")
	}
	return serve(ctx, c, port, browser, out)
}

func serve(ctx context.Context, c Console, port int, browser bool, out io.Writer) error {
	l, err := listen(c.Handler(), port)
	if err != nil {
		c.Close()
		return err
	}
	defer l.close(c)
	fmt.Fprintln(out, "AliceLoop console:", l.URL)
	if browser {
		browse(l.URL)
	}
	return l.wait(ctx)
}

// OpenBrowser opens url in the system browser without waiting for it.
func OpenBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Dir = config.HomeDir()
	if h, e := os.UserHomeDir(); e == nil {
		cmd.Dir = h
	}
	if e := cmd.Start(); e == nil {
		go cmd.Wait()
	}
}
