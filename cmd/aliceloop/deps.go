package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/portwatcher/aliceloop/internal/desktop"
	"github.com/portwatcher/aliceloop/internal/webui"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps"
)

// consoleDeps is what the console checks and installs: the runtime and
// the OCR models where c says, the Windows input driver and the webview.
func consoleDeps(c config.Config) []deps.Dependency {
	list := append(deps.Standard(c), deps.PlatformInput(c.RuntimeDir)...)
	return append(list, desktop.WebView(desktop.MyGo{}))
}

// newConsole is the console with its dependency gate: what is missing
// starts installing at once, in the background.
func newConsole(ctx context.Context, c config.Config) *webui.Server {
	s := webui.New(ctx, c)
	s.UseDeps(deps.NewManager(consoleDeps(c)...))
	return s
}

// installRuntime is `aliceloop runtime install`: the runtime (and the OCR
// models with ocr, the classifier models with models) under dir, through
// the same dependencies the console installs, printing progress to out.
// list replaces them in tests.
func installRuntime(ctx context.Context, out io.Writer, dir string, ocr, models bool, list []deps.Dependency) error {
	if list == nil {
		list = []deps.Dependency{&deps.Runtime{Dir: dir}}
		if ocr {
			list = append(list, &deps.OCR{Dir: dir})
		}
		if models {
			list = append(list, &deps.Models{Dir: dir})
		}
		list = append(list, deps.PlatformInput(dir)...)
	}
	for _, d := range list {
		st := d.Check(ctx)
		if st.OK {
			fmt.Fprintf(out, "%s %s already installed: %s\n", st.Title, st.Version, st.Path)
			continue
		}
		if st.RestartRequired {
			fmt.Fprintf(out, "%s installed; restart Windows and reopen AliceLoop\n", st.Title)
			continue
		}
		p := progressPrinter{out: out}
		if err := d.Install(ctx, p.print); err != nil {
			return err
		}
		st = d.Check(ctx)
		if st.RestartRequired {
			fmt.Fprintf(out, "%s installed; restart Windows and reopen AliceLoop\n", st.Title)
			continue
		}
		if !st.OK {
			return fmt.Errorf("%s: %s", st.Title, st.Detail)
		}
		if st.Name == "maa" {
			fmt.Fprintln(out, "MaaFramework installed:", st.Path)
		} else {
			fmt.Fprintf(out, "%s %s installed: %s\n", st.Title, st.Version, st.Path)
		}
	}
	return nil
}

// progressPrinter prints each new step on a line and a download's bytes
// every tenth of the way.
type progressPrinter struct {
	out   io.Writer
	last  string
	tenth int64
}

func (p *progressPrinter) print(pr deps.Progress) {
	if pr.Message != p.last {
		p.last, p.tenth = pr.Message, -1
		fmt.Fprintf(p.out, "  %s\n", pr.Message)
	}
	if pr.Total > 0 {
		if t := pr.Done * 10 / pr.Total; t > p.tenth {
			p.tenth = t
			fmt.Fprintf(p.out, "    %d%% of %.1f MB\n", t*10, float64(pr.Total)/(1<<20))
		}
	}
}

// doctorDeps prints one doctor row per dependency, from the same checks
// the console's gate shows.
func doctorDeps(ctx context.Context, w io.Writer, list []deps.Dependency) {
	for _, d := range list {
		st := d.Check(ctx)
		switch {
		case st.OK:
			detail := strings.TrimSpace(st.Version + " " + parenthesized(st.Path))
			if st.Name == "maa" {
				detail += ", loaded through maa-framework-go"
			}
			fmt.Fprintf(w, "%s\tOK\t%s\n", st.Title, detail)
		case st.RestartRequired:
			fmt.Fprintf(w, "%s\tRESTART\t%s\n", st.Title, st.Detail)
		case st.Required && st.Manual:
			fmt.Fprintf(w, "%s\tBLOCKED\t%s\n", st.Title, st.Detail)
		case st.Required:
			fmt.Fprintf(w, "%s\tMISSING\t%s; run aliceloop runtime install or start the console\n", st.Title, st.Detail)
		case st.Manual:
			fmt.Fprintf(w, "%s\tOPTIONAL\t%s\n", st.Title, st.Detail)
		default:
			fmt.Fprintf(w, "%s\tOPTIONAL\t%s; run aliceloop runtime install\n", st.Title, st.Detail)
		}
	}
}

func parenthesized(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}
