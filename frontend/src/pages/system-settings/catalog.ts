import type {
  Catalog,
  ModelConfiguration,
  ModelProfile,
  Provider,
} from './service';

export function catalogOf(configuration: ModelConfiguration): Catalog {
  return {
    providers: configuration.providers.map(
      ({ credential_configured: _, ...provider }) => provider,
    ),
    profiles: configuration.profiles,
    default_profile: configuration.default_profile ?? '',
  };
}
export function replaceProvider(catalog: Catalog, provider: Provider): Catalog {
  return {
    ...catalog,
    providers: catalog.providers.some((item) => item.id === provider.id)
      ? catalog.providers.map((item) =>
          item.id === provider.id ? provider : item,
        )
      : [...catalog.providers, provider],
  };
}
export function replaceModel(catalog: Catalog, profile: ModelProfile): Catalog {
  return {
    ...catalog,
    profiles: catalog.profiles.some((item) => item.id === profile.id)
      ? catalog.profiles.map((item) =>
          item.id === profile.id ? profile : item,
        )
      : [...catalog.profiles, profile],
  };
}
export function providerLabel(provider: Provider) {
  return provider.name || provider.id;
}
