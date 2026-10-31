//go:build !windows

package main

import (
	"fmt"
	"os"
)

// runApplyUpdate is only meaningful on Windows; Unix applies in-process.
func runApplyUpdate([]string) {
	fmt.Fprintln(os.Stderr, "__apply-update 仅在 Windows 使用")
	os.Exit(1)
}
