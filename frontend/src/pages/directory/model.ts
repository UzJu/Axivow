import { getIntl } from '@umijs/max';
import type {
  Department,
  DepartmentDeleteStrategy,
} from '@/services/axivow/departments';

export type DepartmentNode = Department & { children: DepartmentNode[] };

export type DeleteStrategyOption = {
  value: DepartmentDeleteStrategy;
  label: string;
  disabled: boolean;
};

function compareName(a: Department, b: Department) {
  return a.name.localeCompare(b.name, 'zh-Hans-CN');
}

/** 把后端返回的扁平部门列表（含 parent_id）组装成多根树，并按名称稳定排序。 */
export function buildTree(items: Department[]): DepartmentNode[] {
  const nodes = new Map<string, DepartmentNode>();
  for (const item of items) {
    nodes.set(item.id, { ...item, children: [] });
  }

  const roots: DepartmentNode[] = [];
  for (const node of nodes.values()) {
    const parent = node.parent_id ? nodes.get(node.parent_id) : undefined;
    if (parent) {
      parent.children.push(node);
    } else {
      // 无 parent_id 或父节点不在当前结果中时按根节点展示，避免静默丢节点。
      roots.push(node);
    }
  }

  const sortNodes = (list: DepartmentNode[]) => {
    list.sort(compareName);
    for (const node of list) sortNodes(node.children);
  };
  sortNodes(roots);
  return roots;
}

/** 深度优先展开树，顺序与 buildTree 一致。 */
export function flattenTree(nodes: DepartmentNode[]): Department[] {
  const out: Department[] = [];
  const walk = (list: DepartmentNode[]) => {
    for (const node of list) {
      out.push(node);
      walk(node.children);
    }
  };
  walk(nodes);
  return out;
}

/** 完整路径文案；后端未返回 path 时退回当前节点名称，不猜测上级。 */
export function pathLabel(dept: Department): string {
  const path = dept.path?.length
    ? dept.path
    : [{ id: dept.id, name: dept.name }];
  return path.map((node) => node.name).join(' / ');
}

/** 只有没有子部门时才允许删除；有终端时仍需在删除弹窗选择处理方式。 */
export function canDelete(_dept: Department, childrenCount: number): boolean {
  return childrenCount === 0;
}

/** 删除时的终端处理选项；一级部门没有上级，不能迁移到父部门。 */
export function deleteStrategyOptions(
  dept: Department,
): DeleteStrategyOption[] {
  const intl = getIntl();
  return [
    {
      value: 'reassign_parent',
      label: intl.formatMessage({
        id: 'pages.directory.delete.reassignParent',
        defaultMessage: '迁移到上级部门',
      }),
      disabled: dept.parent_id == null,
    },
    {
      value: 'unassign',
      label: intl.formatMessage({
        id: 'pages.directory.delete.unassign',
        defaultMessage: '置为未归属',
      }),
      disabled: false,
    },
  ];
}

/** 返回某部门全部后代 ID（不含自身）。 */
export function descendantIds(items: Department[], id: string): string[] {
  const out: string[] = [];
  const walk = (parentId: string) => {
    for (const item of items) {
      if (item.parent_id === parentId) {
        out.push(item.id);
        walk(item.id);
      }
    }
  };
  walk(id);
  return out;
}

/**
 * 搜索时保留命中节点及其祖先和后代；没有搜索词时返回 null 表示展示全部。
 * 前端只做展示过滤，实际部门数据仍来自 `listDepartments`。
 */
export function visibleDepartmentIds(
  items: Department[],
  query: string,
): Set<string> | null {
  const q = query.trim().toLowerCase();
  if (!q) return null;

  const byId = new Map(items.map((item) => [item.id, item]));
  const visible = new Set(
    items.filter((item) => item.name.toLowerCase().includes(q)).map((i) => i.id),
  );

  const addDescendants = (id: string) => {
    for (const item of items) {
      if (item.parent_id === id && !visible.has(item.id)) {
        visible.add(item.id);
        addDescendants(item.id);
      }
    }
  };
  for (const id of [...visible]) addDescendants(id);

  for (const id of [...visible]) {
    let cursor = byId.get(id)?.parent_id ?? null;
    while (cursor && !visible.has(cursor)) {
      visible.add(cursor);
      cursor = byId.get(cursor)?.parent_id ?? null;
    }
  }

  return visible;
}

/** 按可见集合裁剪树，同时保持祖先链，避免搜索时命中项失去上下文。 */
export function filterTree(
  nodes: DepartmentNode[],
  visible: Set<string> | null,
): DepartmentNode[] {
  if (!visible) return nodes;
  return nodes
    .filter((node) => visible.has(node.id))
    .map((node) => ({ ...node, children: filterTree(node.children, visible) }));
}

/** 从扁平列表推导路径；优先使用后端 path。 */
export function departmentPath(
  items: Department[],
  id: string,
): Department[] {
  const byId = new Map(items.map((item) => [item.id, item]));
  const result: Department[] = [];
  const seen = new Set<string>();
  let cursor = byId.get(id);
  while (cursor && !seen.has(cursor.id)) {
    seen.add(cursor.id);
    result.unshift(cursor);
    cursor = cursor.parent_id ? byId.get(cursor.parent_id) : undefined;
  }
  return result;
}
