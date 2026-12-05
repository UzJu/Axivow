import { SafetyCertificateOutlined } from '@ant-design/icons';
import { ProCard, ProDescriptions } from '@ant-design/pro-components';
import { useIntl, useModel, useParams } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Input,
  InputNumber,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import type { Policy, PolicyRevision } from '@/services/ant-design-pro/api';
import {
  getPolicy,
  publishPolicy,
  putPolicyRevision,
  rollbackPolicy,
} from '@/services/ant-design-pro/api';

const DEFAULT_YAML = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-outbound-secrets
spec:
  mode: observe
  rules:
    - id: mask-api-keys-before-prompt
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: secret.api_key
      then:
        action: deny
`;

const statusColor: Record<string, string> = {
  draft: 'default',
  validated: 'blue',
  observe_published: 'cyan',
  block_published: 'red',
  superseded: 'default',
  rolled_back: 'orange',
};

export default function PolicyDetailPage() {
  const intl = useIntl();
  const { id } = useParams<{ id: string }>();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canDraft = permissions.includes('policies:draft');
  const canPublishBlock = permissions.includes('policies:publish_block');
  const canPublishObserve = permissions.includes('policies:publish_observe');
  const canRollback = permissions.includes('policies:rollback');

  const [policy, setPolicy] = useState<Policy | null>(null);
  const [yaml, setYaml] = useState(DEFAULT_YAML);
  const [revision, setRevision] = useState<PolicyRevision | null>(null);
  const [rollbackTo, setRollbackTo] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!id) return;
    getPolicy(id)
      .then((p) => {
        setPolicy(p);
        setRollbackTo(p.current_revision > 0 ? p.current_revision : null);
      })
      .catch((err) =>
        setError(
          err instanceof Error
            ? err.message
            : intl.formatMessage({
                id: 'pages.policies.loadFailed',
                defaultMessage: '加载策略失败',
              }),
        ),
      );
  }, [id, intl]);

  const saveRevision = async () => {
    if (!id || !policy) return;
    setBusy(true);
    try {
      const next = policy.current_revision + 1;
      const rev = await putPolicyRevision(id, next, yaml);
      setRevision(rev);
      setPolicy({ ...policy, current_revision: next });
      message.success(
        intl.formatMessage(
          {
            id: 'pages.policies.savedRevision',
            defaultMessage: '已保存版本 {revision}（{hash}）',
          },
          { revision: rev.revision, hash: rev.hash.slice(0, 8) },
        ),
      );
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.policies.saveFailed',
              defaultMessage: '保存失败',
            }),
      );
    } finally {
      setBusy(false);
    }
  };

  const publish = async (mode: 'observe' | 'block') => {
    if (!id || !revision) {
      message.warning(
        intl.formatMessage({
          id: 'pages.policies.saveFirst',
          defaultMessage: '请先保存一个版本',
        }),
      );
      return;
    }
    setBusy(true);
    try {
      const updated = await publishPolicy(id, mode, revision.hash);
      setPolicy(updated);
      message.success(
        intl.formatMessage(
          mode === 'block'
            ? {
                id: 'pages.policies.publishedBlock',
                defaultMessage: '已发布拦截策略',
              }
            : {
                id: 'pages.policies.publishedObserve',
                defaultMessage: '已发布观察策略',
              },
        ),
      );
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.policies.publishFailed',
              defaultMessage: '发布失败',
            }),
      );
    } finally {
      setBusy(false);
    }
  };

  const rollback = async () => {
    if (!id || rollbackTo == null) return;
    setBusy(true);
    try {
      const rev = await rollbackPolicy(id, rollbackTo);
      setRevision(rev);
      setYaml(rev.policy_yaml);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.policies.rolledBack',
            defaultMessage: '已回滚并生成版本 {revision}',
          },
          { revision: rev.revision },
        ),
      );
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.policies.rollbackFailed',
              defaultMessage: '回滚失败',
            }),
      );
    } finally {
      setBusy(false);
    }
  };

  if (error) return <Alert type="error" showIcon title={error} />;
  if (!policy) return null;

  return (
    <div>
      <div style={{ marginBottom: 12 }}>
        <PageHeading
          icon={<SafetyCertificateOutlined />}
          title={policy.name}
          subtitle={
            <Space size={8}>
              <Tag color={policy.mode === 'block' ? 'red' : 'blue'}>
                {intl.formatMessage(
                  policy.mode === 'block'
                    ? {
                        id: 'pages.policies.modeBlock',
                        defaultMessage: '拦截',
                      }
                    : {
                        id: 'pages.policies.modeObserve',
                        defaultMessage: '观察',
                      },
                )}
              </Tag>
              <Tag color={statusColor[policy.status] ?? 'default'}>
                {policy.status}
              </Tag>
            </Space>
          }
        />
      </div>
      <ProCard title={policy.name} variant="outlined">
        <ProDescriptions
          column={3}
          dataSource={policy}
          columns={[
            {
              title: intl.formatMessage({
                id: 'pages.policies.mode',
                defaultMessage: '模式',
              }),
              dataIndex: 'mode',
              render: (_, r) => (
                <Tag color={r.mode === 'block' ? 'red' : 'blue'}>
                  {intl.formatMessage(
                    r.mode === 'block'
                      ? {
                          id: 'pages.policies.modeBlock',
                          defaultMessage: '拦截',
                        }
                      : {
                          id: 'pages.policies.modeObserve',
                          defaultMessage: '观察',
                        },
                  )}
                </Tag>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'pages.policies.status',
                defaultMessage: '状态',
              }),
              dataIndex: 'status',
              render: (_, r) => (
                <Tag color={statusColor[r.status] ?? 'default'}>{r.status}</Tag>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'pages.policies.currentRevision',
                defaultMessage: '当前版本',
              }),
              dataIndex: 'current_revision',
            },
          ]}
        />
        <Typography.Paragraph type="secondary" style={{ marginTop: 12 }}>
          {intl.formatMessage({
            id: 'pages.policies.modeNote',
            defaultMessage:
              '观察只记录、不改变行为；拦截 仅在客户端实际支持的同步控制点执行。发布后 Agent 需确认并应用，未确认不显示为已生效。',
          })}
        </Typography.Paragraph>
      </ProCard>

      <ProCard
        title={intl.formatMessage({
          id: 'pages.policies.yamlTitle',
          defaultMessage: '策略 YAML',
        })}
        variant="outlined"
        style={{ marginTop: 16 }}
        extra={
          revision ? (
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.policies.currentRevisionInfo',
                  defaultMessage: '当前版本 {revision} · {hash}',
                },
                {
                  revision: revision.revision,
                  hash: revision.hash.slice(0, 8),
                },
              )}
            </Typography.Text>
          ) : null
        }
      >
        <Input.TextArea
          value={yaml}
          onChange={(e) => setYaml(e.target.value)}
          autoSize={{ minRows: 14, maxRows: 30 }}
          spellCheck={false}
          disabled={!canDraft}
          className="policy-editor"
        />
        <Space style={{ marginTop: 12 }} wrap>
          <Button
            type="primary"
            onClick={saveRevision}
            loading={busy}
            disabled={!canDraft}
          >
            {intl.formatMessage({
              id: 'pages.policies.saveAsNew',
              defaultMessage: '保存为新版本',
            })}
          </Button>
          <Button
            onClick={() => publish('observe')}
            loading={busy}
            disabled={!canPublishObserve}
          >
            {intl.formatMessage({
              id: 'pages.policies.publishObserve',
              defaultMessage: '发布观察',
            })}
          </Button>
          <Button
            danger
            onClick={() => publish('block')}
            loading={busy}
            disabled={!canPublishBlock}
          >
            {intl.formatMessage({
              id: 'pages.policies.publishBlock',
              defaultMessage: '发布拦截',
            })}
          </Button>
          {canRollback && (
            <>
              <InputNumber
                min={1}
                value={rollbackTo ?? undefined}
                onChange={setRollbackTo}
                placeholder={intl.formatMessage({
                  id: 'pages.policies.revisionPlaceholder',
                  defaultMessage: '版本号',
                })}
              />
              <Button
                onClick={rollback}
                loading={busy}
                disabled={rollbackTo == null}
              >
                {intl.formatMessage({
                  id: 'pages.policies.rollbackTo',
                  defaultMessage: '回滚到该版本',
                })}
              </Button>
            </>
          )}
        </Space>
      </ProCard>
    </div>
  );
}
