package desktop

import (
	"context"
	"errors"
	"io"
	"testing"
)

// offeringShell is a shell without a webview that can offer to install
// one (MyGo on Windows); accept says whether the person took the offer
// and the installation made the window available.
type offeringShell struct {
	fakeShell
	accept  bool
	offered error
}

func (o *offeringShell) OfferWebView(_ context.Context, reason error) bool {
	o.offered = reason
	if o.accept {
		o.unavailable = nil
	}
	return o.accept
}

// A missing webview is offered before the window would open: accepted
// and installed, the window opens; refused, the console goes to the
// browser (TestRunWithoutAWindowServesInTheBrowser covers that path).
func TestRunOffersTheWebView(t *testing.T) {
	c := newConsole(t)
	shell := &offeringShell{fakeShell: fakeShell{unavailable: errors.New("the Microsoft Edge WebView2 Runtime is not installed"), see: func(Window) {}}, accept: true}
	if err := Run(context.Background(), c, shell, io.Discard); err != nil {
		t.Fatal(err)
	}
	if shell.offered == nil || len(shell.shown) != 1 {
		t.Fatalf("offered %v, windows shown %d", shell.offered, len(shell.shown))
	}

	opened := noBrowser(t)
	refused := &offeringShell{fakeShell: fakeShell{unavailable: errors.New("the Microsoft Edge WebView2 Runtime is not installed")}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, newConsole(t), refused, io.Discard) }()
	waitFor(t, opened)
	cancel()
	<-done
	if refused.offered == nil || len(refused.shown) != 0 {
		t.Fatalf("refused: offered %v, windows shown %d", refused.offered, len(refused.shown))
	}
}

// The webview dependency reports the shell's answer and is optional and
// manual: the console never installs it.
func TestWebViewDependency(t *testing.T) {
	st := WebView(&fakeShell{unavailable: errors.New("no display")}).Check(context.Background())
	if st.OK || st.Required || !st.Manual || st.Name != "webview" || st.Detail == "" {
		t.Fatalf("missing webview = %+v", st)
	}
	if st := WebView(&fakeShell{}).Check(context.Background()); !st.OK {
		t.Fatalf("present webview = %+v", st)
	}
}
