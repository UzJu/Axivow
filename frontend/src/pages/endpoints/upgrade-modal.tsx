import {
  ModalForm,
  ProFormSelect,
  ProFormText,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Alert, App } from 'antd';
import type { ReactElement } from 'react';
import { useState } from 'react';
import type { AgentRelease } from '@/services/ant-design-pro/api';
import { createUpgradeJob } from '@/services/ant-design-pro/api';
import { apiErrorMessage } from '@/services/axivow/actions';
import type { EndpointRow } from '@/services/axivow/inventory';
import {
  type RolloutIssue,
  rolloutErrorBody,
  rolloutIssueLabel,
} from '@/services/axivow/rollouts';

type Props = {
  endpoint: EndpointRow;
  releases: AgentRelease[];
  trigger: ReactElement;
  onSuccess: () => void;
};

/**
 * 单个端点的手工升级入口。预检失败时保留弹窗并把服务端 issues 原样展示，
 * 避免只弹一个通用 toast 让用户拿 request_id 去反查原因。
 */
export default function EndpointUpgradeModal({
  endpoint,
  releases,
  trigger,
  onSuccess,
}: Props) {
  const intl = useIntl();
  const { message } = App.useApp();
  const [issues, setIssues] = useState<RolloutIssue[]>([]);

  return (
    <ModalForm
      title={intl.formatMessage({
        id: 'pages.endpoints.upgrade.modalTitle',
        defaultMessage: '升级端点',
      })}
      trigger={trigger}
      onOpenChange={(open) => {
        if (open) setIssues([]);
      }}
      onFinish={async (values) => {
        try {
          await createUpgradeJob(
            endpoint.id,
            (values as { release_version: string }).release_version,
          );
          message.success(
            intl.formatMessage({
              id: 'pages.endpoints.upgrade.success',
              defaultMessage: '升级任务已下发（pending）',
            }),
          );
          onSuccess();
          return true;
        } catch (error) {
          const body = rolloutErrorBody(error);
          if (body.issues.length > 0) {
            setIssues(body.issues);
            return false;
          }
          message.error(
            apiErrorMessage(
              error,
              intl.formatMessage({
                id: 'pages.endpoints.upgrade.failed',
                defaultMessage: '升级任务下发失败',
              }),
            ),
          );
          return false;
        }
      }}
    >
      {issues.length > 0 ? (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title={intl.formatMessage({
            id: 'pages.endpoints.upgrade.preflightFailed',
            defaultMessage: '升级预检未通过',
          })}
          description={
            <ul style={{ margin: 0, paddingInlineStart: 20 }}>
              {issues.map((issue) => (
                <li key={`${issue.code}:${issue.message}`}>
                  {rolloutIssueLabel(issue.code)}：{issue.message}
                </li>
              ))}
            </ul>
          }
        />
      ) : null}
      {releases.length > 0 ? (
        <ProFormSelect
          name="release_version"
          label={intl.formatMessage({
            id: 'pages.endpoints.upgrade.targetVersion',
            defaultMessage: '目标版本',
          })}
          rules={[{ required: true }]}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.upgrade.selectPlaceholder',
            defaultMessage: '选择发布索引中的版本',
          })}
          options={releases.map((release) => ({
            label: `${release.version}（${release.os}/${release.arch}）`,
            value: release.version,
          }))}
          fieldProps={{ showSearch: true }}
        />
      ) : (
        <ProFormText
          name="release_version"
          label={intl.formatMessage({
            id: 'pages.endpoints.upgrade.targetVersion',
            defaultMessage: '目标版本',
          })}
          rules={[{ required: true }]}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.upgrade.manualPlaceholder',
            defaultMessage: '发布索引不可用，请手动输入版本号',
          })}
        />
      )}
    </ModalForm>
  );
}
