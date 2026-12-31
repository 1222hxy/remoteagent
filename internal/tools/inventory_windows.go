package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Read installed desktop programs locally. WinGet's list refreshes external
// sources even when the caller only wants the names of installed programs.
func installedSoftware(ctx context.Context) (string, error) {
	const path = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	seen := map[string]bool{}
	var rows []string
	var failure error
	for _, hive := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			key, err := registry.OpenKey(hive, path, registry.ENUMERATE_SUB_KEYS|view)
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					failure = err
				}
				continue
			}
			names, err := key.ReadSubKeyNames(-1)
			key.Close()
			if err != nil {
				failure = err
				continue
			}
			for _, name := range names {
				if err := ctx.Err(); err != nil {
					return "", err
				}
				item, err := registry.OpenKey(hive, path+`\`+name, registry.QUERY_VALUE|view)
				if err != nil {
					if !errors.Is(err, os.ErrNotExist) {
						failure = err
					}
					continue
				}
				title, _, _ := item.GetStringValue("DisplayName")
				version, _, _ := item.GetStringValue("DisplayVersion")
				hidden, _, _ := item.GetIntegerValue("SystemComponent")
				item.Close()
				if strings.TrimSpace(title) == "" || hidden == 1 {
					continue
				}
				line := strings.Join(strings.Fields(title+" "+version), " ")
				if !seen[line] {
					seen[line] = true
					rows = append(rows, line)
				}
			}
		}
	}
	if len(rows) == 0 && failure != nil {
		return "", failure
	}
	slices.SortFunc(rows, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	if failure != nil {
		rows = append(rows, "[truncated]")
	}
	return strings.Join(rows, "\n"), nil
}

func volumeType(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var root [windows.MAX_PATH + 1]uint16
	var name [256]uint16
	if err = windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return "", err
	}
	if err = windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, nil, &name[0], uint32(len(name))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(name[:]), nil
}

func powerStatus(m map[string]any) {
	var status struct {
		AC, Flags, Percent, Saver byte
		Remaining, Full           uint32
	}
	ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus").Call(uintptr(unsafe.Pointer(&status)))
	if ok == 0 {
		metricFailure(m, "battery", err)
		return
	}
	if status.Flags == 255 || status.Flags&128 != 0 {
		return
	}
	battery := map[string]any{"charging": status.Flags&8 != 0}
	if status.Percent <= 100 {
		battery["charge_percent"] = status.Percent
	}
	if status.AC <= 1 {
		battery["ac_connected"] = status.AC == 1
	}
	m["battery"] = []map[string]any{battery}
}

func temperatures(ctx context.Context) ([]temperature, error) {
	var failure error
	for _, provider := range []string{"LibreHardwareMonitor", "OpenHardwareMonitor"} {
		rows, err := query[struct {
			Identifier, Name, SensorType string
			Value                        float32
		}](ctx, "Sensor", nil, "root/"+provider)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				return nil, err
			}
			if strings.Contains(strings.ToLower(err.Error()), "access denied") || strings.Contains(err.Error(), "拒绝访问") {
				failure = fmt.Errorf("%w: %s", os.ErrPermission, provider)
			}
			continue
		}
		var result []temperature
		for _, r := range rows {
			if r.SensorType != "Temperature" || !strings.Contains(strings.ToLower(r.Identifier), "cpu") {
				continue
			}
			if r.Value > 0 && r.Value < 150 {
				result = append(result, temperature{r.Name, float64(r.Value), provider})
			}
		}
		if len(result) > 0 {
			return result, nil
		}
	}
	if failure != nil {
		return nil, failure
	}
	return nil, fmt.Errorf("%w: 未发现 CPU 温度传感器，请检查 LibreHardwareMonitor 或 OpenHardwareMonitor 的 WMI 数据源", ErrUnsupported)
}
