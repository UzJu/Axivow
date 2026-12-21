package runtime

import (
	"context"
	"path/filepath"
	"time"
)

func ResolveSessionClientPID(spoolPath, sessionID, product string) error {
	return ResolveSessionClientPIDContext(context.Background(), spoolPath, sessionID, product)
}

func ResolveSessionClientPIDContext(ctx context.Context, spoolPath, sessionID, product string) error {
	return ResolveSessionClientPIDContextFrom(ctx, spoolPath, sessionID, product, 0)
}

// ResolveSessionClientPIDContextFrom resolves a client once from an explicit or
// recorded hook PID, reusing a fresh same-product client/negative cache only
// while the cached client remains bound to the hook parent PID. Enumeration
// happens outside the per-session lock; before writing, the latest record is
// reloaded so concurrent hook PID writes are preserved.
func ResolveSessionClientPIDContextFrom(ctx context.Context, spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now().UTC()
	product = normalizeSessionProduct(product)
	existing, loadErr := LoadSessionPID(filepath.Dir(spoolPath), sessionID)
	sameProduct := loadErr == nil && existing.EffectiveProduct() == product
	existingHookPID := 0
	if sameProduct {
		existingHookPID = existing.HookProcessPID()
	}
	requestHookPID := pid
	if requestHookPID <= 0 {
		requestHookPID = existingHookPID
	}
	if sameProduct {
		freshClient := existing.reusableFreshClient(now)
		// The fresh client cache is bound to both the recorded hook PID and the
		// hook process parent PID observed when the client was resolved. A new
		// client instance for the same session has a different parent (or did
		// not go through the hook pre-record), so it revalidates immediately
		// instead of trusting a stale client for the reuse window.
		if freshClient && !existing.clientCacheMatchesHookParent(existing.HookParentPID) {
			freshClient = false
		}
		if freshClient && pid > 0 && existingHookPID != pid {
			freshClient = false
		}
		if freshClient {
			return nil
		}
		if existing.freshResolveFailureFor(now, requestHookPID) {
			return nil
		}
	}
	snapshotParent := 0
	if sameProduct {
		snapshotParent = existing.HookParentPID
	}
	recBase := SessionPID{SessionID: sessionID, Product: product}
	startPID, startHook := 0, true
	switch {
	case pid > 0:
		startPID, recBase.HookPID = pid, pid
		if sameProduct && existingHookPID == pid {
			recBase.HookParentPID = snapshotParent
		}
	case sameProduct && existingHookPID > 0:
		startPID, recBase.HookPID = existingHookPID, existingHookPID
		recBase.HookParentPID = snapshotParent
	case sameProduct && existing.PID > 0:
		// Stale client without a hook PID: verify only that exact process, never
		// walk ancestors of an unrelated reused PID.
		startPID, startHook = existing.PID, false
		recBase.HookPID, recBase.HookParentPID = existing.HookPID, existing.HookParentPID
		recBase.ClientPID, recBase.ClientHookParentPID = existing.ClientPID, existing.ClientHookParentPID
		recBase.ClientStartTime = existing.ClientStartTime
		recBase.PID, recBase.PIDKind, recBase.ObservedAt = existing.PID, existing.PIDKind, existing.ObservedAt
	default:
		return nil
	}
	procs, enumErr := enumerateSessionProcesses()
	if err := ctx.Err(); err != nil {
		return err
	}
	return withSessionPIDLock(spoolPath, sessionID, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		latest, latestErr := LoadSessionPID(filepath.Dir(spoolPath), sessionID)
		latestSame := latestErr == nil && latest.EffectiveProduct() == product
		if latestSame {
			if latest.reusableFreshClient(now) && latest.clientCacheMatchesHookParent(latest.HookParentPID) {
				return nil
			}
			if latest.freshResolveFailureFor(now, requestHookPID) {
				return nil
			}
			if startHook {
				if snapshotParent > 0 {
					// A newer hook from a different client context arrived while
					// enumerating: discard this stale resolution and leave the new
					// hook record for its own resolution pass.
					if latest.HookParentPID != snapshotParent {
						return nil
					}
				} else if latest.HookParentPID > 0 {
					return nil
				}
			}
		}
		rec := SessionPID{SessionID: sessionID, Product: product}
		if startHook {
			rec.HookParentPID = snapshotParent
			rec.HookPID = recBase.HookPID
			if snapshotParent > 0 && latestSame && latest.HookParentPID == snapshotParent {
				if lp := latest.HookProcessPID(); lp > 0 {
					rec.HookPID = lp
				}
			}
		} else if latestSame {
			rec.HookPID, rec.HookParentPID = latest.HookPID, latest.HookParentPID
			rec.ClientPID, rec.ClientHookParentPID = latest.ClientPID, latest.ClientHookParentPID
			rec.ClientStartTime = latest.ClientStartTime
			rec.PID, rec.PIDKind, rec.ObservedAt = latest.PID, latest.PIDKind, latest.ObservedAt
		} else {
			rec = recBase
		}
		if enumErr == nil {
			maxDepth := SessionPIDMaxDepth
			if !startHook {
				maxDepth = 0
			}
			if client, ok := ResolveProductProcess(procs, startPID, product, maxDepth); ok && client.PID > 0 {
				// A stale client PID whose start time changed was reused: reject it.
				reused := !startHook && existing.ClientPID == client.PID && existing.ClientStartTime != nil &&
					(client.StartTime == nil || client.StartTime.Sub(*existing.ClientStartTime).Abs() > 2*time.Second)
				if !reused {
					rec.PID, rec.PIDKind, rec.ClientPID, rec.ObservedAt = client.PID, PIDKindClient, client.PID, now
					if client.StartTime != nil {
						st := client.StartTime.UTC()
						rec.ClientStartTime = &st
					}
					if startHook && rec.HookParentPID > 0 {
						rec.ClientHookParentPID = rec.HookParentPID
					}
					rec.clearResolveFailure()
					return writeSessionPID(spoolPath, rec)
				}
			}
			rec.setResolveFailure(now, requestHookPID)
			if startHook {
				rec.ClientPID, rec.ClientStartTime, rec.ClientHookParentPID = 0, nil, 0
				finalizeSessionPID(&rec, now)
			}
			return writeSessionPID(spoolPath, rec)
		}
		// Enumeration failed transiently: never persist a 10-minute "no client"
		// negative cache. Preserve an existing fresh client when possible; the next
		// hook event will try again.
		if latestSame {
			if cp, ok := latest.freshClient(now); ok &&
				latest.clientCacheMatchesHookParent(latest.HookParentPID) {
				rec.ClientPID, rec.ClientStartTime = cp, latest.ClientStartTime
				rec.ClientHookParentPID = latest.ClientHookParentPID
				rec.PID, rec.PIDKind, rec.ObservedAt = latest.PID, latest.PIDKind, latest.ObservedAt
			}
		}
		if startHook {
			finalizeSessionPID(&rec, now)
		}
		return writeSessionPID(spoolPath, rec)
	})
}
