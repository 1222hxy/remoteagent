package tui

import (
	"golang.org/x/sys/windows"
	"testing"
)

func TestReviewedCommandIsOneArgument(t *testing.T) {
	for _, command := range []string{"Get-Date", "Get-Date\nGet-Location", `Write-Output "a b" 'C:\example\'`, "Write-Output x\\"} {
		args, err := windows.DecomposeCommandLine("pwsh.exe " + approvedArgs(command))
		if err != nil || len(args) != 6 || args[4] != "-Command" || args[5] != command {
			t.Fatalf("%q %v", args, err)
		}
	}
}
