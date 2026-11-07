import { SafetyCertificateOutlined } from '@ant-design/icons';
import { Descriptions } from 'antd';
import type { AuditVerifyResult } from '@/services/axivow/audit';
import { formatDateTime, reasonLabel, StatusTag } from './shared';
import './style.less';

/**
 * 链校验结果卡片。ok 只证明链内一致性；外部篡改发现依赖 WORM 或签名锚定，
 * 卡片必须同时展示失败 seq 与原因，不能只用红色表达失败。
 */
export default function ChainVerificationResult({
  result,
}: {
  result: AuditVerifyResult;
}) {
  const ok = result.ok ?? result.valid;
  return (
    <section
      className="access-card audit-panel audit-verify"
      aria-label="链校验结果"
    >
      <div className="audit-panel__head">
        <div className="audit-panel__title">
          <SafetyCertificateOutlined />
          <strong>链校验结果</strong>
          <StatusTag
            status={ok ? 'success' : 'error'}
            label={ok ? '校验通过' : '校验失败'}
          />
        </div>
        <span className="audit-time">
          校验于 {formatDateTime(result.verified_at)}
        </span>
      </div>

      <Descriptions
        column={{ xs: 1, sm: 2, md: 3 }}
        size="small"
        bordered
        items={[
          {
            key: 'checked',
            label: '已校验',
            children: `${result.checked} 条`,
          },
          {
            key: 'range',
            label: 'seq 区间',
            children:
              result.first_seq != null && result.last_seq != null
                ? `${result.first_seq} – ${result.last_seq}`
                : '—',
          },
          {
            key: 'head',
            label: '链头 seq',
            children: result.head_seq ?? '—',
          },
          ...(ok
            ? []
            : [
                {
                  key: 'failure',
                  label: '失败 seq',
                  children: result.failure_seq ?? '—',
                },
                {
                  key: 'reason',
                  label: '失败原因',
                  children: (
                    <span>
                      {reasonLabel(result.reason)}
                      {result.reason ? (
                        <code className="audit-inline-code">
                          {result.reason}
                        </code>
                      ) : null}
                    </span>
                  ),
                },
                {
                  key: 'index',
                  label: '失败位置',
                  children: result.failure_index ?? '—',
                },
              ]),
        ]}
      />

      {result.note ? <p className="audit-panel__note">{result.note}</p> : null}
    </section>
  );
}
