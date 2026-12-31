package tools

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	p "remoteagent/internal/protocol"
)

func TestGPUAndErrors(t *testing.T) {
	rows, err := parseGPU("\"Test, A\", 55, 2048, 8192, 53, 12.55\nB, N/A, 0, 1024, [Not Supported], N/A")
	if err != nil || len(rows) != 2 || rows[0]["power_w"] != 12.55 || rows[0]["temperature_c"] != float64(53) || rows[1]["temperature_c"] != nil || rows[1]["errors"] == nil {
		t.Fatal(rows, err)
	}
	for e, want := range map[error]p.Code{context.DeadlineExceeded: p.Timeout, os.ErrPermission: p.Denied, ErrUnsupported: p.Unsupported, os.ErrNotExist: p.Missing, context.Canceled: p.Cancelled} {
		if got := ErrorCode(errors.Join(e, errors.New("test"))); got != want {
			t.Fatalf("%v %v", got, want)
		}
	}
}

func TestInventoryTelemetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	if runtime.GOOS == "windows" {
		start := time.Now()
		v, err := Run(ctx, Request{Name: "software"})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("software: %d lines in %s", len(strings.Split(v.(string), "\n")), time.Since(start))
	}
	v, err := Run(ctx, Request{Name: "disk"})
	if err != nil {
		t.Fatal(err)
	}
	row := v.(map[string]any)
	if row["unit"] != "bytes" || row["total"] == nil {
		t.Fatal(row)
	}
	if runtime.GOOS == "windows" && (row["fstype"] == nil || row["inodes_total"] != nil) {
		t.Fatal(row)
	}
	t.Logf("disk type %v", row["fstype"])
	v, err = Run(ctx, Request{Name: "disk", Action: "list"})
	if err != nil || len(v.(map[string]any)["partitions"].([]map[string]any)) == 0 {
		t.Fatal(err)
	}
	v, err = hardware(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hw := v.(map[string]any)
	if hw["temperature_c"] == nil && hw["errors"].(map[string]*p.Fault)["temperature_c"] == nil {
		t.Fatal("missing sensor reason")
	}
	t.Logf("CPU temperature available: %v, battery: %v", hw["temperature_c"] != nil, hw["battery"] != nil)
}
