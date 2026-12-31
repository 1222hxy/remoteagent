package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/shirou/gopsutil/v4/sensors"
	"golang.org/x/sys/unix"
)

func systemDrive() string { return "/" }
func nvidiaSMI() string   { return "/usr/bin/nvidia-smi" }

const (
	dpkgQuery  = "/usr/bin/dpkg-query"
	aptCache   = "/usr/bin/apt-cache"
	aptGet     = "/usr/bin/apt-get"
	pingPath   = "/usr/bin/ping"
	journalctl = "/usr/bin/journalctl"
	systemctl  = "/usr/bin/systemctl"
)

func platformChecks(m map[string]*capability) {
	m["software"].check("dpkg-query", dpkgQuery, "list")
	for _, exe := range []string{aptCache, aptGet} {
		m["software"].check(filepath.Base(exe), exe, "install", "uninstall", "update")
	}
	m["network"].check("ping", pingPath, "ping")
	m["maintenance"].check("journalctl", journalctl, "logs")
	m["maintenance"].check("systemctl", systemctl, "services", "startup")
	m["power"].check("systemctl", systemctl)
}

func sysValue(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func platformHardware(ctx context.Context, m map[string]any) {
	model := sysValue("/sys/class/dmi/id/product_name")
	if model == "" {
		model = strings.TrimRight(sysValue("/proc/device-tree/model"), "\x00")
	}
	if model == "" {
		metricFailure(m, "model", errors.New("no readable DMI or device tree model"))
	} else {
		m["model"] = model
	}
	supplies, err := os.ReadDir("/sys/class/power_supply")
	batteries := map[string]any{}
	var power []map[string]any
	for _, s := range supplies {
		dir := filepath.Join("/sys/class/power_supply", s.Name())
		if sysValue(dir+"/type") != "Battery" {
			continue
		}
		entry := map[string]any{"name": s.Name()}
		if n, e := strconv.Atoi(sysValue(dir + "/capacity")); e == nil && n >= 0 && n <= 100 {
			entry["charge_percent"] = n
		}
		if state := sysValue(dir + "/status"); state != "" && state != "Unknown" {
			entry["charging"] = state == "Charging"
			entry["status"] = state
		}
		power = append(power, entry)
		batteries[s.Name()] = nil
		for _, metric := range []string{"energy_full", "charge_full"} {
			full, _ := strconv.ParseUint(sysValue(dir+"/"+metric), 10, 64)
			design, _ := strconv.ParseUint(sysValue(dir+"/"+metric+"_design"), 10, 64)
			if full > 0 && design > 0 {
				batteries[s.Name()] = 100 * float64(full) / float64(design)
				break
			}
		}
	}
	if len(batteries) == 0 {
		metricFailure(m, "battery_health_percent", err)
	} else {
		m["battery_health_percent"] = batteries
		m["battery"] = power
	}
}

func processes(ctx context.Context) (any, error) {
	pids, err := process.PidsWithContext(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, min(2048, len(pids)))
	skipped := 0
	for _, pid := range pids[:min(2048, len(pids))] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := process.Process{Pid: pid}
		name, err := p.NameWithContext(ctx)
		if err != nil {
			skipped++
			continue
		}
		row := map[string]any{"name": name, "pid": pid}
		if start, e := p.CreateTimeWithContext(ctx); e == nil {
			row["started_ms"] = start
		}
		if mem, e := p.MemoryInfoWithContext(ctx); e == nil {
			row["rss_bytes"] = mem.RSS
		}
		if t, e := p.TimesWithContext(ctx); e == nil {
			row["cpu_seconds"] = t.User + t.System
		}
		rows = append(rows, row)
	}
	return map[string]any{"processes": rows, "skipped": skipped, "partial": len(pids) > 2048}, nil
}

func killProcess(ctx context.Context, pid int, start int64) error {
	// A pidfd keeps the signal bound to this instance, even if the PID is reused.
	fd, err := unix.PidfdOpen(pid, 0)
	if errors.Is(err, unix.ENOSYS) {
		return fmt.Errorf("%w: kernel lacks pidfd", ErrUnsupported)
	}
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	p := process.Process{Pid: int32(pid)}
	created, err := p.CreateTimeWithContext(ctx)
	if err != nil {
		return err
	}
	if created != start {
		return errors.New("process start time changed")
	}
	ids, err := p.UidsWithContext(ctx)
	if err != nil {
		return err
	}
	if len(ids) < 2 || ids[0] < 1000 || int(ids[0]) != os.Geteuid() || ids[0] != ids[1] {
		return fmt.Errorf("%w: protected or different account", os.ErrPermission)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
}

var packageID = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{0,126}[a-z0-9]$`)

func software(ctx context.Context, action, id string) (any, error) {
	if action == "list" {
		return command(ctx, dpkgQuery, "-W", "-f=${db:Status-Abbrev} ${binary:Package} ${Version}\\n")
	}
	// Some apt versions fall back to regular expressions on a missing name.
	// Check the exact package exists before requesting any change.
	info, err := command(ctx, aptCache, "show", "--no-all-versions", id)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(info, "Package: "+id+"\n") {
		return nil, errors.New("no exact apt package match")
	}
	args := []string{"-y", "--no-remove", "install", id}
	switch action {
	case "uninstall":
		args = []string{"-y", "remove", id}
	case "update":
		args = []string{"-y", "--no-remove", "--only-upgrade", "install", id}
	}
	return command(ctx, aptGet, args...)
}

func ping(ctx context.Context, ip string) (any, error) {
	return command(ctx, pingPath, "-n", "-c", "4", "-W", "2", ip)
}

func maintenance(ctx context.Context, action string) (any, error) {
	switch action {
	case "logs":
		return command(ctx, journalctl, "-n", "40", "--no-pager", "-q")
	case "startup":
		return command(ctx, systemctl, "--no-pager", "list-unit-files", "--type=service", "--state=enabled")
	default:
		return command(ctx, systemctl, "--no-pager", "list-units", "--type=service", "--all")
	}
}

func power(ctx context.Context, action string) (any, error) {
	if action == "shutdown" {
		action = "poweroff"
	}
	return command(ctx, systemctl, "--no-ask-password", action)
}

func volumeType(path string) (string, error) { return "", ErrUnsupported }

func temperatures(ctx context.Context) ([]temperature, error) {
	rows, err := sensors.TemperaturesWithContext(ctx)
	var result []temperature
	for _, r := range rows {
		key := strings.ToLower(r.SensorKey)
		if strings.Contains(key, "cpu") || strings.Contains(key, "coretemp") || strings.Contains(key, "k10temp") || strings.Contains(key, "zenpower") || strings.Contains(key, "core_") {
			if r.Temperature > 0 && r.Temperature < 150 {
				result = append(result, temperature{r.SensorKey, r.Temperature, "hwmon"})
			}
		}
	}
	if len(result) == 0 && err == nil {
		err = ErrUnsupported
	}
	return result, err
}
