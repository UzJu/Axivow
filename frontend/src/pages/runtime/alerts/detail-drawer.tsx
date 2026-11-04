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
  RuntimeAlertRuleInfo,
  RuntimeAlertStatus,
} from '@/services/axivow/alerts';
import { triageRuntimeAlert } from '@/services/axivow/alerts';
import AlertConversation from './alert-conversation';
import AlertDetections from './alert-detections';
import DetectionFindings from '../detection-findings';
import AlertInvestigation from './investigation';
import AlertJudgment from './judgment';
import { DetectionSourceTag, JudgmentTag } from './judgment-ui';
import {
  agentProductLabel,
  conclusionMeta,
  detectionMethodMeta,
  effectMeta,
  formatAlertTime,
  ruleDetection,
  ruleModeMeta,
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

export default function AlertDetailDrawer({
  alert,
  canTriage,
  canRunJudgment,
  canReadJudgment,
  ruleCatalog,
  endpointNames,
  onClose,
  onUpdated,
}: {
  alert: RuntimeAlert | null;
  canTriage: boolean;
  canRunJudgment: boolean;
  /** 缺少 runtime:judgment_read 时不渲染 AI 研判列/摘要/Tab。 */
  canReadJudgment: boolean;
  /** builtin_rules 目录（规则标题与检测逻辑）；不可用时为空映射。 */
  ruleCatalog?: ReadonlyMap<string, RuntimeAlertRuleInfo>;
  /** endpoint_id → hostname；加载失败时为空映射，页面回退展示 ID。 */
  endpointNames?: ReadonlyMap<string, string>;
  onClose: () => void;
  onUpdated: (alert: RuntimeAlert) => void;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<TriageValues>();
  const [expanded, setExpanded] = useState(false);
  const [activeTab, setActiveTab] = useState('overview');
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
    setJudgmentRun({ alertId: alert?.alert_id, nonce: 0 });
  }, [alert?.alert_id]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!alert) return;
    form.setFieldsValue({
      status: alert.status as RuntimeAlertStatus,
      comment: '',
    });
    setError('');
  }, [alert?.alert_id, form]);

  const effect = effectMeta(alert?.effect_status);
  const status = statusMeta(alert?.status);
  const severity = severityMeta(alert?.severity);
  const ruleSeverity = severityMeta(alert?.rule_severity);
  const ruleMode = ruleModeMeta(alert?.rule_mode);
  const title = alert?.detection?.display_title ?? '';
  const detection = ruleDetection(alert?.rule_id, ruleCatalog);
  const ruleSummary = alert
    ? ruleCatalog?.get(alert.rule_id)?.description
    : undefined;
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
    setActiveTab('judgment');
    // 概要块的“发起 AI 研判”切换到 Tab 并触发一次轮询；已挂载时不重复触发。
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
            <Button type="primary" onClick={() => setActiveTab('triage')}>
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
            {alert.rule_id ? (
              <Typography.Text code className="alert-drawer__rule-id">
                {alert.rule_id}
              </Typography.Text>
            ) : null}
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
                label: '告警概览',
                children: (
                  <AlertOverview
                    key={alert.alert_id}
                    alert={alert}
                    title={title}
                    endpoint={endpointHostname || endpointId}
                    canReadJudgment={canReadJudgment}
                    canRunJudgment={canRunJudgment}
                    onOpenJudgment={() => setActiveTab('judgment')}
                    onRunJudgment={startJudgment}
                    onInvestigate={() => setActiveTab('investigation')}
                    onTriage={() => setActiveTab('triage')}
                  />
                ),
              },
              {
                key: 'conversation',
                label: '会话对话',
                children: (
                  <AlertConversation key={alert.alert_id} alert={alert} />
                ),
              },
              {
                key: 'detections',
                label: '检测历史',
                children: (
                  <AlertDetections key={alert.alert_id} alert={alert} />
                ),
              },
              ...(canReadJudgment
                ? [
                    {
                      key: 'detection-findings',
                      label: '家族检测',
                      children: (
                        <DetectionFindings
                          sessionId={scopeValue(alert.scope, 'runtime_session_id')}
                          canRead={canReadJudgment}
                          canTriage={canTriage}
                          title="AI 语义检测结论"
                        />
                      ),
                    },
                    {
                      key: 'judgment',
                      label: 'AI 研判',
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
                  ]
                : []),
              {
                key: 'technical',
                label: '证据与字段',
                children: (
                  <div className="alert-detail-grid">
                    <div className="alert-detail-stack">
                      {' '}
                      <section className="alert-drawer__section">
                        <div className="alert-drawer__section-head">
                          <h3>命中依据</h3>
                        </div>
                        {ruleSummary ? (
                          <Typography.Paragraph>
                            {ruleSummary}
                          </Typography.Paragraph>
                        ) : null}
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
                      </section>{' '}
                      <Descriptions
                        column={{ xs: 1, sm: 2 }}
                        size="small"
                        bordered
                        items={[
                          {
                            key: 'rule',
                            label: '规则',
                            children: (
                              <div className="alert-drawer__rule">
                                <span className="alert-drawer__rule-title">
                                  {title}
                                </span>
                                {alert.rule_id ? (
                                  <Typography.Text
                                    code
                                    className="alert-drawer__rule-id"
                                  >
                                    {alert.rule_id}
                                  </Typography.Text>
                                ) : null}
                              </div>
                            ),
                          },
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
                            key: 'rule-severity',
                            label: '规则严重度',
                            children: alert.rule_severity ? (
                              <Tag color={ruleSeverity.color}>
                                {ruleSeverity.label}
                              </Tag>
                            ) : (
                              '未上报'
                            ),
                          },
                          {
                            key: 'rule-mode',
                            label: '执行模式',
                            children: alert.rule_mode ? (
                              <Tag color={ruleMode.color}>{ruleMode.label}</Tag>
                            ) : (
                              '未上报'
                            ),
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
                      {' '}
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
                      </section>{' '}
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
                ),
              },
              {
                key: 'investigation',
                label: '关联调查',
                children: (
                  <AlertInvestigation
                    key={alert.alert_id}
                    alert={alert}
                    ruleCatalog={ruleCatalog}
                  />
                ),
              },
              {
                key: 'rule',
                label: '检测规则',
                children: (
                  <div className="alert-detail-stack">
                    {' '}
                    <section className="alert-drawer__section">
                      <div className="alert-drawer__section-head">
                        <h3>检测逻辑</h3>
                        <span>当前规则目录 · 非命中时快照</span>
                      </div>
                      {detection ? (
                        <div className="alert-drawer__detection">
                          <div className="alert-drawer__detection-row">
                            <span className="alert-drawer__detection-label">
                              检测方法
                            </span>
                            <Tag
                              color={
                                detectionMethodMeta(detection.method).color
                              }
                            >
                              {detectionMethodMeta(detection.method).label}
                            </Tag>
                          </div>
                          <div className="alert-drawer__detection-row">
                            <span className="alert-drawer__detection-label">
                              检测信号
                            </span>
                            {detection.signals.length ? (
                              itemList(
                                detection.signals,
                                'alert-drawer__list',
                                false,
                              )
                            ) : (
                              <Typography.Text type="secondary">
                                未上报
                              </Typography.Text>
                            )}
                          </div>
                          <div className="alert-drawer__detection-row">
                            <span className="alert-drawer__detection-label">
                              局限
                            </span>
                            {detection.limitations.length ? (
                              itemList(
                                detection.limitations,
                                'alert-drawer__list',
                                false,
                              )
                            ) : (
                              <Typography.Text type="secondary">
                                未上报
                              </Typography.Text>
                            )}
                          </div>
                        </div>
                      ) : (
                        <Typography.Text type="secondary">
                          未上报检测逻辑。
                        </Typography.Text>
                      )}
                    </section>
                    <Link to="/protection/runtime">
                      查看运行时防护配置 <ArrowRightOutlined />
                    </Link>
                  </div>
                ),
              },
              {
                key: 'triage',
                forceRender: true,
                label: '处置',
                children: (
                  <div className="alert-detail-stack">
                    <Descriptions
                      title="当前处置状态"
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
