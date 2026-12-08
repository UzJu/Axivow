import { ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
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
  ok: {
    id: 'pages.audit.healthOk',
    defaultMessage: '正常',
    tone: 'success' as const,
  },
  failed: {
    id: 'pages.audit.healthFailed',
    defaultMessage: '异常',
    tone: 'error' as const,
  },
  unknown: {
    id: 'pages.audit.healthUnknown',
    defaultMessage: '未巡检',
    tone: 'default' as const,
  },
};

/**
 * 审计链健康摘要：定时巡检状态、链头 seq 与最近巡检时间。
 * 巡检失败时直接给出 failure_seq 与原因，不能只用颜色表达异常。
 */
export default function AuditHealthSummary() {
  const intl = useIntl();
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
        apiErrorOf(
          integrityResult.reason,
          intl.formatMessage({
            id: 'pages.audit.integrityLoadFailed',
            defaultMessage: '审计完整性巡检状态加载失败',
          }),
        ),
      );
    }
    if (headResult.status === 'fulfilled') {
      setHead(headResult.value);
      setHeadError('');
    } else {
      setHead(undefined);
      setHeadError(
        apiErrorOf(
          headResult.reason,
          intl.formatMessage({
            id: 'pages.audit.headLoadFailed',
            defaultMessage: '链头读取失败',
          }),
        ).message,
      );
    }
    setLoading(false);
  }, [intl]);

  useEffect(() => {
    void load();
  }, [load]);

  const state = integrity?.state ?? 'unknown';
  const meta = stateMeta[state] ?? stateMeta.unknown;
  const metaLabel = intl.formatMessage({
    id: meta.id,
    defaultMessage: meta.defaultMessage,
  });
  const unavailable = Boolean(integrityError);
  const displayMeta = unavailable
    ? {
        label: intl.formatMessage({
          id: 'pages.audit.healthUnavailable',
          defaultMessage: '不可用',
        }),
        tone: 'warning' as const,
      }
    : { label: metaLabel, tone: meta.tone };
  const headSeq = head ? Math.max(head.next_seq - 1, 0) : undefined;
  const notChecked = intl.formatMessage({
    id: 'pages.audit.healthNotChecked',
    defaultMessage: '尚未巡检',
  });
  const lastChecked = integrity?.last_checked_at
    ? formatDateTime(integrity.last_checked_at, notChecked)
    : notChecked;

  return (
    <section
      className="audit-health"
      aria-label={intl.formatMessage({
        id: 'pages.audit.healthAria',
        defaultMessage: '审计链健康摘要',
      })}
    >
      <div className="audit-health__head">
        <div className="audit-health__intro">
          <strong>
            {intl.formatMessage({
              id: 'pages.audit.healthTitle',
              defaultMessage: '审计链健康',
            })}
          </strong>
          <span>
            {intl.formatMessage({
              id: 'pages.audit.healthHint',
              defaultMessage:
                '巡检状态来自 API 进程内最近一次定时校验，不在此处触发校验；进程重启后为未知。',
            })}
          </span>
        </div>
        <Button
          size="small"
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={() => void load()}
        >
          {intl.formatMessage({
            id: 'pages.audit.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      </div>

      <div className="audit-health__stats">
        <Statistic
          title={intl.formatMessage({
            id: 'pages.audit.healthChainStatus',
            defaultMessage: '链状态',
          })}
          value={displayMeta.label}
          loading={loading && !integrity && !integrityError}
          formatter={() => (
            <StatusTag status={displayMeta.tone} label={displayMeta.label} />
          )}
        />
        <Statistic
          title={intl.formatMessage({
            id: 'pages.audit.chainHeadSeq',
            defaultMessage: '链头 seq',
          })}
          value={headSeq ?? '—'}
          loading={loading && !head && !headError}
          styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
        />
        <Statistic
          title={intl.formatMessage({
            id: 'pages.audit.healthLastChecked',
            defaultMessage: '最近巡检',
          })}
          value={lastChecked}
          loading={loading && !integrity && !integrityError}
          styles={{ content: { fontSize: 18 } }}
        />
        <Statistic
          title={intl.formatMessage({
            id: 'pages.audit.healthCheckedEntries',
            defaultMessage: '巡检条目',
          })}
          value={integrity?.checked_entries ?? '—'}
          suffix={
            integrity
              ? intl.formatMessage({
                  id: 'pages.audit.healthEntriesSuffix',
                  defaultMessage: '条',
                })
              : undefined
          }
          loading={loading && !integrity && !integrityError}
          styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
        />
        <Statistic
          title={intl.formatMessage({
            id: 'pages.audit.healthOrganizations',
            defaultMessage: '覆盖组织',
          })}
          value={integrity?.organizations ?? '—'}
          suffix={
            integrity
              ? intl.formatMessage({
                  id: 'pages.audit.healthOrganizationsSuffix',
                  defaultMessage: '个',
                })
              : undefined
          }
          loading={loading && !integrity && !integrityError}
          styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
        />
      </div>

      {state === 'failed' && integrity ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage(
            {
              id: 'pages.audit.healthFailedTitle',
              defaultMessage: '审计链巡检失败：seq {seq}',
            },
            { seq: integrity.failure_seq ?? '—' },
          )}
          description={
            <>
              <div>
                {intl.formatMessage(
                  {
                    id: 'pages.audit.healthFailureReason',
                    defaultMessage: '原因：{reason}',
                  },
                  { reason: reasonLabel(integrity.failure_reason) },
                )}
                {integrity.failure_reason ? (
                  <code className="audit-inline-code">
                    {integrity.failure_reason}
                  </code>
                ) : null}
              </div>
              {integrity.failure_organization_id ? (
                <div>
                  {intl.formatMessage({
                    id: 'pages.audit.healthFailedOrg',
                    defaultMessage: '失败组织：',
                  })}
                  <code className="audit-inline-code">
                    {integrity.failure_organization_id}
                  </code>
                </div>
              ) : null}
              <div>
                {intl.formatMessage(
                  {
                    id: 'pages.audit.healthFailureSummary',
                    defaultMessage:
                      '最近巡检 {time}，失败组织 {count} 个。巡检失败不代表已确认外部篡改；需要结合签名锚点与 Checkpoint 验证判断。',
                  },
                  {
                    time: lastChecked,
                    count: integrity.failed_organizations ?? 0,
                  },
                )}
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
          title={intl.formatMessage({
            id: 'pages.audit.healthUnknownTitle',
            defaultMessage: '尚无巡检结果',
          })}
          description={intl.formatMessage({
            id: 'pages.audit.healthUnknownDescription',
            defaultMessage:
              'API 进程重启后巡检状态为 unknown；等待下一次定时巡检，或在账本视图手动发起链校验。',
          })}
          className="audit-health__alert"
        />
      ) : null}

      {unavailable ? (
        <Alert
          type={integrityError?.status === 503 ? 'warning' : 'error'}
          showIcon
          title={
            integrityError?.status === 503
              ? intl.formatMessage({
                  id: 'pages.audit.healthDisabled',
                  defaultMessage: '完整性巡检未启用',
                })
              : intl.formatMessage({
                  id: 'pages.audit.healthLoadFailed',
                  defaultMessage: '完整性巡检状态加载失败',
                })
          }
          description={integrityError?.message}
          className="audit-health__alert"
        />
      ) : null}

      {headError ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.audit.healthHeadUnavailable',
            defaultMessage: '链头不可用',
          })}
          description={headError}
          className="audit-health__alert"
        />
      ) : null}
    </section>
  );
}
