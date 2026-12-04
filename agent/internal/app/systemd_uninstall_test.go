package app

import (
	"crypto/ed25519"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestSystemdUninstallConsumesApprovedAcknowledgment(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mutate      func(*agentv1.ControlCommand)
		acknowledge bool
		accept      bool
	}{
		{name: "approved", acknowledge: true, accept: true},
		{name: "missing_acknowledgment"},
		{name: "missing_approval", acknowledge: true, mutate: func(c *agentv1.ControlCommand) { c.ApprovalId = "" }},
		{name: "different_installation", acknowledge: true, mutate: func(c *agentv1.ControlCommand) { c.InstallationId = "old-install" }},
		{name: "different_endpoint", acknowledge: true, mutate: func(c *agentv1.ControlCommand) { c.TargetId = "old-endpoint" }},
		{name: "different_organization", acknowledge: true, mutate: func(c *agentv1.ControlCommand) { c.OrganizationId = "other-org" }},
		{name: "expired", acknowledge: true, mutate: func(c *agentv1.ControlCommand) {
			c.IssuedAtUnixNano = time.Now().Add(-time.Minute).UnixNano()
			c.ExpiresAtUnixNano = time.Now().Add(-time.Second).UnixNano()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, private := newCommandTestApp(t)
			cmd := newV3TestCommand(private, nil)
			cmd.Action = agentv1.ControlAction_CONTROL_ACTION_UNINSTALL
			cmd.ApprovalId = "approved-ticket"
			if tc.mutate != nil {
				tc.mutate(cmd)
			}
			cmd.Signature = ed25519.Sign(private, commandSignPayloadV3(cmd))
			if tc.acknowledge {
				journal, err := a.commandJournal()
				if err != nil {
					t.Fatal(err)
				}
				if err := journal.record(cmd.GetCommandId(), cmd.GetNonce(), &agentv1.ActionResult{Status: agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED}); err != nil {
					t.Fatal(err)
				}
			}
			signature := cmd.Signature[0]
			cmd.Signature[0] ^= 1
			if err := a.consumeSystemdUninstall(cmd); err == nil {
				t.Fatal("forged signature accepted")
			}
			cmd.Signature[0] = signature
			if !tc.accept {
				if err := a.consumeSystemdUninstall(cmd); err == nil {
					t.Fatal("unauthorized cleanup accepted")
				}
				return
			}
			var group sync.WaitGroup
			results := make(chan error, 2)
			for range 2 {
				group.Go(func() { results <- a.consumeSystemdUninstall(cmd) })
			}
			group.Wait()
			close(results)
			accepted := 0
			for err := range results {
				if err == nil {
					accepted++
				}
			}
			if accepted != 1 {
				t.Fatalf("accepted %d concurrent worker requests", accepted)
			}
			if err := a.consumeSystemdUninstall(cmd); err == nil {
				t.Fatal("consumed cleanup accepted again")
			}
		})
	}
}
