import { getIntl } from '@umijs/max';

export function errorText(err: unknown, fallback: string) {
  const error = err as {
    response?: { data?: { error?: string; message?: string; code?: string } };
    message?: string;
  };
  const body = error?.response?.data;
  return (
    body?.error ||
    body?.message ||
    body?.code ||
    (err instanceof Error ? err.message : fallback)
  );
}

/** 后端在自动发布失败时返回 500 {error:"publish_failed"}。 */
export function mutationErrorText(err: unknown, action: string) {
  const intl = getIntl();
  const detail = errorText(
    err,
    intl.formatMessage({
      id: 'pages.gateway.shared.requestFailed',
      defaultMessage: '请求失败',
    }),
  );
  if (detail === 'publish_failed') {
    return intl.formatMessage(
      {
        id: 'pages.gateway.apps.mutationPublishFailed',
        defaultMessage:
          '{action}失败：自动发布到网关失败（publish_failed），变更未生效',
      },
      { action },
    );
  }
  return detail;
}
