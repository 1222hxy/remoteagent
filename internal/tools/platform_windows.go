package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unsafe"

	"github.com/yusufpapurcu/wmi"
	"golang.org/x/sys/windows"
)

func systemDrive() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return ""
	}
	return filepath.VolumeName(dir) + `\`
}

func systemPath(name string) string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, name)
}
func nvidiaSMI() string { return systemPath("nvidia-smi.exe") }

const (
	pingExe     = "ping.exe"
	eventLogExe = "wevtutil.exe"
	powerExe    = "shutdown.exe"
)

func wingetPath() (string, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Microsoft", "WindowsApps", "winget.exe"), nil
}

func platformChecks(m map[string]*capability) {
	winget, _ := wingetPath()
	m["software"].check("winget.exe", winget, "install", "uninstall", "update")
	m["network"].check(pingExe, systemPath(pingExe), "ping")
	m["maintenance"].check(eventLogExe, systemPath(eventLogExe), "logs")
	m["power"].check(powerExe, systemPath(powerExe))
}

// WMI calls are serialized inside the library. Bound in-flight work to one
// query, even if a caller cancels while the provider is still returning data.
var wmiSlot = make(chan struct{}, 1)

func query[T any](ctx context.Context, class string, namespace ...any) ([]T, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case wmiSlot <- struct{}{}:
	}
	done := make(chan error, 1)
	var rows []T
	go func() {
		defer func() { <-wmiSlot }()
		done <- wmi.Query(wmi.CreateQuery(&rows, "", class), &rows, namespace...)
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-done:
		return rows, err
	}
}

func platformHardware(ctx context.Context, m map[string]any) {
	powerStatus(m)
	pcs, err := query[struct{ Model string }](ctx, "Win32_ComputerSystem")
	if err != nil || len(pcs) == 0 || pcs[0].Model == "" {
		metricFailure(m, "model", err)
	} else {
		m["model"] = pcs[0].Model
	}
	design, err := query[struct {
		InstanceName     string
		DesignedCapacity uint32
	}](ctx, "BatteryStaticData", nil, "root/wmi")
	if err != nil || len(design) == 0 {
		metricFailure(m, "battery_health_percent", err)
		return
	}
	full, err := query[struct {
		InstanceName        string
		FullChargedCapacity uint32
	}](ctx, "BatteryFullChargedCapacity", nil, "root/wmi")
	if err != nil || len(full) == 0 {
		metricFailure(m, "battery_health_percent", err)
		return
	}
	batteries := map[string]any{}
	for _, d := range design {
		batteries[d.InstanceName] = nil
		for _, f := range full {
			if d.InstanceName == f.InstanceName && d.DesignedCapacity > 0 && f.FullChargedCapacity > 0 {
				batteries[d.InstanceName] = 100 * float64(f.FullChargedCapacity) / float64(d.DesignedCapacity)
			}
		}
	}
	m["battery_health_percent"] = batteries
}

func processes(ctx context.Context) (any, error) {
	// Avoid importing gopsutil/process on Windows: its init enables debug privilege.
	type info struct {
		Name                                         string
		ProcessId                                    uint32
		CreationDate                                 time.Time
		WorkingSetSize, KernelModeTime, UserModeTime uint64
	}
	procs, err := query[info](ctx, "Win32_Process")
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, min(2048, len(procs)))
	for _, p := range procs[:min(2048, len(procs))] {
		row := map[string]any{"pid": p.ProcessId, "name": p.Name, "rss_bytes": p.WorkingSetSize, "cpu_seconds": float64(p.KernelModeTime+p.UserModeTime) / 1e7}
		if !p.CreationDate.IsZero() {
			row["started_ms"] = p.CreationDate.UnixMilli()
		}
		rows = append(rows, row)
	}
	return map[string]any{"processes": rows, "partial": len(procs) > 2048}, nil
}

func killProcess(ctx context.Context, pid int, start int64) error {
	// Query and terminate through the same handle so a recycled PID cannot be hit.
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return err
	}
	if created.Nanoseconds()/1e6 != start {
		return errors.New("process start time changed")
	}
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	owner, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	var critical, session uint32
	if err := windows.NtQueryInformationProcess(h, windows.ProcessBreakOnTermination, unsafe.Pointer(&critical), 4, nil); err != nil {
		return err
	}
	if err := windows.ProcessIdToSessionId(uint32(pid), &session); err != nil {
		return err
	}
	if critical != 0 || session == 0 || !owner.User.Sid.Equals(self.User.Sid) {
		return fmt.Errorf("%w: protected or different account", os.ErrPermission)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return windows.TerminateProcess(h, 1)
}

var packageID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)

func software(ctx context.Context, action, id string) (any, error) {
	if action == "list" {
		return installedSoftware(ctx)
	}
	exe, err := wingetPath()
	if err != nil {
		return nil, err
	}
	if action == "update" {
		action = "upgrade"
	}
	return command(ctx, exe, action, "--id", id, "--exact", "--scope", "user", "--silent", "--disable-interactivity")
}

func ping(ctx context.Context, ip string) (any, error) {
	return console(ctx, pingExe, "-n", "4", "-w", "2000", ip)
}

func console(ctx context.Context, name string, args ...string) (string, error) {
	out, err := command(ctx, systemPath(name), args...)
	if err != nil || out == "" {
		return out, err
	}
	// Windows console utilities use the OEM code page.
	b := []byte(out)
	wide := make([]uint16, len(b))
	n, err := windows.MultiByteToWideChar(1, 0, &b[0], int32(len(b)), &wide[0], int32(len(wide)))
	if err != nil {
		return "", err
	}
	return windows.UTF16ToString(wide[:n]), nil
}

func maintenance(ctx context.Context, action string) (any, error) {
	switch action {
	case "logs":
		return console(ctx, eventLogExe, "qe", "System", "/rd:true", "/c:40", "/f:text", "/uni:false")
	case "startup":
		return query[struct{ Name, Location, User string }](ctx, "Win32_StartupCommand")
	default:
		return query[struct{ Name, DisplayName, State string }](ctx, "Win32_Service")
	}
}

func power(ctx context.Context, action string) (any, error) {
	switches := map[string]string{"shutdown": "/s /t 0", "reboot": "/r /t 0", "hibernate": "/h"}
	return command(ctx, systemPath(powerExe), strings.Fields(switches[action])...)
}
