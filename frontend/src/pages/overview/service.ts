import { request } from '@umijs/max';
import type { EndpointClassCount } from '@/components/AIInventory/address-class';

/** Organization-wide model identity counts by classified address class. */
export type ModelAddressSummary = {
  model_count: number;
  endpoint_count: number;
  relay_model_count: number;
  classes: EndpointClassCount[];
};

export async function getModelAddressSummary() {
  return request<ModelAddressSummary>(
    '/api/v1/model-endpoints/address-summary',
    {
      method: 'GET',
    },
  );
}
