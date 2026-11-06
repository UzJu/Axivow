package deepseekharness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func inventoryPayload(t *testing.T, eventID string, observation map[string]any) []byte {
	t.Helper()
	ctx := map[string]any{
		"profile":      "web",
		"harness_home": "/home/user/.dsh",
		"runtime_id":   "runtime-1",
	}
	return v2Payload(t, eventID, inventoryObservationEventName, observation, ctx)
}

func newInventoryObservation(generation int, complete bool, items []map[string]any, partIndex, partCount int) map[string]any {
	return map[string]any{
		"schema":       inventorySchemaV1,
		"snapshot_id":  "snap-1",
		"runtime_id":   "runtime-1",
		"profile":      "web",
		"harness_home": "/home/user/.dsh",
		"scope":        "global",
		"generation":   generation,
		"part_index":   partIndex,
		"part_count":   partCount,
		"complete":     complete,
		"items":        items,
	}
}

func runInventory(t *testing.T, spool string, payload []byte) {
	t.Helper()
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(payload), &out, runtime.Policy{}, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("inventory observation must not emit a decision: %q", out.String())
	}
}

func TestInventoryObservationPublishesCompleteGeneration(t *testing.T) {
	spool := recordingSpool(t)
	stateDir := filepath.Dir(spool)
	instance := instanceID("/home/user/.dsh", "web")
	items := []map[string]any{
		{"kind": "tool", "name": "bash", "source": "tool-registry", "visibility": "visible_in_scope", "definition_hash": "abc"},
		{"kind": "skill", "name": "review", "provider": "filesystem", "source": "project-dsh", "path": "/work/.dsh/skills/review/SKILL.md"},
	}
	runInventory(t, spool, inventoryPayload(t, "inv-1", newInventoryObservation(1, true, items, 0, 1)))

	record, err := ReadInventoryRecord(stateDir, instance, "global")
	if err != nil || record == nil {
		t.Fatalf("record = %+v err = %v", record, err)
	}
	if !record.Complete || record.Generation != 1 || len(record.Items) != 2 {
		t.Fatalf("record = %+v", record)
	}
}

func TestInventoryObservationHalfPartsNeverReplaceCompleteGeneration(t *testing.T) {
	spool := recordingSpool(t)
	stateDir := filepath.Dir(spool)
	instance := instanceID("/home/user/.dsh", "web")
	items := []map[string]any{{"kind": "tool", "name": "bash"}}
	runInventory(t, spool, inventoryPayload(t, "inv-2", newInventoryObservation(2, true, items, 0, 1)))

	// 第二代只到第 1/2 片：不能发布，也不能删除第一代。
	runInventory(t, spool, inventoryPayload(t, "inv-3", newInventoryObservation(3, true, items, 0, 2)))
	record, err := ReadInventoryRecord(stateDir, instance, "global")
	if err != nil || record == nil {
		t.Fatalf("record = %+v err = %v", record, err)
	}
	if record.Generation != 2 {
		t.Fatalf("half generation replaced complete one: %+v", record)
	}
}

func TestInventoryObservationOldGenerationDoesNotOverwrite(t *testing.T) {
	spool := recordingSpool(t)
	stateDir := filepath.Dir(spool)
	instance := instanceID("/home/user/.dsh", "web")
	runInventory(t, spool, inventoryPayload(t, "inv-4", newInventoryObservation(5, true, []map[string]any{{"kind": "tool", "name": "new"}}, 0, 1)))
	runInventory(t, spool, inventoryPayload(t, "inv-5", newInventoryObservation(4, true, []map[string]any{{"kind": "tool", "name": "old"}}, 0, 1)))
	record, _ := ReadInventoryRecord(stateDir, instance, "global")
	if record == nil || record.Generation != 5 || record.Items[0].Name != "new" {
		t.Fatalf("old generation overwrote newer one: %+v", record)
	}
}

func TestInventoryObservationRejectsInvalidParts(t *testing.T) {
	spool := recordingSpool(t)
	stateDir := filepath.Dir(spool)
	instance := instanceID("/home/user/.dsh", "web")
	bad := newInventoryObservation(1, true, nil, 2, 2) // part_index 越界
	runInventory(t, spool, inventoryPayload(t, "inv-6", bad))
	record, err := ReadInventoryRecord(stateDir, instance, "global")
	if err != nil {
		t.Fatalf("ReadInventoryRecord: %v", err)
	}
	if record != nil {
		t.Fatalf("invalid part must not publish: %+v", record)
	}
}

func TestInventoryObservationConflictingDuplicatePartRejected(t *testing.T) {
	spool := recordingSpool(t)
	stateDir := filepath.Dir(spool)
	instance := instanceID("/home/user/.dsh", "web")
	first := newInventoryObservation(1, false, []map[string]any{{"kind": "tool", "name": "a"}}, 0, 2)
	runInventory(t, spool, inventoryPayload(t, "inv-7", first))
	conflict := newInventoryObservation(1, false, []map[string]any{{"kind": "tool", "name": "b"}}, 0, 2)
	runInventory(t, spool, inventoryPayload(t, "inv-8", conflict))
	runInventory(t, spool, inventoryPayload(t, "inv-9", newInventoryObservation(1, true, []map[string]any{{"kind": "tool", "name": "c"}}, 1, 2)))

	record, err := ReadInventoryRecord(stateDir, instance, "global")
	if err != nil {
		t.Fatalf("ReadInventoryRecord: %v", err)
	}
	if record != nil {
		for _, item := range record.Items {
			if item.Name == "b" || item.Name == "a" {
				t.Fatalf("conflicting part was merged: %+v", record.Items)
			}
		}
	}
}

func TestInventoryObservationPayloadIsBounded(t *testing.T) {
	spool := recordingSpool(t)
	items := make([]map[string]any, inventoryMaxItems+1)
	for i := range items {
		items[i] = map[string]any{"kind": "tool", "name": fmt.Sprintf("t-%d", i)}
	}
	runInventory(t, spool, inventoryPayload(t, "inv-10", newInventoryObservation(1, true, items, 0, 1)))
	record, _ := ReadInventoryRecord(filepath.Dir(spool), instanceID("/home/user/.dsh", "web"), "global")
	if record != nil {
		t.Fatalf("oversized payload must be rejected, got %d items", len(record.Items))
	}
}

func TestInventoryObservationIsNotAPolicyEvent(t *testing.T) {
	raw := inventoryPayload(t, "inv-11", newInventoryObservation(1, true, nil, 0, 1))
	event, err := parseBridgeEvent(raw)
	if err != nil {
		t.Fatalf("parseBridgeEvent: %v", err)
	}
	if event.EventName != inventoryObservationEventName {
		t.Fatalf("event name = %q", event.EventName)
	}
	var payload map[string]any
	if err := json.Unmarshal(event.Event, &payload); err != nil {
		t.Fatalf("observation payload: %v", err)
	}
	if payload["schema"] != inventorySchemaV1 {
		t.Fatalf("schema = %v", payload["schema"])
	}
}
