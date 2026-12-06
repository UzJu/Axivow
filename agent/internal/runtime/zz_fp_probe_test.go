package runtime

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestFPProbe is a temporary local aid for false-positive audits. It reads
// Bash commands from the file named by FP_CORPUS (one per line, # comments and
// blank lines skipped) and prints the self-protection verdict for each.
func TestFPProbe(t *testing.T) {
	path := os.Getenv("FP_CORPUS")
	if path == "" {
		t.Skip("FP_CORPUS not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		command := strings.TrimSpace(line)
		if command == "" || strings.HasPrefix(command, "#") {
			continue
		}
		reason := bashTamperReason(command, "/tmp")
		verdict := "ALLOW"
		if reason != "" {
			verdict = "DENY"
		}
		fmt.Printf("VERDICT\t%s\t%s\n", verdict, command)
	}
}
