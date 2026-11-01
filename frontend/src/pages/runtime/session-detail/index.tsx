import { useParams } from '@umijs/max';
import { Alert } from 'antd';
import SessionObservability from '@/components/SessionTrace/SessionObservability';

export default function SessionTracePage() {
  const { id } = useParams<{ id: string }>();

  if (!id) {
    return <Alert type="warning" showIcon title="缺少会话 ID" />;
  }
  return <SessionObservability sessionId={id} showTerminalLink />;
}
