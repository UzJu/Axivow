import {
  ApartmentOutlined,
  BranchesOutlined,
  DesktopOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { useModel } from '@umijs/max';
import {
  Alert,
  App,
  Breadcrumb,
  Button,
  Form,
  Input,
  Modal,
  Radio,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Tree,
  TreeSelect,
  Typography,
} from 'antd';
import type { TableColumnsType, TreeDataNode } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { type PagedListState, usePagedList } from '@/hooks/usePagedList';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type Department,
  type DepartmentDeleteStrategy,
  createDepartment,
  deleteDepartment,
  listDepartments,
  updateDepartment,
  updateEndpointOwnership,
} from '@/services/axivow/departments';
import {
  type EndpointRow,
  listEndpointsPage,
} from '@/services/axivow/inventory';
import AssignDepartmentModal from '@/pages/endpoints/ownership-modals';
import {
  buildTree,
  deleteStrategyOptions,
  departmentPath,
  descendantIds,
  filterTree,
  pathLabel,
  visibleDepartmentIds,
} from './model';
import './style.less';

const PAGE_SIZE = 10;

const statusLabels: Record<string, string> = {
  online: '在线',
  offline: '离线',
  revoked: '已撤销',
  uninstalling: '卸载中',
  upgrading: '升级中',
  upgrade_failed: '升级失败',
  rollback: '回滚中',
};

const osLabels: Record<string, string> = {
  darwin: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

function statusLabel(status: string) {
  return statusLabels[status] ?? status;
}

function highlight(text: string, query: string) {
  const q = query.trim();
  if (!q) return text;
  const index = text.toLowerCase().indexOf(q.toLowerCase());
  if (index < 0) return text;
  return (
    <>
      {text.slice(0, index)}
      <mark>{text.slice(index, index + q.length)}</mark>
      {text.slice(index + q.length)}
    </>
  );
}

function sortByPath(departments: Department[]) {
  return [...departments].sort((a, b) =>
    pathLabel(a).localeCompare(pathLabel(b), 'zh-Hans-CN'),
  );
}

function toTreeData(
  nodes: ReturnType<typeof buildTree>,
  visible: Set<string> | null,
  query: string,
  onAddChild: ((departmentId: string) => void) | null,
): TreeDataNode[] {
  return filterTree(nodes, visible).map((node) => ({
    key: node.id,
    title: (
      <span className="directory-tree-node">
        <span className="directory-tree-name">
          {highlight(node.name, query)}
        </span>
        <span className="directory-tree-count" title="含子部门终端数">
          {node.total_endpoint_count}
        </span>
        {onAddChild ? (
          <Button
            type="text"
            size="small"
            className="directory-tree-add"
            icon={<PlusOutlined />}
            aria-label={`在「${node.name}」下添加子部门`}
            title="添加子部门"
            onClick={(event) => {
              event.stopPropagation();
              onAddChild(node.id);
            }}
          />
        ) : null}
      </span>
    ),
    children: toTreeData(node.children, visible, query, onAddChild),
  }));
}

type TreeSelectNode = {
  value: string;
  title: string;
  children?: TreeSelectNode[];
  disabled?: boolean;
};

function toSelectData(
  nodes: ReturnType<typeof buildTree>,
  disabledIds: Set<string>,
): TreeSelectNode[] {
  return nodes.map((node) => ({
    value: node.id,
    title: node.name,
    disabled: disabledIds.has(node.id),
    children: node.children.length
      ? toSelectData(node.children, disabledIds)
      : undefined,
  }));
}

function OwnerText({ endpoint }: { endpoint: EndpointRow }) {
  if (!endpoint.owner?.name) {
    return <Typography.Text type="secondary">未登记</Typography.Text>;
  }
  return (
    <div className="directory-owner">
      <span>{endpoint.owner.name}</span>
      {endpoint.owner.account ? (
        <span className="directory-owner-account">
          {endpoint.owner.account}
        </span>
      ) : null}
    </div>
  );
}

function Pager({ list }: { list: PagedListState<EndpointRow> }) {
  return (
    <PagedFooter list={list} pageSize={PAGE_SIZE} style={{ marginTop: 12 }} />
  );
}

function DirectEndpointsSection({
  department,
  canUpdate,
  onChanged,
}: {
  department: Department;
  canUpdate: boolean;
  onChanged: () => void;
}) {
  const { message } = App.useApp();
  const [removing, setRemoving] = useState<string | null>(null);
  const list = usePagedList<EndpointRow>({
    key: department.id,
    fetcher: (cursor) =>
      listEndpointsPage({
        cursor,
        limit: PAGE_SIZE,
        department_id: department.id,
        include_descendants: false,
      }),
  });

  const removeFromDepartment = async (endpoint: EndpointRow) => {
    setRemoving(endpoint.id);
    try {
      await updateEndpointOwnership(endpoint.id, { department_id: null });
      message.success(`已将 ${endpoint.hostname} 置为未归属`);
      list.reload();
      onChanged();
    } catch (error) {
      message.error(apiErrorMessage(error, '移出部门失败'));
    } finally {
      setRemoving(null);
    }
  };

  const columns: TableColumnsType<EndpointRow> = [
    {
      title: '终端电脑',
      dataIndex: 'hostname',
      width: 170,
      render: (_: unknown, row: EndpointRow) => row.hostname,
    },
    {
      title: '用户名',
      width: 150,
      render: (_: unknown, row: EndpointRow) => <OwnerText endpoint={row} />,
    },
    {
      title: '系统',
      width: 140,
      render: (_: unknown, row: EndpointRow) =>
        `${osLabels[row.os] ?? row.os} ${row.architecture}`,
    },
    {
      title: '状态',
      width: 100,
      render: (_: unknown, row: EndpointRow) => statusLabel(row.status),
    },
    {
      title: 'Agent 版本',
      width: 110,
      render: (_: unknown, row: EndpointRow) =>
        row.agent_version ? `v${row.agent_version}` : '—',
    },
    ...(canUpdate
      ? [
          {
            title: '操作',
            width: 100,
            render: (_: unknown, row: EndpointRow) => (
              <Button
                type="link"
                size="small"
                loading={removing === row.id}
                onClick={() => void removeFromDepartment(row)}
              >
                移出部门
              </Button>
            ),
          },
        ]
      : []),
  ];

  return (
    <div>
      {list.error ? (
        <Alert
          type="warning"
          showIcon
          title="直接归属终端加载失败"
          description={`${list.error}。当前表格不完整，不代表该部门没有终端。`}
          action={
            <Button size="small" onClick={list.reload}>
              重试
            </Button>
          }
        />
      ) : null}
      <Table<EndpointRow>
        rowKey="id"
        size="small"
        loading={list.loading}
        columns={columns}
        dataSource={list.items}
        pagination={false}
        locale={{
          emptyText: list.error
            ? '终端数据未加载'
            : list.loading
              ? '加载中'
              : '该部门还没有直接归属的终端',
        }}
        scroll={{ x: 760 }}
      />
      <Pager list={list} />
    </div>
  );
}

function UnassignedView({
  departments,
  unassignedCount,
  canUpdate,
  onChanged,
}: {
  departments: Department[];
  unassignedCount: number;
  canUpdate: boolean;
  onChanged: () => void;
}) {
  const [assignIds, setAssignIds] = useState<string[] | null>(null);
  const list = usePagedList<EndpointRow>({
    key: 'unassigned',
    fetcher: (cursor) =>
      listEndpointsPage({ cursor, limit: PAGE_SIZE, unassigned: true }),
  });

  const columns: TableColumnsType<EndpointRow> = [
    {
      title: '终端电脑',
      dataIndex: 'hostname',
      width: 170,
    },
    {
      title: '用户名',
      width: 150,
      render: (_: unknown, row: EndpointRow) => <OwnerText endpoint={row} />,
    },
    {
      title: '系统',
      width: 140,
      render: (_: unknown, row: EndpointRow) =>
        `${osLabels[row.os] ?? row.os} ${row.architecture}`,
    },
    {
      title: '状态',
      width: 100,
      render: (_: unknown, row: EndpointRow) => statusLabel(row.status),
    },
    {
      title: 'Agent 版本',
      width: 110,
      render: (_: unknown, row: EndpointRow) =>
        row.agent_version ? `v${row.agent_version}` : '—',
    },
    ...(canUpdate
      ? [
          {
            title: '操作',
            width: 90,
            render: (_: unknown, row: EndpointRow) => (
              <Button
                type="link"
                size="small"
                onClick={() => setAssignIds([row.id])}
              >
                指派
              </Button>
            ),
          },
        ]
      : []),
  ];

  return (
    <div>
      <div className="directory-detail-head">
        <Breadcrumb
          items={[{ title: '组织目录' }, { title: '未归属终端' }]}
        />
        <div className="directory-detail-title-row">
          <div className="directory-detail-title">
            <WarningOutlined />
            <h2>未归属终端</h2>
            <Tag color="orange">需要处理</Tag>
          </div>
          {canUpdate ? (
            <Button
              type="primary"
              disabled={list.items.length === 0}
              onClick={() => setAssignIds(list.items.map((item) => item.id))}
            >
              批量指派当前页
            </Button>
          ) : null}
        </div>
      </div>
      <Alert
        type="warning"
        showIcon
        className="directory-alert"
        title={`${unassignedCount} 台终端还没有部门归属`}
        description="未归属终端不会被任何部门视图包含，也不会自动进入发布范围；请显式指派或保持可见。"
      />
      <div className="directory-stats">
        <div className="directory-stat">
          <span>未归属终端</span>
          <b>{unassignedCount}</b>
        </div>
        <div className="directory-stat">
          <span>部门数</span>
          <b>{departments.length}</b>
        </div>
      </div>
      {list.error ? (
        <Alert
          type="warning"
          showIcon
          title="未归属终端加载失败"
          description={`${list.error}。当前列表不完整，不代表没有未归属终端。`}
          action={
            <Button size="small" onClick={list.reload}>
              重试
            </Button>
          }
        />
      ) : null}
      <Table<EndpointRow>
        rowKey="id"
        size="small"
        loading={list.loading}
        columns={columns}
        dataSource={list.items}
        pagination={false}
        locale={{
          emptyText: list.error
            ? '终端数据未加载'
            : list.loading
              ? '加载中'
              : '全部终端都已归属',
        }}
        scroll={{ x: 720 }}
      />
      <Pager list={list} />
      <AssignDepartmentModal
        open={assignIds !== null}
        endpointIds={assignIds ?? []}
        departments={departments}
        onClose={() => setAssignIds(null)}
        onAssigned={() => {
          list.reload();
          onChanged();
        }}
      />
    </div>
  );
}

type DepartmentFormMode = 'create' | 'rename' | 'move';

function DepartmentFormModal({
  open,
  mode,
  departments,
  current,
  defaultParentId,
  onClose,
  onSaved,
}: {
  open: boolean;
  mode: DepartmentFormMode;
  departments: Department[];
  current?: Department | null;
  defaultParentId?: string | null;
  onClose: () => void;
  onSaved: (department: Department) => void;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<{
    name?: string;
    parent_id?: string | null;
  }>();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const name = Form.useWatch('name', form);
  const parentId = Form.useWatch('parent_id', form) ?? null;

  const title =
    mode === 'create'
      ? '新建部门'
      : mode === 'rename'
        ? '重命名部门'
        : '移动部门';
  const okText =
    mode === 'create' ? '创建部门' : mode === 'rename' ? '保存' : '确认移动';

  const disabledIds = useMemo(() => {
    if (mode !== 'move' || !current) return new Set<string>();
    return new Set([current.id, ...descendantIds(departments, current.id)]);
  }, [departments, mode, current]);

  const treeData = useMemo(
    () => toSelectData(buildTree(departments), disabledIds),
    [departments, disabledIds],
  );

  const parent = departments.find((item) => item.id === parentId);
  const previewName =
    mode === 'create'
      ? name || '新部门'
      : mode === 'rename'
        ? name || current?.name || '部门'
        : current?.name || '部门';
  const preview = parent
    ? `${pathLabel(parent)} / ${previewName}`
    : previewName;

  const initialValues =
    mode === 'rename'
      ? { name: current?.name ?? '' }
      : {
          name: '',
          parent_id:
            mode === 'create'
              ? (defaultParentId ?? null)
              : (current?.parent_id ?? null),
        };

  const submit = async () => {
    setError('');
    setSubmitting(true);
    try {
      if (mode === 'create') {
        const created = await createDepartment({
          name: (name ?? '').trim(),
          parent_id: parentId ?? null,
        });
        message.success(`已创建部门「${pathLabel(created)}」`);
        onSaved(created);
      } else if (mode === 'rename' && current) {
        const updated = await updateDepartment(current.id, {
          name: (name ?? '').trim(),
        });
        message.success('部门名称已更新');
        onSaved(updated);
      } else if (mode === 'move' && current) {
        const updated = await updateDepartment(current.id, {
          parent_id: parentId ?? null,
        });
        message.success('部门已移动；终端随部门移动，策略与发布引用不变');
        onSaved(updated);
      }
    } catch (caught) {
      setError(apiErrorMessage(caught, '保存部门失败'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      title={title}
      okText={okText}
      cancelText="取消"
      confirmLoading={submitting}
      destroyOnHidden
      onCancel={() => {
        if (!submitting) onClose();
      }}
      onOk={() => void form.submit()}
    >
      {mode === 'move' ? (
        <Alert
          type="info"
          showIcon
          className="directory-alert"
          title="部门内终端会随部门移动；策略、发布计划和注册码引用不变。"
        />
      ) : null}
      {error ? (
        <Alert
          type="error"
          showIcon
          className="directory-alert"
          title="保存失败"
          description={error}
        />
      ) : null}
      <Form
        form={form}
        layout="vertical"
        initialValues={initialValues}
        onFinish={() => void submit()}
      >
        {mode === 'create' || mode === 'move' ? (
          <Form.Item label="上级部门" name="parent_id">
            <TreeSelect
              aria-label="上级部门"
              allowClear
              showSearch={{
                filterTreeNode: (inputValue, node) =>
                  String(node.title ?? '')
                    .toLowerCase()
                    .includes(inputValue.toLowerCase()),
              }}
              treeDefaultExpandAll
              treeData={treeData}
              placeholder={
                mode === 'create' ? '无（一级部门）' : '移到一级部门'
              }
            />
          </Form.Item>
        ) : null}
        {mode !== 'move' ? (
          <Form.Item
            label="部门名称"
            name="name"
            rules={[
              { required: true, message: '请输入部门名称' },
              { max: 64, message: '名称不能超过 64 个字符' },
            ]}
          >
            <Input
              aria-label="部门名称"
              placeholder="例如：平台组"
              maxLength={64}
              autoComplete="off"
            />
          </Form.Item>
        ) : null}
        <Form.Item label="路径预览">
          <div className="directory-path-preview">{preview}</div>
        </Form.Item>
      </Form>
    </Modal>
  );
}

function DeleteDepartmentModal({
  department,
  childrenCount,
  directCount,
  open,
  onClose,
  onDeleted,
}: {
  department: Department | null;
  childrenCount: number;
  directCount: number;
  open: boolean;
  onClose: () => void;
  onDeleted: (department: Department) => void;
}) {
  const { message } = App.useApp();
  const [strategy, setStrategy] = useState<DepartmentDeleteStrategy>('unassign');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open || !department) return;
    setStrategy(department.parent_id ? 'reassign_parent' : 'unassign');
    setError('');
  }, [open, department]);

  const blocked = childrenCount > 0;

  const confirm = async () => {
    if (!department || blocked) return;
    setSubmitting(true);
    setError('');
    try {
      await deleteDepartment(department.id, strategy);
      message.success(`已删除部门「${pathLabel(department)}」`);
      onDeleted(department);
    } catch (caught) {
      setError(apiErrorMessage(caught, '删除部门失败'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      title={blocked ? '不能删除部门' : '删除部门'}
      okText={blocked ? '无法删除' : '删除部门'}
      cancelText="取消"
      okButtonProps={{ danger: true, disabled: blocked }}
      confirmLoading={submitting}
      destroyOnHidden
      onCancel={() => {
        if (!submitting) onClose();
      }}
      onOk={() => void confirm()}
    >
      {department ? (
        <Typography.Paragraph type="secondary">
          部门路径：{pathLabel(department)}
        </Typography.Paragraph>
      ) : null}
      {blocked ? (
        <Alert
          type="warning"
          showIcon
          title={`该部门还有 ${childrenCount} 个子部门`}
          description="请先移动或删除子部门，再删除当前部门。"
        />
      ) : (
        <>
          <Alert
            type="warning"
            showIcon
            className="directory-alert"
            title="删除后不可恢复"
            description={
              directCount > 0
                ? `当前有 ${directCount} 台终端直接归属该部门，必须选择处理方式。`
                : '当前部门没有直接归属的终端。'
            }
          />
          {directCount > 0 && department ? (
            <Radio.Group
              value={strategy}
              onChange={(event) => setStrategy(event.target.value)}
              options={deleteStrategyOptions(department).map((option) => ({
                value: option.value,
                label: option.label,
                disabled: option.disabled,
              }))}
            />
          ) : null}
        </>
      )}
      {error ? (
        <Alert
          type="error"
          showIcon
          className="directory-alert"
          title="删除失败"
          description={error}
        />
      ) : null}
    </Modal>
  );
}

export default function DirectoryPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canUpdate = permissions.includes('endpoints:update');

  const [departments, setDepartments] = useState<Department[]>([]);
  const [unassignedCount, setUnassignedCount] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [selectedUnassigned, setSelectedUnassigned] = useState(false);
  const [expandedKeys, setExpandedKeys] = useState<string[]>([]);
  const [search, setSearch] = useState('');
  const [formState, setFormState] = useState<{
    mode: DepartmentFormMode;
    current?: Department | null;
    parentId?: string | null;
  } | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Department | null>(null);

  const loadDepartments = useCallback(async () => {
    setLoading(true);
    try {
      const result = await listDepartments();
      setDepartments(result.items);
      setUnassignedCount(result.unassigned_endpoint_count);
      setError('');
    } catch (caught) {
      setError(apiErrorMessage(caught, '部门树加载失败'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadDepartments();
  }, [loadDepartments]);

  useEffect(() => {
    if (loading || error) return;
    if (selectedUnassigned) return;
    if (selectedId) {
      if (!departments.some((item) => item.id === selectedId)) {
        setSelectedId(null);
      }
      return;
    }
    const roots = sortByPath(
      departments.filter((item) => item.parent_id === null),
    );
    if (roots[0]) setSelectedId(roots[0].id);
  }, [departments, loading, error, selectedId, selectedUnassigned]);

  const selectedDept = departments.find((item) => item.id === selectedId);
  const children = useMemo(
    () =>
      selectedDept
        ? sortByPath(
            departments.filter((item) => item.parent_id === selectedDept.id),
          )
        : [],
    [departments, selectedDept],
  );

  const roots = useMemo(() => buildTree(departments), [departments]);
  const visible = useMemo(
    () => visibleDepartmentIds(departments, search),
    [departments, search],
  );
  const openCreate = useCallback(
    (parentId: string | null) => setFormState({ mode: 'create', parentId }),
    [],
  );
  const treeData = useMemo(
    () => toTreeData(roots, visible, search, canUpdate ? openCreate : null),
    [roots, visible, search, canUpdate, openCreate],
  );
  const effectiveExpanded = search.trim() && visible
    ? [...visible]
    : expandedKeys;

  const selectDepartment = (id: string) => {
    setSelectedId(id);
    setSelectedUnassigned(false);
    const ancestors = departmentPath(departments, id)
      .slice(0, -1)
      .map((item) => item.id);
    if (ancestors.length) {
      setExpandedKeys((previous) =>
        Array.from(new Set([...previous, ...ancestors])),
      );
    }
  };

  const handleSaved = async (saved: Department) => {
    setFormState(null);
    await loadDepartments();
    setSelectedId(saved.id);
    setSelectedUnassigned(false);
    if (saved.parent_id) {
      setExpandedKeys((previous) =>
        Array.from(new Set([...previous, saved.parent_id as string])),
      );
    }
  };

  const handleDeleted = async (deleted: Department) => {
    setDeleteTarget(null);
    await loadDepartments();
    setSelectedUnassigned(false);
    if (deleted.parent_id) {
      setSelectedId(deleted.parent_id);
      setExpandedKeys((previous) =>
        Array.from(new Set([...previous, deleted.parent_id as string])),
      );
    } else {
      setSelectedId(null);
    }
  };

  const openRename = () =>
    setFormState({ mode: 'rename', current: selectedDept });
  const openMove = () =>
    setFormState({ mode: 'move', current: selectedDept });

  const assignedCount = departments.reduce(
    (total, item) => total + item.direct_endpoint_count,
    0,
  );
  const maxDepth = departments.reduce(
    (max, item) => Math.max(max, item.path?.length ?? 1),
    0,
  );

  const crumbItems = selectedDept
    ? (selectedDept.path?.length
        ? selectedDept.path
        : departmentPath(departments, selectedDept.id).map((item) => ({
            id: item.id,
            name: item.name,
          }))
      ).map((node) => ({ title: node.name }))
    : [];

  return (
    <>
      <PageHeading
        icon={<ApartmentOutlined />}
        title="组织目录"
        subtitle="维护企业部门树，并把终端归属到部门；归属只用于组织治理与筛选，不改变权限。"
        actions={
          canUpdate ? (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => openCreate(null)}
            >
              新建一级部门
            </Button>
          ) : null
        }
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          className="directory-alert"
          title="部门树加载失败"
          description={`${error}。无法确认当前是否有部门，不能把失败展示成空目录。`}
          action={
            <Button size="small" onClick={() => void loadDepartments()}>
              重试
            </Button>
          }
        />
      ) : null}

      {!error && (departments.length > 0 || unassignedCount > 0) ? (
        <div className="directory-summary">
          <div className="directory-stat">
            <span>
              <ApartmentOutlined /> 部门
            </span>
            <b>
              {departments.length}
              <small>个</small>
            </b>
          </div>
          <div className="directory-stat">
            <span>
              <DesktopOutlined /> 已归属终端
            </span>
            <b>
              {assignedCount}
              <small>台</small>
            </b>
          </div>
          <div className="directory-stat">
            <span>
              <WarningOutlined /> 未归属终端
            </span>
            <b>
              {unassignedCount}
              <small>台</small>
            </b>
          </div>
          <div className="directory-stat">
            <span>
              <BranchesOutlined /> 最深层级
            </span>
            <b>
              {maxDepth}
              <small>层</small>
            </b>
          </div>
        </div>
      ) : null}

      <div className="directory-shell">
        <aside className="directory-tree-panel">
          <div className="directory-tree-toolbar">
            <Input
              aria-label="搜索部门"
              placeholder="搜索部门"
              allowClear
              prefix={<SearchOutlined />}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
            <Button
              aria-label="刷新部门树"
              icon={<ReloadOutlined />}
              onClick={() => void loadDepartments()}
            />
          </div>
          <div className="directory-tree-body">
            {loading && departments.length === 0 ? (
              <div className="directory-tree-loading">
                <Spin />
              </div>
            ) : null}
            {!loading && !error && departments.length === 0 ? (
              <div className="directory-empty">
                <ApartmentOutlined />
                <b>还没有部门</b>
                <span>先创建一级部门，再把终端指派进来。</span>
                {canUpdate ? (
                  <Button
                    type="primary"
                    size="small"
                    onClick={() => openCreate(null)}
                  >
                    创建一级部门
                  </Button>
                ) : null}
              </div>
            ) : null}
            {!error && departments.length > 0 ? (
              treeData.length > 0 ? (
                <Tree
                  blockNode
                  showLine={false}
                  treeData={treeData}
                  selectedKeys={
                    selectedUnassigned || !selectedId ? [] : [selectedId]
                  }
                  expandedKeys={effectiveExpanded}
                  onExpand={(keys) => setExpandedKeys(keys.map(String))}
                  onSelect={(keys) => {
                    const key = keys[0];
                    if (key) selectDepartment(String(key));
                  }}
                />
              ) : (
                <div className="directory-empty">
                  <SearchOutlined />
                  <b>没有匹配的部门</b>
                  <span>换个关键词试试，或清除搜索。</span>
                  <Button size="small" onClick={() => setSearch('')}>
                    清除搜索
                  </Button>
                </div>
              )
            ) : null}
          </div>
          {!error ? (
            <div className="directory-tree-foot">
              <Button
                type="text"
                block
                className={`directory-unassigned ${
                  selectedUnassigned ? 'is-active' : ''
                }`}
                icon={<WarningOutlined />}
                onClick={() => {
                  setSelectedUnassigned(true);
                  setSelectedId(null);
                }}
              >
                <span className="directory-unassigned-name">未归属终端</span>
                <Tag color={unassignedCount > 0 ? 'orange' : 'default'}>
                  {unassignedCount}
                </Tag>
              </Button>
            </div>
          ) : null}
        </aside>

        <section className="directory-detail-panel">
          {error ? (
            <div className="directory-empty directory-detail-empty">
              <WarningOutlined />
              <b>组织目录加载失败</b>
              <span>部门树与统计都不可用；请重试，不能把失败展示成空目录。</span>
              <Button size="small" onClick={() => void loadDepartments()}>
                重试
              </Button>
            </div>
          ) : loading && departments.length === 0 ? (
            <div className="directory-detail-loading">
              <Spin />
            </div>
          ) : selectedUnassigned ? (
            <UnassignedView
              departments={departments}
              unassignedCount={unassignedCount}
              canUpdate={canUpdate}
              onChanged={() => void loadDepartments()}
            />
          ) : departments.length === 0 ? (
            <div className="directory-empty directory-detail-empty">
              <ApartmentOutlined />
              <b>还没有部门</b>
              <span>
                创建一级部门后，可以继续添加子部门，并在终端列表里指派归属。
              </span>
            </div>
          ) : selectedDept ? (
            <>
              <div className="directory-detail-head">
                <Breadcrumb items={crumbItems} />
                <div className="directory-detail-title-row">
                  <div className="directory-detail-title">
                    <ApartmentOutlined />
                    <h2>{selectedDept.name}</h2>
                  </div>
                  {canUpdate ? (
                    <Space wrap>
                      <Button
                        size="small"
                        icon={<PlusOutlined />}
                        onClick={() => openCreate(selectedDept.id)}
                      >
                        添加子部门
                      </Button>
                      <Button size="small" onClick={openRename}>
                        重命名
                      </Button>
                      <Button size="small" onClick={openMove}>
                        移动
                      </Button>
                      <Button
                        size="small"
                        danger
                        onClick={() => setDeleteTarget(selectedDept)}
                      >
                        删除
                      </Button>
                    </Space>
                  ) : null}
                </div>
              </div>
              <div className="directory-stats">
                <div className="directory-stat">
                  <span>直接归属终端</span>
                  <b>{selectedDept.direct_endpoint_count}</b>
                </div>
                <div className="directory-stat">
                  <span>含子部门终端</span>
                  <b>{selectedDept.total_endpoint_count}</b>
                </div>
                <div className="directory-stat">
                  <span>子部门</span>
                  <b>{children.length}</b>
                </div>
              </div>
              <Tabs
                className="directory-tabs"
                items={[
                  {
                    key: 'endpoints',
                    label: `直接归属终端 (${selectedDept.direct_endpoint_count})`,
                    children: (
                      <DirectEndpointsSection
                        department={selectedDept}
                        canUpdate={canUpdate}
                        onChanged={() => void loadDepartments()}
                      />
                    ),
                  },
                  {
                    key: 'children',
                    label: `子部门 (${children.length})`,
                    children: (
                      <Table<Department>
                        rowKey="id"
                        size="small"
                        pagination={false}
                        dataSource={children}
                        locale={{ emptyText: '还没有子部门' }}
                        columns={[
                          {
                            title: '子部门',
                            dataIndex: 'name',
                            render: (_: unknown, row: Department) =>
                              row.name,
                          },
                          {
                            title: '含子部门终端',
                            width: 140,
                            render: (_: unknown, row: Department) =>
                              `${row.total_endpoint_count} 台`,
                          },
                          {
                            title: '直接归属',
                            width: 120,
                            render: (_: unknown, row: Department) =>
                              `${row.direct_endpoint_count} 台`,
                          },
                          {
                            title: '操作',
                            width: 90,
                            render: (_: unknown, row: Department) => (
                              <Button
                                type="link"
                                size="small"
                                onClick={() => selectDepartment(row.id)}
                              >
                                进入
                              </Button>
                            ),
                          },
                        ]}
                      />
                    ),
                  },
                ]}
              />
            </>
          ) : (
            <div className="directory-empty directory-detail-empty">
              <ApartmentOutlined />
              <b>选择一个部门</b>
              <span>从左侧部门树选择一个部门，查看它的终端、子部门与统计。</span>
            </div>
          )}
        </section>
      </div>

      <DepartmentFormModal
        open={formState !== null}
        mode={formState?.mode ?? 'create'}
        departments={departments}
        current={formState?.current ?? null}
        defaultParentId={formState?.parentId ?? null}
        onClose={() => setFormState(null)}
        onSaved={(saved) => void handleSaved(saved)}
      />
      <DeleteDepartmentModal
        open={deleteTarget !== null}
        department={deleteTarget}
        childrenCount={children.length}
        directCount={deleteTarget?.direct_endpoint_count ?? 0}
        onClose={() => setDeleteTarget(null)}
        onDeleted={(deleted) => void handleDeleted(deleted)}
      />
    </>
  );
}
