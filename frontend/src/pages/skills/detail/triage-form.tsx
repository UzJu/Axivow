import { getIntl, useIntl } from '@umijs/max';
import { Alert, Button, Form, Input, Select } from 'antd';
import { useEffect, useState } from 'react';
import type { Finding } from '@/services/ant-design-pro/api';
import type { Assignee } from '@/services/axivow/assessments';
import { getAssignees, triageFinding } from '@/services/axivow/assessments';
export default function TriageForm({
  finding,
  onChanged,
}: {
  finding: Finding;
  onChanged: (finding: Finding) => void;
}) {
  const intl = useIntl();
  const [form] = Form.useForm<{
    state: string;
    comment: string;
    assignee_id?: string;
  }>();
  const action = Form.useWatch('state', form);
  const [assignees, setAssignees] = useState<Assignee[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => {
    form.resetFields();
    setError('');
  }, [finding.id, form]);
  useEffect(() => {
    if (action !== 'remediation_requested') return;
    let active = true;
    void getAssignees()
      .then((data) => {
        if (active) setAssignees(data.items);
      })
      .catch(() => {
        if (active)
          setError(
            getIntl().formatMessage({
              id: 'pages.skills.detail.assigneesLoadFailed',
              defaultMessage: '负责人列表加载失败',
            }),
          );
      });
    return () => {
      active = false;
    };
  }, [action]);
  const submit = async (values: {
    state: string;
    comment: string;
    assignee_id?: string;
  }) => {
    setLoading(true);
    setError('');
    try {
      const updated = await triageFinding(finding.id, {
        state: values.state,
        comment: values.comment,
        ...(values.state === 'remediation_requested'
          ? { assignee_id: values.assignee_id }
          : {}),
      });
      onChanged(updated);
      form.resetFields();
    } catch (error) {
      const e = error as { data?: { message?: string } };
      setError(
        e.data?.message ||
          intl.formatMessage({
            id: 'pages.skills.detail.triageSaveFailed',
            defaultMessage: '处置未能保存，请重试',
          }),
      );
    } finally {
      setLoading(false);
    }
  };
  return (
    <section>
      <h3>
        {intl.formatMessage({
          id: 'pages.skills.detail.triageTitle',
          defaultMessage: '处理风险',
        })}
      </h3>
      <Form form={form} layout="vertical" onFinish={submit} disabled={loading}>
        <Form.Item
          name="state"
          label={intl.formatMessage({
            id: 'pages.skills.detail.triageMethod',
            defaultMessage: '处理方式',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.skills.detail.triageMethodRequired',
                defaultMessage: '请选择处理方式',
              }),
            },
          ]}
        >
          <Select
            placeholder={intl.formatMessage({
              id: 'pages.skills.detail.triageMethodPlaceholder',
              defaultMessage: '选择处理方式',
            })}
            options={[
              {
                value: 'remediation_requested',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.triageRemediation',
                  defaultMessage: '指派修复',
                }),
              },
              {
                value: 'false_positive',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.triageFalsePositive',
                  defaultMessage: '标记误报',
                }),
              },
              {
                value: 'accepted_risk',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.triageAcceptedRisk',
                  defaultMessage: '接受风险',
                }),
              },
              {
                value: 'resolved',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.triageResolved',
                  defaultMessage: '标记已修复',
                }),
              },
            ]}
          />
        </Form.Item>
        {action === 'remediation_requested' && (
          <Form.Item
            name="assignee_id"
            label={intl.formatMessage({
              id: 'pages.skills.detail.assignee',
              defaultMessage: '修复负责人',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.skills.detail.assigneeRequired',
                  defaultMessage: '请选择负责人',
                }),
              },
            ]}
          >
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.skills.detail.assigneePlaceholder',
                defaultMessage: '选择负责人',
              })}
              options={assignees.map((user) => ({
                value: user.id,
                label: user.name,
              }))}
            />
          </Form.Item>
        )}
        <Form.Item
          name="comment"
          label={intl.formatMessage({
            id: 'pages.skills.detail.triageComment',
            defaultMessage: '处理说明',
          })}
          rules={[
            {
              required: true,
              whitespace: true,
              message: intl.formatMessage({
                id: 'pages.skills.detail.triageCommentRequired',
                defaultMessage: '请填写处理理由',
              }),
            },
            {
              max: 1000,
              message: intl.formatMessage({
                id: 'pages.skills.detail.triageCommentMax',
                defaultMessage: '最多 1000 字',
              }),
            },
          ]}
        >
          <Input.TextArea
            rows={3}
            maxLength={1000}
            placeholder={intl.formatMessage({
              id: 'pages.skills.detail.triageCommentPlaceholder',
              defaultMessage: '说明判断依据或修复要求',
            })}
          />
        </Form.Item>
        {error && (
          <Alert type="error" title={error} style={{ marginBottom: 12 }} />
        )}
        <Button type="primary" htmlType="submit" loading={loading}>
          {intl.formatMessage({
            id: 'pages.skills.detail.triageSubmit',
            defaultMessage: '确认处置',
          })}
        </Button>
      </Form>
    </section>
  );
}
