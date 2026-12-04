import { describe, expect, it } from 'vitest';
import type { Department } from '@/services/axivow/departments';
import {
  buildTree,
  canDelete,
  deleteStrategyOptions,
  descendantIds,
  departmentPath,
  filterTree,
  flattenTree,
  pathLabel,
  visibleDepartmentIds,
} from './model';

function dept(overrides: Partial<Department>): Department {
  return {
    id: 'd1',
    parent_id: null,
    name: '部门',
    labels: {},
    path: [],
    direct_endpoint_count: 0,
    total_endpoint_count: 0,
    created_at: '2026-12-04T00:00:00Z',
    updated_at: '2026-12-04T00:00:00Z',
    ...overrides,
  };
}

describe('buildTree', () => {
  it('supports multiple roots and sorts siblings by name', () => {
    const roots = buildTree([
      dept({ id: 'b', name: 'Beta' }),
      dept({ id: 'a', name: 'Alpha' }),
      dept({ id: 'a-2', parent_id: 'a', name: 'Alpha Child' }),
      dept({ id: 'a-1', parent_id: 'a', name: 'Alpha First' }),
    ]);

    expect(roots.map((node) => node.name)).toEqual(['Alpha', 'Beta']);
    expect(roots[0].children.map((node) => node.name)).toEqual([
      'Alpha Child',
      'Alpha First',
    ]);
  });

  it('keeps an orphan parent as a root instead of dropping it', () => {
    const roots = buildTree([dept({ id: 'o', parent_id: 'missing' })]);
    expect(roots.map((node) => node.id)).toEqual(['o']);
  });
});

describe('flattenTree', () => {
  it('returns depth-first order matching the tree', () => {
    const roots = buildTree([
      dept({ id: 'a', name: 'Alpha' }),
      dept({ id: 'a-1', parent_id: 'a', name: 'Alpha Child' }),
      dept({ id: 'b', name: 'Beta' }),
    ]);
    expect(flattenTree(roots).map((node) => node.id)).toEqual([
      'a',
      'a-1',
      'b',
    ]);
  });
});

describe('pathLabel', () => {
  it('joins the backend path with a slash', () => {
    expect(
      pathLabel(
        dept({
          id: 'p',
          name: '平台组',
          path: [
            { id: 'r', name: '研发部' },
            { id: 'p', name: '平台组' },
          ],
        }),
      ),
    ).toBe('研发部 / 平台组');
  });

  it('falls back to the node name when path is missing', () => {
    expect(pathLabel(dept({ name: '财务部' }))).toBe('财务部');
  });
});

describe('delete helpers', () => {
  it('allows deletion only when there are no children', () => {
    const department = dept({});
    expect(canDelete(department, 0)).toBe(true);
    expect(canDelete(department, 1)).toBe(false);
  });

  it('disables reassign_parent for a root department', () => {
    const options = deleteStrategyOptions(dept({ parent_id: null }));
    expect(
      options.find((option) => option.value === 'reassign_parent')?.disabled,
    ).toBe(true);
    expect(
      options.find((option) => option.value === 'unassign')?.disabled,
    ).toBe(false);
  });

  it('enables reassign_parent for a nested department', () => {
    const options = deleteStrategyOptions(dept({ parent_id: 'parent' }));
    expect(
      options.find((option) => option.value === 'reassign_parent')?.disabled,
    ).toBe(false);
  });
});

describe('tree navigation helpers', () => {
  const items = [
    dept({ id: 'r', name: '研发部' }),
    dept({ id: 'p', parent_id: 'r', name: '平台组' }),
    dept({ id: 'p1', parent_id: 'p', name: '客户端组' }),
    dept({ id: 'f', name: '财务部' }),
  ];

  it('collects descendants and derives paths', () => {
    expect(descendantIds(items, 'r')).toEqual(['p', 'p1']);
    expect(departmentPath(items, 'p1').map((node) => node.name)).toEqual([
      '研发部',
      '平台组',
      '客户端组',
    ]);
  });

  it('keeps ancestors and descendants visible while searching', () => {
    const visible = visibleDepartmentIds(items, '平台');
    expect(visible).not.toBeNull();
    expect([...(visible ?? [])].sort()).toEqual(['p', 'p1', 'r']);
  });

  it('filters the tree without losing matched ancestors', () => {
    const roots = buildTree(items);
    const filtered = filterTree(roots, new Set(['r', 'p']));
    expect(filtered).toHaveLength(1);
    expect(filtered[0].id).toBe('r');
    expect(filtered[0].children.map((node) => node.id)).toEqual(['p']);
  });
});
