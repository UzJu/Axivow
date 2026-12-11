package agentgrpc

import (
	"context"
	"sort"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeAssetStore records asset observations so the snapshot mapping can be
// asserted without a database.
type fakeAssetStore struct {
	inventory.AssetStore
	upserts                 []assetUpsert
	tombstones              []tombstoneCall
	batchCalls              []inventory.AssetSnapshotWrite
	observedScopes          []string
	observedScopesByProduct map[string][]string
	observedProducts        []string
}

type assetUpsert struct {
	asset   inventory.Asset
	version inventory.AssetVersion
	obs     inventory.EndpointAssetObservation
}

type tombstoneCall struct {
	product string
	scope   string
	keys    []string
}

func (f *fakeAssetStore) UpsertAssetObservation(_ context.Context, _ string, a inventory.Asset, v inventory.AssetVersion, o inventory.EndpointAssetObservation) error {
	f.upserts = append(f.upserts, assetUpsert{asset: a, version: v, obs: o})
	return nil
}

// ApplyAssetSnapshot 记录批量调用，并同时写入既有的 upserts/tombstones 记录，
// 让既有断言（按 item 观察入库结果）无需整体重写。
func (f *fakeAssetStore) ApplyAssetSnapshot(_ context.Context, _, _ string, in inventory.AssetSnapshotWrite) error {
	f.batchCalls = append(f.batchCalls, in)
	for _, item := range in.Observations {
		f.upserts = append(f.upserts, assetUpsert{asset: item.Asset, version: item.Version, obs: item.Observation})
	}
	for _, t := range in.Tombstones {
		f.tombstones = append(f.tombstones, tombstoneCall{product: t.AgentProduct, scope: t.SourceScope, keys: t.PresentSourceKeys})
	}
	return nil
}

func (f *fakeAssetStore) TombstoneAbsentObservations(_ context.Context, _, _, product, scope string, keys []string) error {
	f.tombstones = append(f.tombstones, tombstoneCall{product: product, scope: scope, keys: keys})
	return nil
}

func (f *fakeAssetStore) ObservedScopes(_ context.Context, _, _, product string) ([]string, error) {
	f.observedProducts = append(f.observedProducts, product)
	if f.observedScopesByProduct != nil {
		if product == "" {
			// The real store drops the product predicate for an empty product,
			// so it returns the scopes of every product.
			all := make([]string, 0)
			for _, scopes := range f.observedScopesByProduct {
				all = append(all, scopes...)
			}
			sort.Strings(all)
			return all, nil
		}
		return append([]string(nil), f.observedScopesByProduct[product]...), nil
	}
	return append([]string(nil), f.observedScopes...), nil
}

// tombstonesByScope indexes the recorded tombstone calls by scope. It assumes
// a single product, which is true for the legacy-compatibility tests.
func (f *fakeAssetStore) tombstonesByScope() map[string]tombstoneCall {
	out := make(map[string]tombstoneCall, len(f.tombstones))
	for _, call := range f.tombstones {
		out[call.scope] = call
	}
	return out
}
