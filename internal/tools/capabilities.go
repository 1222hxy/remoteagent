package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type capability struct {
	Actions []string    `json:"actions"`
	Tools   []toolCheck `json:"tools,omitempty"`
}

type toolCheck struct {
	Name   string   `json:"name"`
	UsedBy []string `json:"used_by"`
	Status string   `json:"status"`
}

// Inspect only the fixed local paths used by the corresponding operations.
// File presence is not evidence of permission or of a working service.
func (c *capability) check(name, path string, uses ...string) {
	if len(uses) == 0 {
		uses = c.Actions
	}
	status := "unknown"
	if filepath.IsAbs(path) && !strings.HasPrefix(filepath.ToSlash(path), "//") {
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			status = "missing"
		case err == nil && !info.IsDir():
			status = "present"
		}
	}
	c.Tools = append(c.Tools, toolCheck{Name: name, UsedBy: uses, Status: status})
}

func capabilities() map[string]*capability {
	m := map[string]*capability{
		"system":      {Actions: []string{}},
		"hardware":    {Actions: []string{}},
		"disk":        {Actions: []string{"usage", "list", "large", "clean"}},
		"process":     {Actions: []string{"list", "kill"}},
		"software":    {Actions: []string{"list", "install", "uninstall", "update"}},
		"network":     {Actions: []string{"interfaces", "dns", "ping"}},
		"maintenance": {Actions: []string{"services", "startup", "logs"}},
		"power":       {Actions: []string{"shutdown", "reboot", "hibernate"}},
	}
	m["system"].check("nvidia-smi", nvidiaSMI(), "gpu")
	platformChecks(m)
	return m
}
