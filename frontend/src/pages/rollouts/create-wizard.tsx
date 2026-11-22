import { MinusCircleOutlined, PlusOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  DatePicker,
  Form,
  InputNumber,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  Tag,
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
  return (
    <div>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {title}
      </Typography.Text>
      <div style={{ marginTop: 4 }}>
        {entries.length ? (
          <Space size={[4, 4]} wrap>
            {entries.map(([key, count]) => (
              <Tag key={key}>
                {key} × {count}
              </Tag>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        )}
      </div>
    </div>
  );
}

/** 预检问题与 dry-run 预览；预检失败时 preview 为空，不能展示伪造的数量。 */
export function PreflightPanel({
  result,
}: {
  result: RolloutPreflightResult | null;
}) {
  if (!result) return null;
  const passed = result.ok && result.issues.length === 0;
  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      <Alert
        showIcon
        type={passed ? 'success' : 'error'}
        title={passed ? '预检通过' : '预检未通过'}
        description={
          passed ? '以下为本次计划的范围预览，尚未下发任何 offer。' : undefined
        }
      />
      {result.issues.length > 0 ? (
        <ul style={{ margin: 0, paddingInlineStart: 20 }}>
          {result.issues.map((issue) => (
            <li key={`${issue.code}:${issue.message}`}>
              <Space size={6} wrap>
                <Typography.Text strong>
                  {rolloutIssueLabel(issue.code)}
                </Typography.Text>
                <Typography.Text code>{issue.code}</Typography.Text>
              </Space>
              <div>
                {issue.message}
                {issue.endpoint_ids?.length
                  ? `（影响 ${issue.endpoint_ids.length} 台端点）`
                  : ''}
              </div>
            </li>
          ))}
        </ul>
      ) : null}
      {result.preview ? (
        <>
          <Typography.Text>共 {result.preview.total} 台端点</Typography.Text>
          <CountTags title="按系统" data={result.preview.by_os} />
          <CountTags title="按架构" data={result.preview.by_arch} />
          <CountTags title="按当前版本" data={result.preview.by_version} />
          <Table
            size="small"
            rowKey="seq"
            pagination={false}
            dataSource={result.preview.waves}
            columns={[
              {
                title: '波次',
                dataIndex: 'seq',
                width: 120,
                render: (value: number) => `第 ${value} 波`,
              },
              {
                title: '端点',
                dataIndex: 'endpoints',
                render: (value: number) => `${value} 台`,
              },
            ]}
          />
        </>
      ) : null}
    </Space>
  );
}

function uniqueVersions(releases: { version: string }[]): string[] {
  return [...new Set(releases.map((release) => release.version))].sort((a, b) =>
    b.localeCompare(a, undefined, { numeric: true }),
  );
}

export default function CreateWizard({
  open,
  onClose,
  onCreated,
}: CreateWizardProps) {
  const { message } = App.useApp();
  const [form] = Form.useForm<WizardValues>();
  // 每次打开/关闭、字段变化或重新发起预检都递增；迟到的响应代次不匹配时丢弃，
  // 避免旧会话的预览重新启用「创建」。
  const preflightGeneration = useRef(0);
  const [versions, setVersions] = useState<string[]>([]);
  const [groups, setGroups] = useState<EndpointGroup[]>([]);
  const [optionsError, setOptionsError] = useState('');
  const [checking, setChecking] = useState(false);
  const [creating, setCreating] = useState(false);
  const [preflight, setPreflight] = useState<RolloutPreflightResult | null>(
    null,
  );
  const [preflightInput, setPreflightInput] =
    useState<CreateRolloutInput | null>(null);

  useEffect(() => {
    // 打开和关闭都会使在途预检失效；重开时同时清掉上一轮的 loading 状态。
    preflightGeneration.current += 1;
    setChecking(false);
    setCreating(false);
    if (!open) return;
    let alive = true;
    form.resetFields();
    setPreflight(null);
    setPreflightInput(null);
    setOptionsError('');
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
        setOptionsError(apiErrorMessage(error, '加载发布版本或设备组失败'));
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

  const runPreflight = async () => {
    let values: WizardValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    const input = buildCreateInput(values, true);
    const generation = preflightGeneration.current + 1;
    preflightGeneration.current = generation;
    setChecking(true);
    try {
      const result = await createRollout(input);
      if (generation !== preflightGeneration.current) return;
      setPreflight(result);
      setPreflightInput(result.ok && result.issues.length === 0 ? input : null);
    } catch (error) {
      if (generation !== preflightGeneration.current) return;
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        setPreflight({ ok: false, issues: body.issues, preview: null });
        setPreflightInput(null);
      } else {
        setPreflight(null);
        setPreflightInput(null);
        message.error(apiErrorMessage(error, '预检失败'));
      }
    } finally {
      // 只有仍是最后一次预检时才结束 loading；被取代的请求不覆盖新的状态。
      if (generation === preflightGeneration.current) setChecking(false);
    }
  };

  const create = async () => {
    if (creating || checking || !preflightOk || !preflightInput) return;
    setCreating(true);
    try {
      const result = await createRollout({ ...preflightInput, dry_run: false });
      if (!result.rollout) {
        message.error('创建失败：服务端未返回计划');
        return;
      }
      message.success(
        `升级计划已创建，目标版本 v${result.rollout.target_version}`,
      );
      onCreated(result.rollout);
      onClose();
    } catch (error) {
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        setPreflight({ ok: false, issues: body.issues, preview: null });
      }
      message.error(apiErrorMessage(error, '创建升级计划失败'));
    } finally {
      setCreating(false);
    }
  };

  return (
    <Modal
      open={open}
      title="创建升级计划"
      width={760}
      onCancel={() => {
        if (!checking && !creating) onClose();
      }}
      destroyOnHidden
      footer={[
        <Button key="cancel" disabled={checking || creating} onClick={onClose}>
          取消
        </Button>,
        <Button
          key="preflight"
          loading={checking}
          onClick={() => void runPreflight()}
        >
          预检
        </Button>,
        <Button
          key="create"
          type="primary"
          disabled={!preflightOk || checking}
          loading={creating}
          onClick={() => void create()}
        >
          创建升级计划
        </Button>,
      ]}
    >
      {optionsError ? (
        <Alert
          type="warning"
          showIcon
          title="发布索引或设备组加载失败"
          description={`${optionsError}。修正后可关闭窗口重试。`}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={{
          waves: [{ percent: 10 }, { percent: 40 }, { percent: 50 }],
          failure_threshold: 10,
          auto_advance: false,
        }}
        onValuesChange={() => {
          // 任一字段变化后旧预检结果（含在途请求）失效，避免用过期预览创建计划。
          preflightGeneration.current += 1;
          setChecking(false);
          setPreflight(null);
          setPreflightInput(null);
        }}
      >
        <Form.Item
          name="target_version"
          label="目标版本"
          rules={[{ required: true, message: '请选择发布索引中的目标版本' }]}
        >
          <Select
            aria-label="目标版本"
            showSearch
            placeholder="选择发布索引中的版本"
            options={versionOptions}
          />
        </Form.Item>
        <Form.Item
          name="group_ids"
          label="设备组"
          rules={[{ required: true, message: '至少选择一个设备组' }]}
        >
          <Select
            aria-label="设备组"
            mode="multiple"
            placeholder="选择设备组（创建时快照，后续组变化不影响本计划）"
            options={groups.map((group) => ({
              value: group.id,
              label: group.name,
            }))}
          />
        </Form.Item>
        <Form.Item label="波次比例（总和必须为 100%）" required>
          <Form.List
            name="waves"
            rules={[
              {
                validator: async (_, value?: { percent?: number }[]) => {
                  const waves = value ?? [];
                  if (waves.length === 0) {
                    throw new Error('至少需要一个波次');
                  }
                  if (waves.length > MAX_WAVES) {
                    throw new Error(
                      `最多 ${MAX_WAVES} 个波次，当前 ${waves.length} 个`,
                    );
                  }
                  const total = waves.reduce(
                    (sum, wave) => sum + (wave?.percent ?? 0),
                    0,
                  );
                  if (total !== 100) {
                    throw new Error(`当前合计 ${total}%，必须等于 100%`);
                  }
                },
              },
            ]}
          >
            {(fields, { add, remove }, { errors }) => (
              <>
                {fields.map((field, index) => (
                  <Space key={field.key} align="baseline">
                    <Form.Item
                      {...field}
                      rules={[{ required: true, message: '请填写比例' }]}
                    >
                      <InputNumber
                        min={1}
                        max={100}
                        precision={0}
                        aria-label={`第 ${index + 1} 波比例`}
                        placeholder="比例"
                      />
                    </Form.Item>
                    <Button
                      type="text"
                      aria-label={`删除第 ${index + 1} 波`}
                      icon={<MinusCircleOutlined />}
                      disabled={fields.length === 1}
                      onClick={() => remove(field.name)}
                    />
                  </Space>
                ))}
                <Button
                  type="dashed"
                  icon={<PlusOutlined />}
                  disabled={fields.length >= MAX_WAVES}
                  onClick={() => add({ percent: 10 })}
                >
                  添加波次
                </Button>
                <Form.ErrorList errors={errors} />
              </>
            )}
          </Form.List>
        </Form.Item>
        <Form.Item
          name="failure_threshold"
          label="失败阈值（%，已结束 target 中失败占比超过该值则自动暂停，P1 仅作为计划参数）"
          rules={[{ required: true, message: '请填写失败阈值' }]}
        >
          <InputNumber min={0} max={100} precision={0} style={{ width: 160 }} />
        </Form.Item>
        <Form.Item name="auto_advance" label="自动推进" valuePropName="checked">
          <Switch />
        </Form.Item>
        <Form.Item name="window" label="执行窗口（可选）">
          <DatePicker.RangePicker
            showTime
            style={{ width: '100%' }}
            disabledDate={(current) => current.isBefore(dayjs().startOf('day'))}
          />
        </Form.Item>
        <Form.Item name="rollback_version" label="回滚版本（可选）">
          <Select
            aria-label="回滚版本"
            allowClear
            placeholder="选择回滚版本（必须存在于发布索引）"
            options={versionOptions}
          />
        </Form.Item>
      </Form>
      <PreflightPanel result={preflight} />
    </Modal>
  );
}
