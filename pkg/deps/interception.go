package deps

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/maaext"
)

// Interception is the Windows keyboard/mouse filter driver. Registration
// alone is not readiness: its devices must be usable after a Windows restart.
type Interception struct{ Dir string }

type inputProbe struct {
	Ready, Registered bool
	Boot              string
	Detail            string
}

type inputSystem interface {
	probe(context.Context) (inputProbe, error)
	install(context.Context, string) error
}

// PlatformInput adds the system input dependency only on Windows hosts.
func PlatformInput(dir string) []Dependency {
	if runtime.GOOS != "windows" {
		return nil
	}
	return []Dependency{&Interception{Dir: dir}}
}

func (d *Interception) directory() string {
	dir := d.Dir
	if dir == "" {
		dir = filepath.Join(config.HomeDir(), "runtime")
	}
	return filepath.Join(dir, "interception")
}

func (d *Interception) Check(ctx context.Context) Status {
	return checkInterception(ctx, d.directory(), nativeInputSystem{})
}

func checkInterception(ctx context.Context, dir string, system inputSystem) Status {
	st := Status{Name: "interception", Title: "Windows input driver", Required: true, URL: interceptionReleaseURL, Path: dir}
	p, err := system.probe(ctx)
	if err != nil {
		st.Manual, st.Detail = true, err.Error()
		return st
	}
	if p.Ready {
		st.OK, st.Version = true, "Interception"
		return st
	}
	if !p.Registered {
		st.Detail = "not installed"
		return st
	}
	// The receipt records the kernel-reported boot time, not the install time.
	// Once the boot changes, an unusable driver is a device/system error,
	// never an excuse to install again or demand endless restarts.
	boot, readErr := os.ReadFile(filepath.Join(dir, "installed-boot"))
	if readErr == nil && p.Boot != "" && string(boot) == p.Boot {
		st.RestartRequired = true
		st.Detail = "驱动已安装，请重启 Windows 后重新打开 AliceLoop。"
		return st
	}
	st.Manual = true
	st.Detail = "驱动已安装但不可用；若刚手动安装请重启 Windows，否则检查键鼠连接和系统驱动状态，然后重新打开 AliceLoop。" + p.Detail
	return st
}

func (d *Interception) Install(ctx context.Context, progress func(Progress)) error {
	ctx, cancel := context.WithTimeout(ctx, installInputTimeout)
	defer cancel()
	return installInterception(ctx, d.directory(), nativeInputSystem{}, http.DefaultClient, officialInterception, progress)
}

func installInterception(ctx context.Context, dir string, system inputSystem, client maaext.Fetcher, release inputRelease, progress func(Progress)) error {
	st := checkInterception(ctx, dir, system)
	if st.OK || st.RestartRequired {
		return nil
	}
	if st.Manual {
		return fmt.Errorf("%s", st.Detail)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	setup, err := prepareInputInstaller(ctx, dir, client, release, progress)
	if err != nil {
		return err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			os.Remove(setup)
		}
	}()
	// Another app instance may have installed the driver during the download.
	p, err := system.probe(ctx)
	if err != nil {
		return err
	}
	if p.Ready || p.Registered {
		return nil
	}
	if p.Boot == "" {
		return fmt.Errorf("cannot identify the Windows boot; the driver was not installed")
	}
	if err := config.WriteFile(filepath.Join(dir, "installed-boot"), []byte(p.Boot)); err != nil {
		return err
	}
	if progress != nil {
		progress(Progress{Stage: "permission", Message: "请批准 Windows 管理员授权，以安装键盘和鼠标驱动。"})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	handedOff = true
	if err := system.install(ctx, setup); err != nil {
		return err
	}
	p, err = system.probe(ctx)
	if err != nil {
		return err
	}
	if !p.Ready && !p.Registered {
		return fmt.Errorf("installer finished but the Windows input driver is not registered")
	}
	if progress != nil && !p.Ready {
		progress(Progress{Stage: "restart", Message: "驱动已安装，请重启 Windows。"})
	}
	return nil
}
