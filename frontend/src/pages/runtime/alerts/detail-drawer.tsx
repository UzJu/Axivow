import {
  ArrowRightOutlined,
  FullscreenExitOutlined,
  FullscreenOutlined,
} from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Collapse,
  Descriptions,
  Drawer,
  Form,
  Input,
  Select,
  Space,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import type {
  RuntimeAlert,
  RuntimeAlertStatus,
} from '@/services/axivow/alerts';
import { triageRuntimeAlert } from '@/services/axivow/alerts';
import type { RuntimeJudgment } from '@/services/axivow/judgments';
import { listAlertJudgments } from '@/services/axivow/judgments';
import DetectionFindings from '../detection-findings';
import AlertConversation from './alert-conversation';
import AlertDetections from './alert-detections';
import { CoverageSummary } from './coverage-panel';
import AlertInvestigation from './investigation';
import AlertJudgment from './judgment';
import { DetectionSourceTag, JudgmentTag } from './judgment-ui';
import {
  agentProductLabel,
  conclusionMeta,
  effectMeta,
  formatAlertTime,
  scopeValue,
  severityMeta,
  statusMeta,
  traceLink,
  triageStatusOptions,
} from './model';
import AlertOverview from './overview';
import './style.less';

const { TextArea } = Input;

type TriageValues = {
  status: RuntimeAlertStatus;
  comment?: string;
};

function errorMessage(error: unknown) {
  const body = (error as { data?: { message?: string }; message?: string })
    ?.data?.message;
  if (body) return body;
  return error instanceof Error ? error.message : '分诊提交失败，请重试';
}

function itemList(items: string[], className: string, mono: boolean) {
  return (
    <ul className={className}>
      {items.map((item) => (
        <li key={item}>
          {mono ? (
            <Typography.Text code>{item}</Typography.Text>
          ) : (
            <Typography.Text>{item}</Typography.Text>
          )}
        </li>
      ))}
    </ul>
  );
}

/**
 * 概览中的上下文覆盖摘要：只读取最新一条研判的 coverage，不触发研判列表页签
 * 的完整加载；失败时降级为提示，不影响告警概览。
 */
function LatestCoverageSummary({
  alertId,
  refreshKey,
}: {
  alertId: string;
  refreshKey: number;
}) {
  const [judgment, setJudgment] = useState<RuntimeJudgment | null>();
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setFailed(false);
    setJudgment(undefined);
    listAlertJudgments(alertId, 1)
      .then((items) => {
        if (!cancelled) setJudgment(items[0] ?? null);
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [alertId, refreshKey]);

  if (loading) {
    return (
      <Typography.Text type="secondary">正在读取上下文覆盖…</Typography.Text>
    );
  }
  if (failed) {
    return (
      <Typography.Text type="secondary">
        上下文覆盖读取失败；可在下方“AI 研判详情”中重试。
      </Typography.Text>
    );
  }
  return <CoverageSummary judgment={judgment} />;
}

export default function AlertDetailDrawer({
  alert,
  canTriage,
  canRunJudgment,
  canReadJudgment,
  endpointNames,
  onClose,
  onUpdated,
}: {
  alert: RuntimeAlert | null;
  canTriage: boolean;
  canRunJudgment: boolean;
  /** 缺少 runtime:judgment_read 时不渲染 AI 研判列/摘要/Tab。 */
  canReadJudgment: boolean;
  /** endpoint_id → hostname；加载失败时为空映射，页面回退展示 ID。 */
  endpointNames?: ReadonlyMap<string, string>;
  onClose: () => void;
  onUpdated: (alert: RuntimeAlert) => void;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<TriageValues>();
  const [expanded, setExpanded] = useState(false);
  const [activeTab, setActiveTab] = useState('overview');
  // 概览中的“AI 研判详情”折叠区默认收起，保持研判列表按需加载。
  const [judgmentExpanded, setJudgmentExpanded] = useState(false);
  const [judgmentRun, setJudgmentRun] = useState<{
    alertId?: string;
    nonce: number;
  }>({ nonce: 0 });
  // 只有仍然属于当前告警的触发才生效，避免切换告警后误触发新告警的研判。
  const judgmentRunNonce =
    judgmentRun.alertId === alert?.alert_id ? judgmentRun.nonce : 0;
  useEffect(() => {
    setExpanded(false);
    setActiveTab('overview');
    setJudgmentExpanded(false);
    setJudgmentRun({ alertId: alert?.alert_id, nonce: 0 });
  }, [alert?.alert_id]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    // 只在分诊页签已挂载时同步表单值，避免 Form 未连接实例的告警。
    if (!alert || activeTab !== 'disposition') return;
    form.setFieldsValue({
      status: alert.status as RuntimeAlertStatus,
      comment: '',
    });
    setError('');
  }, [activeTab, alert?.alert_id, form]);

  const effect = effectMeta(alert?.effect_status);
  const status = statusMeta(alert?.status);
  const severity = severityMeta(alert?.severity);
  const title = alert?.detection?.display_title ?? '';
  const conclusion = alert ? conclusionMeta(alert) : null;
  const reason = alert?.reason?.trim() ?? '';
  const evidence = alert?.evidence ?? [];
  const evidenceEventIds = alert?.evidence_event_ids ?? [];
  const link = useMemo(() => traceLink(alert?.scope), [alert?.scope]);

  const endpointId = scopeValue(alert?.scope, 'endpoint_id');
  const endpointHostname = endpointId
    ? (endpointNames?.get(endpointId) ?? '')
    : '';
  const endpointText = endpointId
    ? endpointHostname
      ? `${endpointHostname}（${endpointId}）`
      : endpointId
    : '未提供';

  const submit = async (values: TriageValues) => {
    if (!alert || !canTriage) return;
    setSaving(true);
    setError('');
    try {
      const comment = values.comment?.trim();
      const updated = await triageRuntimeAlert(alert.alert_id, {
        status: values.status,
        ...(comment ? { comment } : {}),
      });
      onUpdated({ ...alert, ...updated });
      message.success('分诊已保存');
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const startJudgment = () => {
    setActiveTab('overview');
    setJudgmentExpanded(true);
    // “发起 AI 研判”展开概览中的研判详情并触发一次轮询；已挂载时不重复触发。
    setJudgmentRun((prev) => ({
      alertId: alert?.alert_id,
      nonce: prev.alertId === alert?.alert_id ? prev.nonce + 1 : 1,
    }));
  };

  return (
    <Drawer
      open={Boolean(alert)}
      size={expanded ? '100vw' : 'min(920px, 100vw)'}
      extra={
        <Button
          aria-label={expanded ? '收起详情' : '展开完整详情'}
          icon={expanded ? <FullscreenExitOutlined /> : <FullscreenOutlined />}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? '收起详情' : '展开完整详情'}
        </Button>
      }
      footer={
        <div className="alert-detail-footer">
          <Typography.Text type="secondary">
            {alert ? `告警 ${alert.alert_id}` : ''}
          </Typography.Text>
          <Space>
            <Button onClick={onClose}>返回列表</Button>
            <Button type="primary" onClick={() => setActiveTab('disposition')}>
              处理告警
            </Button>
          </Space>
        </div>
      }
      onClose={onClose}
      className={`alert-drawer ${expanded ? 'alert-drawer--expanded' : ''}`}
      title={
        alert ? (
          <div className="alert-drawer__title">
            <div className="alert-drawer__title-main">
              <span>{title}</span>
              <Tag color={severity.color}>{severity.label}</Tag>
              <Tag color={status.color}>{status.label}</Tag>
              <DetectionSourceTag detection={alert.detection} />
              {canReadJudgment ? (
                <JudgmentTag
                  judgment={alert.judgment}
                  showScore={false}
                  showFlags={false}
                />
              ) : null}
            </div>
          </div>
        ) : (
          '告警详情'
        )
      }
    >
      {alert && conclusion ? (
        <div className="alert-drawer__body">
          <Tabs
            activeKey={activeTab}
            onChange={setActiveTab}
            items={[
              {
                key: 'overview',
                label: '概览',
                children: (
                  <div className="alert-detail-stack">
                    <AlertOverview
                      key={alert.alert_id}
                      alert={alert}
                      title={title}
                      endpoint={endpointHostname || endpointId}
                      canReadJudgment={canReadJudgment}
                      canRunJudgment={canRunJudgment}
                      onOpenJudgment={() => setJudgmentExpanded(true)}
                      onRunJudgment={startJudgment}
                      onInvestigate={() => setActiveTab('disposition')}
                      onTriage={() => setActiveTab('disposition')}
                    />
                    {canReadJudgment ? (
                      <section className="alert-drawer__section">
                        <div className="alert-drawer__section-head">
                          <h3>上下文覆盖摘要</h3>
                          <span>只读 · 来自最新 AI 研判</span>
                        </div>
                        <LatestCoverageSummary
                          key={alert.alert_id}
                          alertId={alert.alert_id}
                          refreshKey={judgmentRunNonce}
                        />
                        <Collapse
                          size="small"
                          activeKey={judgmentExpanded ? ['judgment'] : []}
                          onChange={(keys) =>
                            setJudgmentExpanded(
                              (Array.isArray(keys) ? keys : [keys]).includes(
                                'judgment',
                              ),
                            )
                          }
                          items={[
                            {
                              key: 'judgment',
                              label: 'AI 研判详情',
                              children: (
                                <AlertJudgment
                                  key={alert.alert_id}
                                  alert={alert}
                                  canRead={canReadJudgment}
                                  canRun={canRunJudgment}
                                  canTriage={canTriage}
                                  runNonce={judgmentRunNonce}
                                />
                              ),
                            },
                          ]}
                        />
                      </section>
                    ) : null}
                  </div>
                ),
              },
              {
                key: 'context',
                label: '上下文',
                children: (
                  <div className="alert-detail-stack">
                    <section className="alert-drawer__section">
                      <div className="alert-drawer__section-head">
                        <h3>会话对话</h3>
                        <span>按需加载</span>
                      </div>
                      <AlertConversation key={alert.alert_id} alert={alert} />
                    </section>
                    <div className="alert-detail-grid">
                      <div className="alert-detail-stack">
                        <section className="alert-drawer__section">
                          <div className="alert-drawer__section-head">
                            <h3>命中依据</h3>
                          </div>
                          {reason ? (
                            <>
                              <Typography.Text type="secondary">
                                检测器上报的原始原因（英文）
                              </Typography.Text>
                              <Typography.Paragraph className="alert-drawer__reason">
                                {reason}
                              </Typography.Paragraph>
                            </>
                          ) : (
                            <Typography.Text type="secondary">
                              未上报命中原因。
                            </Typography.Text>
                          )}
                          {evidence.length ? (
                            itemList(evidence, 'alert-drawer__list', true)
                          ) : (
                            <Typography.Text type="secondary">
                              未上报证据。
                            </Typography.Text>
                          )}
                        </section>
                        <Descriptions
                          column={{ xs: 1, sm: 2 }}
                          size="small"
                          bordered
                          items={[
                            {
                              key: 'category',
                              label: '类别',
                              children: alert.detection?.category_label || '—',
                            },
                            {
                              key: 'control-point',
                              label: '控制点',
                              children: alert.control_point || '未上报',
                            },
                            {
                              key: 'effect',
                              label: '策略落地状态',
                              children: effect.note ? (
                                <Tooltip title={effect.note}>
                                  <Tag color={effect.color}>{effect.label}</Tag>
                                </Tooltip>
                              ) : (
                                <Tag color={effect.color}>{effect.label}</Tag>
                              ),
                            },
                            {
                              key: 'count',
                              label: '命中次数',
                              children: alert.count ?? '—',
                            },
                            {
                              key: 'first',
                              label: '首次出现',
                              children: formatAlertTime(alert.first_seen),
                            },
                            {
                              key: 'last',
                              label: '最近出现',
                              children: formatAlertTime(alert.last_seen),
                            },
                          ]}
                        />
                      </div>
                      <div className="alert-detail-stack">
                        <section className="alert-drawer__section">
                          <div className="alert-drawer__section-head">
                            <h3>上下文</h3>
                          </div>
                          <Descriptions
                            column={{ xs: 1, sm: 2 }}
                            size="small"
                            bordered
                            items={[
                              {
                                key: 'product',
                                label: 'AI Agent',
                                children:
                                  agentProductLabel(
                                    scopeValue(alert.scope, 'agent_product'),
                                  ) || '未提供',
                              },
                              {
                                key: 'endpoint',
                                label: '端点',
                                children: endpointId ? (
                                  <Link
                                    to={`/inventory/endpoints?endpoint=${encodeURIComponent(endpointId)}`}
                                  >
                                    {endpointText}
                                  </Link>
                                ) : (
                                  endpointText
                                ),
                              },
                              {
                                key: 'osuser',
                                label: 'OS 用户',
                                children:
                                  scopeValue(alert.scope, 'os_user_id') ||
                                  '未提供',
                              },
                              {
                                key: 'session',
                                label: '原生会话 ID',
                                children:
                                  scopeValue(alert.scope, 'session_id') ||
                                  '未提供',
                              },
                              {
                                key: 'policy',
                                label: '策略版本',
                                children: alert.policy_version || '未提供',
                              },
                            ]}
                          />
                        </section>
                        <section className="alert-drawer__section">
                          <div className="alert-drawer__section-head">
                            <h3>证据事件</h3>
                            <span>{evidenceEventIds.length} 条引用</span>
                          </div>
                          {evidenceEventIds.length ? (
                            <Space orientation="vertical" size={4}>
                              {evidenceEventIds.map((eventId) => (
                                <Typography.Text
                                  key={eventId}
                                  code
                                  copyable={{ text: eventId }}
                                >
                                  {eventId}
                                </Typography.Text>
                              ))}
                            </Space>
                          ) : (
                            <Typography.Text type="secondary">
                              未提供证据事件。
                            </Typography.Text>
                          )}
                          {link ? (
                            <div className="alert-drawer__link">
                              <Link to={link.to}>
                                <Button
                                  type="link"
                                  size="small"
                                  icon={<ArrowRightOutlined />}
                                >
                                  {link.label}
                                </Button>
                              </Link>
                            </div>
                          ) : null}
                        </section>
                      </div>
                    </div>
                  </div>
                ),
              },
              {
                key: 'detection',
                label: '检测',
                children: (
                  <div className="alert-detail-stack">
                    <section className="alert-drawer__section">
                      <div className="alert-drawer__section-head">
                        <h3>检测历史</h3>
                        <span>不可变的检测实例</span>
                      </div>
                      <AlertDetections key={alert.alert_id} alert={alert} />
                    </section>
                    {canReadJudgment ? (
                      <section className="alert-drawer__section">
                        <div className="alert-drawer__section-head">
                          <h3>家族检测</h3>
                          <span>按需加载 · 最多展示前 20 条</span>
                        </div>
                        <Collapse
                          size="small"
                          items={[
                            {
                              key: 'findings',
                              label: '展开家族检测 findings（只读）',
                              children: (
                                <div className="alert-detail-stack">
                                  <Typography.Text type="secondary">
                                    家族检测在告警详情中仅作只读展示，不提供确认/误报操作；告警处置请使用“处置”页签，finding
                                    级复核请在会话详情中完成。
                                  </Typography.Text>
                                  <DetectionFindings
                                    sessionId={scopeValue(
                                      alert.scope,
                                      'runtime_session_id',
                                    )}
                                    canRead={canReadJudgment}
                                    canTriage={false}
                                    maxRows={20}
                                    title="AI 语义检测结论"
                                  />
                                </div>
                              ),
                            },
                          ]}
                        />
                      </section>
                    ) : null}
                  </div>
                ),
              },
              {
                key: 'disposition',
                label: '处置',
                children: (
                  <div className="alert-detail-stack">
                    <AlertInvestigation key={alert.alert_id} alert={alert} />
                    <section className="alert-drawer__section">
                      <div className="alert-drawer__section-head">
                        <h3>当前处置状态</h3>
                      </div>
                      <Descriptions
                        column={1}
                        items={[
                          {
                            key: 'status',
                            label: '当前状态',
                            children: status.label,
                          },
                          {
                            key: 'assignee',
                            label: '负责人',
                            children: alert.assignee_id || '未分配',
                          },
                          {
                            key: 'updated',
                            label: '告警最近更新',
                            children: formatAlertTime(alert.updated_at),
                          },
                          {
                            key: 'comment',
                            label: '最近备注',
                            children: alert.comment || '暂无处置备注',
                          },
                        ]}
                      />
                    </section>
                    <section className="alert-drawer__section">
                      <div className="alert-drawer__section-head">
                        <h3>分诊</h3>
                      </div>
                      {!canTriage ? (
                        <Alert
                          type="warning"
                          showIcon
                          title="当前账号缺少 runtime:triage 权限"
                          description="仅可查看告警。"
                        />
                      ) : null}
                      <Form
                        key={alert.alert_id}
                        form={form}
                        layout="vertical"
                        initialValues={{ status: alert.status }}
                        onFinish={submit}
                        disabled={!canTriage || saving}
                      >
                        <Form.Item
                          name="status"
                          label="处置状态"
                          rules={[
                            { required: true, message: '请选择处置状态' },
                          ]}
                        >
                          <Select options={triageStatusOptions()} />
                        </Form.Item>
                        <Form.Item name="comment" label="备注">
                          <TextArea
                            rows={3}
                            maxLength={4000}
                            showCount
                            placeholder="记录判断依据、复核结论或后续动作"
                          />
                        </Form.Item>
                        {error ? (
                          <Alert type="error" showIcon title={error} />
                        ) : null}
                        <Button
                          type="primary"
                          htmlType="submit"
                          loading={saving}
                          disabled={!canTriage}
                        >
                          保存分诊
                        </Button>
                      </Form>
                    </section>
                  </div>
                ),
              },
            ]}
          />
        </div>
      ) : null}
    </Drawer>
  );
}
