import { beforeEach, describe, expect, it, vi } from 'vitest';
import { request } from '@umijs/max';
import {
  bulkAssignDepartments,
  bulkAssignOwners,
  createDepartment,
  deleteDepartment,
  listDepartments,
  updateDepartment,
  updateEndpointOwnership,
} from './departments';

const headers = { 'X-CSRF-Token': 'csrf-test' };

vi.mock('@/services/axivow/mutations', () => ({
  mutationHeaders: vi.fn(async () => headers),
}));

vi.mock('@umijs/max', () => ({ request: vi.fn() }));

const mockRequest = vi.mocked(request);

describe('department API client', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('lists departments and preserves the unassigned count', async () => {
    mockRequest.mockResolvedValue({
      items: [
        {
          id: 'dept-1',
          parent_id: null,
          name: '研发部',
          labels: {},
          path: [{ id: 'dept-1', name: '研发部' }],
          direct_endpoint_count: 2,
          total_endpoint_count: 2,
          created_at: '2026-12-04T10:00:00Z',
          updated_at: '2026-12-04T10:00:00Z',
        },
      ],
      unassigned_endpoint_count: 7,
    });

    const result = await listDepartments();

    expect(result.unassigned_endpoint_count).toBe(7);
    expect(result.items).toHaveLength(1);
    expect(mockRequest).toHaveBeenCalledWith('/api/v1/departments', {
      method: 'GET',
      params: { include_counts: true, q: undefined },
    });
  });

  it('sends the sibling name and parent when creating a department', async () => {
    mockRequest.mockResolvedValue({ id: 'dept-2' });

    await createDepartment({ name: '平台组', parent_id: 'dept-1' });

    expect(mockRequest).toHaveBeenCalledWith('/api/v1/departments', {
      method: 'POST',
      headers,
      data: { name: '平台组', parent_id: 'dept-1' },
    });
  });

  it('omits a parent id when moving a department to the first level', async () => {
    mockRequest.mockResolvedValue({ id: 'dept-2' });

    await updateDepartment('dept-2', { parent_id: null });

    expect(mockRequest).toHaveBeenCalledWith('/api/v1/departments/dept-2', {
      method: 'PATCH',
      headers,
      data: { parent_id: null },
    });
  });

  it('sends the delete strategy instead of silently unassigning', async () => {
    mockRequest.mockResolvedValue(undefined);

    await deleteDepartment('dept-3', 'unassign');

    expect(mockRequest).toHaveBeenCalledWith('/api/v1/departments/dept-3', {
      method: 'DELETE',
      headers,
      data: { strategy: 'unassign' },
    });
  });

  it('sends the exact member ids when bulk assigning a department', async () => {
    mockRequest.mockResolvedValue({ updated: 2, failed: [] });

    const result = await bulkAssignDepartments(['ep-1', 'ep-2'], 'dept-3');

    expect(result.updated).toBe(2);
    expect(mockRequest).toHaveBeenCalledWith(
      '/api/v1/endpoints/department-assignments',
      {
        method: 'POST',
        headers,
        data: { endpoint_ids: ['ep-1', 'ep-2'], department_id: 'dept-3' },
      },
    );
  });

  it('maps the owner to the documented owner_name/owner_account fields', async () => {
    mockRequest.mockResolvedValue({ updated: 1, failed: [] });

    await bulkAssignOwners(['ep-1'], { name: '李晨', account: 'lichen' });

    expect(mockRequest).toHaveBeenCalledWith(
      '/api/v1/endpoints/owner-assignments',
      {
        method: 'POST',
        headers,
        data: {
          endpoint_ids: ['ep-1'],
          owner_name: '李晨',
          owner_account: 'lichen',
        },
      },
    );
  });

  it('patches a single endpoint with only the provided ownership fields', async () => {
    mockRequest.mockResolvedValue({ id: 'ep-1' });

    await updateEndpointOwnership('ep-1', { department_id: null });

    expect(mockRequest).toHaveBeenCalledWith('/api/v1/endpoints/ep-1', {
      method: 'PATCH',
      headers,
      data: { department_id: null },
    });
  });
});
