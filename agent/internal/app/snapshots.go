package app

import agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"

// rememberSnapshot keeps the newest snapshot per product so a reconnect can
// resend it immediately instead of waiting for the next discovery interval.
func (a *App) rememberSnapshot(snap *agentv1.AssetSnapshot) {
	if snap == nil {
		return
	}
	a.snapshotMu.Lock()
	defer a.snapshotMu.Unlock()
	for i, existing := range a.lastSnapshots {
		if existing.GetAgentProduct() == snap.GetAgentProduct() {
			a.lastSnapshots[i] = snap
			return
		}
	}
	a.lastSnapshots = append(a.lastSnapshots, snap)
}

// resendSnapshots re-queues cached snapshots on a new stream. Snapshots are
// queued in memory; one consumed by a stream that failed mid-send would
// otherwise be lost until the next scan.
func (a *App) resendSnapshots() {
	a.snapshotMu.Lock()
	snaps := append([]*agentv1.AssetSnapshot(nil), a.lastSnapshots...)
	a.snapshotMu.Unlock()
	if a.client == nil {
		return
	}
	for _, snap := range snaps {
		a.client.SendAssetSnapshot(snap)
	}
}
