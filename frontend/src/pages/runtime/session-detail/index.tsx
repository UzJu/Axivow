import { useModel, useParams } from '@umijs/max';
import { Alert, Flex } from 'antd';
import SessionObservability from '@/components/SessionTrace/SessionObservability';
import SessionAiRisk from './ai-risk';
import DetectionFindings from '../detection-findings';
import SessionMemoryCard from './memory';

export default function SessionTracePage() {
  const { id } = useParams<{ id: string }>();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canReadJudgment = permissions.includes('runtime:judgment_read');
  const canRunJudgment = permissions.includes('runtime:judgment_run');
  const canTriage = permissions.includes('runtime:triage');

  if (!id) {
    return <Alert type="warning" showIcon title="缺少会话 ID" />;
  }
  return (
    <Flex vertical gap="middle">
      <SessionObservability sessionId={id} showTerminalLink />
      <SessionAiRisk sessionId={id} canRead={canReadJudgment} />
      <DetectionFindings sessionId={id} canRead={canReadJudgment} canTriage={canTriage} />
      <SessionMemoryCard
        sessionId={id}
        canRead={canReadJudgment}
        canRebuild={canRunJudgment}
      />
    </Flex>
  );
}
