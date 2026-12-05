import { useIntl } from '@umijs/max';
import { Descriptions, Drawer, Typography } from 'antd';
import dayjs from 'dayjs';
import { UserGlyph } from '@/components/AccessControl';
import type { AuditRecord } from '@/services/axivow/audit';
import {
  actorLabel,
  describeAction,
  describeResult,
  describeTarget,
  outcomeMetaOf,
  outcomeOf,
  shortId,
} from './catalog';

type Props = {
  record?: AuditRecord;
  onClose: () => void;
};

/** 单条审计记录的证据视图：动作、结果、目标、请求 ID 与脱敏变更摘要。 */
export default function AuditDetail({ record, onClose }: Props) {
  const intl = useIntl();
  const diff =
    record?.diff && Object.keys(record.diff).length > 0
      ? JSON.stringify(record.diff, null, 2)
      : '';
  const meta = record ? describeAction(record.action) : undefined;
  const outcome = record ? outcomeOf(record.result) : undefined;
  const outcomeMeta = outcome ? outcomeMetaOf(outcome) : undefined;

  return (
    <Drawer
      title={intl.formatMessage({
        id: 'pages.audit.detailTitle',
        defaultMessage: '操作详情',
      })}
      open={Boolean(record)}
      onClose={onClose}
      size={480}
      className="access-drawer audit-drawer"
      destroyOnHidden
    >
      {record && meta && outcome && outcomeMeta ? (
        <div className="audit-detail">
          <div className="audit-detail__actor">
            <UserGlyph seed={record.actor_id} size={36} />
            <span className="access-identity-text">
              <strong>{actorLabel(record)}</strong>
              <small>
                {record.actor_username
                  ? `@${record.actor_username}`
                  : record.actor_type === 'agent'
                    ? 'Agent'
                    : shortId(record.actor_id)}
              </small>
            </span>
          </div>

          <Descriptions
            column={1}
            size="small"
            bordered
            items={[
              {
                key: 'action',
                label: intl.formatMessage({
                  id: 'pages.audit.fieldAction',
                  defaultMessage: '动作',
                }),
                children: (
                  <span className="audit-detail__action">
                    <span aria-hidden="true">{meta.icon}</span>
                    <strong>{meta.label}</strong>
                    <code>{record.action}</code>
                  </span>
                ),
              },
              {
                key: 'outcome',
                label: intl.formatMessage({
                  id: 'pages.audit.fieldOutcome',
                  defaultMessage: '结果',
                }),
                children: (
                  <span className={`audit-outcome is-${outcomeMeta.tone}`}>
                    <i aria-hidden="true" />
                    {outcomeMeta.label}
                    <small>{describeResult(record.result)}</small>
                  </span>
                ),
              },
              {
                key: 'target',
                label: intl.formatMessage({
                  id: 'pages.audit.fieldTarget',
                  defaultMessage: '目标',
                }),
                children: record.target_id
                  ? `${describeTarget(record.target_type)} · ${record.target_id}`
                  : describeTarget(record.target_type),
              },
              {
                key: 'time',
                label: intl.formatMessage({
                  id: 'pages.audit.fieldTime',
                  defaultMessage: '时间',
                }),
                children: dayjs(record.created_at).format(
                  'YYYY-MM-DD HH:mm:ss',
                ),
              },
              {
                key: 'request',
                label: intl.formatMessage({
                  id: 'pages.audit.fieldRequestId',
                  defaultMessage: '请求 ID',
                }),
                children: record.request_id ? (
                  <Typography.Text
                    copyable={{
                      text: record.request_id,
                      tooltips: [
                        intl.formatMessage({
                          id: 'pages.audit.copyRequestId',
                          defaultMessage: '复制请求 ID',
                        }),
                        intl.formatMessage({
                          id: 'pages.audit.copied',
                          defaultMessage: '已复制',
                        }),
                      ],
                    }}
                    className="access-mono"
                  >
                    {record.request_id}
                  </Typography.Text>
                ) : (
                  '—'
                ),
              },
            ]}
          />

          <section className="audit-detail__diff">
            <h3>
              {intl.formatMessage({
                id: 'pages.audit.diffTitle',
                defaultMessage: '变更摘要',
              })}
            </h3>
            {diff ? (
              <pre>{diff}</pre>
            ) : (
              <p>
                {intl.formatMessage({
                  id: 'pages.audit.noDiff',
                  defaultMessage: '该操作没有记录变更摘要。',
                })}
              </p>
            )}
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
