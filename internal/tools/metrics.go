package tools

import (
	"context"
	"errors"
	"os"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/sensors"
)

func missing(err error) map[string]string {
	reason := "no data reported by hardware or driver"
	if err != nil {
		reason = err.Error()
	}
	return map[string]string{"unavailable": reason}
}

func system(ctx context.Context) (any, error) {
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	m := map[string]any{"hostname": host, "os": runtime.GOOS, "arch": runtime.GOARCH}
	before, e1 := gnet.IOCountersWithContext(ctx, false)
	start := time.Now()
	pc, err := cpu.PercentWithContext(ctx, 250*time.Millisecond, false)
	if err != nil || len(pc) == 0 {
		m["cpu_percent"] = missing(err)
	} else {
		m["cpu_percent"] = pc[0]
	}
	after, e2 := gnet.IOCountersWithContext(ctx, false)
	elapsed := time.Since(start).Seconds()
	if e1 != nil || e2 != nil || len(before) == 0 || len(after) == 0 {
		m["network"] = missing(errors.Join(e1, e2))
	} else if after[0].BytesRecv < before[0].BytesRecv || after[0].BytesSent < before[0].BytesSent {
		m["network"] = missing(errors.New("interface counters reset"))
	} else {
		m["network"] = map[string]float64{
			"rx_bytes_per_sec": float64(after[0].BytesRecv-before[0].BytesRecv) / elapsed,
			"tx_bytes_per_sec": float64(after[0].BytesSent-before[0].BytesSent) / elapsed,
		}
	}
	if v, err := mem.VirtualMemoryWithContext(ctx); err != nil {
		m["memory"] = missing(err)
	} else {
		m["memory"] = map[string]uint64{"total_bytes": v.Total, "available_bytes": v.Available, "used_bytes": v.Used}
	}
	if usage, err := disk.UsageWithContext(ctx, systemDrive()); err != nil {
		m["disk"] = missing(err)
	} else {
		m["disk"] = usage
	}
	gpuCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	gpu, err := command(gpuCtx, nvidiaSMI(), "--query-gpu=name,utilization.gpu,memory.used,memory.total", "--format=csv")
	if err != nil || gpu == "" {
		m["gpu"] = missing(err)
	} else {
		m["gpu"] = gpu
	}
	return m, ctx.Err()
}

func hardware(ctx context.Context) (any, error) {
	m := map[string]any{"logical_cpus": runtime.NumCPU()}
	if cpus, err := cpu.InfoWithContext(ctx); err != nil || len(cpus) == 0 || cpus[0].ModelName == "" {
		m["cpu_model"] = missing(err)
	} else {
		m["cpu_model"] = cpus[0].ModelName
	}
	temps, err := sensors.TemperaturesWithContext(ctx)
	if len(temps) == 0 {
		m["temperature_c"] = missing(err)
	} else {
		m["temperature_c"] = temps
	}
	platformHardware(ctx, m)
	return m, ctx.Err()
}
