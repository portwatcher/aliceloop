package maa

import (
	"context"
	"fmt"
	"image"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// LocalOCR recognizes already captured images without opening a target window
// or requesting input privileges. It never falls back to a paid vision API.
type LocalOCR struct {
	RuntimeDir, LibraryPath, ResourcePath string
	mu                                    sync.Mutex
	d                                     *Driver
}

func (o *LocalOCR) Connect(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.d != nil {
		return ctx.Err()
	}
	path, err := FindLibrary(o.RuntimeDir, o.LibraryPath)
	if err != nil {
		return err
	}
	d := &Driver{RuntimeDir: o.RuntimeDir, LibraryPath: o.LibraryPath, ResourcePath: o.ResourcePath}
	d.lib, err = openLibrary(path)
	if err != nil {
		return err
	}
	d.a, err = loadAPI(d.lib)
	if err == nil {
		resource := FindResource(o.RuntimeDir, o.ResourcePath)
		if resource == "" {
			err = fmt.Errorf("local OCR resource bundle is unavailable")
		} else {
			err = d.bindResource(ctx, resource)
		}
	}
	if err != nil {
		_ = d.Close()
		return err
	}
	o.d = d
	return nil
}

func (o *LocalOCR) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, kind string) (string, []bridge.TextBlock, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.d == nil {
		return "", nil, fmt.Errorf("local OCR is not connected")
	}
	return o.d.recognize(ctx, img, rect, kind)
}

func (o *LocalOCR) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.d == nil {
		return nil
	}
	err := o.d.Close()
	o.d = nil
	return err
}

func (d *Driver) bindResource(ctx context.Context, resource string) error {
	a := d.a
	d.res = a.MaaResourceCreate()
	if d.res == 0 {
		return fmt.Errorf("Maa resource creation failed")
	}
	if err := d.wait(ctx, d.res, a.MaaResourcePostBundle(d.res, resource), a.MaaResourceStatus); err != nil {
		return err
	}
	d.task = a.MaaTaskerCreate()
	if d.task == 0 || a.MaaTaskerBindResource(d.task, d.res) == 0 || (d.ctrl != 0 && a.MaaTaskerBindController(d.task, d.ctrl) == 0) {
		return fmt.Errorf("Maa tasker initialization failed")
	}
	return nil
}
