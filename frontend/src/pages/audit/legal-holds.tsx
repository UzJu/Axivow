import {
  PlusOutlined,
  ReloadOutlined,
  UnlockOutlined,
} from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  AutoComplete,
  Button,
  Empty,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Table,
  Tooltip,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useState } from 'react';
import { EndpointSelect, UserSelect } from '@/components/ResourceSelect';
import { PagedFooter } from '@/components/PagedFooter';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type {
  AuditLegalHold,
  AuditLegalHoldRequest,
  AuditLegalHoldScope,
} from '@/services/axivow/audit';
import {
  createAuditLegalHold,
  listAuditLegalHolds,
  releaseAuditLegalHold,
} from '@/services/axivow/audit';
import {
  formatDateTime,
  StatusTag,
  shortHash,
  TimeText,
} from './shared';
import './style.less';

const HOLDS_PAGE_SIZE = 20;

const scopeMeta: Record<  AuditLegalHoldScope,
  { id: string; defaultMessage: string; hintId: string; hintDefault: string }
> = {
  global: {
    id: 'pages.audit.holdScopeGlobal',
    defaultMessage: '全局',
    hintId: 'pages.audit.holdScopeGlobalHint',
    hintDefault: '组织内全部账本事件',
  },
  action: {
    id: 'pages.audit.holdScopeAction',
    defaultMessage: '按动作',
    hintId: 'pages.audit.holdScopeActionHint',
    hintDefault: '精确动作或点分前缀',
  },
  target: {
    id: 'pages.audit.holdScopeTarget',
    defaultMessage: '按目标',
    hintId: 'pages.audit.holdScopeTargetHint',
    hintDefault: '目标 ID，可限定目标类型',
  },
  range: {
    id: 'pages.audit.holdScopeRange',
    defaultMessage: '按 seq 区间',
    hintId: 'pages.audit.holdScopeRangeHint',
    hintDefault: '0 表示开区间',
  },
};

/**
 * 后端审计账本已使用的目标类型，作为输入建议；target_type 仍是自由字符串，
 * 新类型不需要改前端即可使用。
 */
const targetTypeOptions = [
  'endpoint',
  'user',
  'asset',
  'policy',
  'finding',
  'assessment',
  'runtime_alert',
  'runtime_detection_finding',
  'agent_session',
  'model_profile',
  'model_configuration',
  'organization',
].map((value) => ({ value }));

function scopeDetail(hold: AuditLegalHold) {
  const intl = getIntl();
  if (hold.scope === 'action')
    return (
      hold.action ||
      intl.formatMessage({
        id: 'pages.audit.holdActionUnspecified',
        defaultMessage: '未指定动作',
      })
    );
  if (hold.scope === 'target') {
    return (
      [hold.target_type, hold.target_id].filter(Boolean).join(' · ') ||
      intl.formatMessage({
        id: 'pages.audit.holdTargetUnspecified',
        defaultMessage: '未指定目标',
      })
    );
  }
  if (hold.scope === 'range') {
    return `seq ${hold.from_seq || '∞'} – ${hold.to_seq || '∞'}`;
  }
  return intl.formatMessage({
    id: 'pages.audit.holdScopeAllEvents',
    defaultMessage: '组织全部账本事件',
  });
}

function validity(hold: AuditLegalHold) {
  const intl = getIntl();
  if (hold.active) {
    return {
      from: intl.formatMessage(
        { id: 'pages.audit.holdFrom', defaultMessage: '自 {time}' },
        { time: formatDateTime(hold.created_at) },
      ),
      to: intl.formatMessage({
        id: 'pages.audit.holdActive',
        defaultMessage: '持续生效',
      }),
    };
  }
  return {
    from: formatDateTime(hold.created_at),
    to: intl.formatMessage(
      { id: 'pages.audit.holdTo', defaultMessage: '至 {time}' },
      { time: formatDateTime(hold.released_at) },
    ),
  };
}

/**
 * 法律保留：命中范围的账本事件不会被保留策略删除。所有操作都需要
 * audit:verify；创建必须写明原因，释放是危险操作，需要再次确认。
 */
export default function AuditLegalHoldsPanel({
  canManage,
}: {
  canManage: boolean;
}) {
  const intl = useIntl();
  const { message } = AntApp.useApp();
  const [createForm] = Form.useForm<
    AuditLegalHoldRequest & { from_seq?: number; to_seq?: number }
  >();
  const [releaseForm] = Form.useForm<{ reason: string }>();
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [releaseTarget, setReleaseTarget] = useState<AuditLegalHold>();
  const [releasing, setReleasing] = useState(false);
  const scope = Form.useWatch('scope', createForm);
  const targetType = Form.useWatch('target_type', createForm);
  const scopeLabelOf = (value: AuditLegalHoldScope) =>
    intl.formatMessage({
      id: scopeMeta[value].id,
      defaultMessage: scopeMeta[value].defaultMessage,
    });
  const scopeOptions = Object.entries(scopeMeta).map(([value, def]) => ({
    value,
    label: intl.formatMessage(
      {
        id: 'pages.audit.holdScopeOption',
        defaultMessage: '{label} · {hint}',
      },
      {
        label: intl.formatMessage({
          id: def.id,
          defaultMessage: def.defaultMessage,
        }),
        hint: intl.formatMessage({
          id: def.hintId,
          defaultMessage: def.hintDefault,
        }),
      },
    ),
  }));

  const paged = usePagedList<AuditLegalHold, { active_total?: number }>({
    key: 'legal-holds',
    enabled: canManage,
    fetcher: async (cursor) => {
      const data = await listAuditLegalHolds({
        cursor,
        limit: HOLDS_PAGE_SIZE,
      });
      return {
        items: data.items ?? [],
        next_cursor: data.next_cursor ?? null,
        total: data.total,
        meta: { active_total: data.active_total },
      };
    },
  });
  const holds = paged.items;
  const activeTotal = paged.meta?.active_total;

  const submitCreate = async (
    values: AuditLegalHoldRequest & {
      from_seq?: number;
      to_seq?: number;
    },
  ) => {
    setCreating(true);
    try {
      const payload: AuditLegalHoldRequest = {
        scope: values.scope,
        reason: values.reason.trim(),
      };
      if (values.scope === 'action') payload.action = values.action?.trim();
      if (values.scope === 'target') {
        payload.target_type = values.target_type?.trim() || undefined;
        payload.target_id = values.target_id?.trim();
      }
      if (values.scope === 'range') {
        payload.from_seq = values.from_seq ?? 0;
        payload.to_seq = values.to_seq ?? 0;
      }
      const hold = await createAuditLegalHold(payload);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.audit.holdCreated',
            defaultMessage: '已创建法律保留 {id}',
          },
          { id: shortHash(hold.id) },
        ),
      );
      setCreateOpen(false);
      createForm.resetFields();
      paged.reload();
    } catch {
      // 全局请求错误已提示。
    } finally {
      setCreating(false);
    }
  };

  const submitRelease = async () => {
    if (!releaseTarget) return;
    let values: { reason: string };
    try {
      values = await releaseForm.validateFields();
    } catch {
      return;
    }
    if (!values.reason?.trim()) return;
    setReleasing(true);
    try {
      await releaseAuditLegalHold(releaseTarget.id);
      message.success(
        intl.formatMessage({
          id: 'pages.audit.holdReleased',
          defaultMessage: '法律保留已释放',
        }),
      );
      setReleaseTarget(undefined);
      releaseForm.resetFields();
      paged.reload();
    } catch {
      // 全局请求错误已提示。
    } finally {
      setReleasing(false);
    }
  };

  const columns: ColumnsType<AuditLegalHold> = [
    {
      title: intl.formatMessage({
        id: 'pages.audit.holdScope',
        defaultMessage: '范围',
      }),
      key: 'scope',
      width: 200,
      render: (_, hold) => (
        <div className="audit-hold-scope">
          <strong>
            {scopeMeta[hold.scope] ? scopeLabelOf(hold.scope) : hold.scope}
          </strong>
          <small>{scopeDetail(hold)}</small>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.holdReason',
        defaultMessage: '原因',
      }),
      dataIndex: 'reason',
      key: 'reason',
      width: 210,
      ellipsis: true,
      render: (value: string) => (
        <Tooltip title={value}>
          <span>{value}</span>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.holdValidity',
        defaultMessage: '有效期',
      }),
      key: 'validity',
      width: 200,
      render: (_, hold) => {
        const range = validity(hold);
        return (
          <div className="audit-hold-validity">
            <span className="audit-time">{range.from}</span>
            <span className="audit-time">{range.to}</span>
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.holdStatus',
        defaultMessage: '状态',
      }),
      key: 'status',
      width: 90,
      render: (_, hold) => (
        <StatusTag
          status={hold.active ? 'success' : 'default'}
          label={
            hold.active
              ? intl.formatMessage({
                  id: 'pages.audit.holdActiveTag',
                  defaultMessage: '生效中',
                })
              : intl.formatMessage({
                  id: 'pages.audit.holdReleasedTag',
                  defaultMessage: '已释放',
                })
          }
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.holdCreatedBy',
        defaultMessage: '创建人',
      }),
      dataIndex: 'created_by',
      key: 'created_by',
      width: 100,
      render: (value?: string) => (
        <Tooltip
          title={
            value ||
            intl.formatMessage({
              id: 'pages.audit.holdCreatorUnknown',
              defaultMessage: '未上报',
            })
          }
        >
          <code className="audit-hash">{shortHash(value)}</code>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.holdCreatedAt',
        defaultMessage: '创建时间',
      }),
      dataIndex: 'created_at',
      key: 'created_at',
      width: 150,
      render: (value: string) => <TimeText value={value} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.colActions',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 90,
      render: (_, hold) =>
        hold.active && canManage ? (
          <Button
            type="link"
            size="small"
            danger
            icon={<UnlockOutlined />}
            onClick={() => {
              releaseForm.resetFields();
              setReleaseTarget(hold);
            }}
          >
            {intl.formatMessage({
              id: 'pages.audit.holdRelease',
              defaultMessage: '释放',
            })}
          </Button>
        ) : (
          <span className="audit-time">—</span>
        ),
    },
  ];

  if (!canManage) {
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'pages.audit.holdPermissionRequired',
          defaultMessage: '需要 audit:verify 权限',
        })}
        description={intl.formatMessage({
          id: 'pages.audit.holdPermissionDescription',
          defaultMessage: '法律保留的查询、创建与释放都受 audit:verify 控制。',
        })}
      />
    );
  }

  const activeCount = activeTotal ?? '—';

  return (
    <section
      className="audit-panel"
      aria-label={intl.formatMessage({
        id: 'pages.audit.holdAria',
        defaultMessage: '法律保留',
      })}
    >
      <div className="audit-panel__head">
        <div className="audit-panel__title">
          <UnlockOutlined />
          <strong>
            {intl.formatMessage({
              id: 'pages.audit.holdTitle',
              defaultMessage: '法律保留',
            })}
          </strong>
          <span className="audit-panel__hint">
            {intl.formatMessage(
              {
                id: 'pages.audit.holdHint',
                defaultMessage:
                  '命中范围的账本不会被保留策略删除；当前 {count} 条生效中。',
              },
              { count: activeCount },
            )}
          </span>
        </div>
        <div className="audit-panel__actions">
          <Button
            size="small"
            icon={<ReloadOutlined />}
            loading={paged.loading}
            onClick={() => paged.reload()}
          >
            {intl.formatMessage({
              id: 'pages.audit.refresh',
              defaultMessage: '刷新',
            })}
          </Button>
          <Button
            size="small"
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => setCreateOpen(true)}
          >
            {intl.formatMessage({
              id: 'pages.audit.holdCreate',
              defaultMessage: '创建保留',
            })}
          </Button>
        </div>
      </div>

      {paged.error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.audit.holdsLoadFailed',
            defaultMessage: '法律保留加载失败',
          })}
          description={pagedFailureNote(paged.error, paged.lastSuccessAt)}
          action={
            <Button size="small" onClick={() => paged.reload()}>
              {intl.formatMessage({
                id: 'pages.audit.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 12 }}
        />
      ) : null}

      <Table<AuditLegalHold>
        className="access-table audit-table"
        rowKey="id"
        size="medium"
        columns={columns}
        dataSource={holds}
        loading={paged.loading}
        pagination={false}
        scroll={{ x: 1040 }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={intl.formatMessage({
                id: 'pages.audit.holdsEmpty',
                defaultMessage:
                  '还没有法律保留。需要对特定动作、目标或 seq 区间保留证据时创建。',
              })}
            />
          ),
        }}
      />
      <PagedFooter list={paged} pageSize={HOLDS_PAGE_SIZE} totalUnit="条" />

      <Modal
        open={createOpen}
        title={intl.formatMessage({
          id: 'pages.audit.holdCreateTitle',
          defaultMessage: '创建法律保留',
        })}
        okText={intl.formatMessage({
          id: 'pages.audit.holdCreate',
          defaultMessage: '创建保留',
        })}
        cancelText={intl.formatMessage({
          id: 'pages.audit.cancel',
          defaultMessage: '取消',
        })}
        confirmLoading={creating}
        destroyOnHidden
        onOk={() => createForm.submit()}
        onCancel={() => {
          setCreateOpen(false);
          createForm.resetFields();
        }}
      >
        <Form
          form={createForm}
          layout="vertical"
          requiredMark={false}
          initialValues={{ scope: 'global' }}
          onFinish={submitCreate}
        >
          <Form.Item
            name="scope"
            label={intl.formatMessage({
              id: 'pages.audit.holdScopeLabel',
              defaultMessage: '保留范围',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.audit.holdScopeRequired',
                  defaultMessage: '请选择保留范围',
                }),
              },
            ]}
          >
            <Select options={scopeOptions} />
          </Form.Item>
          {scope === 'action' ? (
            <Form.Item
              name="action"
              label={intl.formatMessage({
                id: 'pages.audit.holdAction',
                defaultMessage: '动作',
              })}
              extra={intl.formatMessage({
                id: 'pages.audit.holdActionExtra',
                defaultMessage:
                  '按精确动作或点分前缀匹配，如 endpoint 匹配 endpoint.disable。',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.audit.holdActionRequired',
                    defaultMessage: '请输入动作',
                  }),
                },
              ]}
            >
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.audit.holdActionPlaceholder',
                  defaultMessage: '如 endpoint.disable',
                })}
              />
            </Form.Item>
          ) : null}
          {scope === 'target' ? (
            <>
              <Form.Item
                name="target_type"
                label={intl.formatMessage({
                  id: 'pages.audit.holdTargetType',
                  defaultMessage: '目标类型（可选）',
                })}
                extra={intl.formatMessage({
                  id: 'pages.audit.holdTargetTypeExtra',
                  defaultMessage:
                    'endpoint、user 可从已注册资源选择；其他类型按后端定义填写 ID。',
                })}
              >
                <AutoComplete
                  allowClear
                  options={targetTypeOptions}
                  placeholder={intl.formatMessage({
                    id: 'pages.audit.holdTargetTypePlaceholder',
                    defaultMessage: '如 endpoint',
                  })}
                  onChange={() =>
                    createForm.setFieldValue('target_id', undefined)
                  }
                />
              </Form.Item>
              <Form.Item
                name="target_id"
                label={intl.formatMessage({
                  id: 'pages.audit.holdTargetId',
                  defaultMessage: '目标 ID',
                })}
                rules={[
                  {
                    required: true,
                    message: intl.formatMessage({
                      id: 'pages.audit.holdTargetIdRequired',
                      defaultMessage: '请选择或输入目标 ID',
                    }),
                  },
                ]}
              >
                {targetType === 'endpoint' ? (
                  <EndpointSelect
                    placeholder={intl.formatMessage({
                      id: 'pages.audit.holdSelectEndpoint',
                      defaultMessage: '选择端点',
                    })}
                  />
                ) : targetType === 'user' ? (
                  <UserSelect
                    placeholder={intl.formatMessage({
                      id: 'pages.audit.holdSelectUser',
                      defaultMessage: '选择用户',
                    })}
                  />
                ) : (
                  <Input
                    placeholder={intl.formatMessage({
                      id: 'pages.audit.holdTargetIdPlaceholder',
                      defaultMessage: '目标 ID',
                    })}
                  />
                )}
              </Form.Item>
            </>
          ) : null}
          {scope === 'range' ? (
            <div className="audit-form-row">
              <Form.Item
                name="from_seq"
                label={intl.formatMessage({
                  id: 'pages.audit.fromSeq',
                  defaultMessage: '起始 seq',
                })}
              >
                <InputNumber
                  min={0}
                  precision={0}
                  controls={false}
                  placeholder={intl.formatMessage({
                    id: 'pages.audit.holdRangePlaceholder',
                    defaultMessage: '0 = 开区间',
                  })}
                  style={{ width: '100%' }}
                />
              </Form.Item>
              <Form.Item
                name="to_seq"
                label={intl.formatMessage({
                  id: 'pages.audit.toSeq',
                  defaultMessage: '结束 seq',
                })}
                dependencies={['from_seq']}
                rules={[
                  ({ getFieldValue }) => ({
                    validator(_, value) {
                      const from = getFieldValue('from_seq') as
                        | number
                        | undefined;
                      if (value && from && value < from) {
                        return Promise.reject(
                          new Error(
                            intl.formatMessage({
                              id: 'pages.audit.seqOrderInvalid',
                              defaultMessage: '结束 seq 不能小于起始 seq',
                            }),
                          ),
                        );
                      }
                      return Promise.resolve();
                    },
                  }),
                ]}
              >
                <InputNumber
                  min={0}
                  precision={0}
                  controls={false}
                  placeholder={intl.formatMessage({
                    id: 'pages.audit.holdRangePlaceholder',
                    defaultMessage: '0 = 开区间',
                  })}
                  style={{ width: '100%' }}
                />
              </Form.Item>
            </div>
          ) : null}
          <Form.Item
            name="reason"
            label={intl.formatMessage({
              id: 'pages.audit.holdReasonLabel',
              defaultMessage: '保留原因',
            })}
            rules={[
              {
                required: true,
                whitespace: true,
                message: intl.formatMessage({
                  id: 'pages.audit.holdReasonRequired',
                  defaultMessage: '请填写保留原因',
                }),
              },
            ]}
          >
            <Input.TextArea
              rows={3}
              maxLength={500}
              showCount
              placeholder={intl.formatMessage({
                id: 'pages.audit.holdReasonPlaceholder',
                defaultMessage: '说明调查、诉讼或合规要求',
              })}
            />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={Boolean(releaseTarget)}
        title={intl.formatMessage({
          id: 'pages.audit.holdReleaseTitle',
          defaultMessage: '释放法律保留',
        })}
        okText={intl.formatMessage({
          id: 'pages.audit.holdReleaseConfirm',
          defaultMessage: '确认释放',
        })}
        cancelText={intl.formatMessage({
          id: 'pages.audit.cancel',
          defaultMessage: '取消',
        })}
        okButtonProps={{ danger: true }}
        confirmLoading={releasing}
        destroyOnHidden
        onOk={() => void submitRelease()}
        onCancel={() => {
          setReleaseTarget(undefined);
          releaseForm.resetFields();
        }}
      >
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.audit.holdReleaseAlertTitle',
            defaultMessage: '释放后该范围的账本会重新受保留策略约束',
          })}
          description={intl.formatMessage({
            id: 'pages.audit.holdReleaseAlertBody',
            defaultMessage:
              '请确认相关调查或合规流程已经结束。释放原因仅用于本次操作确认，接口不接收该字段，也不会写入审计记录。',
          })}
          style={{ marginBottom: 16 }}
        />
        {releaseTarget ? (
          <p className="audit-panel__note">
            {intl.formatMessage(
              {
                id: 'pages.audit.holdReleaseScope',
                defaultMessage: '范围：{scope} · {detail}',
              },
              {
                scope: scopeMeta[releaseTarget.scope]
                  ? scopeLabelOf(releaseTarget.scope)
                  : releaseTarget.scope,
                detail: scopeDetail(releaseTarget),
              },
            )}
          </p>
        ) : null}
        <Form form={releaseForm} layout="vertical" requiredMark={false}>
          <Form.Item
            name="reason"
            label={intl.formatMessage({
              id: 'pages.audit.holdReleaseReason',
              defaultMessage: '释放原因',
            })}
            rules={[
              {
                required: true,
                whitespace: true,
                message: intl.formatMessage({
                  id: 'pages.audit.holdReleaseReasonRequired',
                  defaultMessage: '请填写释放原因',
                }),
              },
            ]}
          >
            <Input.TextArea
              rows={3}
              maxLength={500}
              showCount
              placeholder={intl.formatMessage({
                id: 'pages.audit.holdReleaseReasonPlaceholder',
                defaultMessage: '说明释放依据或审批编号',
              })}
            />
          </Form.Item>
        </Form>
      </Modal>
    </section>
  );
}
