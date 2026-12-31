package tools

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	p "remoteagent/internal/protocol"
)

type temperature struct {
	Sensor string  `json:"sensor"`
	Value  float64 `json:"value"`
	Source string  `json:"source"`
}

func rounded(v float64) float64 { return math.Round(v*100) / 100 }

func ErrorCode(err error) p.Code {
	switch {
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return p.Timeout
	case errors.Is(err, context.Canceled):
		return p.Cancelled
	case errors.Is(err, os.ErrPermission):
		return p.Denied
	case errors.Is(err, ErrUnsupported) || errors.Is(err, errors.ErrUnsupported):
		return p.Unsupported
	case errors.Is(err, os.ErrNotExist):
		return p.Missing
	case errors.Is(err, os.ErrExist):
		return p.Conflict
	}
	return p.Failure
}

func metricError(err error) *p.Fault {
	if err == nil {
		err = fmt.Errorf("%w: no data reported by hardware or driver", ErrUnsupported)
	}
	return &p.Fault{Code: ErrorCode(err), Message: err.Error()}
}

func metricFailure(m map[string]any, key string, err error) {
	m[key] = nil
	faults, _ := m["errors"].(map[string]*p.Fault)
	if faults == nil {
		faults = map[string]*p.Fault{}
		m["errors"] = faults
	}
	faults[key] = metricError(err)
}

func gpuMetrics(ctx context.Context) ([]map[string]any, error) {
	output, err := command(ctx, nvidiaSMI(), "--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw", "--format=csv,noheader,nounits")
	if err != nil {
		return nil, err
	}
	return parseGPU(output)
}

func parseGPU(output string) ([]map[string]any, error) {
	reader := csv.NewReader(strings.NewReader(output))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = 6
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrUnsupported
	}
	result := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		info := map[string]any{"name": strings.TrimSpace(rec[0])}
		for i, key := range []string{"utilization_percent", "memory_used_mib", "memory_total_mib", "temperature_c", "power_w"} {
			raw := strings.TrimSpace(rec[i+1])
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				metricFailure(info, key, fmt.Errorf("%w: %s", ErrUnsupported, raw))
			} else {
				info[key] = rounded(value)
			}
		}
		result = append(result, info)
	}
	return result, nil
}
