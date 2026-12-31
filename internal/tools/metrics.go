package tools

import (
	"context"
	"errors"
	"os"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
)

func system(ctx context.Context) (any, error) {
	name, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	m := map[string]any{"hostname": name, "os": runtime.GOOS, "arch": runtime.GOARCH}
	if uptime, err := host.UptimeWithContext(ctx); err == nil {
		m["uptime_seconds"] = uptime
	} else {
		metricFailure(m, "uptime_seconds", err)
	}
	before, e1 := gnet.IOCountersWithContext(ctx, false)
	start := time.Now()
	pc, err := cpu.PercentWithContext(ctx, 250*time.Millisecond, false)
	if err != nil || len(pc) == 0 {
		metricFailure(m, "cpu_percent", err)
	} else {
		m["cpu_percent"] = rounded(pc[0])
	}
	after, e2 := gnet.IOCountersWithContext(ctx, false)
	elapsed := time.Since(start).Seconds()
	if e1 != nil || e2 != nil || len(before) == 0 || len(after) == 0 {
		metricFailure(m, "network", errors.Join(e1, e2))
	} else if after[0].BytesRecv < before[0].BytesRecv || after[0].BytesSent < before[0].BytesSent {
		metricFailure(m, "network", errors.New("interface counters reset"))
	} else {
		m["network"] = map[string]float64{
			"rx_bytes_per_sec": rounded(float64(after[0].BytesRecv-before[0].BytesRecv) / elapsed),
			"tx_bytes_per_sec": rounded(float64(after[0].BytesSent-before[0].BytesSent) / elapsed),
		}
	}
	if v, err := mem.VirtualMemoryWithContext(ctx); err != nil {
		metricFailure(m, "memory", err)
	} else {
		m["memory"] = map[string]uint64{"total_bytes": v.Total, "available_bytes": v.Available, "used_bytes": v.Used}
	}
	if usage, err := diskUsage(ctx, systemDrive(), ""); err != nil {
		metricFailure(m, "disk", err)
	} else {
		m["disk"] = usage
	}
	gpuCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	gpus, err := gpuMetrics(gpuCtx)
	if err != nil {
		metricFailure(m, "gpu", err)
	} else {
		m["gpu"] = gpus
	}
	return m, ctx.Err()
}

func hardware(ctx context.Context) (any, error) {
	m := map[string]any{"logical_cpus": runtime.NumCPU()}
	if cpus, err := cpu.InfoWithContext(ctx); err != nil || len(cpus) == 0 || cpus[0].ModelName == "" {
		metricFailure(m, "cpu_model", err)
	} else {
		m["cpu_model"] = cpus[0].ModelName
	}
	budget, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	temps, err := temperatures(budget)
	if len(temps) == 0 {
		metricFailure(m, "temperature_c", err)
	} else {
		m["temperature_c"] = temps
	}
	platformHardware(budget, m)
	return m, ctx.Err()
}
