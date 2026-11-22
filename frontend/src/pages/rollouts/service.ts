import { request } from '@umijs/max';

/** 设备组列表（GET /api/v1/endpoint-groups，endpoints:read）。 */
export type EndpointGroup = {
  id: string;
  name: string;
  labels?: Record<string, string>;
  created_at: string;
};

export async function listEndpointGroups(): Promise<{
  items: EndpointGroup[];
  next_cursor: string | null;
}> {
  return request('/api/v1/endpoint-groups', {
    method: 'GET',
    params: { limit: 200 },
  });
}
