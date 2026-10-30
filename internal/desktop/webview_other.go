//go:build !windows

package desktop

import (
	"context"
	"errors"
)

// webViewVersion is unknown outside Windows: the system's webview has no
// version of its own apart from the operating system's.
func webViewVersion() string { return "" }

// installWebView opens the webview's page: macOS ships WKWebView, and
// WebKitGTK comes from the distribution's packages.
func installWebView(context.Context) error {
	if u := webViewURL(); u != "" {
		OpenBrowser(u)
	}
	return errors.New("install the webview with the system's package manager")
}

// OfferWebView offers nothing outside Windows; Run falls back to the
// browser and says why.
func (MyGo) OfferWebView(context.Context, error) bool { return false }
