import { request } from '@umijs/max';
import type { EndpointRow } from '@/services/axivow/inventory';
import { mutationHeaders } from '@/services/axivow/mutations';

/**
 * 组织目录（部门树）与终端归属 API。
 *
 * 契约见 `docs/superpowers/plans/2026-12-04-endpoint-department-implementation.md`：
 * 部门是 `endpoint_groups` 的树形扩展，终端通过 `group_id` 归属一个部门；
 * 用户名（员工姓名）与部门相互独立，均不影响权限或 Agent 状态。
 */

export type DepartmentPathNode = { id: string; name: string };

export type Department = {
  id: string;
  parent_id: string | null;
  name: string;
  labels: Record<string, string>;
  path: DepartmentPathNode[];
  direct_endpoint_count: number;
  total_endpoint_count: number;
  created_at: string;
  updated_at: string;
};

export type DepartmentCreateInput = {
  name: string;
  parent_id: string | null;
  labels?: Record<string, string>;
};

export type DepartmentUpdateInput = {
  name?: string;
  parent_id?: string | null;
  labels?: Record<string, string>;
};

export type DepartmentDeleteStrategy = 'reassign_parent' | 'unassign';

export type EndpointOwner = { name: string; account: string };

export type AssignmentFailure = {
  endpoint_id: string;
  code: string;
  message: string;
};

export type AssignmentResult = {
  updated: number;
  failed: AssignmentFailure[];
};

export type DepartmentList = {
  items: Department[];
  unassigned_endpoint_count: number;
};

export type EndpointOwnershipUpdate = {
  department_id?: string | null;
  owner_name?: string;
  owner_account?: string;
};

/** GET /api/v1/departments：返回扁平部门列表与全组织未归属终端数。 */
export async function listDepartments(q?: string): Promise<DepartmentList> {
  const response = await request<DepartmentList>('/api/v1/departments', {
    method: 'GET',
    params: { include_counts: true, q: q || undefined },
  });
  return {
    items: response.items ?? [],
    unassigned_endpoint_count: response.unassigned_endpoint_count ?? 0,
  };
}

/** GET /api/v1/departments/{id}：单个部门（含 path 与计数）。 */
export async function getDepartment(id: string): Promise<Department> {
  return request<Department>(
    `/api/v1/departments/${encodeURIComponent(id)}`,
    { method: 'GET' },
  );
}

/** POST /api/v1/departments：新建部门；parent_id 为 null 表示一级部门。 */
export async function createDepartment(
  input: DepartmentCreateInput,
): Promise<Department> {
  return request<Department>('/api/v1/departments', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: input,
  });
}

/** PATCH /api/v1/departments/{id}：重命名或移动部门。 */
export async function updateDepartment(
  id: string,
  input: DepartmentUpdateInput,
): Promise<Department> {
  return request<Department>(
    `/api/v1/departments/${encodeURIComponent(id)}`,
    {
      method: 'PATCH',
      headers: await mutationHeaders(),
      data: input,
    },
  );
}

/** DELETE /api/v1/departments/{id}：删除前必须明确终端处理策略。 */
export async function deleteDepartment(
  id: string,
  strategy: DepartmentDeleteStrategy,
): Promise<void> {
  await request(`/api/v1/departments/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: await mutationHeaders(),
    data: { strategy },
  });
}

/** PATCH /api/v1/endpoints/{id}：更新单台终端的部门归属或用户名。 */
export async function updateEndpointOwnership(
  endpointId: string,
  input: EndpointOwnershipUpdate,
): Promise<EndpointRow> {
  return request<EndpointRow>(
    `/api/v1/endpoints/${encodeURIComponent(endpointId)}`,
    {
      method: 'PATCH',
      headers: await mutationHeaders(),
      data: input,
    },
  );
}

/** POST /api/v1/endpoints/department-assignments：批量指派部门。 */
export async function bulkAssignDepartments(
  endpointIds: string[],
  departmentId: string | null,
): Promise<AssignmentResult> {
  return request<AssignmentResult>(
    '/api/v1/endpoints/department-assignments',
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: {
        endpoint_ids: endpointIds,
        department_id: departmentId,
      },
    },
  );
}

/** POST /api/v1/endpoints/owner-assignments：批量设置同一用户名。 */
export async function bulkAssignOwners(
  endpointIds: string[],
  owner: EndpointOwner,
): Promise<AssignmentResult> {
  return request<AssignmentResult>('/api/v1/endpoints/owner-assignments', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: {
      endpoint_ids: endpointIds,
      owner_name: owner.name,
      owner_account: owner.account,
    },
  });
}
