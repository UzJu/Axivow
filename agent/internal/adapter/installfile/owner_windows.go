//go:build windows

package installfile

import "os"

func restoreOwner(string, os.FileInfo) {}

func restoreCreated(string) {}
