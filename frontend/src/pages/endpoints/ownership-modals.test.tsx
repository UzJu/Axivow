import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { Department } from '@/services/axivow/departments';
import DepartmentFilter from './department-filter';
import AssignDepartmentModal from './ownership-modals';

const api = vi.hoisted(() => ({
  bulkAssignDepartments: vi.fn(),
  bulkAssignOwners: vi.fn(),
}));

vi.mock('@/services/axivow/departments', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/departments')>();
  return {
    ...actual,
    bulkAssignDepartments: api.bulkAssignDepartments,
    bulkAssignOwners: api.bulkAssignOwners,
  };
});

function dept(overrides: Partial<Department>): Department {
  return {
    id: 'd-1',
    parent_id: null,
    name: '研发部',
    labels: {},
    path: [{ id: 'd-1', name: '研发部' }],
    direct_endpoint_count: 0,
    total_endpoint_count: 0,
    created_at: '2026-12-04T00:00:00Z',
    updated_at: '2026-12-04T00:00:00Z',
    ...overrides,
  };
}

const departments = [
  dept({ id: 'd-1', name: '研发部' }),
  dept({
    id: 'd-2',
    parent_id: 'd-1',
    name: '平台组',
    path: [
      { id: 'd-1', name: '研发部' },
      { id: 'd-2', name: '平台组' },
    ],
  }),
];

async function chooseDepartment(comboboxName: string, option: string) {
  await page.getByRole('combobox', { name: comboboxName }).click();
  await page.getByText(option, { exact: true }).click();
}

beforeEach(async () => {
  await page.viewport(1200, 900);
  vi.clearAllMocks();
});

describe('DepartmentFilter', () => {
  it('keeps include_descendants enabled when selecting a department', async () => {
    const onChange = vi.fn();
    await render(
      <DepartmentFilter
        departments={departments}
        value={{ include_descendants: true, unassigned: false }}
        onChange={onChange}
      />,
    );

    await chooseDepartment('按部门筛选', '研发部');

    expect(onChange).toHaveBeenCalledWith({
      department_id: 'd-1',
      include_descendants: true,
      unassigned: false,
    });
  });
});

describe('AssignDepartmentModal', () => {
  it('submits every selected endpoint to the chosen department', async () => {
    api.bulkAssignDepartments.mockResolvedValue({ updated: 2, failed: [] });
    const onClose = vi.fn();
    const onAssigned = vi.fn();

    await render(
      <AntApp>
        <AssignDepartmentModal
          open
          endpointIds={['ep-1', 'ep-2']}
          departments={departments}
          onClose={onClose}
          onAssigned={onAssigned}
        />
      </AntApp>,
    );

    await chooseDepartment('目标部门', '研发部');
    await page.getByRole('button', { name: '确认指派' }).click();

    expect(api.bulkAssignDepartments).toHaveBeenCalledWith(
      ['ep-1', 'ep-2'],
      'd-1',
    );
    expect(onAssigned).toHaveBeenCalled();
    expect(onClose).toHaveBeenCalled();
  });

  it('lists failed endpoints instead of reporting a full success', async () => {
    api.bulkAssignDepartments.mockResolvedValue({
      updated: 1,
      failed: [
        {
          endpoint_id: 'ep-2',
          code: 'endpoint_not_found',
          message: '终端不存在或已不属于当前组织',
        },
      ],
    });
    const onClose = vi.fn();

    await render(
      <AntApp>
        <AssignDepartmentModal
          open
          endpointIds={['ep-1', 'ep-2']}
          departments={departments}
          onClose={onClose}
          onAssigned={() => {}}
        />
      </AntApp>,
    );

    await chooseDepartment('目标部门', '研发部');
    await page.getByRole('button', { name: '确认指派' }).click();

    await expect
      .element(page.getByText(/部分终端处理失败：1 台成功，1 台失败/))
      .toBeVisible();
    await expect
      .element(page.getByText(/ep-2：终端不存在或已不属于当前组织/))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '重试失败项' }))
      .toBeVisible();
    expect(onClose).not.toHaveBeenCalled();
  });
});
