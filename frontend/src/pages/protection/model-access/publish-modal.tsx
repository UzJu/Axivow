import { SendOutlined, StopOutlined } from '@ant-design/icons';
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
  if (action === 'block') return '阻断';
  if (action === 'allow') return '允许';
  return '观察';
}

function RuleLine({ rule, tone }: { rule: EgressRule; tone?: string }) {
  const { styles } = useModelAccessStyles();
  const scope = ruleScopeText(rule);
  return (
    <div className={styles.diffItem}>
      <div className={styles.diffHead}>
        <Tag color={tone}>{actionLabel(rule.action)}</Tag>
        <span className={styles.mono}>{rule.id}</span>
      </div>
      <div className={styles.diffMeta}>
        主机 {rule.hosts.join('、')} · 端口 {rulePortsText(rule)}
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
        修改前：{before.hosts.join('、')} · 端口 {rulePortsText(before)} ·{' '}
        {oldScope.endpoints} · {oldScope.products}
      </div>
      <div className={styles.diffMeta}>
        修改后：{after.hosts.join('、')} · 端口 {rulePortsText(after)} ·{' '}
        {newScope.endpoints} · {newScope.products}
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
  const { styles } = useModelAccessStyles();
  if (count === 0) return null;
  return (
    <div className={styles.drawerSection}>
      <div className={styles.drawerSectionHead}>
        <div className={styles.drawerSectionTitle}>
          {title} {count} 条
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
  const { styles } = useModelAccessStyles();
  const total = diff.added.length + diff.modified.length + diff.removed.length;
  if (total === 0) {
    return (
      <Typography.Text type="secondary" className={styles.cellNote}>
        规则内容没有变化；本次发布只会更新发布模式或重新发布相同规则，仍会生成新的策略修订并等待终端回执。
      </Typography.Text>
    );
  }
  return (
    <>
      <DiffSection title="新增规则" count={diff.added.length}>
        {diff.added.map((rule) => (
          <RuleLine key={rule.id} rule={rule} tone="red" />
        ))}
      </DiffSection>
      <DiffSection title="修改规则" count={diff.modified.length}>
        {diff.modified.map((entry) => (
          <ModifiedLine
            key={entry.after.id}
            before={entry.before}
            after={entry.after}
          />
        ))}
      </DiffSection>
      <DiffSection title="移除规则" count={diff.removed.length}>
        {diff.removed.map((rule) => (
          <RuleLine key={rule.id} rule={rule} tone="default" />
        ))}
      </DiffSection>
      {diff.removed.length > 0 ? (
        <Typography.Text type="secondary" className={styles.cellNote}>
          移除后的处理：发布后，被移除规则不再命中。若地址没有其他规则匹配，将按默认动作「
          {policy.default_action === 'block' ? '阻断' : '允许'}
          」处理；同时命中的其他规则仍由端点执行层按已发布策略判定。
        </Typography.Text>
      ) : null}
      <div className={styles.cellNote}>
        规则变更相对已发布修订 #{originRevision || 0}
        。若在其它窗口保存过草稿，请刷新后重新核对。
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
      title="发布模型访问控制策略"
      open={open}
      onCancel={onClose}
      onOk={onPublish}
      okText={mode === 'block' ? '发布为阻断' : '发布为观察'}
      okButtonProps={{ danger: mode === 'block', disabled: okDisabled }}
      confirmLoading={busy}
      width={720}
      destroyOnHidden
    >
      <div className={styles.publish}>
        <div className={styles.publishSummary}>
          <span>
            规则 <strong>{policy?.rules.length ?? 0}</strong> 条
          </span>
          <span>
            阻断规则 <strong>{blockCount}</strong> 条
          </span>
          <span>
            当前策略修订 <strong>#{data?.revision ?? '—'}</strong>
          </span>
          <span>
            已发布修订{' '}
            <strong>{originRevision ? `#${originRevision}` : '未发布'}</strong>
          </span>
        </div>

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
              <StopOutlined /> 发布为阻断
            </strong>
            <em>
              {allowlistMode
                ? '白名单模式尚未启用，无法发布阻断。'
                : hasBlock
                  ? '命中规则的地址在已验证终端执行层被阻断。需要 policies:publish_block 权限。'
                  : '当前策略没有阻断规则，不能以阻断模式发布。'}
              {!allowlistMode && hasBlock && !canPublishBlock
                ? ' 当前账号缺少发布阻断权限。'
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
            <strong>发布为观察</strong>
            <em>
              下发并记录执行证据，不阻断访问；建议先用观察确认终端覆盖范围。
              {!canPublishObserve ? ' 当前账号缺少发布观察权限。' : ''}
            </em>
          </Radio>
        </Radio.Group>

        {allowlistMode ? (
          <Alert
            type="error"
            showIcon
            title="白名单模式尚未启用，无法发布"
            description="默认动作为阻断时，后端会拒绝任何模式的发布，避免未列出的地址全部被阻断。请先在全局设置中改为默认允许，并添加显式阻断规则。"
          />
        ) : null}

        {mode === 'block' ? (
          <Typography.Text type="secondary" className={styles.cellNote}>
            阻断只对已下发并应用策略的终端生效，发布成功后仍需核对终端回执与地址执行证据。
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
                <SendOutlined /> 下发条件与回执
              </div>
              <span className={styles.drawerHint}>
                控制台发布成功、终端下发成功和观测到实际阻断是三种不同状态。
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
                label: '可下发条件',
                children:
                  '终端需声明 policy:egress:v1 且执行层验证通过；其余终端会被扣留并显示“未下发”。',
              },
              {
                key: 'receipt',
                label: '终端回执',
                children: summary
                  ? `当前组织已上报的终端×地址证据中：阻断 ${summary.blocked} 条、未生效 ${summary.unenforced} 条、仅观察 ${summary.observe_only} 条、未下发 ${summary.withheld} 条。发布后以新的回执为准。`
                  : '尚未读取到终端出口证据；发布后可在模型地址列表查看回执。',
              },
              {
                key: 'terminal',
                label: '单台终端能力',
                children:
                  '本页不推断单台终端是否满足下发条件；以模型地址详情中的终端证据为准。',
              },
            ]}
          />
        </div>

        {hasBlock ? (
          <Typography.Text className={styles.cellNote}>
            当前规则中的阻断地址：
            {policy?.rules
              .filter((rule) => rule.action === 'block')
              .slice(0, 4)
              .map(
                (rule) => `${rule.hosts.join('、')}（${rulePortsText(rule)}）`,
              )
              .join('；')}
            {(blockCount ?? 0) > 4 ? ` 等 ${blockCount} 条` : ''}
          </Typography.Text>
        ) : null}
      </div>
    </Modal>
  );
}
