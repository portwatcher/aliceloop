package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// webView2Bootstrapper is Microsoft's Evergreen Bootstrapper, a small
// signed installer that downloads and installs the current WebView2
// Runtime.
const webView2Bootstrapper = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

// webView2Client is the WebView2 Runtime's EdgeUpdate client ID.
const webView2Client = `Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`

// webViewVersion reads the installed WebView2 Runtime's version from
// EdgeUpdate's registration, machine-wide or per user; "" when absent.
func webViewVersion() string {
	for _, k := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\` + webView2Client},
		{registry.LOCAL_MACHINE, `SOFTWARE\` + webView2Client},
		{registry.CURRENT_USER, `Software\` + webView2Client},
	} {
		key, err := registry.OpenKey(k.root, k.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := key.GetStringValue("pv")
		key.Close()
		if err == nil && v != "" && v != "0.0.0.0" {
			return v
		}
	}
	return ""
}

// installWebView downloads the Evergreen Bootstrapper, checks its
// Authenticode signature and runs it, waiting for it to finish. When the
// bootstrapper cannot be fetched it opens the download page instead and
// says so.
func installWebView(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "aliceloop-webview2-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	setup := filepath.Join(dir, "MicrosoftEdgeWebview2Setup.exe")
	if err := fetchFile(ctx, webView2Bootstrapper, setup, 32<<20); err != nil {
		OpenBrowser(webViewURL())
		return fmt.Errorf("the WebView2 bootstrapper could not be downloaded (%v); its download page is open in the browser", err)
	}
	if err := verifySignature(setup); err != nil {
		return fmt.Errorf("the WebView2 bootstrapper's signature does not verify: %w", err)
	}
	cmd := exec.CommandContext(ctx, setup, "/install")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the WebView2 bootstrapper failed: %w", err)
	}
	return nil
}

func fetchFile(ctx context.Context, url, dest string, limit int64) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = errors.New("the file is larger than expected")
	}
	return err
}

// verifySignature asks WinVerifyTrust whether path carries a valid
// Authenticode signature that chains to a trusted root.
func verifySignature(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: p}
	data := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
	}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	return err
}

// idYes is MessageBox's IDYES.
const idYes = 6

func messageBox(text string, style uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("AliceLoop")
	r, _ := windows.MessageBox(0, t, c, style|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return r
}

// OfferWebView tells the person the window needs the WebView2 Runtime and
// offers Microsoft's bootstrapper; a refusal or a failed installation
// leaves the console to the browser.
func (MyGo) OfferWebView(ctx context.Context, reason error) bool {
	msg := fmt.Sprintf("AliceLoop 的窗口需要 Microsoft Edge WebView2 Runtime，但无法使用（%v）。\n\n"+
		"选择“是”：下载并运行微软的 WebView2 安装程序（Evergreen Bootstrapper），装好后打开窗口。\n"+
		"选择“否”：在浏览器中打开控制台。\n\n手动下载：%s", reason, webViewURL())
	if messageBox(msg, windows.MB_YESNO|windows.MB_ICONWARNING) != idYes {
		return false
	}
	if err := installWebView(ctx); err != nil {
		messageBox(fmt.Sprintf("WebView2 Runtime 没有装好：%v\n\n控制台将在浏览器中打开。手动下载：%s", err, webViewURL()), windows.MB_OK|windows.MB_ICONWARNING)
		return false
	}
	return MyGo{}.Available() == nil
}
