import { NodeIndexOutlined } from '@ant-design/icons';
import { useIntl, useModel, useParams } from '@umijs/max';
import { Alert, Flex, Typography } from 'antd';
import { PageHeading } from '@/components/SecurityPage';
import SessionObservability from '@/components/SessionTrace/SessionObservability';
import DetectionFindings from '../detection-findings';
import SessionAiRisk from './ai-risk';
import SessionMemoryCard from './memory';

export default function SessionTracePage() {
  const intl = useIntl();
  const { id } = useParams<{ id: string }>();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canReadJudgment = permissions.includes('runtime:judgment_read');
  const canRunJudgment = permissions.includes('runtime:judgment_run');
  const canTriage = permissions.includes('runtime:triage');

  if (!id) {
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'pages.runtime.sessionDetail.missingSessionId',
          defaultMessage: '缺少会话 ID',
        })}
      />
    );
  }
  return (
    <Flex vertical gap="middle">
      <PageHeading
        icon={<NodeIndexOutlined />}
        title={intl.formatMessage({
          id: 'pages.runtime.sessionDetail.title',
          defaultMessage: '会话详情',
        })}
        meta={
          <Typography.Text code copyable>
            {id}
          </Typography.Text>
        }
      />
      <SessionObservability sessionId={id} showTerminalLink />
      <SessionAiRisk sessionId={id} canRead={canReadJudgment} />
      <DetectionFindings
        sessionId={id}
        canRead={canReadJudgment}
        canTriage={canTriage}
      />
      <SessionMemoryCard
        sessionId={id}
        canRead={canReadJudgment}
        canRebuild={canRunJudgment}
      />
    </Flex>
  );
}
