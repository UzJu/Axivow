package inventory

import "strings"

// ResolveModelEndpointAddresses fills base_url on model declaration assets
// from a provider configuration observed in the same endpoint, AI product and
// source scope. The model usage aggregate folds the two rows the same way; the
// endpoint inventory must resolve it too so a declaration is not reported as
// having no address.
func ResolveModelEndpointAddresses(assets []EndpointAsset) {
	type providerKey struct{ product, scope, provider string }
	addresses := make(map[providerKey]string)
	for _, asset := range assets {
		if asset.AssetType != AssetTypeModelEndpoint {
			continue
		}
		provider := metadataText(asset.Metadata, "provider", "name")
		address := metadataText(asset.Metadata, "base_url", "endpoint")
		if provider == "" || address == "" {
			continue
		}
		key := providerKey{asset.AgentProduct, asset.SourceScope, provider}
		if _, exists := addresses[key]; !exists {
			addresses[key] = address
		}
	}
	for i := range assets {
		asset := &assets[i]
		if asset.AssetType != AssetTypeModelEndpoint ||
			metadataText(asset.Metadata, "endpoint", "base_url") != "" {
			continue
		}
		provider := metadataText(asset.Metadata, "model_provider")
		if provider == "" {
			continue
		}
		address, ok := addresses[providerKey{asset.AgentProduct, asset.SourceScope, provider}]
		if !ok {
			continue
		}
		if asset.Metadata == nil {
			asset.Metadata = map[string]any{}
		}
		asset.Metadata["base_url"] = address
	}
}

func metadataText(metadata map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := metadata[key].(string)
		if ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// AssignModelEndpointIdentities sets ModelIdentity on model endpoint assets so
// consumers count a model declaration and the provider configuration it
// references once. The identity mirrors the model usage aggregate:
//   - a declaration is model:<provider>:<model>;
//   - a provider configuration referenced by a declaration in the same
//     endpoint, product and scope shares that declaration's identity;
//   - an unreferenced provider configuration, bare endpoint or environment
//     evidence keeps its own identity.
func AssignModelEndpointIdentities(assets []EndpointAsset) {
	type providerKey struct{ product, scope, provider string }
	declarations := make(map[providerKey]string)
	for i := range assets {
		asset := &assets[i]
		if asset.AssetType != AssetTypeModelEndpoint {
			continue
		}
		model := metadataText(asset.Metadata, "model")
		if model == "" {
			continue
		}
		provider := metadataText(asset.Metadata, "model_provider")
		identity := "model:" + strings.ToLower(provider) + ":" + strings.ToLower(model)
		asset.ModelIdentity = identity
		if provider == "" {
			continue
		}
		key := providerKey{asset.AgentProduct, asset.SourceScope, provider}
		if _, exists := declarations[key]; !exists {
			declarations[key] = identity
		}
	}
	for i := range assets {
		asset := &assets[i]
		if asset.AssetType != AssetTypeModelEndpoint || asset.ModelIdentity != "" {
			continue
		}
		provider := metadataText(asset.Metadata, "provider", "name")
		if provider != "" {
			if identity, ok := declarations[providerKey{asset.AgentProduct, asset.SourceScope, provider}]; ok {
				asset.ModelIdentity = identity
				continue
			}
			address := metadataText(asset.Metadata, "base_url", "endpoint")
			asset.ModelIdentity = "provider:" + strings.ToLower(provider) + ":" + strings.ToLower(address)
			continue
		}
		if address := metadataText(asset.Metadata, "base_url", "endpoint"); address != "" {
			asset.ModelIdentity = "url:" + strings.ToLower(strings.TrimRight(address, "/"))
			continue
		}
		if env := metadataText(asset.Metadata, "env_var", "env_key"); env != "" {
			asset.ModelIdentity = "env:" + strings.ToLower(env)
			continue
		}
		asset.ModelIdentity = "name:" + strings.ToLower(asset.Name)
	}
}
