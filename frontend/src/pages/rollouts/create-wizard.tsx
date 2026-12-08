import {
  MinusCircleOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  DatePicker,
  Descriptions,
  Form,
  InputNumber,
  Modal,
  Select,
  Space,
  Steps,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import { useEffect, useMemo, useRef, useState } from 'react';
import { listAgentReleases } from '@/services/ant-design-pro/api';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type AgentRollout,
  type CreateRolloutInput,
  createRollout,
  type RolloutPreflightResult,
  rolloutErrorBody,
  rolloutIssueLabel,
} from '@/services/axivow/rollouts';
import { formatWindow, uniqueVersions } from './model';
import { type EndpointGroup, listEndpointGroups } from './service';

const MAX_WAVES = 20;

export type WizardValues = {
  target_version: string;
  group_ids: string[];
  waves: { percent: number }[];
  failure_threshold: number;
  auto_advance: boolean;
  window?: [Dayjs | null, Dayjs | null] | null;
  rollback_version?: string;
};

export type CreateWizardProps = {
  open: boolean;
  onClose: () => void;
  onCreated: (rollout: AgentRollout) => void;
};

/** 百分比输入转服务端 0..1 小数；窗口转 ISO；dry_run 由调用方决定。 */
export function buildCreateInput(
  values: WizardValues,
  dryRun: boolean,
): CreateRolloutInput {
  return {
    target_version: values.target_version,
    scope: { type: 'group', group_ids: values.group_ids ?? [] },
    waves: (values.waves ?? []).map((wave) => ({ percent: wave.percent })),
    failure_threshold: (values.failure_threshold ?? 0) / 100,
    auto_advance: Boolean(values.auto_advance),
    window_start: values.window?.[0]
      ? values.window[0].toISOString()
      : undefined,
    window_end: values.window?.[1] ? values.window[1].toISOString() : undefined,
    rollback_version: values.rollback_version || undefined,
    dry_run: dryRun,
  };
}

function CountTags({
  title,
  data,
}: {
  title: string;
  data: Record<string, number>;
}) {
  const entries = Object.entries(data ?? {});
  if (entries.length === 0) return null;
  return (
    <Space size={4} wrap>
      <Typography.Text type="secondary">{title}</Typography.Text>
      {entries.map(([key, count]) => (
        <Tag key={key}>
          {key} × {count}
        </Tag>
      ))}
    </Space>
  );
}

/** 预检排除的端点 ID 并集；用于计算可升级台数，避免重复计数。 */
function excludedEndpointIds(result: RolloutPreflightResult): Set<string> {
  const excluded = new Set<string>();
  for (const issue of result.issues) {
    for (const id of issue.endpoint_ids ?? []) excluded.add(id);
  }
  return excluded;
}

/**
 * 版本与范围步骤里的预检摘要。只在预检已有结果时展示；
 * 任何字段变化都会清空预检，因此这里的数据始终对应当前表单。
 */
export function PreflightScopeSummary({
  result,
}: {
  result: RolloutPreflightResult;
}) {
  const intl = useIntl();
  const preview = result.preview;
  if (!preview) return null;
  const excluded = excludedEndpointIds(result);
  const upgradable = Math.max(preview.total - excluded.size, 0);
  const artifactIssue = result.issues.find(
    (issue) =>
      issue.code === 'artifact_missing' ||
      issue.code === 'release_index_invalid',
  );
  const reasonIssues = result.issues.filter(
    (issue) => (issue.endpoint_ids?.length ?? 0) > 0,
  );
  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      <Descriptions
        size="small"
        bordered
        column={{ xs: 1, sm: 2, lg: 3 }}
        items={[
          {
            key: 'total',
            label: intl.formatMessage({
              id: 'pages.rollouts.wizard.candidateEndpoints',
              defaultMessage: '候选终端',
            }),
            children: intl.formatMessage(
              {
                id: 'pages.rollouts.count.endpoints',
                defaultMessage: '{count} 台',
              },
              { count: preview.total },
            ),
          },
          {
            key: 'upgradable',
            label: intl.formatMessage({
              id: 'pages.rollouts.wizard.upgradableEndpoints',
              defaultMessage: '可升级终端',
            }),
            children: intl.formatMessage(
              {
                id: 'pages.rollouts.count.endpoints',
                defaultMessage: '{count} 台',
              },
              { count: upgradable },
            ),
          },
          {
            key: 'excluded',
            label: intl.formatMessage({
              id: 'pages.rollouts.wizard.excludedEndpoints',
              defaultMessage: '排除终端',
            }),
            children: intl.formatMessage(
              {
                id: 'pages.rollouts.count.endpoints',
                defaultMessage: '{count} 台',
              },
              { count: excluded.size },
            ),
          },
        ]}
      />
      <CountTags
        title={intl.formatMessage({
          id: 'pages.rollouts.wizard.byOs',
          defaultMessage: '系统',
        })}
        data={preview.by_os}
      />
      <CountTags
        title={intl.formatMessage({
          id: 'pages.rollouts.wizard.byArch',
          defaultMessage: '架构',
        })}
        data={preview.by_arch}
      />
      <CountTags
        title={intl.formatMessage({
          id: 'pages.rollouts.wizard.byVersion',
          defaultMessage: '来源版本',
        })}
        data={preview.by_version}
      />
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.artifactAvailability',
          defaultMessage: '目标包可用性：',
        })}
        {artifactIssue
          ? artifactIssue.message
          : intl.formatMessage({
              id: 'pages.rollouts.wizard.artifactCovered',
              defaultMessage: '发布索引中的目标版本制品已覆盖范围内全部平台。',
            })}
      </Typography.Text>
      {reasonIssues.length > 0 ? (
        <Space orientation="vertical" size={2}>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.exclusionReasons',
              defaultMessage: '排除原因',
            })}
          </Typography.Text>
          {reasonIssues.map((issue) => (
            <span key={`${issue.code}:${issue.message}`}>
              {rolloutIssueLabel(issue.code)} ·{' '}
              {intl.formatMessage(
                {
                  id: 'pages.rollouts.count.endpoints',
                  defaultMessage: '{count} 台',
                },
                { count: issue.endpoint_ids?.length },
              )}
              <Typography.Text type="secondary">
                （{issue.message}）
              </Typography.Text>
            </span>
          ))}
        </Space>
      ) : null}
      {result.issues.length > 0 ? (
        <Typography.Text type="danger">
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.preflightBlocked',
            defaultMessage:
              '预检未通过：按当前范围创建会被后端拒绝，请先处理上述排除项。',
          })}
        </Typography.Text>
      ) : null}
    </Space>
  );
}

/** 预检问题列表；预检失败时 preview 为空，不能展示伪造的数量。 */
export function PreflightIssueList({
  result,
}: {
  result: RolloutPreflightResult;
}) {
  const intl = useIntl();
  if (result.issues.length === 0) return null;
  return (
    <Space orientation="vertical" size={4} style={{ width: '100%' }}>
      {result.issues.map((issue) => (
        <div key={`${issue.code}:${issue.message}`}>
          <Typography.Text strong>
            {rolloutIssueLabel(issue.code)}
          </Typography.Text>
          <Typography.Text code style={{ marginInlineStart: 8 }}>
            {issue.code}
          </Typography.Text>
          <div>
            {issue.message}
            {issue.endpoint_ids?.length
              ? intl.formatMessage(
                  {
                    id: 'pages.rollouts.wizard.affectedEndpoints',
                    defaultMessage: '（影响 {count} 台端点）',
                  },
                  { count: issue.endpoint_ids.length },
                )
              : ''}
          </div>
        </div>
      ))}
    </Space>
  );
}

export type PreviewWaveRow = {
  seq: number;
  percent?: number;
  endpoints?: number;
};

/** 批次预览：0 台批次就地标明「无目标终端」，不隐藏后端状态。 */
export function PreflightWaveTable({ waves }: { waves: PreviewWaveRow[] }) {
  const intl = useIntl();
  return (
    <Table<PreviewWaveRow>
      size="small"
      rowKey="seq"
      pagination={false}
      dataSource={waves}
      columns={[
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.wizard.waveColumn',
            defaultMessage: '批次',
          }),
          dataIndex: 'seq',
          width: 110,
          render: (value: number) =>
            intl.formatMessage(
              {
                id: 'pages.rollouts.wave.waveNumber',
                defaultMessage: '第 {seq} 批',
              },
              { seq: value },
            ),
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.wizard.wavePercent',
            defaultMessage: '本批比例',
          }),
          dataIndex: 'percent',
          width: 110,
          render: (value?: number) => (value === undefined ? '—' : `${value}%`),
        },
        {
          title: intl.formatMessage({
            id: 'pages.rollouts.wizard.waveActual',
            defaultMessage: '实际台数',
          }),
          dataIndex: 'endpoints',
          render: (value?: number) =>
            value === undefined ? (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.rollouts.wizard.determinedAfterPreflight',
                  defaultMessage: '预检后确定',
                })}
              </Typography.Text>
            ) : value === 0 ? (
              <Space size={4}>
                <span>
                  {intl.formatMessage(
                    {
                      id: 'pages.rollouts.count.endpoints',
                      defaultMessage: '{count} 台',
                    },
                    { count: value },
                  )}
                </span>
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.rollouts.wave.noTargets',
                    defaultMessage: '无目标终端',
                  })}
                </Tag>
              </Space>
            ) : (
              intl.formatMessage(
                {
                  id: 'pages.rollouts.count.endpoints',
                  defaultMessage: '{count} 台',
                },
                { count: value },
              )
            ),
        },
      ]}
    />
  );
}

const STEP_ITEMS = [
  {
    id: 'pages.rollouts.wizard.stepScope',
    defaultMessage: '版本与范围',
  },
  {
    id: 'pages.rollouts.wizard.stepWaves',
    defaultMessage: '批次与推进',
  },
  {
    id: 'pages.rollouts.wizard.stepPreflight',
    defaultMessage: '预检与确认',
  },
];

const INITIAL_VALUES = {
  waves: [{ percent: 10 }, { percent: 40 }, { percent: 50 }],
  failure_threshold: 10,
  auto_advance: false,
};

export default function CreateWizard({
  open,
  onClose,
  onCreated,
}: CreateWizardProps) {
  const intl = useIntl();
  const { message } = App.useApp();
  const [form] = Form.useForm<WizardValues>();
  // 每次打开/关闭、字段变化或重新发起预检都递增；迟到的响应代次不匹配时丢弃，
  // 避免旧会话的预览重新启用「创建」。
  const preflightGeneration = useRef(0);
  const [step, setStep] = useState(0);
  const [versions, setVersions] = useState<string[]>([]);
  const [groups, setGroups] = useState<EndpointGroup[]>([]);
  const [optionsLoading, setOptionsLoading] = useState(false);
  const [optionsError, setOptionsError] = useState('');
  const [checking, setChecking] = useState(false);
  const [creating, setCreating] = useState(false);
  const [preflight, setPreflight] = useState<RolloutPreflightResult | null>(
    null,
  );
  const [preflightInput, setPreflightInput] =
    useState<CreateRolloutInput | null>(null);

  const timeZone = useMemo(
    () => Intl.DateTimeFormat().resolvedOptions().timeZone,
    [],
  );

  useEffect(() => {
    // 打开和关闭都会使在途预检失效；重开时同时清掉上一轮的 loading 状态。
    preflightGeneration.current += 1;
    setChecking(false);
    setCreating(false);
    if (!open) return;
    let alive = true;
    form.resetFields();
    setStep(0);
    setPreflight(null);
    setPreflightInput(null);
    setOptionsError('');
    setOptionsLoading(true);
    Promise.all([listAgentReleases(), listEndpointGroups()])
      .then(([releaseResult, groupResult]) => {
        if (!alive) return;
        setVersions(uniqueVersions(releaseResult.items ?? []));
        setGroups(groupResult.items ?? []);
      })
      .catch((error) => {
        if (!alive) return;
        setVersions([]);
        setGroups([]);
        setOptionsError(
          apiErrorMessage(
            error,
            intl.formatMessage({
              id: 'pages.rollouts.wizard.loadOptionsFailed',
              defaultMessage: '加载发布版本或设备组失败',
            }),
          ),
        );
      })
      .finally(() => {
        if (alive) setOptionsLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [open, form]);

  const preflightOk = Boolean(
    preflight?.ok && preflight.issues.length === 0 && preflightInput !== null,
  );

  const versionOptions = useMemo(
    () => versions.map((version) => ({ value: version, label: `v${version}` })),
    [versions],
  );
  const groupNames = useMemo(
    () => new Map(groups.map((group) => [group.id, group.name])),
    [groups],
  );

  const watchedWaves = Form.useWatch('waves', form) as
    | { percent?: number }[]
    | undefined;
  const watchedThreshold = Form.useWatch('failure_threshold', form) as
    | number
    | undefined;
  const watchedAutoAdvance = Form.useWatch('auto_advance', form) as
    | boolean
    | undefined;
  const watchedWindow = Form.useWatch('window', form) as
    | [Dayjs | null, Dayjs | null]
    | null
    | undefined;
  const watchedGroups = Form.useWatch('group_ids', form) as
    | string[]
    | undefined;
  const watchedVersion = Form.useWatch('target_version', form) as
    | string
    | undefined;
  const watchedRollback = Form.useWatch('rollback_version', form) as
    | string
    | undefined;

  const waves = watchedWaves ?? [];
  const waveTotal = waves.reduce((sum, wave) => sum + (wave?.percent ?? 0), 0);
  const previewWaves = preflight?.preview?.waves;
  const zeroTargetWaves = (previewWaves ?? []).filter(
    (wave) => wave.endpoints === 0,
  );

  const runPreflight = async (): Promise<boolean> => {
    const values = form.getFieldsValue(true) as WizardValues;
    const input = buildCreateInput(values, true);
    const generation = preflightGeneration.current + 1;
    preflightGeneration.current = generation;
    setChecking(true);
    try {
      const result = await createRollout(input);
      if (generation !== preflightGeneration.current) return false;
      setPreflight(result);
      setPreflightInput(result.ok && result.issues.length === 0 ? input : null);
      return true;
    } catch (error) {
      if (generation !== preflightGeneration.current) return false;
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        setPreflight({ ok: false, issues: body.issues, preview: null });
        setPreflightInput(null);
        return true;
      }
      setPreflight(null);
      setPreflightInput(null);
      message.error(
        apiErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.rollouts.wizard.preflightFailed',
            defaultMessage: '预检失败',
          }),
        ),
      );
      return false;
    } finally {
      // 只有仍是最后一次预检时才结束 loading；被取代的请求不覆盖新的状态。
      if (generation === preflightGeneration.current) setChecking(false);
    }
  };

  const goNext = async () => {
    if (step === 0) {
      try {
        await form.validateFields(['target_version', 'group_ids']);
      } catch {
        return;
      }
      setStep(1);
      return;
    }
    if (step === 1) {
      try {
        await form.validateFields(['waves', 'failure_threshold']);
      } catch {
        return;
      }
      if (await runPreflight()) setStep(2);
    }
  };

  const applyHalfSplit = () => {
    // 比例调整由用户点击确认；这里只写入表单，仍需重新预检。
    form.setFieldsValue({ waves: [{ percent: 50 }, { percent: 50 }] });
    setStep(1);
  };

  const create = async () => {
    if (creating || checking || !preflightOk || !preflightInput) return;
    setCreating(true);
    try {
      const result = await createRollout({ ...preflightInput, dry_run: false });
      if (!result.rollout) {
        message.error(
          intl.formatMessage({
            id: 'pages.rollouts.wizard.createNoRollout',
            defaultMessage: '创建失败：服务端未返回计划',
          }),
        );
        return;
      }
      message.success(
        intl.formatMessage(
          {
            id: 'pages.rollouts.wizard.created',
            defaultMessage:
              '升级计划已创建，请在详情页启动第 1 批（目标版本 v{version}）',
          },
          { version: result.rollout.target_version },
        ),
      );
      onCreated(result.rollout);
      onClose();
    } catch (error) {
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        // 保留表单输入和已有预览，只替换问题列表。
        setPreflight({
          ok: false,
          issues: body.issues,
          preview: preflight?.preview ?? null,
        });
      }
      message.error(
        apiErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.rollouts.wizard.createFailed',
            defaultMessage: '创建升级计划失败',
          }),
        ),
      );
    } finally {
      setCreating(false);
    }
  };

  const cancelBlocked = checking || creating;

  const footer = (() => {
    if (step === 0) {
      return [
        <Button key="cancel" disabled={cancelBlocked} onClick={onClose}>
          {intl.formatMessage({
            id: 'common.action.cancel',
            defaultMessage: '取消',
          })}
        </Button>,
        <Button key="next" type="primary" onClick={() => void goNext()}>
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.next',
            defaultMessage: '下一步',
          })}
        </Button>,
      ];
    }
    if (step === 1) {
      return [
        <Button key="back" disabled={checking} onClick={() => setStep(0)}>
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.previous',
            defaultMessage: '上一步',
          })}
        </Button>,
        <Button
          key="next"
          type="primary"
          loading={checking}
          onClick={() => void goNext()}
        >
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.next',
            defaultMessage: '下一步',
          })}
        </Button>,
      ];
    }
    return [
      <Button
        key="back"
        disabled={checking || creating}
        onClick={() => setStep(1)}
      >
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.previous',
          defaultMessage: '上一步',
        })}
      </Button>,
      <Button
        key="recheck"
        loading={checking}
        disabled={creating}
        onClick={() => void runPreflight()}
      >
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.recheck',
          defaultMessage: '重新预检',
        })}
      </Button>,
      <Tooltip
        key="create-tip"
        title={
          preflightOk
            ? intl.formatMessage({
                id: 'pages.rollouts.wizard.createHintReady',
                defaultMessage: '创建后计划处于进行中但未启动，不会自动投递',
              })
            : intl.formatMessage({
                id: 'pages.rollouts.wizard.createHintBlocked',
                defaultMessage: '预检通过后才能创建',
              })
        }
      >
        <Button
          type="primary"
          disabled={!preflightOk || checking}
          loading={creating}
          onClick={() => void create()}
        >
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.create',
            defaultMessage: '创建计划',
          })}
        </Button>
      </Tooltip>,
    ];
  })();

  return (
    <Modal
      open={open}
      title={intl.formatMessage({
        id: 'pages.rollouts.wizard.title',
        defaultMessage: '创建升级计划',
      })}
      width={880}
      onCancel={() => {
        if (!cancelBlocked) onClose();
      }}
      destroyOnHidden
      footer={footer}
      styles={{
        body: { maxHeight: '62vh', overflowY: 'auto', paddingRight: 8 },
      }}
    >
      {optionsError ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.rollouts.wizard.optionsLoadFailedTitle',
            defaultMessage: '发布索引或设备组加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.rollouts.wizard.optionsLoadFailedDesc',
              defaultMessage: '{error}。修正后可关闭窗口重试。',
            },
            { error: optionsError },
          )}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Steps
        current={step}
        size="small"
        items={STEP_ITEMS.map((item) => ({
          title: intl.formatMessage(item),
        }))}
        onChange={(next) => {
          // 只能回到已完成的步骤；向前必须经过校验与预检。
          if (next < step && !cancelBlocked) setStep(next);
        }}
        style={{ marginBottom: 20 }}
      />
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={INITIAL_VALUES}
        onValuesChange={() => {
          // 任一字段变化后旧预检结果（含在途请求）失效，避免用过期预览创建计划。
          preflightGeneration.current += 1;
          setChecking(false);
          setPreflight(null);
          setPreflightInput(null);
        }}
      >
        <div style={{ display: step === 0 ? 'block' : 'none' }}>
          <Form.Item
            name="target_version"
            label={intl.formatMessage({
              id: 'pages.rollouts.wizard.targetVersion',
              defaultMessage: '目标版本',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.rollouts.wizard.targetVersionRequired',
                  defaultMessage: '请选择发布索引中的目标版本',
                }),
              },
            ]}
          >
            <Select
              aria-label={intl.formatMessage({
                id: 'pages.rollouts.wizard.targetVersion',
                defaultMessage: '目标版本',
              })}
              showSearch
              loading={optionsLoading}
              placeholder={intl.formatMessage({
                id: 'pages.endpoints.upgrade.selectPlaceholder',
                defaultMessage: '选择发布索引中的版本',
              })}
              options={versionOptions}
            />
          </Form.Item>
          <Form.Item
            name="group_ids"
            label={intl.formatMessage({
              id: 'pages.rollouts.wizard.groups',
              defaultMessage: '设备组',
            })}
            extra={intl.formatMessage({
              id: 'pages.rollouts.wizard.groupsExtra',
              defaultMessage:
                '创建时保存目标终端快照，后续设备组变更不影响本次计划。',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.rollouts.wizard.groupsRequired',
                  defaultMessage: '至少选择一个设备组',
                }),
              },
            ]}
          >
            <Select
              aria-label={intl.formatMessage({
                id: 'pages.rollouts.wizard.groups',
                defaultMessage: '设备组',
              })}
              mode="multiple"
              loading={optionsLoading}
              placeholder={intl.formatMessage({
                id: 'pages.rollouts.wizard.groupsPlaceholder',
                defaultMessage: '选择设备组',
              })}
              options={groups.map((group) => ({
                value: group.id,
                label: group.name,
              }))}
            />
          </Form.Item>
          <Form.Item
            name="rollback_version"
            label={intl.formatMessage({
              id: 'pages.rollouts.wizard.rollbackVersion',
              defaultMessage: '回滚版本（可选）',
            })}
            extra={intl.formatMessage({
              id: 'pages.rollouts.wizard.rollbackVersionExtra',
              defaultMessage:
                '留空即「未指定」。计划级回滚是详情页的独立操作：按该版本创建反向计划，仅对已验证且上报 agent:upgrade_offer_v2 的端点生效。',
            })}
          >
            <Select
              aria-label={intl.formatMessage({
                id: 'pages.rollouts.wizard.rollbackVersionAria',
                defaultMessage: '回滚版本',
              })}
              allowClear
              placeholder={intl.formatMessage({
                id: 'pages.rollouts.state.unspecified',
                defaultMessage: '未指定',
              })}
              options={versionOptions}
            />
          </Form.Item>
          {preflight ? <PreflightScopeSummary result={preflight} /> : null}
        </div>

        <div style={{ display: step === 1 ? 'block' : 'none' }}>
          <Typography.Title level={5}>
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.wavesTitle',
              defaultMessage: '批次划分',
            })}
          </Typography.Title>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.wavesDesc',
              defaultMessage:
                '比例按预检时的目标终端快照累计分配，最后一批取剩余；每批终端在激活该批后才投递。',
            })}
          </Typography.Text>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.rollouts.wizard.waveRatioLabel',
              defaultMessage: '批次比例',
            })}
            required
            style={{ marginTop: 12, marginBottom: 4 }}
          >
            <Form.List
              name="waves"
              rules={[
                {
                  validator: async (_, value?: { percent?: number }[]) => {
                    const list = value ?? [];
                    if (list.length === 0) {
                      throw new Error(
                        intl.formatMessage({
                          id: 'pages.rollouts.wizard.waveAtLeastOne',
                          defaultMessage: '至少需要一个批次',
                        }),
                      );
                    }
                    if (list.length > MAX_WAVES) {
                      throw new Error(
                        intl.formatMessage(
                          {
                            id: 'pages.rollouts.wizard.waveTooMany',
                            defaultMessage:
                              '最多 {max} 个批次，当前 {count} 个',
                          },
                          { max: MAX_WAVES, count: list.length },
                        ),
                      );
                    }
                    const total = list.reduce(
                      (sum, wave) => sum + (wave?.percent ?? 0),
                      0,
                    );
                    if (total !== 100) {
                      throw new Error(
                        intl.formatMessage(
                          {
                            id: 'pages.rollouts.wizard.waveTotalInvalid',
                            defaultMessage: '当前合计 {total}%，必须等于 100%',
                          },
                          { total },
                        ),
                      );
                    }
                  },
                },
              ]}
            >
              {(fields, { add, remove }, { errors }) => (
                <>
                  <Table
                    size="small"
                    rowKey="key"
                    pagination={false}
                    dataSource={fields}
                    columns={[
                      {
                        title: intl.formatMessage({
                          id: 'pages.rollouts.wizard.waveColumn',
                          defaultMessage: '批次',
                        }),
                        width: 100,
                        render: (_, __, index) =>
                          intl.formatMessage(
                            {
                              id: 'pages.rollouts.wave.waveNumber',
                              defaultMessage: '第 {seq} 批',
                            },
                            { seq: index + 1 },
                          ),
                      },
                      {
                        title: intl.formatMessage({
                          id: 'pages.rollouts.wizard.wavePercent',
                          defaultMessage: '本批比例',
                        }),
                        width: 180,
                        render: (_, field) => (
                          <Form.Item
                            name={[field.name, 'percent']}
                            rules={[
                              {
                                required: true,
                                message: intl.formatMessage({
                                  id: 'pages.rollouts.wizard.percentRequired',
                                  defaultMessage: '请填写比例',
                                }),
                              },
                            ]}
                            style={{ marginBottom: 0 }}
                          >
                            <InputNumber
                              min={1}
                              max={100}
                              precision={0}
                              suffix="%"
                              aria-label={intl.formatMessage(
                                {
                                  id: 'pages.rollouts.wizard.wavePercentAria',
                                  defaultMessage: '第 {index} 批比例',
                                },
                                { index: fields.indexOf(field) + 1 },
                              )}
                              placeholder={intl.formatMessage({
                                id: 'pages.rollouts.wizard.percentPlaceholder',
                                defaultMessage: '比例',
                              })}
                              style={{ width: 120 }}
                            />
                          </Form.Item>
                        ),
                      },
                      {
                        title: intl.formatMessage({
                          id: 'pages.rollouts.wizard.expectedEndpoints',
                          defaultMessage: '预计终端数',
                        }),
                        render: (_, field) => {
                          const index = fields.indexOf(field);
                          const expected = previewWaves?.[index]?.endpoints;
                          if (expected === undefined) {
                            return (
                              <Typography.Text type="secondary">
                                {intl.formatMessage({
                                  id: 'pages.rollouts.wizard.determinedAfterPreflight',
                                  defaultMessage: '预检后确定',
                                })}
                              </Typography.Text>
                            );
                          }
                          return expected === 0 ? (
                            <Space size={4}>
                              <span>
                                {intl.formatMessage(
                                  {
                                    id: 'pages.rollouts.count.endpoints',
                                    defaultMessage: '{count} 台',
                                  },
                                  { count: expected },
                                )}
                              </span>
                              <Tag>
                                {intl.formatMessage({
                                  id: 'pages.rollouts.wave.noTargets',
                                  defaultMessage: '无目标终端',
                                })}
                              </Tag>
                            </Space>
                          ) : (
                            intl.formatMessage(
                              {
                                id: 'pages.rollouts.count.endpoints',
                                defaultMessage: '{count} 台',
                              },
                              { count: expected },
                            )
                          );
                        },
                      },
                      {
                        title: '',
                        width: 56,
                        render: (_, field) => (
                          <Button
                            type="text"
                            aria-label={intl.formatMessage(
                              {
                                id: 'pages.rollouts.wizard.deleteWaveAria',
                                defaultMessage: '删除第 {index} 批',
                              },
                              { index: fields.indexOf(field) + 1 },
                            )}
                            icon={<MinusCircleOutlined />}
                            disabled={fields.length === 1}
                            onClick={() => remove(field.name)}
                          />
                        ),
                      },
                    ]}
                  />
                  <Space style={{ marginTop: 8 }} wrap>
                    <Button
                      type="dashed"
                      icon={<PlusOutlined />}
                      disabled={fields.length >= MAX_WAVES}
                      onClick={() => add({ percent: 10 })}
                    >
                      {intl.formatMessage({
                        id: 'pages.rollouts.wizard.addWave',
                        defaultMessage: '添加批次',
                      })}
                    </Button>
                    <Typography.Text
                      type={waveTotal === 100 ? 'secondary' : 'danger'}
                    >
                      {intl.formatMessage(
                        {
                          id: 'pages.rollouts.wizard.waveTotal',
                          defaultMessage: '合计 {total}%',
                        },
                        { total: waveTotal },
                      )}
                      {waveTotal === 100
                        ? ''
                        : intl.formatMessage({
                            id: 'pages.rollouts.wizard.waveTotalSuffix',
                            defaultMessage: '，必须等于 100%',
                          })}
                    </Typography.Text>
                  </Space>
                  <Form.ErrorList errors={errors} />
                </>
              )}
            </Form.List>
          </Form.Item>
          {zeroTargetWaves.length > 0 ? (
            <Space orientation="vertical" size={2}>
              <Typography.Text>
                {intl.formatMessage(
                  {
                    id: 'pages.rollouts.wizard.zeroTargetWaves',
                    defaultMessage:
                      '第 {seqs} 批没有目标终端：该批激活后不会向任何终端投递；自动推进时由 Worker 跳过，手动模式下需要点「推进下一批」。',
                  },
                  {
                    seqs: zeroTargetWaves.map((wave) => wave.seq).join('、'),
                  },
                )}
              </Typography.Text>
              <Space size={8}>
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.rollouts.wizard.halfSplitHint',
                    defaultMessage: '若希望每批都覆盖终端，可改为两批各 50%。',
                  })}
                </Typography.Text>
                <Button size="small" onClick={applyHalfSplit}>
                  {intl.formatMessage({
                    id: 'pages.rollouts.wizard.applyHalfSplit',
                    defaultMessage: '改为两批各 50%',
                  })}
                </Button>
              </Space>
            </Space>
          ) : null}

          <Typography.Title level={5} style={{ marginTop: 20 }}>
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.conditionsTitle',
              defaultMessage: '推进条件',
            })}
          </Typography.Title>
          <Form.Item
            name="auto_advance"
            label={intl.formatMessage({
              id: 'pages.rollouts.wizard.autoAdvance',
              defaultMessage: '自动推进',
            })}
            valuePropName="checked"
            extra={intl.formatMessage({
              id: 'pages.rollouts.wizard.autoAdvanceExtra',
              defaultMessage:
                '关闭：在当前批全部终端结束后，由管理员在详情页手动推进。开启：由 Worker 在当前批结束后按部署配置的停留间隔自动推进；执行窗口与失败阈值仅在此模式下生效。',
            })}
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="window"
            label={
              <Space size={4}>
                {intl.formatMessage({
                  id: 'pages.rollouts.wizard.windowLabel',
                  defaultMessage: '执行窗口（可选）',
                })}
                <Tooltip
                  title={intl.formatMessage({
                    id: 'pages.rollouts.wizard.windowTooltip',
                    defaultMessage:
                      '窗口只约束自动推进。窗口开始前不会自动推进；窗口结束后计划仍未完成时，Worker 会把计划自动暂停（pause_reason=window_elapsed）。暂停后不再激活新批次或物化新 offer；已物化但尚未投递的 offer 仍可能送达，已在下载/替换中的终端继续完成并由 Agent 回报。手动推进、暂停和恢复不受窗口限制。',
                  })}
                >
                  <QuestionCircleOutlined
                    aria-label={intl.formatMessage({
                      id: 'pages.rollouts.wizard.windowTooltipAria',
                      defaultMessage: '执行窗口说明',
                    })}
                  />
                </Tooltip>
              </Space>
            }
            extra={intl.formatMessage(
              {
                id: 'pages.rollouts.wizard.windowExtra',
                defaultMessage:
                  '按浏览器本地时区选择（{timeZone}）；留空表示不限制时间。',
              },
              { timeZone },
            )}
          >
            <DatePicker.RangePicker
              showTime
              style={{ width: '100%' }}
              disabledDate={(current) =>
                current.isBefore(dayjs().startOf('day'))
              }
            />
          </Form.Item>
          <Form.Item
            name="failure_threshold"
            label={intl.formatMessage({
              id: 'pages.rollouts.wizard.failureThreshold',
              defaultMessage: '失败阈值（%）',
            })}
            extra={intl.formatMessage({
              id: 'pages.rollouts.wizard.failureThresholdExtra',
              defaultMessage:
                '仅在自动推进开启且 Worker 运行时生效：失败率 = 失败 ÷（失败 + 已验证 + 已回滚 + 已跳过），严格超过阈值时 Worker 自动暂停计划。阈值作为计划参数保存并随计划展示。',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.rollouts.wizard.failureThresholdRequired',
                  defaultMessage: '请填写失败阈值',
                }),
              },
            ]}
          >
            <InputNumber
              min={0}
              max={100}
              precision={0}
              style={{ width: 160 }}
            />
          </Form.Item>
        </div>

        <div style={{ display: step === 2 ? 'block' : 'none' }}>
          {checking ? (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.rollouts.wizard.checking',
                defaultMessage: '正在预检…',
              })}
            </Typography.Text>
          ) : null}
          {!checking && !preflight ? (
            <Space orientation="vertical">
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.rollouts.wizard.noPreflight',
                  defaultMessage: '当前没有可用的预检结果，请重新预检。',
                })}
              </Typography.Text>
              <Button onClick={() => void runPreflight()}>
                {intl.formatMessage({
                  id: 'pages.rollouts.wizard.recheck',
                  defaultMessage: '重新预检',
                })}
              </Button>
            </Space>
          ) : null}
          {preflight ? (
            <Space
              orientation="vertical"
              size="middle"
              style={{ width: '100%' }}
            >
              <div>
                <Typography.Text type={preflightOk ? 'success' : 'danger'}>
                  {preflightOk
                    ? intl.formatMessage({
                        id: 'pages.rollouts.wizard.preflightPassed',
                        defaultMessage: '预检通过',
                      })
                    : intl.formatMessage({
                        id: 'pages.rollouts.wizard.preflightFailedTitle',
                        defaultMessage: '预检未通过',
                      })}
                </Typography.Text>
                <Typography.Text type="secondary">
                  {preflightOk
                    ? intl.formatMessage({
                        id: 'pages.rollouts.wizard.preflightPassedDesc',
                        defaultMessage:
                          '。确认以下范围后创建计划，创建不会自动投递。',
                      })
                    : intl.formatMessage({
                        id: 'pages.rollouts.wizard.preflightFailedDesc',
                        defaultMessage:
                          '。请返回上一步调整版本、范围或批次比例。',
                      })}
                </Typography.Text>
              </div>
              <PreflightIssueList result={preflight} />
              <Descriptions
                size="small"
                bordered
                column={{ xs: 1, sm: 2, lg: 3 }}
                items={[
                  {
                    key: 'version',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.targetVersion',
                      defaultMessage: '目标版本',
                    }),
                    children: watchedVersion
                      ? `v${watchedVersion}`
                      : intl.formatMessage({
                          id: 'pages.rollouts.wizard.notSelected',
                          defaultMessage: '未选择',
                        }),
                  },
                  {
                    key: 'groups',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.groups',
                      defaultMessage: '设备组',
                    }),
                    children:
                      (watchedGroups ?? [])
                        .map((id) => groupNames.get(id) ?? id)
                        .join(
                          intl.formatMessage({
                            id: 'pages.rollouts.listSeparator',
                            defaultMessage: '、',
                          }),
                        ) ||
                      intl.formatMessage({
                        id: 'pages.rollouts.wizard.notSelected',
                        defaultMessage: '未选择',
                      }),
                  },
                  {
                    key: 'total',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.candidateEndpoints',
                      defaultMessage: '候选终端',
                    }),
                    children: preflight.preview
                      ? intl.formatMessage(
                          {
                            id: 'pages.rollouts.count.endpoints',
                            defaultMessage: '{count} 台',
                          },
                          { count: preflight.preview.total },
                        )
                      : '—',
                  },
                  {
                    key: 'upgradable',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.upgradableCount',
                      defaultMessage: '可升级台数',
                    }),
                    children: preflight.preview
                      ? intl.formatMessage(
                          {
                            id: 'pages.rollouts.count.endpoints',
                            defaultMessage: '{count} 台',
                          },
                          {
                            count: Math.max(
                              preflight.preview.total -
                                excludedEndpointIds(preflight).size,
                              0,
                            ),
                          },
                        )
                      : '—',
                  },
                  {
                    key: 'waves',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.waveComposition',
                      defaultMessage: '批次构成',
                    }),
                    children:
                      waves
                        .map((wave) => `${wave.percent ?? 0}%`)
                        .join(' / ') || '—',
                  },
                  {
                    key: 'advance',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.advanceMode',
                      defaultMessage: '推进方式',
                    }),
                    children: watchedAutoAdvance
                      ? intl.formatMessage({
                          id: 'pages.rollouts.summary.auto',
                          defaultMessage: '自动推进',
                        })
                      : intl.formatMessage({
                          id: 'pages.rollouts.summary.manual',
                          defaultMessage: '手动推进',
                        }),
                  },
                  {
                    key: 'window',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.windowShort',
                      defaultMessage: '执行窗口',
                    }),
                    children: formatWindow(
                      watchedWindow?.[0]?.toISOString(),
                      watchedWindow?.[1]?.toISOString(),
                    ),
                  },
                  {
                    key: 'threshold',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.thresholdShort',
                      defaultMessage: '失败阈值',
                    }),
                    children: `${watchedThreshold ?? 0}%`,
                  },
                  {
                    key: 'rollback',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.rollbackVersionShort',
                      defaultMessage: '回滚版本',
                    }),
                    children: watchedRollback
                      ? `v${watchedRollback}`
                      : intl.formatMessage({
                          id: 'pages.rollouts.state.unspecified',
                          defaultMessage: '未指定',
                        }),
                  },
                  {
                    key: 'behavior',
                    label: intl.formatMessage({
                      id: 'pages.rollouts.wizard.afterCreate',
                      defaultMessage: '创建后行为',
                    }),
                    span: 3,
                    children: intl.formatMessage({
                      id: 'pages.rollouts.wizard.afterCreateDesc',
                      defaultMessage:
                        '计划以「进行中·未启动」创建，不会自动投递；需要在详情页点击「启动」激活第 1 批。',
                    }),
                  },
                ]}
              />
              <div>
                <Typography.Title level={5}>
                  {intl.formatMessage({
                    id: 'pages.rollouts.wizard.wavePreview',
                    defaultMessage: '批次预览',
                  })}
                </Typography.Title>
                <PreflightWaveTable
                  waves={waves.map((wave, index) => ({
                    seq: index + 1,
                    percent: wave.percent,
                    endpoints: previewWaves?.[index]?.endpoints,
                  }))}
                />
              </div>
              {zeroTargetWaves.length > 0 ? (
                <Space size={8} wrap>
                  <Typography.Text type="secondary">
                    {intl.formatMessage(
                      {
                        id: 'pages.rollouts.wizard.zeroTargetWavesPreview',
                        defaultMessage:
                          '第 {seqs} 批无目标终端。若希望先升级一台，可改为两批各 50%。',
                      },
                      {
                        seqs: zeroTargetWaves
                          .map((wave) => wave.seq)
                          .join('、'),
                      },
                    )}
                  </Typography.Text>
                  <Button size="small" onClick={applyHalfSplit}>
                    {intl.formatMessage({
                      id: 'pages.rollouts.wizard.applyHalfSplit',
                      defaultMessage: '改为两批各 50%',
                    })}
                  </Button>
                </Space>
              ) : null}
              {preflightOk ? (
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.rollouts.wizard.createOnlyHint',
                    defaultMessage:
                      '点击「创建计划」只保存计划，不会向任何终端投递 offer。',
                  })}
                </Typography.Text>
              ) : null}
            </Space>
          ) : null}
        </div>
      </Form>
    </Modal>
  );
}
