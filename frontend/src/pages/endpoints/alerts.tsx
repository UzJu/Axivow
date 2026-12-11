import { useIntl } from '@umijs/max';
import { Alert, Button } from 'antd';
import { pagedFailureNote } from '@/hooks/usePagedList';

export default function EndpointPageAlerts({
  departmentsError,
  onRetryDepartments,
  statsError,
  onRetryStats,
  summaryError,
  onRetrySummary,
  listError,
  listLastSuccessAt,
  onRetryList,
  riskError,
  onRetryRisk,
}: {
  departmentsError: string;
  onRetryDepartments: () => void;
  statsError: string;
  onRetryStats: () => void;
  summaryError: string;
  onRetrySummary: () => void;
  listError: string;
  listLastSuccessAt: number | null;
  onRetryList: () => void;
  riskError: string;
  onRetryRisk: () => void;
}) {
  const intl = useIntl();
  const retry = intl.formatMessage({
    id: 'common.action.retry',
    defaultMessage: '重试',
  });

  return (
    <>
      {departmentsError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.departmentsTitle',
            defaultMessage: '部门数据加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.departmentsDesc',
              defaultMessage:
                '{error}。暂时无法按部门筛选或批量指派，终端列表不受影响。',
            },
            { error: departmentsError },
          )}
          action={
            <Button size="small" onClick={onRetryDepartments}>
              {retry}
            </Button>
          }
        />
      )}
      {statsError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.statsTitle',
            defaultMessage: '资产统计加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.statsDesc',
              defaultMessage: '{error}。顶部统计可能不完整，列表数据不受影响。',
            },
            { error: statsError },
          )}
          action={
            <Button size="small" onClick={onRetryStats}>
              {retry}
            </Button>
          }
        />
      )}
      {summaryError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.summaryTitle',
            defaultMessage: '端点清单摘要加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.summaryDesc',
              defaultMessage:
                '{error}。覆盖、组件与模型列可能为空，不代表终端没有资产。',
            },
            { error: summaryError },
          )}
          action={
            <Button size="small" onClick={onRetrySummary}>
              {retry}
            </Button>
          }
        />
      )}
      {listError && (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.listTitle',
            defaultMessage: '端点列表加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.listDesc',
              defaultMessage: '{note}当前列表不完整，不代表没有更多端点。',
            },
            { note: pagedFailureNote(listError, listLastSuccessAt) },
          )}
          action={
            <Button size="small" onClick={onRetryList}>
              {retry}
            </Button>
          }
        />
      )}
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.riskTitle',
            defaultMessage: '风险摘要加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.riskDesc',
              defaultMessage:
                '{error}。风险列显示“风险未加载”，不代表终端无风险。',
            },
            { error: riskError },
          )}
          action={
            <Button size="small" onClick={onRetryRisk}>
              {retry}
            </Button>
          }
        />
      )}
    </>
  );
}
