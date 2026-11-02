import { Descriptions, Drawer, Typography } from 'antd';
import dayjs from 'dayjs';
import { UserGlyph } from '@/components/AccessControl';
import type { AuditRecord } from '@/services/axivow/audit';
import {
  actorLabel,
  describeAction,
  describeResult,
  describeTarget,
  outcomeMeta,
  outcomeOf,
  shortId,
} from './catalog';

type Props = {
  record?: AuditRecord;
  onClose: () => void;
};

/** 单条审计记录的证据视图：动作、结果、目标、请求 ID 与脱敏变更摘要。 */
export default function AuditDetail({ record, onClose }: Props) {
  const diff =
    record?.diff && Object.keys(record.diff).length > 0
      ? JSON.stringify(record.diff, null, 2)
      : '';
  const meta = record ? describeAction(record.action) : undefined;
  const outcome = record ? outcomeOf(record.result) : undefined;

  return (
    <Drawer
      title="操作详情"
      open={Boolean(record)}
      onClose={onClose}
      size={480}
      className="access-drawer audit-drawer"
      destroyOnHidden
    >
      {record && meta && outcome ? (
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
                label: '动作',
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
                label: '结果',
                children: (
                  <span className={`audit-outcome is-${outcomeMeta[outcome].tone}`}>
                    <i aria-hidden="true" />
                    {outcomeMeta[outcome].label}
                    <small>{describeResult(record.result)}</small>
                  </span>
                ),
              },
              {
                key: 'target',
                label: '目标',
                children: record.target_id
                  ? `${describeTarget(record.target_type)} · ${record.target_id}`
                  : describeTarget(record.target_type),
              },
              {
                key: 'time',
                label: '时间',
                children: dayjs(record.created_at).format('YYYY-MM-DD HH:mm:ss'),
              },
              {
                key: 'request',
                label: '请求 ID',
                children: record.request_id ? (
                  <Typography.Text
                    copyable={{ text: record.request_id, tooltips: ['复制请求 ID', '已复制'] }}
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
            <h3>变更摘要</h3>
            {diff ? <pre>{diff}</pre> : <p>该操作没有记录变更摘要。</p>}
          </section>
        </div>
      ) : null}
    </Drawer>
  );
}
