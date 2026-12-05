import {
  ApartmentOutlined,
  EllipsisOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { getIntl, useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App,
  Breadcrumb,
  Button,
  Descriptions,
  Dropdown,
  Empty,
  Form,
  Input,
  Modal,
  Radio,
  Segmented,
  Space,
  Spin,
  Table,
  Tabs,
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
} from '@/services/axivow/departments';
import {
  type EndpointDepartmentRef,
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

const statusLabels: Record<string, { id: string; defaultMessage: string }> = {
  online: { id: 'pages.directory.status.online', defaultMessage: '在线' },
  offline: { id: 'pages.directory.status.offline', defaultMessage: '离线' },
  revoked: { id: 'pages.directory.status.revoked', defaultMessage: '已撤销' },
  uninstalling: {
    id: 'pages.directory.status.uninstalling',
    defaultMessage: '卸载中',
  },
  upgrading: {
    id: 'pages.directory.status.upgrading',
    defaultMessage: '升级中',
  },
  upgrade_failed: {
    id: 'pages.directory.status.upgradeFailed',
    defaultMessage: '升级失败',
  },
  rollback: {
    id: 'pages.directory.status.rollback',
    defaultMessage: '回滚中',
  },
};

const osLabels: Record<string, string> = {
  darwin: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

function statusLabel(status: string) {
  const descriptor = statusLabels[status];
  return descriptor ? getIntl().formatMessage(descriptor) : status;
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

function departmentRefLabel(
  department: EndpointDepartmentRef | null | undefined,
) {
  if (!department) {
    return getIntl().formatMessage({
      id: 'pages.directory.department.unassigned',
      defaultMessage: '未归属',
    });
  }
  const path = department.path ?? [];
  return path.length
    ? path.map((node) => node.name).join(' / ')
    : department.name;
}

function toTreeData(
  nodes: ReturnType<typeof buildTree>,
  visible: Set<string> | null,
  query: string,
  onAddChild: ((departmentId: string) => void) | null,
): TreeDataNode[] {
  const intl = getIntl();
  return filterTree(nodes, visible).map((node) => ({
    key: node.id,
    title: (
      <span className="directory-tree-node">
        <span className="directory-tree-name">
          {highlight(node.name, query)}
        </span>
        <span className="directory-tree-count">
          {intl.formatMessage(
            {
              id: 'pages.directory.tree.count',
              defaultMessage: '含下级 {count} 台',
            },
            { count: node.total_endpoint_count },
          )}
        </span>
        {onAddChild ? (
          <Button
            type="text"
            size="small"
            className="directory-tree-add"
            icon={<PlusOutlined />}
            aria-label={intl.formatMessage(
              {
                id: 'pages.directory.tree.addChildAria',
                defaultMessage: '在「{name}」下添加子部门',
              },
              { name: node.name },
            )}
            title={intl.formatMessage({
              id: 'pages.directory.tree.addChild',
              defaultMessage: '添加子部门',
            })}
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
  const intl = useIntl();
  if (!endpoint.owner?.name) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.directory.owner.notRegistered',
          defaultMessage: '未登记',
        })}
      </Typography.Text>
    );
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

function DepartmentText({
  department,
  onLocate,
}: {
  department: EndpointDepartmentRef | null | undefined;
  onLocate?: (departmentId: string) => void;
}) {
  if (!department) {
    return (
      <Typography.Text type="secondary">
        {getIntl().formatMessage({
          id: 'pages.directory.department.unassigned',
          defaultMessage: '未归属',
        })}
      </Typography.Text>
    );
  }
  const label = departmentRefLabel(department);
  if (!onLocate) return <span>{label}</span>;
  return (
    <Button
      type="link"
      size="small"
      className="directory-dept-link"
      onClick={() => onLocate(department.id)}
    >
      {label}
    </Button>
  );
}

function Pager({ list }: { list: PagedListState<EndpointRow> }) {
  return (
    <PagedFooter list={list} pageSize={PAGE_SIZE} style={{ marginTop: 12 }} />
  );
}

function endpointColumns(options: {
  intl: ReturnType<typeof useIntl>;
  canUpdate: boolean;
  showDepartment: boolean;
  onLocate?: (departmentId: string) => void;
  onAdjust: (endpoint: EndpointRow) => void;
}): TableColumnsType<EndpointRow> {
  const { intl, canUpdate, showDepartment, onLocate, onAdjust } = options;
  const columns: TableColumnsType<EndpointRow> = [
    {
      title: intl.formatMessage({
        id: 'pages.directory.column.hostname',
        defaultMessage: '终端',
      }),
      dataIndex: 'hostname',
      width: 170,
      ellipsis: true,
    },
    {
      title: intl.formatMessage({
        id: 'pages.directory.column.owner',
        defaultMessage: '用户名',
      }),
      width: 150,
      render: (_: unknown, row: EndpointRow) => <OwnerText endpoint={row} />,
    },
  ];
  if (showDepartment) {
    columns.push({
      title: intl.formatMessage({
        id: 'pages.directory.column.department',
        defaultMessage: '归属部门',
      }),
      width: 200,
      ellipsis: true,
      render: (_: unknown, row: EndpointRow) => (
        <DepartmentText department={row.department} onLocate={onLocate} />
      ),
    });
  }
  columns.push(
    {
      title: intl.formatMessage({
        id: 'pages.directory.column.os',
        defaultMessage: '系统',
      }),
      width: 130,
      render: (_: unknown, row: EndpointRow) =>
        `${osLabels[row.os] ?? row.os} ${row.architecture}`,
    },
    {
      title: intl.formatMessage({
        id: 'pages.directory.column.status',
        defaultMessage: '在线状态',
      }),
      width: 100,
      render: (_: unknown, row: EndpointRow) => statusLabel(row.status),
    },
    {
      title: intl.formatMessage({
        id: 'pages.directory.column.agentVersion',
        defaultMessage: 'Agent 版本',
      }),
      width: 110,
      render: (_: unknown, row: EndpointRow) =>
        row.agent_version ? `v${row.agent_version}` : '—',
    },
  );
  if (canUpdate) {
    columns.push({
      title: intl.formatMessage({
        id: 'pages.directory.column.actions',
        defaultMessage: '操作',
      }),
      width: 100,
      render: (_: unknown, row: EndpointRow) => (
        <Button type="link" size="small" onClick={() => onAdjust(row)}>
          {intl.formatMessage({
            id: 'pages.directory.action.adjust',
            defaultMessage: '调整归属',
          })}
        </Button>
      ),
    });
  }
  return columns;
}

type AssignState = {
  ids: string[];
  current?: EndpointDepartmentRef | null;
};

function EndpointTable({
  list,
  canUpdate,
  showDepartment,
  onLocate,
  onAdjust,
  emptyText,
  selectedIds,
  onSelectionChange,
}: {
  list: PagedListState<EndpointRow>;
  canUpdate: boolean;
  showDepartment: boolean;
  onLocate?: (departmentId: string) => void;
  onAdjust: (endpoint: EndpointRow) => void;
  emptyText: string;
  selectedIds: string[];
  onSelectionChange: (ids: string[]) => void;
}) {
  const intl = useIntl();
  const columns = endpointColumns({
    intl,
    canUpdate,
    showDepartment,
    onLocate,
    onAdjust,
  });

  return (
    <>
      {list.error ? (
        <Alert
          type="warning"
          showIcon
          className="directory-alert"
          title={intl.formatMessage({
            id: 'pages.directory.endpoints.loadFailed',
            defaultMessage: '终端加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.directory.endpoints.loadFailedDesc',
              defaultMessage: '{error}。当前表格不完整，不代表没有终端。',
            },
            { error: list.error },
          )}
          action={
            <Button size="small" onClick={list.reload}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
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
        rowSelection={
          canUpdate
            ? {
                selectedRowKeys: selectedIds,
                preserveSelectedRowKeys: true,
                onChange: (keys) => onSelectionChange(keys.map(String)),
              }
            : undefined
        }
        locale={{
          emptyText: list.error ? (
            intl.formatMessage({
              id: 'pages.directory.endpoints.dataNotLoaded',
              defaultMessage: '终端数据未加载',
            })
          ) : list.loading ? (
            intl.formatMessage({
              id: 'common.status.loading',
              defaultMessage: '加载中',
            })
          ) : (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={emptyText}
            />
          ),
        }}
        scroll={{ x: 900 }}
      />
      <Pager list={list} />
    </>
  );
}

type EndpointScope = 'descendants' | 'direct';

function DepartmentEndpointsSection({
  department,
  departments,
  canUpdate,
  onChanged,
  onLocate,
}: {
  department: Department;
  departments: Department[];
  canUpdate: boolean;
  onChanged: () => void;
  onLocate: (departmentId: string) => void;
}) {
  const intl = useIntl();
  const [scope, setScope] = useState<EndpointScope>('descendants');
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [assign, setAssign] = useState<AssignState | null>(null);

  const list = usePagedList<EndpointRow>({
    key: `${department.id}:${scope}`,
    fetcher: (cursor) =>
      listEndpointsPage({
        cursor,
        limit: PAGE_SIZE,
        department_id: department.id,
        include_descendants: scope === 'descendants',
      }),
  });

  const changeScope = (value: string | number) => {
    setScope(value as EndpointScope);
    setSelectedIds([]);
  };

  const emptyText =
    scope === 'descendants'
      ? intl.formatMessage({
          id: 'pages.directory.endpoints.emptyTotal',
          defaultMessage: '该部门及其子部门都没有终端',
        })
      : intl.formatMessage({
          id: 'pages.directory.endpoints.empty',
          defaultMessage: '该部门没有直接归属的终端',
        });

  return (
    <div>
      <div className="directory-endpoint-toolbar">
        <Segmented
          size="small"
          value={scope}
          onChange={changeScope}
          options={[
            {
              value: 'descendants',
              label: intl.formatMessage(
                {
                  id: 'pages.directory.scope.descendants',
                  defaultMessage: '含下级 {count}',
                },
                { count: department.total_endpoint_count },
              ),
            },
            {
              value: 'direct',
              label: intl.formatMessage(
                {
                  id: 'pages.directory.scope.direct',
                  defaultMessage: '仅本部门 {count}',
                },
                { count: department.direct_endpoint_count },
              ),
            },
          ]}
        />
        {selectedIds.length > 0 ? (
          <Space size={8}>
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.directory.batch.selected',
                  defaultMessage: '已选 {count} 台',
                },
                { count: selectedIds.length },
              )}
            </Typography.Text>
            <Button
              size="small"
              type="primary"
              onClick={() => setAssign({ ids: selectedIds })}
            >
              {intl.formatMessage({
                id: 'pages.directory.batch.adjust',
                defaultMessage: '调整归属',
              })}
            </Button>
          </Space>
        ) : null}
      </div>
      <EndpointTable
        list={list}
        canUpdate={canUpdate}
        showDepartment
        onLocate={onLocate}
        onAdjust={(endpoint) =>
          setAssign({
            ids: [endpoint.id],
            current: endpoint.department ?? null,
          })
        }
        emptyText={emptyText}
        selectedIds={selectedIds}
        onSelectionChange={setSelectedIds}
      />
      <AssignDepartmentModal
        open={assign !== null}
        endpointIds={assign?.ids ?? []}
        currentDepartment={assign?.current}
        departments={departments}
        onClose={() => setAssign(null)}
        onAssigned={() => {
          list.reload();
          onChanged();
        }}
      />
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
  const intl = useIntl();
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [assign, setAssign] = useState<AssignState | null>(null);
  const list = usePagedList<EndpointRow>({
    key: 'unassigned',
    fetcher: (cursor) =>
      listEndpointsPage({ cursor, limit: PAGE_SIZE, unassigned: true }),
  });

  return (
    <div>
      <div className="directory-detail-head">
        <Breadcrumb
          items={[
            {
              title: intl.formatMessage({
                id: 'pages.directory.title',
                defaultMessage: '组织目录',
              }),
            },
            {
              title: intl.formatMessage({
                id: 'pages.directory.unassigned.title',
                defaultMessage: '未归属终端',
              }),
            },
          ]}
        />
        <div className="directory-detail-title-row">
          <div className="directory-detail-title">
            <WarningOutlined />
            <h2>
              {intl.formatMessage({
                id: 'pages.directory.unassigned.title',
                defaultMessage: '未归属终端',
              })}
            </h2>
          </div>
          {selectedIds.length > 0 ? (
            <Space size={8}>
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.directory.batch.selected',
                    defaultMessage: '已选 {count} 台',
                  },
                  { count: selectedIds.length },
                )}
              </Typography.Text>
              <Button
                size="small"
                type="primary"
                onClick={() => setAssign({ ids: selectedIds })}
              >
                {intl.formatMessage({
                  id: 'pages.directory.batch.adjust',
                  defaultMessage: '调整归属',
                })}
              </Button>
            </Space>
          ) : null}
        </div>
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.directory.unassigned.countLine',
              defaultMessage: '共 {count} 台未归属终端',
            },
            { count: unassignedCount },
          )}
          {intl.formatMessage({
            id: 'pages.directory.unassigned.hint',
            defaultMessage:
              '。未归属终端不出现在部门视图中，指派后即可按部门筛选。',
          })}
        </Typography.Text>
      </div>
      <div className="directory-detail-body">
        <EndpointTable
          list={list}
          canUpdate={canUpdate}
          showDepartment={false}
          onAdjust={(endpoint) =>
            setAssign({ ids: [endpoint.id], current: null })
          }
          emptyText={intl.formatMessage({
            id: 'pages.directory.unassigned.empty',
            defaultMessage: '全部终端都已归属',
          })}
          selectedIds={selectedIds}
          onSelectionChange={setSelectedIds}
        />
      </div>
      <AssignDepartmentModal
        open={assign !== null}
        endpointIds={assign?.ids ?? []}
        currentDepartment={assign?.current}
        departments={departments}
        onClose={() => setAssign(null)}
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
  const intl = useIntl();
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
      ? intl.formatMessage({
          id: 'pages.directory.form.createTitle',
          defaultMessage: '新建部门',
        })
      : mode === 'rename'
        ? intl.formatMessage({
            id: 'pages.directory.form.renameTitle',
            defaultMessage: '重命名部门',
          })
        : intl.formatMessage({
            id: 'pages.directory.form.moveTitle',
            defaultMessage: '移动部门',
          });
  const okText =
    mode === 'create'
      ? intl.formatMessage({
          id: 'pages.directory.form.createOk',
          defaultMessage: '创建部门',
        })
      : mode === 'rename'
        ? intl.formatMessage({
            id: 'common.action.save',
            defaultMessage: '保存',
          })
        : intl.formatMessage({
            id: 'pages.directory.form.moveOk',
            defaultMessage: '确认移动',
          });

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
      ? name ||
        intl.formatMessage({
          id: 'pages.directory.form.newDepartment',
          defaultMessage: '新部门',
        })
      : mode === 'rename'
        ? name ||
          current?.name ||
          intl.formatMessage({
            id: 'pages.directory.form.department',
            defaultMessage: '部门',
          })
        : current?.name ||
          intl.formatMessage({
            id: 'pages.directory.form.department',
            defaultMessage: '部门',
          });
  const preview = parent
    ? `${pathLabel(parent)} / ${previewName}`
    : previewName;
  const moveTarget =
    mode === 'move' && !parent
      ? intl.formatMessage(
          {
            id: 'pages.directory.form.rootPreview',
            defaultMessage: '{name}（一级部门）',
          },
          { name: previewName },
        )
      : preview;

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
        message.success(
          intl.formatMessage(
            {
              id: 'pages.directory.form.created',
              defaultMessage: '已创建部门「{path}」',
            },
            { path: pathLabel(created) },
          ),
        );
        onSaved(created);
      } else if (mode === 'rename' && current) {
        const updated = await updateDepartment(current.id, {
          name: (name ?? '').trim(),
        });
        message.success(
          intl.formatMessage({
            id: 'pages.directory.form.renamed',
            defaultMessage: '部门名称已更新',
          }),
        );
        onSaved(updated);
      } else if (mode === 'move' && current) {
        const updated = await updateDepartment(current.id, {
          parent_id: parentId ?? null,
        });
        message.success(
          intl.formatMessage({
            id: 'pages.directory.form.moved',
            defaultMessage: '部门已移动；终端随部门移动，策略与发布引用不变',
          }),
        );
        onSaved(updated);
      }
    } catch (caught) {
      setError(
        apiErrorMessage(
          caught,
          intl.formatMessage({
            id: 'pages.directory.form.saveFailed',
            defaultMessage: '保存部门失败',
          }),
        ),
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      title={title}
      okText={okText}
      cancelText={intl.formatMessage({
        id: 'common.action.cancel',
        defaultMessage: '取消',
      })}
      confirmLoading={submitting}
      destroyOnHidden
      onCancel={() => {
        if (!submitting) onClose();
      }}
      onOk={() => void form.submit()}
    >
      {mode === 'move' && current ? (
        <Descriptions
          size="small"
          column={1}
          style={{ marginBottom: 16 }}
          items={[
            {
              key: 'origin',
              label: intl.formatMessage({
                id: 'pages.directory.move.origin',
                defaultMessage: '原路径',
              }),
              children: pathLabel(current),
            },
            {
              key: 'target',
              label: intl.formatMessage({
                id: 'pages.directory.move.target',
                defaultMessage: '目标路径',
              }),
              children: moveTarget,
            },
          ]}
        />
      ) : null}
      {error ? (
        <Alert
          type="error"
          showIcon
          className="directory-alert"
          title={intl.formatMessage({
            id: 'pages.directory.form.saveFailedTitle',
            defaultMessage: '保存失败',
          })}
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
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.directory.form.parentLabel',
              defaultMessage: '上级部门',
            })}
            name="parent_id"
            extra={
              mode === 'move'
                ? intl.formatMessage({
                    id: 'pages.directory.form.moveHint',
                    defaultMessage:
                      '部门内终端会随部门移动；策略、发布计划和注册码引用不变。',
                  })
                : undefined
            }
          >
            <TreeSelect
              aria-label={intl.formatMessage({
                id: 'pages.directory.form.parentLabel',
                defaultMessage: '上级部门',
              })}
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
                mode === 'create'
                  ? intl.formatMessage({
                      id: 'pages.directory.form.rootPlaceholder',
                      defaultMessage: '无（一级部门）',
                    })
                  : intl.formatMessage({
                      id: 'pages.directory.form.moveToRootPlaceholder',
                      defaultMessage: '移到一级部门',
                    })
              }
            />
          </Form.Item>
        ) : null}
        {mode !== 'move' ? (
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.directory.form.nameLabel',
              defaultMessage: '部门名称',
            })}
            name="name"
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.directory.form.nameRequired',
                  defaultMessage: '请输入部门名称',
                }),
              },
              {
                max: 64,
                message: intl.formatMessage({
                  id: 'pages.directory.form.nameTooLong',
                  defaultMessage: '名称不能超过 64 个字符',
                }),
              },
            ]}
          >
            <Input
              aria-label={intl.formatMessage({
                id: 'pages.directory.form.nameLabel',
                defaultMessage: '部门名称',
              })}
              placeholder={intl.formatMessage({
                id: 'pages.directory.form.namePlaceholder',
                defaultMessage: '例如：平台组',
              })}
              maxLength={64}
              autoComplete="off"
            />
          </Form.Item>
        ) : null}
        {mode !== 'move' ? (
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.directory.form.pathPreview',
              defaultMessage: '路径预览',
            })}
          >
            <div className="directory-path-preview">{preview}</div>
          </Form.Item>
        ) : null}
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
  const intl = useIntl();
  const { message } = App.useApp();
  const [strategy, setStrategy] =
    useState<DepartmentDeleteStrategy>('unassign');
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
      message.success(
        intl.formatMessage(
          {
            id: 'pages.directory.delete.deleted',
            defaultMessage: '已删除部门「{path}」',
          },
          { path: pathLabel(department) },
        ),
      );
      onDeleted(department);
    } catch (caught) {
      setError(
        apiErrorMessage(
          caught,
          intl.formatMessage({
            id: 'pages.directory.delete.deleteFailed',
            defaultMessage: '删除部门失败',
          }),
        ),
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      title={
        blocked
          ? intl.formatMessage({
              id: 'pages.directory.delete.blockedTitle',
              defaultMessage: '不能删除部门',
            })
          : intl.formatMessage({
              id: 'pages.directory.delete.title',
              defaultMessage: '删除部门',
            })
      }
      okText={
        blocked
          ? intl.formatMessage({
              id: 'pages.directory.delete.blockedOk',
              defaultMessage: '无法删除',
            })
          : intl.formatMessage({
              id: 'pages.directory.delete.ok',
              defaultMessage: '删除部门',
            })
      }
      cancelText={intl.formatMessage({
        id: 'common.action.cancel',
        defaultMessage: '取消',
      })}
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
          {intl.formatMessage(
            {
              id: 'pages.directory.delete.path',
              defaultMessage: '部门路径：{path}',
            },
            { path: pathLabel(department) },
          )}
        </Typography.Paragraph>
      ) : null}
      {blocked ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage(
            {
              id: 'pages.directory.delete.hasChildren',
              defaultMessage: '该部门还有 {count} 个子部门',
            },
            { count: childrenCount },
          )}
          description={intl.formatMessage({
            id: 'pages.directory.delete.hasChildrenDesc',
            defaultMessage: '请先移动或删除子部门，再删除当前部门。',
          })}
        />
      ) : (
        <>
          <Typography.Paragraph>
            {intl.formatMessage({
              id: 'pages.directory.delete.irreversible',
              defaultMessage: '删除后不可恢复。',
            })}
            {directCount > 0
              ? intl.formatMessage(
                  {
                    id: 'pages.directory.delete.directEndpoints',
                    defaultMessage:
                      '当前有 {count} 台终端直接归属该部门，请选择处理方式。',
                  },
                  { count: directCount },
                )
              : intl.formatMessage({
                  id: 'pages.directory.delete.noDirectEndpoints',
                  defaultMessage: '当前部门没有直接归属的终端。',
                })}
          </Typography.Paragraph>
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
          style={{ marginTop: 12 }}
          title={intl.formatMessage({
            id: 'pages.directory.delete.failedTitle',
            defaultMessage: '删除失败',
          })}
          description={error}
        />
      ) : null}
    </Modal>
  );
}

export default function DirectoryPage() {
  const intl = useIntl();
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
      setError(
        apiErrorMessage(
          caught,
          intl.formatMessage({
            id: 'pages.directory.error.treeLoad',
            defaultMessage: '部门树加载失败',
          }),
        ),
      );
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
  const effectiveExpanded =
    search.trim() && visible ? [...visible] : expandedKeys;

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
  const openMove = () => setFormState({ mode: 'move', current: selectedDept });

  const assignedCount = departments.reduce(
    (total, item) => total + item.direct_endpoint_count,
    0,
  );

  const crumbItems = selectedDept
    ? (selectedDept.path?.length
        ? selectedDept.path
        : departmentPath(departments, selectedDept.id).map((item) => ({
            id: item.id,
            name: item.name,
          }))
      ).map((node) => ({
        title:
          node.id === selectedDept.id ? (
            node.name
          ) : (
            <Button
              type="link"
              size="small"
              className="directory-crumb-link"
              onClick={() => selectDepartment(node.id)}
            >
              {node.name}
            </Button>
          ),
      }))
    : [];

  const moreMenu = selectedDept
    ? {
        items: [
          {
            key: 'rename',
            label: intl.formatMessage({
              id: 'pages.directory.action.rename',
              defaultMessage: '重命名',
            }),
            onClick: openRename,
          },
          {
            key: 'move',
            label: intl.formatMessage({
              id: 'pages.directory.action.move',
              defaultMessage: '移动',
            }),
            onClick: openMove,
          },
          { type: 'divider' as const },
          {
            key: 'delete',
            danger: true,
            label: intl.formatMessage({
              id: 'common.action.delete',
              defaultMessage: '删除',
            }),
            onClick: () => setDeleteTarget(selectedDept),
          },
        ],
      }
    : { items: [] };

  return (
    <>
      <PageHeading
        icon={<ApartmentOutlined />}
        title={intl.formatMessage({
          id: 'pages.directory.title',
          defaultMessage: '组织目录',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.directory.subtitle',
          defaultMessage:
            '维护企业部门树，并把终端归属到部门；归属只用于组织治理与筛选，不改变权限。',
        })}
        actions={
          canUpdate ? (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => openCreate(null)}
            >
              {intl.formatMessage({
                id: 'pages.directory.action.createRoot',
                defaultMessage: '新建一级部门',
              })}
            </Button>
          ) : null
        }
      />

      {!error && !(loading && departments.length === 0) ? (
        <Typography.Text type="secondary" className="directory-summary-line">
          {intl.formatMessage(
            {
              id: 'pages.directory.summary.line',
              defaultMessage:
                '{departments} 个部门 · {assigned} 台已归属终端 · {unassigned} 台未归属终端',
            },
            {
              departments: departments.length,
              assigned: assignedCount,
              unassigned: unassignedCount,
            },
          )}
        </Typography.Text>
      ) : null}

      {error ? (
        <Alert
          type="error"
          showIcon
          className="directory-alert"
          title={intl.formatMessage({
            id: 'pages.directory.error.treeLoad',
            defaultMessage: '部门树加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.directory.error.treeLoadDesc',
              defaultMessage:
                '{error}。无法确认当前是否有部门，不能把失败展示成空目录。',
            },
            { error },
          )}
          action={
            <Button size="small" onClick={() => void loadDepartments()}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      <div className="directory-shell">
        <aside className="directory-tree-panel">
          <div className="directory-tree-toolbar">
            <Input.Search
              aria-label={intl.formatMessage({
                id: 'pages.directory.tree.searchAria',
                defaultMessage: '搜索部门',
              })}
              placeholder={intl.formatMessage({
                id: 'pages.directory.tree.searchAria',
                defaultMessage: '搜索部门',
              })}
              allowClear
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
            <Button
              aria-label={intl.formatMessage({
                id: 'pages.directory.tree.refreshAria',
                defaultMessage: '刷新部门树',
              })}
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
                <b>
                  {intl.formatMessage({
                    id: 'pages.directory.empty.noDepartments',
                    defaultMessage: '还没有部门',
                  })}
                </b>
                <span>
                  {intl.formatMessage({
                    id: 'pages.directory.empty.noDepartmentsHint',
                    defaultMessage: '先创建一级部门，再把终端指派进来。',
                  })}
                </span>
                {canUpdate ? (
                  <Button
                    type="primary"
                    size="small"
                    onClick={() => openCreate(null)}
                  >
                    {intl.formatMessage({
                      id: 'pages.directory.action.createFirstRoot',
                      defaultMessage: '创建一级部门',
                    })}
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
                  <b>
                    {intl.formatMessage({
                      id: 'pages.directory.tree.noMatch',
                      defaultMessage: '没有匹配的部门',
                    })}
                  </b>
                  <span>
                    {intl.formatMessage({
                      id: 'pages.directory.tree.noMatchHint',
                      defaultMessage: '换个关键词试试，或清除搜索。',
                    })}
                  </span>
                  <Button size="small" onClick={() => setSearch('')}>
                    {intl.formatMessage({
                      id: 'pages.directory.tree.clearSearch',
                      defaultMessage: '清除搜索',
                    })}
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
                onClick={() => {
                  setSelectedUnassigned(true);
                  setSelectedId(null);
                }}
              >
                <span className="directory-unassigned-name">
                  {intl.formatMessage({
                    id: 'pages.directory.unassigned.title',
                    defaultMessage: '未归属终端',
                  })}
                </span>
                <span className="directory-unassigned-count">
                  {intl.formatMessage(
                    {
                      id: 'pages.rollouts.count.endpoints',
                      defaultMessage: '{count} 台',
                    },
                    { count: unassignedCount },
                  )}
                </span>
              </Button>
            </div>
          ) : null}
        </aside>

        <section className="directory-detail-panel">
          {error ? (
            <div className="directory-empty directory-detail-empty">
              <WarningOutlined />
              <b>
                {intl.formatMessage({
                  id: 'pages.directory.error.detailLoadFailed',
                  defaultMessage: '组织目录加载失败',
                })}
              </b>
              <span>
                {intl.formatMessage({
                  id: 'pages.directory.error.detailLoadFailedHint',
                  defaultMessage:
                    '部门树与统计都不可用；请重试，不能把失败展示成空目录。',
                })}
              </span>
              <Button size="small" onClick={() => void loadDepartments()}>
                {intl.formatMessage({
                  id: 'common.action.retry',
                  defaultMessage: '重试',
                })}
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
              <b>
                {intl.formatMessage({
                  id: 'pages.directory.empty.noDepartments',
                  defaultMessage: '还没有部门',
                })}
              </b>
              <span>
                {intl.formatMessage({
                  id: 'pages.directory.empty.noDepartmentsDetailHint',
                  defaultMessage:
                    '创建一级部门后，可以继续添加子部门，并在终端列表里指派归属。',
                })}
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
                    <Space wrap size={8}>
                      <Button
                        size="small"
                        icon={<PlusOutlined />}
                        onClick={() => openCreate(selectedDept.id)}
                      >
                        {intl.formatMessage({
                          id: 'pages.directory.action.addChild',
                          defaultMessage: '添加子部门',
                        })}
                      </Button>
                      <Dropdown trigger={['click']} menu={moreMenu}>
                        <Button
                          size="small"
                          icon={<EllipsisOutlined />}
                          aria-label={intl.formatMessage({
                            id: 'pages.directory.action.more',
                            defaultMessage: '更多操作',
                          })}
                        />
                      </Dropdown>
                    </Space>
                  ) : null}
                </div>
              </div>
              <div className="directory-stats">
                <div className="directory-stat">
                  <span>
                    {intl.formatMessage({
                      id: 'pages.directory.stat.directEndpoints',
                      defaultMessage: '直接归属终端',
                    })}
                  </span>
                  <b>{selectedDept.direct_endpoint_count}</b>
                </div>
                <div className="directory-stat">
                  <span>
                    {intl.formatMessage({
                      id: 'pages.directory.stat.totalEndpoints',
                      defaultMessage: '含下级终端',
                    })}
                  </span>
                  <b>{selectedDept.total_endpoint_count}</b>
                </div>
                <div className="directory-stat">
                  <span>
                    {intl.formatMessage({
                      id: 'pages.directory.stat.children',
                      defaultMessage: '子部门',
                    })}
                  </span>
                  <b>{children.length}</b>
                </div>
              </div>
              <Tabs
                className="directory-tabs"
                items={[
                  {
                    key: 'endpoints',
                    label: intl.formatMessage({
                      id: 'pages.directory.tabs.endpoints',
                      defaultMessage: '终端',
                    }),
                    children: (
                      <DepartmentEndpointsSection
                        key={selectedDept.id}
                        department={selectedDept}
                        departments={departments}
                        canUpdate={canUpdate}
                        onChanged={() => void loadDepartments()}
                        onLocate={selectDepartment}
                      />
                    ),
                  },
                  {
                    key: 'children',
                    label: intl.formatMessage({
                      id: 'pages.directory.tabs.children',
                      defaultMessage: '子部门',
                    }),
                    children: (
                      <Table<Department>
                        rowKey="id"
                        size="small"
                        pagination={false}
                        dataSource={children}
                        locale={{
                          emptyText: (
                            <Empty
                              image={Empty.PRESENTED_IMAGE_SIMPLE}
                              description={intl.formatMessage({
                                id: 'pages.directory.children.empty',
                                defaultMessage: '还没有子部门',
                              })}
                            />
                          ),
                        }}
                        columns={[
                          {
                            title: intl.formatMessage({
                              id: 'pages.directory.children.columnName',
                              defaultMessage: '子部门',
                            }),
                            dataIndex: 'name',
                            render: (_: unknown, row: Department) => (
                              <Button
                                type="link"
                                size="small"
                                className="directory-dept-link"
                                onClick={() => selectDepartment(row.id)}
                              >
                                {row.name}
                              </Button>
                            ),
                          },
                          {
                            title: intl.formatMessage({
                              id: 'pages.directory.children.total',
                              defaultMessage: '含下级终端',
                            }),
                            width: 140,
                            render: (_: unknown, row: Department) =>
                              intl.formatMessage(
                                {
                                  id: 'pages.rollouts.count.endpoints',
                                  defaultMessage: '{count} 台',
                                },
                                { count: row.total_endpoint_count },
                              ),
                          },
                          {
                            title: intl.formatMessage({
                              id: 'pages.directory.children.direct',
                              defaultMessage: '直接归属',
                            }),
                            width: 120,
                            render: (_: unknown, row: Department) =>
                              intl.formatMessage(
                                {
                                  id: 'pages.rollouts.count.endpoints',
                                  defaultMessage: '{count} 台',
                                },
                                { count: row.direct_endpoint_count },
                              ),
                          },
                          {
                            title: intl.formatMessage({
                              id: 'pages.directory.column.actions',
                              defaultMessage: '操作',
                            }),
                            width: 90,
                            render: (_: unknown, row: Department) => (
                              <Button
                                type="link"
                                size="small"
                                onClick={() => selectDepartment(row.id)}
                              >
                                {intl.formatMessage({
                                  id: 'pages.directory.children.enter',
                                  defaultMessage: '进入',
                                })}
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
              <b>
                {intl.formatMessage({
                  id: 'pages.directory.empty.selectDepartment',
                  defaultMessage: '选择一个部门',
                })}
              </b>
              <span>
                {intl.formatMessage({
                  id: 'pages.directory.empty.selectDepartmentHint',
                  defaultMessage:
                    '从左侧部门树选择一个部门，查看它的终端、子部门与统计。',
                })}
              </span>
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
