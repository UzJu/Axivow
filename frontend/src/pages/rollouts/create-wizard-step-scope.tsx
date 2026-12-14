import { useIntl } from '@umijs/max';
import { Form, Select } from 'antd';
import type { RolloutPreflightResult } from '@/services/axivow/rollouts';
import type { VersionOption } from './create-wizard-input';
import { PreflightScopeSummary } from './create-wizard-preflight';
import type { EndpointGroup } from './service';

export function CreateWizardStepScope({
  versionOptions,
  groups,
  optionsLoading,
  preflight,
}: {
  versionOptions: VersionOption[];
  groups: EndpointGroup[];
  optionsLoading: boolean;
  preflight: RolloutPreflightResult | null;
}) {
  const intl = useIntl();
  return (
    <>
      <Form.Item
        name="target_version"
        label={intl.formatMessage({
          id: 'pages.rollouts.wizard.targetVersion',
          defaultMessage: '目标版本',
        })}
        rules={[
          {
            required: true,
            message: intl.formatMessage({
              id: 'pages.rollouts.wizard.targetVersionRequired',
              defaultMessage: '请选择发布索引中的目标版本',
            }),
          },
        ]}
      >
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.rollouts.wizard.targetVersion',
            defaultMessage: '目标版本',
          })}
          showSearch
          loading={optionsLoading}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.upgrade.selectPlaceholder',
            defaultMessage: '选择发布索引中的版本',
          })}
          options={versionOptions}
        />
      </Form.Item>
      <Form.Item
        name="group_ids"
        label={intl.formatMessage({
          id: 'pages.rollouts.wizard.groups',
          defaultMessage: '设备组',
        })}
        extra={intl.formatMessage({
          id: 'pages.rollouts.wizard.groupsExtra',
          defaultMessage:
            '创建时保存目标终端快照，后续设备组变更不影响本次计划。',
        })}
        rules={[
          {
            required: true,
            message: intl.formatMessage({
              id: 'pages.rollouts.wizard.groupsRequired',
              defaultMessage: '至少选择一个设备组',
            }),
          },
        ]}
      >
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.rollouts.wizard.groups',
            defaultMessage: '设备组',
          })}
          mode="multiple"
          loading={optionsLoading}
          placeholder={intl.formatMessage({
            id: 'pages.rollouts.wizard.groupsPlaceholder',
            defaultMessage: '选择设备组',
          })}
          options={groups.map((group) => ({
            value: group.id,
            label: group.name,
          }))}
        />
      </Form.Item>
      <Form.Item
        name="rollback_version"
        label={intl.formatMessage({
          id: 'pages.rollouts.wizard.rollbackVersion',
          defaultMessage: '回滚版本（可选）',
        })}
        extra={intl.formatMessage({
          id: 'pages.rollouts.wizard.rollbackVersionExtra',
          defaultMessage:
            '留空即「未指定」。计划级回滚是详情页的独立操作：按该版本创建反向计划，仅对已验证且上报 agent:upgrade_offer_v2 的端点生效。',
        })}
      >
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.rollouts.wizard.rollbackVersionAria',
            defaultMessage: '回滚版本',
          })}
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.rollouts.state.unspecified',
            defaultMessage: '未指定',
          })}
          options={versionOptions}
        />
      </Form.Item>
      {preflight ? <PreflightScopeSummary result={preflight} /> : null}
    </>
  );
}
