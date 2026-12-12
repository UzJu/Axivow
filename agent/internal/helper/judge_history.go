package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	// defaultJudgeHistoryEvents bounds how many recent session events accompany
	// the current action in one synchronous judgment request.
	defaultJudgeHistoryEvents = 40
	// judgeHistoryReadBytes bounds how much of the spool tail is read.
	judgeHistoryReadBytes = 256 << 10
	// judgeHistoryBudgetBytes bounds the serialized history part of a request.
	// The current event is always included; it is already bounded by
	// MaxBodyBytes.
	judgeHistoryBudgetBytes = 192 << 10
	// judgeHistoryGapReason marks a judgment that ran without the session's
	// local history, so "history not read" is never reported as "checked".
	judgeHistoryGapReason = "judge_history_unreadable"
)

// judgeHistory is a bounded snapshot of the user's local spool taken before the
// deterministic handler appended the current event.
type judgeHistory struct {
	EndOffset int64
	Err       error
}

// snapshotJudgeHistory records the spool size before the handler runs. A
// missing spool means "nothing local yet", not an error.
func snapshotJudgeHistory(spoolPath string) judgeHistory {
	if spoolPath == "" {
		return judgeHistory{}
	}
	info, err := os.Stat(spoolPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return judgeHistory{}
		}
		return judgeHistory{Err: err}
	}
	return judgeHistory{EndOffset: info.Size()}
}

// recentSessionEvents returns up to maxEvents scrubbed events belonging to
// (product, sessionID), oldest first. Only records written before the current
// event are considered and the read is bounded to the tail of the file. Other
// sessions' content is never returned.
func recentSessionEvents(spoolPath, product, sessionID string, history judgeHistory, maxEvents, maxBytes int) ([]judgebridge.Event, error) {
	if history.Err != nil {
		return nil, history.Err
	}
	if spoolPath == "" || sessionID == "" || history.EndOffset <= 0 {
		return nil, nil
	}
	f, err := os.Open(spoolPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	start := history.EndOffset - judgeHistoryReadBytes
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, history.EndOffset-start))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		// The window starts mid-record; drop through the first newline.
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			data = nil
		}
	}
	selected := make([]judgebridge.Event, 0, maxEvents)
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSpace(data[:i])
		data = data[i+1:]
		if len(line) == 0 {
			continue
		}
		var rec runtime.EventRecord
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec.NativeSessionID != sessionID {
			continue
		}
		if product != "" && rec.AgentProduct != "" && rec.AgentProduct != product {
			continue
		}
		selected = append(selected, judgeEventFromRecord(rec))
	}
	if len(selected) > maxEvents {
		selected = selected[len(selected)-maxEvents:]
	}
	// Keep the newest history within the byte budget; drop the oldest first.
	// The newest event is always kept even if it alone exceeds the budget.
	startIdx := len(selected)
	total := 0
	for i := len(selected) - 1; i >= 0; i-- {
		size := len(marshalJudgeEvent(selected[i]))
		if i < len(selected)-1 && total+size > maxBytes {
			break
		}
		total += size
		startIdx = i
	}
	return selected[startIdx:], nil
}

// judgeEventFromRecord converts a stored scrubbed record into the wire event.
// Raw payloads are deliberately not copied.
func judgeEventFromRecord(rec runtime.EventRecord) judgebridge.Event {
	id := rec.EventID
	if id == "" {
		id = hashPayload([]byte(fmt.Sprintf("%s|%s|%s|%d", rec.AgentProduct, rec.NativeEventName, rec.NativeSessionID, rec.ObservedAt.UnixNano())))
	}
	return judgebridge.Event{
		EventID:             id,
		AgentProduct:        rec.AgentProduct,
		ProductVersion:      rec.ProductVersion,
		AdapterVersion:      rec.AdapterVersion,
		Surface:             rec.Surface,
		NativeEventName:     rec.NativeEventName,
		NativeSchemaVersion: rec.NativeSchemaVersion,
		NativeSessionID:     rec.NativeSessionID,
		NativeAgentID:       rec.NativeAgentID,
		NativeToolID:        rec.NativeToolID,
		OSUserID:            rec.OSUserID,
		AgentInstanceID:     rec.AgentInstanceID,
		Normalized:          rec.Fields,
		ObservedAt:          rec.ObservedAt,
	}
}

func marshalJudgeEvent(event judgebridge.Event) []byte {
	data, err := json.Marshal(event)
	if err != nil {
		return nil
	}
	return data
}
