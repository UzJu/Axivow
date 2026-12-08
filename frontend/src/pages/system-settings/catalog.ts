import type {
  Catalog,
  ModelConfiguration,
  ModelProfile,
  Provider,
} from './service';

export function catalogOf(configuration: ModelConfiguration): Catalog {
  return {
    providers: configuration.providers.map(
      ({
        credential_configured: _configured,
        credential_updated_at: _updatedAt,
        ...provider
      }) => provider,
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
export function modelLabel(profile: Pick<ModelProfile, 'name' | 'model'>) {
  return profile.name || profile.model;
}

/**
 * 测试结果由后端持久化，时间可能来自之前的会话，因此同时显示日期与时间。
 */
export function formatTestTime(at: number | string) {
  return new Date(at).toLocaleString(undefined, {
    dateStyle: 'short',
    timeStyle: 'short',
    hour12: false,
  });
}
