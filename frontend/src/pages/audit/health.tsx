import { ReloadOutlined } from '@ant-design/icons';
import { Alert, Button, Statistic } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import type {
  AuditChainHead,
  AuditIntegrityStatus,
} from '@/services/axivow/audit';
import { getAuditChainHead, getAuditIntegrity } from '@/services/axivow/audit';
import { apiErrorOf, formatDateTime, reasonLabel, StatusTag } from './shared';
import './style.less';

type IntegrityError = ReturnType<typeof apiErrorOf>;

const stateMeta = {
  ok: { label: '正常', tone: 'success' as const },
  failed: { label: '异常', tone: 'error' as const },
  unknown: { label: '未巡检', tone: 'default' as const },
};

/**
 * 审计链健康摘要：定时巡检状态、链头 seq 与最近巡检时间。
 * 巡检失败时直接给出 failure_seq 与原因，不能只用颜色表达异常。
 */
export default function AuditHealthSummary() {
  const [integrity, setIntegrity] = useState<AuditIntegrityStatus>();
  const [integrityError, setIntegrityError] = useState<IntegrityError>();
  const [head, setHead] = useState<AuditChainHead>();
  const [headError, setHeadError] = useState('');
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    setLoading(true);
    const [integrityResult, headResult] = await Promise.allSettled([
      getAuditIntegrity(),
      getAuditChainHead(),
    ]);
    if (integrityResult.status === 'fulfilled') {
      setIntegrity(integrityResult.value);
      setIntegrityError(undefined);
    } else {
      setIntegrity(undefined);
      setIntegrityError(
        apiErrorOf(integrityResult.reason, '审计完整性巡检状态加载失败'),
      );
    }
    if (headResult.status === 'fulfilled') {
      setHead(headResult.value);
      setHeadError('');
    } else {
      setHead(undefined);
      setHeadError(apiErrorOf(headResult.reason, '链头读取失败').message);
    }
    setLoading(false);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const state = integrity?.state ?? 'unknown';
  const meta = stateMeta[state] ?? stateMeta.unknown;
  const unavailable = Boolean(integrityError);
  const displayMeta = unavailable
    ? { label: '不可用', tone: 'warning' as const }
    : meta;
  const headSeq = head ? Math.max(head.next_seq - 1, 0) : undefined;
  const lastChecked = integrity?.last_checked_at
    ? formatDateTime(integrity.last_checked_at, '尚未巡检')
    : '尚未巡检';

  return (
    <section className="audit-health" aria-label="审计链健康摘要">
      <div className="audit-health__head">
        <div className="audit-health__intro">
          <strong>审计链健康</strong>
          <span>
            巡检状态来自 API
            进程内最近一次定时校验，不在此处触发校验；进程重启后为未知。
          </span>
        </div>
        <Button
          size="small"
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={() => void load()}
        >
          刷新
        </Button>
      </div>

      <div className="audit-health__stats">
        <Statistic
          title="链状态"
          value={displayMeta.label}
          loading={loading && !integrity && !integrityError}
          formatter={() => (
            <StatusTag status={displayMeta.tone} label={displayMeta.label} />
          )}
        />
        <Statistic
          title="链头 seq"
          value={headSeq ?? '—'}
          loading={loading && !head && !headError}
          styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
        />
        <Statistic
          title="最近巡检"
          value={lastChecked}
          loading={loading && !integrity && !integrityError}
          styles={{ content: { fontSize: 18 } }}
        />
        <Statistic
          title="巡检条目"
          value={integrity?.checked_entries ?? '—'}
          suffix={integrity ? '条' : undefined}
          loading={loading && !integrity && !integrityError}
          styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
        />
        <Statistic
          title="覆盖组织"
          value={integrity?.organizations ?? '—'}
          suffix={integrity ? '个' : undefined}
          loading={loading && !integrity && !integrityError}
          styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
        />
      </div>

      {state === 'failed' && integrity ? (
        <Alert
          type="error"
          showIcon
          title={`审计链巡检失败：seq ${integrity.failure_seq ?? '—'}`}
          description={
            <>
              <div>
                原因：{reasonLabel(integrity.failure_reason)}
                {integrity.failure_reason ? (
                  <code className="audit-inline-code">
                    {integrity.failure_reason}
                  </code>
                ) : null}
              </div>
              {integrity.failure_organization_id ? (
                <div>
                  失败组织：
                  <code className="audit-inline-code">
                    {integrity.failure_organization_id}
                  </code>
                </div>
              ) : null}
              <div>
                最近巡检 {lastChecked}，失败组织{' '}
                {integrity.failed_organizations ?? 0} 个。巡检失败不代表已确认
                外部篡改；需要结合签名锚点与 Checkpoint 验证判断。
              </div>
            </>
          }
          className="audit-health__alert"
        />
      ) : null}

      {state === 'unknown' && !unavailable ? (
        <Alert
          type="warning"
          showIcon
          title="尚无巡检结果"
          description="API 进程重启后巡检状态为 unknown；等待下一次定时巡检，或在账本视图手动发起链校验。"
          className="audit-health__alert"
        />
      ) : null}

      {unavailable ? (
        <Alert
          type={integrityError?.status === 503 ? 'warning' : 'error'}
          showIcon
          title={
            integrityError?.status === 503
              ? '完整性巡检未启用'
              : '完整性巡检状态加载失败'
          }
          description={integrityError?.message}
          className="audit-health__alert"
        />
      ) : null}

      {headError ? (
        <Alert
          type="warning"
          showIcon
          title="链头不可用"
          description={headError}
          className="audit-health__alert"
        />
      ) : null}
    </section>
  );
}
