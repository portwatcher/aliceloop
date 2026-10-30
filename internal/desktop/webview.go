package desktop

import (
	"context"
	"runtime"

	"github.com/portwatcher/aliceloop/pkg/deps"
)

// The window needs the operating system's webview. It is a dependency the
// console reports but does not install: whoever sees the console already
// has a webview or a browser. Only before the window exists can its
// absence be acted on, and only on Windows, where MyGo.OfferWebView shows
// a message box offering Microsoft's Evergreen bootstrapper; elsewhere Run
// falls back to the browser and the console lists the webview as missing.

// webViewURL is where a person gets the webview by hand.
func webViewURL() string {
	switch runtime.GOOS {
	case "windows":
		return "https://developer.microsoft.com/microsoft-edge/webview2/"
	case "linux":
		return "https://webkitgtk.org/"
	}
	return ""
}

func webViewTitle() string {
	switch runtime.GOOS {
	case "windows":
		return "WebView2 Runtime"
	case "linux":
		return "WebKitGTK"
	}
	return "WKWebView"
}

// WebView is the window's webview as a dependency of shell: checked by
// shell.Available, optional (the console runs in a browser without it),
// and left to the person by the console's installation.
func WebView(shell Shell) deps.Dependency {
	return deps.Func{
		CheckFunc: func(context.Context) deps.Status {
			st := deps.Status{Name: "webview", Title: webViewTitle(), Manual: true, URL: webViewURL()}
			if err := shell.Available(); err != nil {
				st.Detail = err.Error() + "; the console runs in the browser instead"
				return st
			}
			st.OK, st.Version = true, webViewVersion()
			return st
		},
		InstallFunc: func(ctx context.Context, _ func(deps.Progress)) error { return installWebView(ctx) },
	}
}

// webViewOfferer is a Shell that can offer to install its missing webview
// before falling back to the browser (MyGo on Windows); true when the
// window can open after all.
type webViewOfferer interface {
	OfferWebView(ctx context.Context, reason error) bool
}
