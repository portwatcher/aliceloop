//go:build windows

package deps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type nativeInputSystem struct{}

func (nativeInputSystem) probe(ctx context.Context) (inputProbe, error) {
	if err := ctx.Err(); err != nil {
		return inputProbe{}, err
	}
	p := inputProbe{}
	if err := win32.CheckInput(); err == nil {
		p.Ready, p.Registered = true, true
		return p, nil
	} else {
		p.Detail = err.Error()
	}
	// SYSTEM_TIMEOFDAY_INFORMATION, as defined by phnt/ntexapi.h. The boot
	// timestamp distinguishes an installation awaiting restart from a driver
	// that remains unavailable after restart.
	var boot struct {
		BootTime, CurrentTime, TimeZoneBias int64
		TimeZoneID, Reserved                uint32
		BootTimeBias, SleepTimeBias         uint64
	}
	if err := windows.NtQuerySystemInformation(windows.SystemTimeOfDayInformation, unsafe.Pointer(&boot), uint32(unsafe.Sizeof(boot)), nil); err != nil {
		return p, fmt.Errorf("read Windows boot time: %w", err)
	}
	if boot.BootTime <= 0 {
		return p, fmt.Errorf("Windows returned an invalid boot time")
	}
	p.Boot = strconv.FormatInt(boot.BootTime, 10)
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return p, err
	}
	for _, device := range []struct{ name, class string }{
		{"keyboard", "{4D36E96B-E325-11CE-BFC1-08002BE10318}"},
		{"mouse", "{4D36E96F-E325-11CE-BFC1-08002BE10318}"},
	} {
		name := device.name
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE)
		if os.IsNotExist(err) {
			return p, nil
		}
		if err != nil {
			return p, fmt.Errorf("check Interception registration: %w", err)
		}
		image, _, err := key.GetStringValue("ImagePath")
		kind, _, kindErr := key.GetIntegerValue("Type")
		key.Close()
		if err != nil || kindErr != nil || kind != 1 || !strings.HasSuffix(strings.ToLower(image), `\drivers\`+name+".sys") {
			return p, nil
		}
		if info, err := os.Stat(filepath.Join(systemDir, "drivers", name+".sys")); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return p, nil
		}
		class, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Class\`+device.class, registry.QUERY_VALUE)
		if os.IsNotExist(err) {
			return p, nil
		}
		if err != nil {
			return p, fmt.Errorf("check Interception device filter: %w", err)
		}
		filters, _, err := class.GetStringsValue("UpperFilters")
		class.Close()
		if os.IsNotExist(err) {
			return p, nil
		}
		if err != nil {
			return p, err
		}
		found := false
		for _, filter := range filters {
			found = found || strings.EqualFold(filter, name)
		}
		if !found {
			return p, nil
		}
	}
	p.Registered = true
	return p, nil
}

func (nativeInputSystem) install(ctx context.Context, path string) error {
	return win32.InstallInputDriver(ctx, path)
}
