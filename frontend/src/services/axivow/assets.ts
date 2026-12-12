import { request } from '@umijs/max';
import type {
  Asset,
  AssetVersion,
  EndpointOwner,
} from '@/services/ant-design-pro/api';

/**
 * Asset detail and observation paging follow `api/openapi/axivow.yaml`
 * (`getAsset`, `listAssets`, `listAssetObservations`). The generated client is
 * not used because its AssetDetail predates observation pagination:
 * `observations` is capped at 50 and `observation_count` carries the total.
 */

export type CatalogAsset = Asset & {
  agent_product?: string;
  /** Latest purpose description collected from observations (SKILL.md front matter). */
  description?: string;
  /** Distinct endpoints currently observing the asset; not a usage count. */
  observation_endpoint_count?: number;
  last_observed_at?: string | null;
};

export type AssetObservation = {
  endpoint_id: string;
  endpoint_hostname?: string;
  /** 组织登记的终端归属人；null 表示尚未登记。 */
  endpoint_owner?: EndpointOwner | null;
  asset_id: string;
  asset_version_id?: string | null;
  agent_product?: string;
  source_scope: string;
  source_key: string;
  source_path?: string;
  permission_state?: string;
  state: string;
  metadata?: Record<string, unknown>;
  address_class?: string;
  first_seen_at: string;
  last_seen_at: string;
};

export type CatalogAssetDetail = CatalogAsset & {
  versions: AssetVersion[];
  relationships: {
    src_asset_id: string;
    dst_asset_id: string;
    relation: string;
    version?: string;
  }[];
  observations: AssetObservation[];
  observation_count: number;
};

export type Page<T> = {
  items: T[];
  next_cursor: string | null;
  total: number;
};

export type AssetListParams = {
  asset_type?: string;
  q?: string;
  approved?: boolean;
  agent_product?: string;
  endpoint_id?: string;
  cursor?: string | null;
  limit?: number;
};

export async function listAssetsPage(
  params: AssetListParams,
): Promise<Page<CatalogAsset>> {
  return request<Page<CatalogAsset>>('/api/v1/assets', {
    method: 'GET',
    params: { ...params, cursor: params.cursor ?? undefined },
  });
}

export async function getAssetDetail(id: string): Promise<CatalogAssetDetail> {
  return request<CatalogAssetDetail>(
    `/api/v1/assets/${encodeURIComponent(id)}`,
    { method: 'GET' },
  );
}

export type AssetObservationParams = {
  cursor?: string | null;
  limit?: number;
  q?: string;
  state?: 'observed' | 'removed';
  agent_product?: string;
};

export async function listAssetObservations(
  assetId: string,
  params: AssetObservationParams,
): Promise<Page<AssetObservation>> {
  return request<Page<AssetObservation>>(
    `/api/v1/assets/${encodeURIComponent(assetId)}/observations`,
    { method: 'GET', params: { ...params, cursor: params.cursor ?? undefined } },
  );
}
