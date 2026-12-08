import { history, useIntl, useParams } from '@umijs/max';
import { Alert, Button, Skeleton } from 'antd';
import { useEffect, useState } from 'react';
import { getAssetRuns } from '@/services/axivow/assessments';
export default function LegacySkillReport() {
  const intl = useIntl();
  const { id } = useParams<{ id: string }>();
  const [error, setError] = useState(false);
  useEffect(() => {
    if (!id) return;
    let active = true;
    void getAssetRuns(id)
      .then((data) => {
        if (active)
          history.replace(
            data.items[0]
              ? `/detection/skills/tasks/${data.items[0].id}`
              : '/detection/skills',
          );
      })
      .catch(() => setError(true));
    return () => {
      active = false;
    };
  }, [id]);
  return error ? (
    <Alert
      type="error"
      title={intl.formatMessage({
        id: 'pages.skillTasks.legacyLoadFailed',
        defaultMessage: '无法读取最近报告',
      })}
      action={
        <Button onClick={() => history.replace('/detection/skills')}>
          {intl.formatMessage({
            id: 'pages.skillTasks.backToDetection',
            defaultMessage: '返回检测中心',
          })}
        </Button>
      }
    />
  ) : (
    <Skeleton active />
  );
}
