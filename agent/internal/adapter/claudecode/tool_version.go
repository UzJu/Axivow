package claudecode

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// The tool identifier ties a fresh assistant record to the actual hook invocation.
// SessionStart and historical transcript headers do not carry that binding.
func toolTranscriptVersion(e HookEvent, now time.Time) string {
	if e.HookEventName != "PostToolUse" && e.HookEventName != "PostToolUseFailure" {
		return ""
	}
	if e.SessionID == "" || e.ToolUseID == "" || !filepath.IsAbs(e.TranscriptPath) || filepath.Base(e.TranscriptPath) != e.SessionID+".jsonl" {
		return ""
	}
	info, err := os.Lstat(e.TranscriptPath)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := os.Open(e.TranscriptPath)
	if err != nil {
		return ""
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) {
		return ""
	}
	const limit = 256 << 10
	offset := max(0, current.Size()-limit)
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	tail, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return ""
	}
	if offset != 0 {
		_, tail, _ = bytes.Cut(tail, []byte{'\n'})
	}
	version := ""
	for {
		line, rest, terminated := bytes.Cut(tail, []byte{'\n'})
		if !terminated {
			return version
		}
		tail = rest
		if !bytes.Contains(line, []byte(e.ToolUseID)) {
			continue
		}
		var row struct {
			Type, SessionID, Version string
			Timestamp                time.Time
			Message                  struct{ Content []struct{ Type, ID string } }
		}
		if json.Unmarshal(line, &row) != nil || row.Type != "assistant" || row.SessionID != e.SessionID || row.Timestamp.After(now) || now.Sub(row.Timestamp) > time.Minute {
			continue
		}
		for _, block := range row.Message.Content {
			if block.Type != "tool_use" || block.ID != e.ToolUseID {
				continue
			}
			candidate := runtime.VersionText(row.Version)
			if candidate == "" || version != "" && version != candidate {
				return ""
			}
			version = candidate
		}
	}
}
