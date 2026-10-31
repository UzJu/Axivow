//go:build !windows

package runtime

import (
	"os"
	"strconv"
)

// OSUserID returns the stable OS user ID (UID) for the calling process. It is
// not a display name: session correlation must survive renames.
func OSUserID() string {
	return strconv.Itoa(os.Getuid())
}
