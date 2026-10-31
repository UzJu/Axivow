package agentgrpc

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestPushPendingDeliversActionsQueuedAfterConnect(t *testing.T) {
	store := &fakeActionStore{actions: map[string]runtime.Action{
		"cmd-1": {ID: "cmd-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionRequested},
	}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	srv.pushInterval = 5 * time.Millisecond
	stream := &fakeStream{ctx: context.Background()}
	out := &sendQueue{stream: stream}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		srv.pushPending(ctx, out, endpointInst(), "darwin", "arm64", "")
		close(done)
	}()

	store.setPending(store.actions["cmd-1"])
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(stream.sentFrames()) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("sent %d frames, want 1", len(frames))
	}
	cmd := frames[0].GetCommand()
	if cmd == nil || cmd.CommandId != "cmd-1" || cmd.Action != agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH {
		t.Fatalf("command = %+v", cmd)
	}
}

func TestControlCommandCarriesConfiguredExpiry(t *testing.T) {
	store := &fakeActionStore{
		pending: []runtime.Action{{
			ID: "cmd-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionRequested,
		}},
		actions: map[string]runtime.Action{
			"cmd-1": {ID: "cmd-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1"},
		},
	}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil, WithCommandTTL(45*time.Minute))
	stream := &fakeStream{ctx: context.Background()}
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("frames = %+v, want one ControlCommand", frames)
	}
	cmd := frames[0].GetCommand()
	if cmd == nil {
		t.Fatalf("frame = %+v, want ControlCommand", frames[0])
	}
	want := time.Now().Add(45 * time.Minute).UnixNano()
	if delta := cmd.ExpiresAtUnixNano - want; delta > int64(time.Minute) || delta < -int64(time.Minute) {
		t.Fatalf("ExpiresAtUnixNano = %d, want about now+45m (%d)", cmd.ExpiresAtUnixNano, want)
	}
}

func TestControlCommandIsSignedAndTamperProof(t *testing.T) {
	store := &fakeActionStore{
		pending: []runtime.Action{{
			ID: "cmd-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionRequested,
		}},
		actions: map[string]runtime.Action{
			"cmd-1": {ID: "cmd-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1"},
		},
	}
	signer, pub := newTestSigner(t)
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, signer)
	stream := &fakeStream{ctx: context.Background()}
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	cmd := stream.sentFrames()[0].GetCommand()
	if cmd == nil {
		t.Fatal("want ControlCommand")
	}
	if !ed25519.Verify(pub, commandSignPayload(cmd), cmd.Signature) {
		t.Fatal("控制命令签名应能由对应公钥验证")
	}
	tamperedPayload := []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
		cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType), "ep-2", cmd.ExpiresAtUnixNano, cmd.Reason))
	if ed25519.Verify(pub, tamperedPayload, cmd.Signature) {
		t.Fatal("篡改目标后命令签名不应通过验证")
	}
}
