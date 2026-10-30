package desktop

import (
	"context"
	"errors"
	"os"
	"runtime"

	"github.com/egoist/mygo"
)

// MyGo is the Shell of github.com/egoist/mygo: a web-mode window in the
// operating system's webview (WebView2 on Windows, WKWebView on macOS,
// WebKitGTK on Linux), loaded through purego without cgo.
type MyGo struct{}

func (MyGo) Available() error {
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no display: DISPLAY and WAYLAND_DISPLAY are unset")
	}
	if !mygo.WebViewAvailable() {
		switch runtime.GOOS {
		case "windows":
			return errors.New("the Microsoft Edge WebView2 Runtime is not installed")
		case "linux":
			return errors.New("WebKitGTK could not be loaded")
		}
		return errors.New("no webview runtime")
	}
	return nil
}

// Show runs MyGo's application loop with one window. The page is plain
// HTTP from the loopback console, so it binds no Go methods (MyGo's bridge
// refuses calls from a page that is not the app's own), and the inspector
// stays off. Dropped files still reach Go with their paths: MyGo's bridge
// script posts every drop of files to WebView2, which resolves the paths,
// while the page gets its own drop event with the File objects. StateKey
// keeps the window's size and position in MyGo's user data directory,
// named after the application.
func (MyGo) Show(ctx context.Context, w Window) error {
	mygo.App.SetName(w.Title)
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     w.Title,
			URL:       w.URL,
			Width:     w.Width,
			Height:    w.Height,
			MinWidth:  w.MinWidth,
			MinHeight: w.MinHeight,
			StateKey:  "console",
			// The console's --bg, light and dark, so loading does not flash.
			BackgroundColor: "light-dark(#f5f7fb, #0d1119)",
			Page:            mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
		})
		if w.FilesDropped != nil {
			win.OnFileDrop(func(e *mygo.FileDropEvent) { w.FilesDropped(e.Paths) })
		}
		if w.Ready != nil {
			w.Ready(func(folder bool) ([]string, error) {
				title := "选择附件"
				if folder {
					title = "选择文件夹"
				}
				return mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: title, Directory: folder, Multiple: true})
			})
		}
	})
	defer context.AfterFunc(ctx, mygo.App.Quit)()
	return mygo.App.Run()
}
