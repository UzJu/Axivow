import { useIntl, useModel } from '@umijs/max';
import { Alert, Flex, Tabs, Typography } from 'antd';
import { useState } from 'react';
import DetectionFindings from '@/pages/runtime/detection-findings';
import type { SessionTrace } from '@/services/axivow/runtime';
import type { SessionPageItem } from '../types';
import SessionMemoryCompact from './SessionMemoryCompact';
import SessionRiskCompact from './SessionRiskCompact';

export type SessionInspectorTab = 'risk' | 'detection' | 'memory';

type Props = {
  trace: SessionTrace;
  session?: SessionPageItem;
  alertTotal?: number;
  /** 可选受控页签；缺省时内部维护。 */
  activeTab?: SessionInspectorTab;
  onTabChange?: (tab: SessionInspectorTab) => void;
  /** 跳到主区“策略”页签。 */
  onNavigatePolicy?: () => void;
};

/**
 * 主工作区的“研判”页签：风险摘要、检测结论、会话记忆。
 * 这些内容不再占独立右栏；完整 AI 研判/记忆分别进抽屉。
 */
export default function SessionInspector({
  trace,
  session,
  alertTotal,
  activeTab,
  onTabChange,
  onNavigatePolicy,
}: Props) {
  const intl = useIntl();
  const [innerTab, setInnerTab] = useState<SessionInspectorTab>('risk');
  const currentTab = activeTab ?? innerTab;
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canReadJudgment = permissions.includes('runtime:judgment_read');
  const canRunJudgment = permissions.includes('runtime:judgment_run');
  const canTriage = permissions.includes('runtime:triage');
  const nativeSessionId = trace.session.native_session_id;

  const changeTab = (key: string) => {
    const next = key as SessionInspectorTab;
    setInnerTab(next);
    onTabChange?.(next);
  };

  const permissionAlert = (
    <Alert
      type="warning"
      showIcon
      title={intl.formatMessage({
        id: 'pages.runtime.sessions.inspector.permissionTitle',
        defaultMessage: '没有查看研判结论的权限',
      })}
      description={intl.formatMessage({
        id: 'pages.runtime.sessions.inspector.permissionDescription',
        defaultMessage:
          '需要 runtime:judgment_read。权限不足时不会渲染为空或伪造结论。',
      })}
    />
  );

  const riskTab = (
    <Flex vertical gap={10}>
      {nativeSessionId ? (
        <Typography.Link
          href={`/runtime/alerts?session_id=${encodeURIComponent(
            nativeSessionId,
          )}`}
        >
          {intl.formatMessage({
            id: 'pages.runtime.sessions.inspector.relatedAlerts',
            defaultMessage: '查看相关告警',
          })}
          {alertTotal ? ` · ${alertTotal}` : ''}
        </Typography.Link>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.sessions.inspector.noNativeSessionId',
            defaultMessage: '该会话未上报原生 session ID，无法关联告警。',
          })}
        </Typography.Text>
      )}
      <SessionRiskCompact
        canReadJudgment={canReadJudgment}
        onNavigatePolicy={onNavigatePolicy}
        session={session}
        trace={trace}
      />
    </Flex>
  );

  const detectionTab = canReadJudgment ? (
    <Flex vertical gap={10}>
      <Typography.Title level={5} style={{ margin: 0 }}>
        {intl.formatMessage({
          id: 'pages.runtime.sessions.inspector.detectionTitle',
          defaultMessage: 'AI 语义检测结论',
        })}
      </Typography.Title>
      <DetectionFindings
        sessionId={trace.session.id}
        canRead={canReadJudgment}
        canTriage={canTriage}
        bare
      />
    </Flex>
  ) : (
    permissionAlert
  );

  const memoryTab = (
    <SessionMemoryCompact
      sessionId={trace.session.id}
      canRead={canReadJudgment}
      canRebuild={canRunJudgment}
    />
  );

  return (
    <Tabs
      size="small"
      activeKey={currentTab}
      onChange={changeTab}
      items={[
        {
          key: 'risk',
          label: intl.formatMessage({
            id: 'pages.runtime.sessions.inspector.tab.risk',
            defaultMessage: '风险',
          }),
          children: riskTab,
        },
        {
          key: 'detection',
          label: intl.formatMessage({
            id: 'pages.runtime.sessions.inspector.tab.detection',
            defaultMessage: '检测',
          }),
          children: detectionTab,
        },
        {
          key: 'memory',
          label: intl.formatMessage({
            id: 'pages.runtime.sessions.inspector.tab.memory',
            defaultMessage: '记忆',
          }),
          children: memoryTab,
        },
      ]}
    />
  );
}
