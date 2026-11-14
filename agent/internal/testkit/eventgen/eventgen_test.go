package eventgen_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/UzJu/Axivow/agent/internal/testkit/eventgen"
)

func TestEventGenUniqueIDs(t *testing.T) {
	const users = 100
	const perUser = 100
	ids := make(map[string]struct{}, users*perUser)
	userIDs := make(map[string]struct{}, users)
	for i := 0; i < users*perUser; i++ {
		ev := eventgen.User(i%users, i/users, 1024)
		if ev.GetEventId() == "" {
			t.Fatal("event_id 为空")
		}
		if _, dup := ids[ev.GetEventId()]; dup {
			t.Fatalf("重复 event_id: %s", ev.GetEventId())
		}
		ids[ev.GetEventId()] = struct{}{}
		userIDs[ev.GetOsUserId()] = struct{}{}
		if size := proto.Size(ev); size < 1024-64 || size > 1024+64 {
			t.Fatalf("proto.Size = %d，超出 1024±64", size)
		}
	}
	if len(userIDs) != users {
		t.Fatalf("user_id 覆盖 %d，want %d", len(userIDs), users)
	}
}

func TestEventGenDeterministic(t *testing.T) {
	a := eventgen.User(3, 7, 128)
	b := eventgen.User(3, 7, 128)
	if !proto.Equal(a, b) {
		t.Fatal("相同 seed/n 应生成相同事件")
	}
	if a.GetSequence() != 8 {
		t.Fatalf("sequence = %d", a.GetSequence())
	}
}

func TestStreamN(t *testing.T) {
	ch := eventgen.StreamN(3, 2)
	count := 0
	seen := map[string]struct{}{}
	for ev := range ch {
		count++
		seen[ev.GetEventId()] = struct{}{}
	}
	if count != 6 || len(seen) != 6 {
		t.Fatalf("StreamN 产出 count=%d unique=%d, want 6", count, len(seen))
	}
}
