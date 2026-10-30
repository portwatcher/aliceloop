package deps

import "context"

// Func is a dependency made of two functions, for what lives outside this
// package (the desktop's webview). A nil InstallFunc installs nothing.
type Func struct {
	CheckFunc   func(ctx context.Context) Status
	InstallFunc func(ctx context.Context, progress func(Progress)) error
}

func (f Func) Check(ctx context.Context) Status { return f.CheckFunc(ctx) }

func (f Func) Install(ctx context.Context, progress func(Progress)) error {
	if f.InstallFunc == nil || f.CheckFunc(ctx).OK {
		return nil
	}
	return f.InstallFunc(ctx, progress)
}
