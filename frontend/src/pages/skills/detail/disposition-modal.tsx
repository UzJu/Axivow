import { useIntl } from '@umijs/max';
import { App, Alert, Form, Input, Modal, Radio } from 'antd';
import { useState } from 'react';
import type { SkillTask } from '@/services/axivow/assessments';
import { disposeSkill } from '@/services/axivow/assessments';
import { shortPath } from './presentation';
import styles from './style.module.less';

const { TextArea } = Input;

export default function DispositionModal({
  open,
  task,
  onClose,
  onDone,
}: {
  open: boolean;
  task: SkillTask;
  onClose: () => void;
  onDone?: () => void;
}) {
  const intl = useIntl();
  const { message } = App.useApp();
  const [form] = Form.useForm<{ action: 'quarantine' | 'delete'; reason: string }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const action = Form.useWatch('action', form) ?? 'quarantine';
  const destructive = action === 'delete';

  const submit = async () => {
    let values: { action: 'quarantine' | 'delete'; reason: string };
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setBusy(true);
    setError('');
    try {
      const result = await disposeSkill({
        asset_id: task.asset_id,
        asset_version_id: task.asset_version_id,
        endpoint_id: task.endpoint_id,
        action: values.action,
        source_path: task.source_path,
        content_hash: task.content_hash,
        reason: values.reason.trim(),
      });
      message.success(
        intl.formatMessage(
          {
            id: 'pages.skills.detail.dispositionSubmitted',
            defaultMessage:
              '处置请求已提交（{id}），等待终端确认执行结果',
          },
          { id: result.id.slice(0, 8) },
        ),
      );
      onDone?.();
      onClose();
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.skills.detail.dispositionSubmitFailed',
              defaultMessage: '处置请求提交失败，请重试',
            }),
      );
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      title={intl.formatMessage({
        id: 'pages.skills.detail.dispositionTitle',
        defaultMessage: '处置 Skill',
      })}
      onCancel={() => !busy && onClose()}
      onOk={submit}
      okText={
        destructive
          ? intl.formatMessage({
              id: 'pages.skills.detail.confirmDelete',
              defaultMessage: '确认删除',
            })
          : intl.formatMessage({
              id: 'pages.skills.detail.confirmQuarantine',
              defaultMessage: '确认隔离',
            })
      }
      okButtonProps={{ danger: destructive, loading: busy }}
      cancelText={intl.formatMessage({
        id: 'pages.skills.detail.cancel',
        defaultMessage: '取消',
      })}
      width={560}
      destroyOnHidden
    >
      {error && (
        <Alert type="error" showIcon title={error} style={{ marginBottom: 16 }} />
      )}
      <p className={styles.dispositionLead}>
        {intl.formatMessage({
          id: 'pages.skills.detail.dispositionLeadPrefix',
          defaultMessage: '处置请求会下发到 ',
        })}
        <strong>
          {task.endpoint_hostname ||
            intl.formatMessage({
              id: 'pages.skills.detail.unknownEndpoint',
              defaultMessage: '未知终端',
            })}
        </strong>
        {intl.formatMessage({
          id: 'pages.skills.detail.dispositionLeadSuffix',
          defaultMessage:
            '，由端点 Agent 重新校验 Skill 路径与内容哈希后执行；提交成功不等于已在终端生效。',
        })}
      </p>
      <dl className={styles.dispositionInfo}>
        <div>
          <dt>
            {intl.formatMessage({
              id: 'pages.skills.detail.endpoint',
              defaultMessage: '终端',
            })}
          </dt>
          <dd>
            {task.endpoint_hostname ||
              intl.formatMessage({
                id: 'pages.skills.detail.unknownEndpoint',
                defaultMessage: '未知终端',
              })}
            {task.endpoint_os ? ` · ${task.endpoint_os}` : ''}
          </dd>
        </div>
        <div>
          <dt>
            {intl.formatMessage({
              id: 'pages.skills.detail.skillPath',
              defaultMessage: 'Skill 路径',
            })}
          </dt>
          <dd>
            <code title={task.source_path}>{shortPath(task.source_path)}</code>
          </dd>
        </div>
        <div>
          <dt>
            {intl.formatMessage({
              id: 'pages.skills.detail.contentVersion',
              defaultMessage: '内容版本',
            })}
          </dt>
          <dd>
            <code title={task.content_hash}>{task.content_hash.slice(0, 12)}</code>
          </dd>
        </div>
        <div>
          <dt>
            {intl.formatMessage({
              id: 'pages.skills.detail.coveredEndpoints',
              defaultMessage: '覆盖终端',
            })}
          </dt>
          <dd>
            {task.observation_count > 1
              ? intl.formatMessage(
                  {
                    id: 'pages.skills.detail.coveredEndpointsMulti',
                    defaultMessage: '共 {count} 台，本次只处置当前终端',
                  },
                  { count: task.observation_count },
                )
              : intl.formatMessage({
                  id: 'pages.skills.detail.oneEndpoint',
                  defaultMessage: '1 台',
                })}
          </dd>
        </div>
      </dl>
      <Form
        form={form}
        layout="vertical"
        initialValues={{ action: 'quarantine' }}
      >
        <Form.Item
          name="action"
          label={intl.formatMessage({
            id: 'pages.skills.detail.dispositionMethod',
            defaultMessage: '处置方式',
          })}
        >
          <Radio.Group
            options={[
              {
                value: 'quarantine',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.quarantineOption',
                  defaultMessage: '隔离（重命名 SKILL.md，可恢复）',
                }),
              },
              {
                value: 'delete',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.deleteOption',
                  defaultMessage: '删除（不可逆，保留归档）',
                }),
              },
            ]}
          />
        </Form.Item>
        <Form.Item
          name="reason"
          label={intl.formatMessage({
            id: 'pages.skills.detail.dispositionReason',
            defaultMessage: '处置原因',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.skills.detail.reasonRequired',
                defaultMessage: '请填写处置原因',
              }),
            },
            {
              min: 4,
              message: intl.formatMessage({
                id: 'pages.skills.detail.reasonMin',
                defaultMessage: '至少填写 4 个字符',
              }),
            },
          ]}
        >
          <TextArea
            rows={3}
            maxLength={500}
            showCount
            placeholder={intl.formatMessage({
              id: 'pages.skills.detail.dispositionReasonPlaceholder',
              defaultMessage:
                '例如：检测到提示词注入与凭据访问，需先隔离再复核',
            })}
          />
        </Form.Item>
      </Form>
      {task.observation_count > 1 && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.skills.detail.otherEndpointsTitle',
            defaultMessage: '其他终端上的同版本 Skill 不会自动处置',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.skills.detail.otherEndpointsDescription',
              defaultMessage:
                '该版本在 {count} 台终端被观察到。需要逐台确认路径后分别处置。',
            },
            { count: task.observation_count },
          )}
        />
      )}
    </Modal>
  );
}
