import { SendOutlined, StopOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import { Alert, Descriptions, Modal, Radio, Tag, Typography } from 'antd';
import type { ReactNode } from 'react';
import {
  diffPolicies,
  policyHasBlock,
  type RuleDiff,
  rulePortsText,
  ruleScopeText,
} from './helpers';
import type {
  EgressPolicyDoc,
  EgressPolicyResponse,
  EgressRule,
  EgressSummary,
} from './service';
import { useModelAccessStyles } from './styles';

type Props = {
  open: boolean;
  policy: EgressPolicyDoc | null;
  origin: EgressPolicyDoc | null;
  originRevision: number;
  summary: EgressSummary | null;
  data: EgressPolicyResponse | null;
  mode: 'observe' | 'block';
  canPublishObserve: boolean;
  canPublishBlock: boolean;
  busy: boolean;
  onModeChange: (mode: 'observe' | 'block') => void;
  onClose: () => void;
  onPublish: () => void;
};

function actionLabel(action: string) {
  const intl = getIntl();
  if (action === 'block') {
    return intl.formatMessage({
      id: 'pages.protection.modelAccess.action.block',
      defaultMessage: '阻断',
    });
  }
  if (action === 'allow') {
    return intl.formatMessage({
      id: 'pages.protection.modelAccess.action.allow',
      defaultMessage: '允许',
    });
  }
  return intl.formatMessage({
    id: 'pages.protection.modelAccess.action.observe',
    defaultMessage: '观察',
  });
}

function RuleLine({ rule, tone }: { rule: EgressRule; tone?: string }) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();
  const scope = ruleScopeText(rule);
  return (
    <div className={styles.diffItem}>
      <div className={styles.diffHead}>
        <Tag color={tone}>{actionLabel(rule.action)}</Tag>
        <span className={styles.mono}>{rule.id}</span>
      </div>
      <div className={styles.diffMeta}>
        {intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.publish.hostsPorts',
            defaultMessage: '主机 {hosts} · 端口 {ports}',
          },
          { hosts: rule.hosts.join('、'), ports: rulePortsText(rule) },
        )}
      </div>
      <div className={styles.diffMeta}>
        {scope.endpoints} · {scope.products}
      </div>
    </div>
  );
}

function ModifiedLine({
  before,
  after,
}: {
  before: EgressRule;
  after: EgressRule;
}) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();
  const oldScope = ruleScopeText(before);
  const newScope = ruleScopeText(after);
  return (
    <div className={styles.diffItem}>
      <div className={styles.diffHead}>
        <Tag color={after.action === 'block' ? 'red' : undefined}>
          {actionLabel(after.action)}
        </Tag>
        <span className={styles.mono}>{after.id}</span>
      </div>
      <div className={styles.diffMeta}>
        {intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.publish.before',
            defaultMessage:
              '修改前：{hosts} · 端口 {ports} · {endpoints} · {products}',
          },
          {
            hosts: before.hosts.join('、'),
            ports: rulePortsText(before),
            endpoints: oldScope.endpoints,
            products: oldScope.products,
          },
        )}
      </div>
      <div className={styles.diffMeta}>
        {intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.publish.after',
            defaultMessage:
              '修改后：{hosts} · 端口 {ports} · {endpoints} · {products}',
          },
          {
            hosts: after.hosts.join('、'),
            ports: rulePortsText(after),
            endpoints: newScope.endpoints,
            products: newScope.products,
          },
        )}
      </div>
    </div>
  );
}

function DiffSection({
  title,
  count,
  children,
}: {
  title: string;
  count: number;
  children: ReactNode;
}) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();
  if (count === 0) return null;
  return (
    <div className={styles.drawerSection}>
      <div className={styles.drawerSectionHead}>
        <div className={styles.drawerSectionTitle}>
          {intl.formatMessage(
            {
              id: 'pages.protection.modelAccess.publish.sectionCount',
              defaultMessage: '{title} {count} 条',
            },
            { title, count },
          )}
        </div>
      </div>
      <div className={styles.ruleList}>{children}</div>
    </div>
  );
}

function DiffBody({
  diff,
  policy,
  originRevision,
}: {
  diff: RuleDiff;
  policy: EgressPolicyDoc;
  originRevision: number;
}) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();
  const total = diff.added.length + diff.modified.length + diff.removed.length;
  if (total === 0) {
    return (
      <Typography.Text type="secondary" className={styles.cellNote}>
        {intl.formatMessage({
          id: 'pages.protection.modelAccess.publish.noRuleChanges',
          defaultMessage:
            '规则内容没有变化；本次发布只会更新发布模式或重新发布相同规则，仍会生成新的策略修订并等待终端回执。',
        })}
      </Typography.Text>
    );
  }
  return (
    <>
      <DiffSection
        title={intl.formatMessage({
          id: 'pages.protection.modelAccess.publish.addedRules',
          defaultMessage: '新增规则',
        })}
        count={diff.added.length}
      >
        {diff.added.map((rule) => (
          <RuleLine key={rule.id} rule={rule} tone="red" />
        ))}
      </DiffSection>
      <DiffSection
        title={intl.formatMessage({
          id: 'pages.protection.modelAccess.publish.modifiedRules',
          defaultMessage: '修改规则',
        })}
        count={diff.modified.length}
      >
        {diff.modified.map((entry) => (
          <ModifiedLine
            key={entry.after.id}
            before={entry.before}
            after={entry.after}
          />
        ))}
      </DiffSection>
      <DiffSection
        title={intl.formatMessage({
          id: 'pages.protection.modelAccess.publish.removedRules',
          defaultMessage: '移除规则',
        })}
        count={diff.removed.length}
      >
        {diff.removed.map((rule) => (
          <RuleLine key={rule.id} rule={rule} tone="default" />
        ))}
      </DiffSection>
      {diff.removed.length > 0 ? (
        <Typography.Text type="secondary" className={styles.cellNote}>
          {intl.formatMessage(
            {
              id: 'pages.protection.modelAccess.publish.removedNote',
              defaultMessage:
                '移除后的处理：发布后，被移除规则不再命中。若地址没有其他规则匹配，将按默认动作「{action}」处理；同时命中的其他规则仍由端点执行层按已发布策略判定。',
            },
            {
              action: intl.formatMessage(
                policy.default_action === 'block'
                  ? {
                      id: 'pages.protection.modelAccess.action.block',
                      defaultMessage: '阻断',
                    }
                  : {
                      id: 'pages.protection.modelAccess.action.allow',
                      defaultMessage: '允许',
                    },
              ),
            },
          )}
        </Typography.Text>
      ) : null}
      <div className={styles.cellNote}>
        {intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.publish.diffBase',
            defaultMessage:
              '规则变更相对已发布修订 #{revision}。若在其它窗口保存过草稿，请刷新后重新核对。',
          },
          { revision: originRevision || 0 },
        )}
      </div>
    </>
  );
}

export default function PublishModal({
  open,
  policy,
  origin,
  originRevision,
  summary,
  data,
  mode,
  canPublishObserve,
  canPublishBlock,
  busy,
  onModeChange,
  onClose,
  onPublish,
}: Props) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();
  const hasBlock = policyHasBlock(policy);
  const allowlistMode = policy?.default_action === 'block';
  const blockAllowed = hasBlock && !allowlistMode && canPublishBlock;
  const diff = diffPolicies(origin, policy);
  const blockCount =
    policy?.rules.filter((rule) => rule.action === 'block').length ?? 0;

  const okDisabled =
    !policy ||
    allowlistMode ||
    (mode === 'block' && !blockAllowed) ||
    (mode === 'observe' && !canPublishObserve);

  return (
    <Modal
      title={intl.formatMessage({
        id: 'pages.protection.modelAccess.publish.title',
        defaultMessage: '发布模型访问控制策略',
      })}
      open={open}
      onCancel={onClose}
      onOk={onPublish}
      okText={intl.formatMessage(
        mode === 'block'
          ? {
              id: 'pages.protection.modelAccess.publish.asBlock',
              defaultMessage: '发布为阻断',
            }
          : {
              id: 'pages.protection.modelAccess.publish.asObserve',
              defaultMessage: '发布为观察',
            },
      )}
      okButtonProps={{ danger: mode === 'block', disabled: okDisabled }}
      confirmLoading={busy}
      width={720}
      destroyOnHidden
    >
      <div className={styles.publish}>
        <div className={styles.publishSummary}>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.rulesCount',
                defaultMessage: '规则 {count} 条',
              },
              { count: policy?.rules.length ?? 0 },
            )}
          </span>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.blockCount',
                defaultMessage: '阻断规则 {count} 条',
              },
              { count: blockCount },
            )}
          </span>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.currentRevision',
                defaultMessage: '当前策略修订 #{revision}',
              },
              { revision: data?.revision ?? '—' },
            )}
          </span>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.publishedRevision',
                defaultMessage: '已发布修订 {revision}',
              },
              {
                revision: originRevision
                  ? `#${originRevision}`
                  : intl.formatMessage({
                      id: 'pages.protection.modelAccess.publish.notPublished',
                      defaultMessage: '未发布',
                    }),
              },
            )}
          </span>
        </div>

        {data?.delivery_readiness ? (
          <Typography.Text
            type="secondary"
            className={styles.cellNote}
            style={{ display: 'block', marginBottom: 12 }}
          >
            {intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.readiness',
                defaultMessage:
                  '终端可接收性：共 {total} 台终端，支持 {supported} 台 · 待验证 {pending} 台 · 不支持 {unsupported} 台。',
              },
              {
                total: data.delivery_readiness.total,
                supported: data.delivery_readiness.supported,
                pending: data.delivery_readiness.pending_review,
                unsupported: data.delivery_readiness.unsupported,
              },
            )}
            {data.delivery_readiness.total > 0 &&
            data.delivery_readiness.supported === 0
              ? intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.noReceivers',
                  defaultMessage:
                    '当前没有终端可接收出口策略：发布只会更新控制台修订并等待回执，egress 规则会被投递层扣留，终端不会收到；终端升级到支持出口控制的 Agent 版本并重新上报能力后会自动下发，不需要手动改配置。',
                })
              : ''}
          </Typography.Text>
        ) : null}

        <Radio.Group
          value={mode}
          onChange={(event) => onModeChange(event.target.value)}
          className={styles.publishGroup}
        >
          <Radio
            value="block"
            disabled={!blockAllowed}
            className={`${styles.publishRadio} ${
              mode === 'block' ? styles.publishRadioActive : ''
            }`}
          >
            <strong>
              <StopOutlined />{' '}
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.publish.asBlock',
                defaultMessage: '发布为阻断',
              })}
            </strong>
            <em>
              {allowlistMode
                ? intl.formatMessage({
                    id: 'pages.protection.modelAccess.publish.allowlistMode',
                    defaultMessage: '白名单模式尚未启用，无法发布阻断。',
                  })
                : hasBlock
                  ? intl.formatMessage({
                      id: 'pages.protection.modelAccess.publish.blockHint',
                      defaultMessage:
                        '命中规则的地址在已验证终端执行层被阻断。需要 policies:publish_block 权限。',
                    })
                  : intl.formatMessage({
                      id: 'pages.protection.modelAccess.publish.noBlockRules',
                      defaultMessage:
                        '当前策略没有阻断规则，不能以阻断模式发布。',
                    })}
              {!allowlistMode && hasBlock && !canPublishBlock
                ? intl.formatMessage({
                    id: 'pages.protection.modelAccess.publish.missingBlockPermission',
                    defaultMessage: ' 当前账号缺少发布阻断权限。',
                  })
                : ''}
            </em>
          </Radio>
          <Radio
            value="observe"
            disabled={!canPublishObserve}
            className={`${styles.publishRadio} ${
              mode === 'observe' ? styles.publishRadioActive : ''
            }`}
          >
            <strong>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.publish.asObserve',
                defaultMessage: '发布为观察',
              })}
            </strong>
            <em>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.publish.observeHint',
                defaultMessage:
                  '下发并记录执行证据，不阻断访问；建议先用观察确认终端覆盖范围。',
              })}
              {!canPublishObserve
                ? intl.formatMessage({
                    id: 'pages.protection.modelAccess.publish.missingObservePermission',
                    defaultMessage: ' 当前账号缺少发布观察权限。',
                  })
                : ''}
            </em>
          </Radio>
        </Radio.Group>

        {allowlistMode ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.protection.modelAccess.publish.allowlistTitle',
              defaultMessage: '白名单模式尚未启用，无法发布',
            })}
            description={intl.formatMessage({
              id: 'pages.protection.modelAccess.publish.allowlistDescription',
              defaultMessage:
                '默认动作为阻断时，后端会拒绝任何模式的发布，避免未列出的地址全部被阻断。请先在全局设置中改为默认允许，并添加显式阻断规则。',
            })}
          />
        ) : null}

        {mode === 'block' ? (
          <Typography.Text type="secondary" className={styles.cellNote}>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.publish.blockNote',
              defaultMessage:
                '阻断只对已下发并应用策略的终端生效，发布成功后仍需核对终端回执与地址执行证据。',
            })}
          </Typography.Text>
        ) : null}

        {policy ? (
          <DiffBody
            diff={diff}
            policy={policy}
            originRevision={originRevision}
          />
        ) : null}

        <div className={styles.drawerSection}>
          <div className={styles.drawerSectionHead}>
            <div>
              <div className={styles.drawerSectionTitle}>
                <SendOutlined />{' '}
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.deliveryTitle',
                  defaultMessage: '下发条件与回执',
                })}
              </div>
              <span className={styles.drawerHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.deliveryHint',
                  defaultMessage:
                    '控制台发布成功、终端下发成功和观测到实际阻断是三种不同状态。',
                })}
              </span>
            </div>
          </div>
          <Descriptions
            size="small"
            bordered
            column={1}
            items={[
              {
                key: 'condition',
                label: intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.condition',
                  defaultMessage: '可下发条件',
                }),
                children: intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.conditionDetail',
                  defaultMessage:
                    '终端需为支持出口控制的 Agent 版本（安装/升级后自动声明 policy:egress:v1=supported）；未声明或显式关闭能力的终端会被扣留并显示“未下发”。',
                }),
              },
              {
                key: 'receipt',
                label: intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.receipt',
                  defaultMessage: '终端回执',
                }),
                children: summary
                  ? intl.formatMessage(
                      {
                        id: 'pages.protection.modelAccess.publish.receiptDetail',
                        defaultMessage:
                          '当前组织已上报的终端×地址证据中：阻断 {blocked} 条、未生效 {unenforced} 条、仅观察 {observe} 条、未下发 {withheld} 条。发布后以新的回执为准。',
                      },
                      {
                        blocked: summary.blocked,
                        unenforced: summary.unenforced,
                        observe: summary.observe_only,
                        withheld: summary.withheld,
                      },
                    )
                  : intl.formatMessage({
                      id: 'pages.protection.modelAccess.publish.noReceipt',
                      defaultMessage:
                        '尚未读取到终端出口证据；发布后可在模型地址列表查看回执。',
                    }),
              },
              {
                key: 'terminal',
                label: intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.terminalCapability',
                  defaultMessage: '单台终端能力',
                }),
                children: intl.formatMessage({
                  id: 'pages.protection.modelAccess.publish.terminalCapabilityDetail',
                  defaultMessage:
                    '本页不推断单台终端是否满足下发条件；以模型地址详情中的终端证据为准。',
                }),
              },
            ]}
          />
        </div>

        {hasBlock ? (
          <Typography.Text className={styles.cellNote}>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.publish.blockAddresses',
              defaultMessage: '当前规则中的阻断地址：',
            })}
            {policy?.rules
              .filter((rule) => rule.action === 'block')
              .slice(0, 4)
              .map(
                (rule) => `${rule.hosts.join('、')}（${rulePortsText(rule)}）`,
              )
              .join('；')}
            {blockCount > 4
              ? intl.formatMessage(
                  {
                    id: 'pages.protection.modelAccess.publish.moreBlockRules',
                    defaultMessage: ' 等 {count} 条',
                  },
                  { count: blockCount },
                )
              : ''}
          </Typography.Text>
        ) : null}
      </div>
    </Modal>
  );
}
