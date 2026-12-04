package runtime

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var productVersionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}([-+][0-9A-Za-z.+-]+)?$`)

// VersionText accepts only bounded version identifiers before they enter the spool.
func VersionText(value string) string {
	if len(value) > 80 || !productVersionPattern.MatchString(value) {
		return ""
	}
	return value
}

// CodexStartupVersion requires session metadata written near a native startup.
// Resumed transcripts retain the creator's version and must never be used here.
func CodexStartupVersion(path, sessionID string, observedAt time.Time) string {
	if sessionID == "" || !filepath.IsAbs(path) || filepath.Ext(path) != ".jsonl" {
		return ""
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return ""
	}
	const limit = 128 << 10
	lines := bufio.NewScanner(io.LimitReader(file, limit))
	lines.Buffer(make([]byte, 4096), limit)
	var line struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		Payload   struct {
			ID      string `json:"id"`
			Version string `json:"cli_version"`
		} `json:"payload"`
	}
	if !lines.Scan() || json.Unmarshal(lines.Bytes(), &line) != nil || line.Type != "session_meta" || line.Payload.ID != sessionID {
		return ""
	}
	if line.Timestamp.After(observedAt) || observedAt.Sub(line.Timestamp) > time.Minute {
		return ""
	}
	return VersionText(line.Payload.Version)
}
