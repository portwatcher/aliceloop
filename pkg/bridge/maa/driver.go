package maa

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/adb"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type Driver struct {
	Target                                         recipe.Target
	RuntimeDir, LibraryPath, ResourcePath, ADBPath string
	Fallback                                       bridge.TargetDriver
	OCR                                            bridge.OCRRecognizer
	Warning                                        func(string)
	lib                                            *library
	a                                              *api
	ctrl, res, task                                uintptr
	fallback                                       bool
	camera                                         *win32.Driver
	nativeControl                                  bool
}

func (d *Driver) Name() string {
	if d.nativeControl {
		return "maa OCR + " + d.camera.Name()
	}
	if d.fallback && d.Fallback != nil {
		return "maa → " + d.Fallback.Name()
	}
	return "maa"
}
func (d *Driver) Connect(ctx context.Context) error {
	path, e := FindLibrary(d.RuntimeDir, d.LibraryPath)
	if e == nil {
		d.lib, e = openLibrary(path)
	}
	if e != nil {
		if d.Fallback == nil {
			return e
		}
		if d.Warning != nil {
			d.Warning("MaaFramework unavailable; using native driver: " + e.Error())
		}
		d.fallback = true
		return d.Fallback.Connect(ctx)
	}
	d.a, e = loadAPI(d.lib)
	if e != nil {
		d.Close()
		return e
	}
	a := d.a
	if d.Target.Platform == "android" {
		adbPath := d.ADBPath
		if adbPath == "" {
			adbPath = "adb"
		}
		adbPath, e = exec.LookPath(adbPath)
		if e != nil {
			d.Close()
			return e
		}
		serial := d.Target.ADBSerial
		if serial == "" {
			d.Close()
			return fmt.Errorf("Maa ADB requires target.adb_serial")
		}
		agentPath := filepath.Join(filepath.Dir(filepath.Dir(path)), "share", "MaaAgentBinary")
		capMethod := d.Target.ScreencapMethod
		if capMethod == 0 {
			capMethod = 2
		}
		inMethod := d.Target.InputMethod
		if inMethod == 0 {
			inMethod = 1
		}
		adbCfg := d.Target.ADBConfig
		if adbCfg == "" {
			adbCfg = "{}"
		}
		d.ctrl = a.MaaAdbControllerCreate(adbPath, serial, capMethod, inMethod, adbCfg, agentPath)
	} else {
		hwnd, err := win32.FindWindow(d.Target.WindowTitle)
		if err != nil {
			d.Close()
			return err
		}
		capMethod := d.Target.ScreencapMethod
		if capMethod == 0 {
			capMethod = 16
		}
		mouseMethod := d.Target.InputMethod
		if mouseMethod == 0 {
			mouseMethod = 4
		}
		keyMethod := d.Target.KeyboardMethod
		if keyMethod == 0 {
			keyMethod = 4
		}
		d.camera = &win32.Driver{Title: d.Target.WindowTitle, InputMethod: d.Target.InputMethod, PermissionNotice: d.Warning}
		if e = d.camera.Connect(ctx); e != nil {
			d.Close()
			return e
		}
		// Maa runs in the unelevated console and cannot capture or control a
		// higher-integrity game. Keep OCR here; only window I/O uses the helper.
		d.nativeControl = d.camera.Elevated() || (d.Target.InputMethod == 1 && d.Target.ScreencapMethod == 0 && d.Target.KeyboardMethod == 0)
		if !d.nativeControl {
			d.ctrl = a.MaaWin32ControllerCreate(hwnd, capMethod, mouseMethod, keyMethod)
		}
	}
	if d.ctrl == 0 && !d.nativeControl {
		d.Close()
		return fmt.Errorf("Maa controller creation failed")
	}
	if !d.nativeControl {
		if e = d.wait(ctx, d.ctrl, a.MaaControllerPostConnection(d.ctrl), a.MaaControllerStatus); e != nil {
			d.Close()
			return e
		}
		// Preserve native resolution so recipes and native fallback use identical pixel coordinates.
		raw := uint8(1)
		a.MaaControllerSetOption(d.ctrl, 3, unsafe.Pointer(&raw), 1)
	}
	if resPath := FindResource(d.RuntimeDir, d.ResourcePath); resPath != "" {
		if e = d.bindResource(ctx, resPath); e != nil {
			d.Close()
			return e
		}
	}
	return nil
}
func (d *Driver) wait(ctx context.Context, handle uintptr, id int64, status func(uintptr, int64) int32) error {
	if id <= 0 {
		return fmt.Errorf("Maa rejected operation")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		switch status(handle, id) {
		case 3000:
			return nil
		case 0, 4000:
			return fmt.Errorf("Maa operation %d failed", id)
		}
		if e := bridge.Wait(ctx, 10*time.Millisecond); e != nil {
			return e
		}
	}
}
func (d *Driver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if d.nativeControl {
		return d.camera.Screencap(ctx)
	}
	if d.fallback {
		return d.Fallback.Screencap(ctx)
	}
	if d.ctrl == 0 {
		return nil, nil, fmt.Errorf("Maa not connected")
	}
	a := d.a
	if e := d.wait(ctx, d.ctrl, a.MaaControllerPostScreencap(d.ctrl), a.MaaControllerStatus); e != nil {
		return nil, nil, e
	}
	buffer := a.MaaImageBufferCreate()
	if buffer == 0 {
		return nil, nil, fmt.Errorf("Maa image allocation failed")
	}
	defer a.MaaImageBufferDestroy(buffer)
	if a.MaaControllerCachedImage(d.ctrl, buffer) == 0 {
		return nil, nil, fmt.Errorf("Maa screenshot unavailable")
	}
	n := a.MaaImageBufferGetEncodedSize(buffer)
	p := a.MaaImageBufferGetEncoded(buffer)
	if n == 0 || n > 128<<20 || p == nil {
		return nil, nil, fmt.Errorf("invalid Maa image buffer")
	}
	b := append([]byte(nil), unsafe.Slice((*byte)(p), int(n))...)
	img, e := png.Decode(bytes.NewReader(b))
	return img, b, e
}
func (d *Driver) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if d.fallback {
		return d.Fallback.RecognizeROI(ctx, img, r, kind)
	}
	if d.task != 0 {
		t, b, e := d.recognize(ctx, img, r, kind)
		if e == nil {
			return t, b, nil
		}
		if d.OCR == nil {
			return "", nil, e
		}
	}
	if d.OCR != nil {
		return d.OCR.RecognizeROI(ctx, img, r, kind)
	}
	return "", nil, fmt.Errorf("set ALICELOOP_MAA_RESOURCE_PATH to a Maa resource bundle containing model/ocr, or configure vision OCR")
}
func (d *Driver) recognize(ctx context.Context, img image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	rect, e := bridge.PixelRect(img, r)
	if e != nil {
		return "", nil, e
	}
	var encoded bytes.Buffer
	// OCR consumes only this ROI. Encoding the entire frame for every region
	// multiplied both inference cost and Maa's retained image-cache memory.
	crop := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(crop, crop.Bounds(), img, rect.Min, draw.Src)
	if e = png.Encode(&encoded, crop); e != nil {
		return "", nil, e
	}
	a := d.a
	buf := a.MaaImageBufferCreate()
	if buf == 0 {
		return "", nil, fmt.Errorf("Maa image allocation failed")
	}
	defer a.MaaImageBufferDestroy(buf)
	if a.MaaImageBufferSetEncoded(buf, encoded.Bytes(), uint64(encoded.Len())) == 0 {
		return "", nil, fmt.Errorf("Maa image decode failed")
	}
	recoType := "OCR"
	if kind == "yolo" {
		recoType = "NeuralNetworkDetect"
	}
	params, _ := json.Marshal(map[string]any{"roi": []int{0, 0, rect.Dx(), rect.Dy()}})
	detail, _, e := d.runRecognition(ctx, recoType, string(params), buf)
	if e != nil {
		return "", nil, e
	}
	var data struct {
		All []struct {
			Text  string  `json:"text"`
			Label string  `json:"label"`
			Score float64 `json:"score"`
			Box   [4]int  `json:"box"`
		} `json:"all"`
	}
	if e = json.Unmarshal([]byte(detail), &data); e != nil {
		return "", nil, e
	}
	blocks := []bridge.TextBlock{}
	texts := []string{}
	for _, item := range data.All {
		txt := item.Text
		if txt == "" {
			txt = item.Label
		}
		texts = append(texts, txt)
		blocks = append(blocks, bridge.TextBlock{Text: txt, Confidence: item.Score, X: rect.Min.X + item.Box[0], Y: rect.Min.Y + item.Box[1], W: item.Box[2], H: item.Box[3]})
	}
	return strings.Join(texts, " "), blocks, nil
}

// runRecognition runs one recognition on an image buffer and returns Maa's
// detail JSON and whether the result passed the recognizer's thresholds.
func (d *Driver) runRecognition(ctx context.Context, recoType, params string, buf uintptr) (string, bool, error) {
	a := d.a
	id := a.MaaTaskerPostRecognition(d.task, recoType, params, buf)
	if e := d.wait(ctx, d.task, id, a.MaaTaskerStatus); e != nil {
		return "", false, e
	}
	defer a.MaaTaskerClearCache(d.task)
	nodes := make([]int64, 16)
	count := uint64(len(nodes))
	var status int32
	if a.MaaTaskerGetTaskDetail(d.task, id, 0, nodes, &count, &status) == 0 || count == 0 || count > uint64(len(nodes)) {
		return "", false, fmt.Errorf("Maa recognition task detail unavailable")
	}
	var reco, action int64
	var completed uint8
	if a.MaaTaskerGetNodeDetail(d.task, nodes[count-1], 0, &reco, &action, &completed) == 0 {
		return "", false, fmt.Errorf("Maa recognition node unavailable")
	}
	detail := a.MaaStringBufferCreate()
	if detail == 0 {
		return "", false, fmt.Errorf("Maa string allocation failed")
	}
	defer a.MaaStringBufferDestroy(detail)
	var hit uint8
	if a.MaaTaskerGetRecognitionDetail(d.task, reco, 0, 0, &hit, 0, detail, 0, 0) == 0 {
		return "", false, fmt.Errorf("Maa %s detail unavailable", recoType)
	}
	return a.MaaStringBufferGet(detail), hit != 0, nil
}
func (d *Driver) Tap(ctx context.Context, x, y int) error {
	if d.nativeControl {
		return d.camera.Tap(ctx, x, y)
	}
	if d.fallback {
		return d.Fallback.Tap(ctx, x, y)
	}
	return d.wait(ctx, d.ctrl, d.a.MaaControllerPostClick(d.ctrl, int32(x), int32(y)), d.a.MaaControllerStatus)
}
func (d *Driver) Swipe(ctx context.Context, x1, y1, x2, y2, ms int) error {
	if d.nativeControl {
		return d.camera.Swipe(ctx, x1, y1, x2, y2, ms)
	}
	if d.fallback {
		return d.Fallback.Swipe(ctx, x1, y1, x2, y2, ms)
	}
	return d.wait(ctx, d.ctrl, d.a.MaaControllerPostSwipe(d.ctrl, int32(x1), int32(y1), int32(x2), int32(y2), int32(ms)), d.a.MaaControllerStatus)
}
func (d *Driver) keyCode(key string) (int, error) {
	if d.Target.Platform == "android" {
		return adb.KeyCode(key)
	}
	return win32.KeyCode(key)
}
func (d *Driver) KeyTap(ctx context.Context, key string) error {
	if d.nativeControl {
		return d.camera.KeyTap(ctx, key)
	}
	if d.fallback {
		return d.Fallback.KeyTap(ctx, key)
	}
	n, e := d.keyCode(key)
	if e != nil {
		return e
	}
	if d.camera != nil && (n == 1 || n == 2 || n == 4) {
		return d.camera.KeyTap(ctx, key)
	}
	return d.wait(ctx, d.ctrl, d.a.MaaControllerPostClickKey(d.ctrl, int32(n)), d.a.MaaControllerStatus)
}
func (d *Driver) KeyHold(ctx context.Context, key string, ms int) error {
	if d.nativeControl {
		return d.camera.KeyHold(ctx, key, ms)
	}
	if d.fallback {
		return d.Fallback.KeyHold(ctx, key, ms)
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	n, e := d.keyCode(key)
	if e != nil {
		return e
	}
	if d.camera != nil && (n == 1 || n == 2 || n == 4) {
		return d.camera.KeyHold(ctx, key, ms)
	}
	downErr := d.wait(ctx, d.ctrl, d.a.MaaControllerPostKeyDown(d.ctrl, int32(n)), d.a.MaaControllerStatus)
	if downErr == nil {
		downErr = bridge.Wait(ctx, time.Duration(ms)*time.Millisecond)
	}
	// Queue key-up even when cancellation races with asynchronous key-down.
	release, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	upErr := d.wait(release, d.ctrl, d.a.MaaControllerPostKeyUp(d.ctrl, int32(n)), d.a.MaaControllerStatus)
	if downErr != nil {
		return downErr
	}
	return upErr
}
func (d *Driver) KeyDown(ctx context.Context, key string) error {
	if d.nativeControl {
		return d.camera.KeyDown(ctx, key)
	}
	if d.fallback {
		if kt, ok := d.Fallback.(bridge.KeyToggle); ok {
			return kt.KeyDown(ctx, key)
		}
		return d.Fallback.KeyTap(ctx, key)
	}
	n, e := d.keyCode(key)
	if e != nil {
		return e
	}
	if d.camera != nil && (n == 1 || n == 2 || n == 4) {
		return d.camera.KeyDown(ctx, key)
	}
	return d.wait(ctx, d.ctrl, d.a.MaaControllerPostKeyDown(d.ctrl, int32(n)), d.a.MaaControllerStatus)
}
func (d *Driver) KeyUp(ctx context.Context, key string) error {
	if d.nativeControl {
		return d.camera.KeyUp(ctx, key)
	}
	if d.fallback {
		if kt, ok := d.Fallback.(bridge.KeyToggle); ok {
			return kt.KeyUp(ctx, key)
		}
		return nil
	}
	n, e := d.keyCode(key)
	if e != nil {
		return e
	}
	if d.camera != nil && (n == 1 || n == 2 || n == 4) {
		return d.camera.KeyUp(ctx, key)
	}
	return d.wait(ctx, d.ctrl, d.a.MaaControllerPostKeyUp(d.ctrl, int32(n)), d.a.MaaControllerStatus)
}
func (d *Driver) MouseMoveRel(ctx context.Context, dx, dy int) error {
	if d.fallback {
		return d.Fallback.MouseMoveRel(ctx, dx, dy)
	}
	if d.camera != nil {
		return d.camera.MouseMoveRel(ctx, dx, dy)
	}
	return fmt.Errorf("Android camera control requires a swipe")
}
func (d *Driver) Wheel(ctx context.Context, at *image.Point, notches int) error {
	if d.camera != nil {
		return d.camera.Wheel(ctx, at, notches)
	}
	if d.fallback {
		if w, ok := d.Fallback.(bridge.WheelInput); ok {
			return w.Wheel(ctx, at, notches)
		}
		return fmt.Errorf("%s does not support wheel", d.Fallback.Name())
	}
	// Maa's Android controller scrolls the way the ADB driver does: by swipe.
	from, to, ms, err := adb.WheelSwipe(at, notches)
	if err != nil {
		return err
	}
	return d.Swipe(ctx, from.X, from.Y, to.X, to.Y, ms)
}
func (d *Driver) InputText(ctx context.Context, text string) error {
	if d.nativeControl {
		return fmt.Errorf("native Windows driver does not support text input")
	}
	if d.fallback {
		if f, ok := d.Fallback.(bridge.TextInput); ok {
			return f.InputText(ctx, text)
		}
		return fmt.Errorf("fallback lacks text input")
	}
	return d.wait(ctx, d.ctrl, d.a.MaaControllerPostInputText(d.ctrl, text), d.a.MaaControllerStatus)
}
func (d *Driver) Close() error {
	if d.fallback {
		return d.Fallback.Close()
	}
	if d.a != nil {
		if d.task != 0 {
			if id := d.a.MaaTaskerPostStop(d.task); id > 0 {
				d.a.MaaTaskerWait(d.task, id)
			}
			d.a.MaaTaskerDestroy(d.task)
			d.task = 0
		}
		if d.res != 0 {
			d.a.MaaResourceDestroy(d.res)
			d.res = 0
		}
		if d.ctrl != 0 {
			d.a.MaaControllerDestroy(d.ctrl)
			d.ctrl = 0
		}
	}
	if d.camera != nil {
		d.camera.Close()
	}
	if d.lib != nil {
		e := d.lib.close()
		d.lib = nil
		return e
	}
	return nil
}
func Version(path string) (string, error) {
	l, e := openLibrary(path)
	if e != nil {
		return "", e
	}
	defer l.close()
	var version func() string
	if e = l.bind("MaaVersion", &version); e != nil {
		return "", e
	}
	return version(), nil
}
