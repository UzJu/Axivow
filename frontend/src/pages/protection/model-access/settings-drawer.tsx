import { CloudServerOutlined, WarningOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Badge,
  Button,
  Drawer,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  anyActionOptions,
  DEFAULT_BLOCKED_NOTICE,
  defaultActionOptions,
  failModeOptions,
  type LayerName,
  layerMeta,
  layerModeOptions,
  layerNames,
  renderNoticeTemplate,
} from './helpers';
import type {
  EgressLayerSummary,
  EgressPolicyDoc,
  EgressSummary,
} from './service';
import { useModelAccessStyles } from './styles';

type Props = {
  open: boolean;
  policy: EgressPolicyDoc | null;
  summary: EgressSummary | null;
  dirty: boolean;
  canDraft: boolean;
  canOpenPublish: boolean;
  busy: boolean;
  check: { ok: boolean; text: string } | null;
  onClose: () => void;
  onChange: (patch: Partial<EgressPolicyDoc>) => void;
  onEnforcement: (patch: Partial<EgressPolicyDoc['enforcement']>) => void;
  onValidate: () => void;
  onSave: () => void;
  onPublish: () => void;
};

function withLegacyAction(
  options: Array<{ value: string; label: string }>,
  value?: string,
) {
  if (!value || options.some((option) => option.value === value)) {
    return options;
  }
  return [
    ...options,
    {
      value,
      label: getIntl().formatMessage(
        {
          id: 'pages.protection.modelAccess.settings.legacyValue',
          defaultMessage: '{value}（旧值）',
        },
        { value },
      ),
    },
  ];
}

function layerReport(
  mode: string,
  row?: EgressLayerSummary,
): {
  tags: Array<{ key: string; label: string; color?: string }>;
  note?: string;
} {
  const intl = getIntl();
  if (mode === 'off') {
    const stale =
      row && (row.applied > 0 || row.partial > 0 || row.failed > 0)
        ? intl.formatMessage({
            id: 'pages.protection.modelAccess.settings.layerOffStale',
            defaultMessage: '终端仍上报已应用，可能是上一次策略留下的状态。',
          })
        : undefined;
    return {
      tags: [
        {
          key: 'off',
          label: intl.formatMessage({
            id: 'pages.protection.modelAccess.settings.layerOff',
            defaultMessage: '配置关闭',
          }),
        },
      ],
      note: stale,
    };
  }
  if (!row) {
    return {
      tags: [
        {
          key: 'none',
          label: intl.formatMessage({
            id: 'pages.protection.modelAccess.settings.noReport',
            defaultMessage: '无上报数据',
          }),
        },
      ],
    };
  }
  const total = row.applied + row.partial + row.failed + row.unsupported;
  if (total === 0) {
    return {
      tags: [
        {
          key: 'none',
          label: intl.formatMessage({
            id: 'pages.protection.modelAccess.settings.noReport',
            defaultMessage: '无上报数据',
          }),
        },
      ],
    };
  }
  if (row.unsupported > 0 && row.applied === 0 && row.partial === 0) {
    return {
      tags: [
        {
          key: 'unsupported',
          label: intl.formatMessage(
            {
              id: 'pages.protection.modelAccess.settings.unsupportedEndpoints',
              defaultMessage: '终端不支持 {count} 台',
            },
            { count: row.unsupported },
          ),
          color: 'default',
        },
      ],
      note:
        row.failed > 0
          ? intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.settings.failedEndpoints',
                defaultMessage: '{count} 台应用失败，需查看终端日志。',
              },
              { count: row.failed },
            )
          : undefined,
    };
  }
  const tags: Array<{ key: string; label: string; color?: string }> = [];
  if (row.applied > 0) {
    tags.push({
      key: 'applied',
      label: intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.settings.appliedCount',
          defaultMessage: '已应用 {count}',
        },
        { count: row.applied },
      ),
      color: 'green',
    });
  }
  if (row.partial > 0) {
    tags.push({
      key: 'partial',
      label: intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.settings.partialCount',
          defaultMessage: '部分应用 {count}',
        },
        { count: row.partial },
      ),
      color: 'orange',
    });
  }
  if (row.failed > 0) {
    tags.push({
      key: 'failed',
      label: intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.settings.failedCount',
          defaultMessage: '失败 {count}',
        },
        { count: row.failed },
      ),
      color: 'red',
    });
  }
  if (row.unsupported > 0) {
    tags.push({
      key: 'unsupported',
      label: intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.settings.unsupportedCount',
          defaultMessage: '不支持 {count}',
        },
        { count: row.unsupported },
      ),
    });
  }
  return { tags };
}

export default function SettingsDrawer({
  open,
  policy,
  summary,
  dirty,
  canDraft,
  canOpenPublish,
  busy,
  check,
  onClose,
  onChange,
  onEnforcement,
  onValidate,
  onSave,
  onPublish,
}: Props) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();

  const allowlistMode = policy?.default_action === 'block';
  const invalidUnknown =
    policy?.default_action === 'block' &&
    policy?.unknown_class_action === 'allow';

  return (
    <Drawer
      title={
        <div className={styles.drawerTitle}>
          <span>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.globalSettings',
              defaultMessage: '全局设置',
            })}
          </span>
          <Tag>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.settings.defaultBehavior',
              defaultMessage: '默认行为与执行层',
            })}
          </Tag>
          {dirty ? (
            <Badge
              status="processing"
              text={intl.formatMessage({
                id: 'pages.protection.modelAccess.settings.draftUnsaved',
                defaultMessage: '草稿未保存',
              })}
            />
          ) : null}
        </div>
      }
      open={open}
      onClose={onClose}
      size={720}
      destroyOnHidden
      footer={
        <div className={styles.footer}>
          <div>
            {check ? (
              <Typography.Text
                className={`${styles.check} ${
                  check.ok ? styles.checkOk : styles.checkBad
                }`}
              >
                {check.text}
              </Typography.Text>
            ) : (
              <Typography.Text className={styles.footerNote}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.settings.footerNote',
                  defaultMessage: '修改只进入草稿；发布后终端才会收到新策略。',
                })}
              </Typography.Text>
            )}
          </div>
          <Space size={8}>
            <Button onClick={onValidate} loading={busy}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.validate.button',
                defaultMessage: '校验',
              })}
            </Button>
            <Button
              onClick={onSave}
              loading={busy}
              disabled={!canDraft || !dirty}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.saveDraft',
                defaultMessage: '保存草稿',
              })}
            </Button>
            <Button
              type="primary"
              onClick={onPublish}
              disabled={!canOpenPublish}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.publishButton',
                defaultMessage: '发布…',
              })}
            </Button>
          </Space>
        </div>
      }
    >
      {!policy ? (
        <div className={styles.empty}>
          {intl.formatMessage({
            id: 'pages.protection.modelAccess.settings.policyNotLoaded',
            defaultMessage: '策略尚未加载。',
          })}
        </div>
      ) : (
        <>
          <div className={styles.drawerSection}>
            <div className={styles.drawerSectionHead}>
              <div>
                <h3 className={styles.sectionTitle}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.defaultBehaviorTitle',
                    defaultMessage: '默认行为',
                  })}
                </h3>
                <span className={styles.sectionHint}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.defaultBehaviorHint',
                    defaultMessage:
                      '未命中规则、运行时无法分类、策略过期是三种不同条件，分别展示实际动作。',
                  })}
                </span>
              </div>
            </div>

            <div className={styles.settingsRow}>
              <div>
                <div className={styles.settingsLabel}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unmatched',
                    defaultMessage: '未命中规则',
                  })}
                </div>
                <div className={styles.settingsDesc}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unmatchedDesc',
                    defaultMessage:
                      '地址不匹配任何规则时，端点按默认动作处理。允许表示放行。',
                  })}
                </div>
              </div>
              <div>
                <Select
                  aria-label={intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unmatchedAria',
                    defaultMessage: '未命中规则的默认动作',
                  })}
                  style={{ width: '100%' }}
                  value={policy.default_action}
                  options={withLegacyAction(
                    defaultActionOptions,
                    policy.default_action,
                  )}
                  onChange={(value) => onChange({ default_action: value })}
                />
                <div className={styles.formHint}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unmatchedHint',
                    defaultMessage:
                      '选择“阻断”会启用白名单语义；后端当前未启用白名单发布，发布会失败。',
                  })}
                </div>
              </div>
            </div>

            <div className={styles.settingsRow}>
              <div>
                <div className={styles.settingsLabel}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unclassified',
                    defaultMessage: '未分类地址',
                  })}
                </div>
                <div className={styles.settingsDesc}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unclassifiedDesc',
                    defaultMessage:
                      '运行时无法判断归属的地址（不是“手动添加但尚未采集”的采集状态）。',
                  })}
                </div>
              </div>
              <div>
                <Select
                  aria-label={intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unclassifiedAria',
                    defaultMessage: '未分类地址动作',
                  })}
                  style={{ width: '100%' }}
                  value={policy.unknown_class_action}
                  options={withLegacyAction(
                    anyActionOptions,
                    policy.unknown_class_action,
                  )}
                  onChange={(value) =>
                    onChange({ unknown_class_action: value })
                  }
                />
                <div className={styles.formHint}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.unclassifiedHint',
                    defaultMessage:
                      '该字段会随策略保存；当前端点出口决策没有读取地址分类结果，未命中规则时仍按上方的默认动作处理。',
                  })}
                </div>
              </div>
            </div>

            <div className={styles.settingsRow}>
              <div>
                <div className={styles.settingsLabel}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.expiry',
                    defaultMessage: '策略过期',
                  })}
                </div>
                <div className={styles.settingsDesc}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.expiryDesc',
                    defaultMessage:
                      '终端无法获得新策略且当前快照过期时，按故障模式处理。',
                  })}
                </div>
              </div>
              <div>
                <Select
                  aria-label={intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.expiryAria',
                    defaultMessage: '策略过期行为',
                  })}
                  style={{ width: '100%' }}
                  value={policy.enforcement.fail_mode}
                  options={failModeOptions}
                  onChange={(value) => onEnforcement({ fail_mode: value })}
                />
                <div className={styles.formHint}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.expiryHint',
                    defaultMessage:
                      '保留规则等于故障关闭；撤销规则等于策略到期即放行。',
                  })}
                </div>
              </div>
            </div>

            {allowlistMode ? (
              <Alert
                type="warning"
                showIcon
                icon={<WarningOutlined />}
                title={intl.formatMessage({
                  id: 'pages.protection.modelAccess.settings.allowlistTitle',
                  defaultMessage: '白名单模式尚未启用',
                })}
                description={intl.formatMessage({
                  id: 'pages.protection.modelAccess.settings.allowlistDesc',
                  defaultMessage:
                    '默认动作是阻断时，后端会拒绝发布，避免未列出的地址全部被阻断。请改为默认允许并添加显式阻断规则。',
                })}
              />
            ) : null}
            {invalidUnknown ? (
              <Alert
                type="error"
                showIcon
                title={intl.formatMessage({
                  id: 'pages.protection.modelAccess.settings.invalidTitle',
                  defaultMessage: '当前组合无法通过校验',
                })}
                description={intl.formatMessage({
                  id: 'pages.protection.modelAccess.settings.invalidDesc',
                  defaultMessage:
                    '默认动作为阻断时，未分类地址不能是允许；请调整后再校验或发布。',
                })}
              />
            ) : null}
          </div>

          <div className={styles.drawerSection}>
            <div className={styles.drawerSectionHead}>
              <div>
                <h3 className={styles.sectionTitle}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.noticeTitle',
                    defaultMessage: '拦截提示',
                  })}
                </h3>
                <span className={styles.sectionHint}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.noticeHint',
                    defaultMessage:
                      '终端本地拦截请求时，AI Agent 界面显示的说明。留空使用默认文案。',
                  })}
                </span>
              </div>
            </div>
            <div className={styles.settingsRow}>
              <div>
                <div className={styles.settingsLabel}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.noticeLabel',
                    defaultMessage: '拦截说明',
                  })}
                </div>
                <div className={styles.settingsDesc}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.noticeDesc',
                    defaultMessage:
                      '随策略下发；修改后需重新发布，终端下一次同步策略后生效。',
                  })}
                </div>
              </div>
              <div>
                <Input.TextArea
                  aria-label={intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.noticeAria',
                    defaultMessage: '拦截提示文案',
                  })}
                  value={policy.notice?.blocked ?? ''}
                  placeholder={DEFAULT_BLOCKED_NOTICE}
                  autoSize={{ minRows: 2, maxRows: 4 }}
                  maxLength={300}
                  showCount
                  onChange={(event) =>
                    onChange({
                      notice: {
                        ...(policy.notice ?? {}),
                        blocked: event.target.value,
                      },
                    })
                  }
                />
                <div className={styles.formHint}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.noticePlaceholders',
                    defaultMessage:
                      "可用占位符：'{address}'、'{host}'、'{port}'、'{rule}'；'{rule}' 会渲染为命中的规则或“默认动作”。不能包含换行。",
                  })}
                </div>
                <Typography.Text type="secondary" className={styles.formHint}>
                  {intl.formatMessage(
                    {
                      id: 'pages.protection.modelAccess.settings.noticePreview',
                      defaultMessage: '预览：{text}',
                    },
                    {
                      text: renderNoticeTemplate(policy.notice?.blocked, {
                        host: 'api.example.com',
                        port: 443,
                        rule: 'block-api-example-com-443',
                      }),
                    },
                  )}
                </Typography.Text>
              </div>
            </div>
          </div>

          <div className={styles.drawerSection}>
            <div className={styles.drawerSectionHead}>
              <div>
                <h3 className={styles.sectionTitle}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.layersTitle',
                    defaultMessage: '执行层',
                  })}
                </h3>
                <span className={styles.sectionHint}>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.layersHint',
                    defaultMessage:
                      '配置方式决定端点可以在哪些层执行；终端状态来自端点上报。配置关闭、终端不支持、无上报数据是三种不同状态。',
                  })}
                </span>
              </div>
            </div>
            <Table<LayerName>
              size="small"
              rowKey={(layer) => layer}
              dataSource={[...layerNames]}
              pagination={false}
              columns={[
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.layer',
                    defaultMessage: '执行层',
                  }),
                  key: 'layer',
                  width: 190,
                  render: (_, layer) => (
                    <div className={styles.stack}>
                      <Tooltip title={layerMeta[layer].limitation}>
                        <span>{layerMeta[layer].label}</span>
                      </Tooltip>
                      <span className={styles.cellNote}>
                        {layerMeta[layer].hint}
                      </span>
                    </div>
                  ),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.layerMode',
                    defaultMessage: '执行方式',
                  }),
                  key: 'mode',
                  width: 140,
                  render: (_, layer) => (
                    <Select
                      size="small"
                      aria-label={intl.formatMessage(
                        {
                          id: 'pages.protection.modelAccess.settings.layerModeAria',
                          defaultMessage: '{layer}执行方式',
                        },
                        { layer: layerMeta[layer].label },
                      )}
                      style={{ width: 112 }}
                      value={policy.enforcement[layer]}
                      options={layerModeOptions}
                      onChange={(value) => onEnforcement({ [layer]: value })}
                    />
                  ),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.settings.layerReport',
                    defaultMessage: '终端上报',
                  }),
                  key: 'report',
                  render: (_, layer) => {
                    const row = summary?.by_layer?.find(
                      (entry) => entry.layer === layer,
                    );
                    const report = layerReport(policy.enforcement[layer], row);
                    return (
                      <div className={styles.stack}>
                        <div className={styles.layerStatus}>
                          {report.tags.map((tag) => (
                            <Tag color={tag.color} key={tag.key}>
                              {tag.label}
                            </Tag>
                          ))}
                        </div>
                        {report.note ? (
                          <span className={styles.cellNote}>{report.note}</span>
                        ) : null}
                      </div>
                    );
                  },
                },
              ]}
            />
            <Typography.Text type="secondary" className={styles.formHint}>
              <CloudServerOutlined />{' '}
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.settings.layerFooter',
                defaultMessage:
                  '下发与执行是两种状态：执行层只在终端实际声明能力并验证通过后生效。未上报数据的层无法判断是否生效；配置关闭的层不会执行规则。端点上报的已应用/部分应用才会进入地址执行结果。',
              })}
            </Typography.Text>
          </div>
        </>
      )}
    </Drawer>
  );
}
