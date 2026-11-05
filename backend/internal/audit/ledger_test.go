package audit

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func ledgerTestEntry() Entry {
	return Entry{
		ID:               "11111111-1111-4111-8111-111111111111",
		OrgID:            "22222222-2222-4222-8222-222222222222",
		OccurredAt:       time.Date(2026, 11, 3, 10, 0, 0, 123456000, time.UTC),
		RecordedAt:       time.Date(2026, 11, 3, 10, 0, 1, 654321000, time.UTC),
		Source:           SourceHTTP,
		ActorType:        "user",
		ActorID:          "33333333-3333-4333-8333-333333333333",
		ActorSnapshot:    map[string]any{"username": "admin", "role": "platform_admin"},
		OnBehalfOf:       "",
		Action:           "endpoint.disable",
		ActionVersion:    "1",
		TargetType:       "endpoint",
		TargetID:         "44444444-4444-4444-8444-444444444444",
		TargetSnapshot:   map[string]any{"hostname": "host-a", "os": "darwin"},
		Outcome:          OutcomeRequested,
		ReasonCode:       "operator_request",
		Reason:           "isolate compromised host",
		RequestID:        "req-1",
		TraceID:          "trace-1",
		CommandID:        "cmd-1",
		ApprovalID:       "55555555-5555-4555-8555-555555555555",
		Payload:          map[string]any{"scope": "endpoint", "dry_run": false},
		RedactionVersion: "1",
		PrevHash:         "previous",
		ChainID:          "default",
	}
}

// sealedChain assigns seq/prev_hash/hash so entries form one valid chain.
func sealedChain(t *testing.T, entries []Entry) []Entry {
	t.Helper()
	prev := ""
	for i := range entries {
		entries[i].Seq = int64(i + 1)
		entries[i].PrevHash = prev
		hash, _, err := ChainHash(prev, entries[i])
		if err != nil {
			t.Fatalf("ChainHash seq %d: %v", entries[i].Seq, err)
		}
		entries[i].Hash = hash
		prev = hash
	}
	return entries
}

func TestCanonicalJSONIsStableAndCompact(t *testing.T) {
	entry := ledgerTestEntry()
	entry.Payload = map[string]any{"text": "<script>alert('x')</script> & more"}

	first, err := CanonicalJSON(entry)
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	second, err := CanonicalJSON(entry)
	if err != nil {
		t.Fatalf("CanonicalJSON again: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("same entry produced different canonical bytes:\n%s\n%s", first, second)
	}
	if bytes.HasSuffix(first, []byte("\n")) {
		t.Fatalf("canonical JSON must not end with a newline: %q", first)
	}
	if bytes.Contains(first, []byte("\\u003c")) {
		t.Fatalf("HTML escaping must be disabled, got %s", first)
	}
	if !bytes.Contains(first, []byte("<script>alert('x')</script> & more")) {
		t.Fatalf("payload text was not preserved: %s", first)
	}
	if bytes.Contains(first, []byte("22222222-2222-4222-8222-222222222222")) {
		t.Fatalf("organization id must not be part of the canonical form: %s", first)
	}
	// Fixed field order: id precedes seq precedes occurred_at.
	idPos := bytes.Index(first, []byte(`"id"`))
	seqPos := bytes.Index(first, []byte(`"seq"`))
	occurredPos := bytes.Index(first, []byte(`"occurred_at"`))
	if idPos < 0 || seqPos < 0 || occurredPos < 0 || !(idPos < seqPos && seqPos < occurredPos) {
		t.Fatalf("unexpected field order: %s", first)
	}
}

func TestCanonicalJSONSortsNestedMapKeys(t *testing.T) {
	a := ledgerTestEntry()
	a.Payload = map[string]any{"b": 2, "a": map[string]any{"z": 1, "y": 2}}
	b := ledgerTestEntry()
	b.Payload = map[string]any{"a": map[string]any{"y": 2, "z": 1}, "b": 2}

	canonicalA, err := CanonicalJSON(a)
	if err != nil {
		t.Fatalf("CanonicalJSON a: %v", err)
	}
	canonicalB, err := CanonicalJSON(b)
	if err != nil {
		t.Fatalf("CanonicalJSON b: %v", err)
	}
	if !bytes.Equal(canonicalA, canonicalB) {
		t.Fatalf("map insertion order changed canonical bytes:\n%s\n%s", canonicalA, canonicalB)
	}
	if !bytes.Contains(canonicalA, []byte(`"payload":{"a":{"y":2,"z":1},"b":2}`)) {
		t.Fatalf("nested map keys are not sorted: %s", canonicalA)
	}

	hashA, _, err := ChainHash("prev", a)
	if err != nil {
		t.Fatalf("ChainHash a: %v", err)
	}
	hashB, _, err := ChainHash("prev", b)
	if err != nil {
		t.Fatalf("ChainHash b: %v", err)
	}
	if hashA != hashB {
		t.Fatalf("map insertion order changed the hash: %s vs %s", hashA, hashB)
	}
}

func TestChainHashIsStable(t *testing.T) {
	entry := ledgerTestEntry()
	first, canonical, err := ChainHash("prev-hash", entry)
	if err != nil {
		t.Fatalf("ChainHash: %v", err)
	}
	second, _, err := ChainHash("prev-hash", entry)
	if err != nil {
		t.Fatalf("ChainHash again: %v", err)
	}
	if first != second {
		t.Fatalf("same entry produced different hashes: %s vs %s", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("hash must be 64 lowercase hex characters, got %q", first)
	}
	if strings.ToLower(first) != first {
		t.Fatalf("hash must be lowercase, got %q", first)
	}
	if len(canonical) == 0 {
		t.Fatal("canonical bytes must be returned")
	}

	otherPrev, _, err := ChainHash("other-prev", entry)
	if err != nil {
		t.Fatalf("ChainHash other prev: %v", err)
	}
	if otherPrev == first {
		t.Fatal("changing prev_hash must change the chain hash")
	}
}

func TestChainHashChangesWithEveryField(t *testing.T) {
	base := ledgerTestEntry()
	baseHash, _, err := ChainHash("prev", base)
	if err != nil {
		t.Fatalf("ChainHash base: %v", err)
	}

	mutations := map[string]func(e *Entry){
		"id":                func(e *Entry) { e.ID = "99999999-9999-4999-8999-999999999999" },
		"seq":               func(e *Entry) { e.Seq = 2 },
		"occurred_at":       func(e *Entry) { e.OccurredAt = e.OccurredAt.Add(time.Second) },
		"recorded_at":       func(e *Entry) { e.RecordedAt = e.RecordedAt.Add(time.Second) },
		"source":            func(e *Entry) { e.Source = SourceAgentGRPC },
		"actor_type":        func(e *Entry) { e.ActorType = "agent" },
		"actor_id":          func(e *Entry) { e.ActorID = "agent-1" },
		"actor_snapshot":    func(e *Entry) { e.ActorSnapshot = map[string]any{"username": "admin"} },
		"on_behalf_of":      func(e *Entry) { e.OnBehalfOf = "66666666-6666-4666-8666-666666666666" },
		"action":            func(e *Entry) { e.Action = "endpoint.enable" },
		"action_version":    func(e *Entry) { e.ActionVersion = "2" },
		"target_type":       func(e *Entry) { e.TargetType = "agent" },
		"target_id":         func(e *Entry) { e.TargetID = "target-2" },
		"target_snapshot":   func(e *Entry) { e.TargetSnapshot = map[string]any{"hostname": "host-b"} },
		"outcome":           func(e *Entry) { e.Outcome = OutcomeDispatched },
		"reason_code":       func(e *Entry) { e.ReasonCode = "other" },
		"reason":            func(e *Entry) { e.Reason = "different reason" },
		"request_id":        func(e *Entry) { e.RequestID = "req-2" },
		"trace_id":          func(e *Entry) { e.TraceID = "trace-2" },
		"command_id":        func(e *Entry) { e.CommandID = "cmd-2" },
		"approval_id":       func(e *Entry) { e.ApprovalID = "77777777-7777-4777-8777-777777777777" },
		"payload":           func(e *Entry) { e.Payload = map[string]any{"scope": "agent"} },
		"redaction_version": func(e *Entry) { e.RedactionVersion = "2" },
		"chain_id":          func(e *Entry) { e.ChainID = "secondary" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			entry := ledgerTestEntry()
			mutate(&entry)
			hash, _, err := ChainHash("prev", entry)
			if err != nil {
				t.Fatalf("ChainHash: %v", err)
			}
			if hash == baseHash {
				t.Fatalf("changing %s did not change the hash", name)
			}
		})
	}
}

func TestChainHashUnicodeIsStable(t *testing.T) {
	entry := ledgerTestEntry()
	entry.Reason = "隔离受感染的端点 🔒"
	entry.Payload = map[string]any{"note": "安全审计 <&> \"quoted\"", "路径": "/tmp/数据"}

	first, canonical, err := ChainHash("prev", entry)
	if err != nil {
		t.Fatalf("ChainHash: %v", err)
	}
	second, _, err := ChainHash("prev", entry)
	if err != nil {
		t.Fatalf("ChainHash again: %v", err)
	}
	if first != second {
		t.Fatalf("unicode entry hashed differently: %s vs %s", first, second)
	}
	for _, want := range []string{"隔离受感染的端点", "🔒", "安全审计 <&>", "路径", "/tmp/数据"} {
		if !bytes.Contains(canonical, []byte(want)) {
			t.Fatalf("canonical form lost %q: %s", want, canonical)
		}
	}
}

func TestVerifyEntriesAcceptsValidChain(t *testing.T) {
	entries := sealedChain(t, []Entry{
		ledgerTestEntry(),
		ledgerTestEntry(),
		ledgerTestEntry(),
	})

	verification, err := VerifyEntries(entries, "")
	if err != nil {
		t.Fatalf("VerifyEntries: %v", err)
	}
	if !verification.OK || verification.Checked != 3 {
		t.Fatalf("expected valid chain, got %+v", verification)
	}
	if verification.FirstSeq != 1 || verification.LastSeq != 3 {
		t.Fatalf("unexpected seq range: %+v", verification)
	}

	// A segment that starts mid-chain verifies against the predecessor hash.
	segment, err := VerifyEntries(entries[1:], entries[0].Hash)
	if err != nil {
		t.Fatalf("VerifyEntries segment: %v", err)
	}
	if !segment.OK || segment.Checked != 2 {
		t.Fatalf("expected valid segment, got %+v", segment)
	}
}

func TestVerifyEntriesEmptyChain(t *testing.T) {
	verification, err := VerifyEntries(nil, "anything")
	if err != nil {
		t.Fatalf("VerifyEntries empty: %v", err)
	}
	if !verification.OK || verification.Checked != 0 || verification.FailureIndex != 0 {
		t.Fatalf("empty chain must verify without failure, got %+v", verification)
	}
}

func TestVerifyEntriesDetectsSeqGap(t *testing.T) {
	entries := sealedChain(t, []Entry{
		ledgerTestEntry(),
		ledgerTestEntry(),
		ledgerTestEntry(),
	})
	entries[2].Seq = 4

	verification, err := VerifyEntries(entries, "")
	if err != nil {
		t.Fatalf("VerifyEntries: %v", err)
	}
	if verification.OK || verification.Reason != VerifyReasonSeqGap {
		t.Fatalf("expected seq_gap, got %+v", verification)
	}
	if verification.FailureIndex != 3 || verification.FailureSeq != 4 {
		t.Fatalf("unexpected failure position: %+v", verification)
	}
}

func TestVerifyEntriesDetectsBrokenLink(t *testing.T) {
	entries := sealedChain(t, []Entry{
		ledgerTestEntry(),
		ledgerTestEntry(),
		ledgerTestEntry(),
	})
	entries[1].PrevHash = strings.Repeat("0", 64)

	verification, err := VerifyEntries(entries, "")
	if err != nil {
		t.Fatalf("VerifyEntries: %v", err)
	}
	if verification.OK || verification.Reason != VerifyReasonPrevHashMismatch {
		t.Fatalf("expected prev_hash_mismatch, got %+v", verification)
	}
	if verification.FailureIndex != 2 {
		t.Fatalf("unexpected failure position: %+v", verification)
	}
}

func TestVerifyEntriesDetectsTamperedPayload(t *testing.T) {
	entries := sealedChain(t, []Entry{
		ledgerTestEntry(),
		ledgerTestEntry(),
		ledgerTestEntry(),
	})
	// Rewrite the payload but keep the stored hash, as a database attacker
	// editing a row without recomputing the chain would.
	entries[1].Payload = map[string]any{"scope": "organization"}

	verification, err := VerifyEntries(entries, "")
	if err != nil {
		t.Fatalf("VerifyEntries: %v", err)
	}
	if verification.OK || verification.Reason != VerifyReasonHashMismatch {
		t.Fatalf("expected hash_mismatch, got %+v", verification)
	}
	if verification.FailureIndex != 2 {
		t.Fatalf("unexpected failure position: %+v", verification)
	}
}

func TestVerifyEntriesRejectsWrongFirstPrev(t *testing.T) {
	entries := sealedChain(t, []Entry{
		ledgerTestEntry(),
		ledgerTestEntry(),
	})

	verification, err := VerifyEntries(entries, "not-the-predecessor")
	if err != nil {
		t.Fatalf("VerifyEntries: %v", err)
	}
	if verification.OK || verification.Reason != VerifyReasonPrevHashMismatch || verification.FailureIndex != 1 {
		t.Fatalf("expected first-entry prev mismatch, got %+v", verification)
	}
}

func TestVerifyEntriesDoesNotPanicOnSparseEntry(t *testing.T) {
	// Nil maps, zero times and empty strings must canonicalize, not panic.
	verification, err := VerifyEntries([]Entry{{Seq: 1}}, "")
	if err != nil {
		t.Fatalf("VerifyEntries: %v", err)
	}
	if verification.OK {
		t.Fatal("an entry with an empty hash must not verify")
	}
	if verification.Reason != VerifyReasonHashMismatch {
		t.Fatalf("expected hash_mismatch, got %+v", verification)
	}
}
