import { getIntl, Link, useIntl } from '@umijs/max';
import { Alert, Button, Drawer, Radio, Space, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type { Readiness } from '@/services/axivow/assessments';
import {
  createAssessment,
  getAssessmentAsset,
  getReadiness,
} from '@/services/axivow/assessments';

export type BatchTarget = { id: string; name: string };

export type BatchSummary = {
  created: number;
  skipped: number;
  failed: number;
};

type Mode = 'static' | 'ai';

type Outcome = BatchTarget & {
  status: 'created' | 'skipped' | 'failed';
  message?: string;
};

const STATUS_COLOR = {
  created: 'green',
  skipped: 'orange',
  failed: 'red',
} as const;

function statusLabel(status: Outcome['status']) {
  const intl = getIntl();
  switch (status) {
    case 'created':
      return intl.formatMessage({
        id: 'component.assetCatalog.batch.created',
        defaultMessage: '已创建',
      });
    case 'skipped':
      return intl.formatMessage({
        id: 'component.assetCatalog.batch.statusSkipped',
        defaultMessage: '已跳过',
      });
    default:
      return intl.formatMessage({
        id: 'component.assetCatalog.batch.statusFailed',
        defaultMessage: '失败',
      });
  }
}

const errorMessage = (error: unknown) => {
  const candidate = error as { data?: { message?: string }; message?: string };
  return (
    candidate?.data?.message ||
    candidate?.message ||
    getIntl().formatMessage({
      id: 'component.assetCatalog.batch.operationFailed',
      defaultMessage: '操作失败，请重试',
    })
  );
};

// 有界并发，避免一次选中大量 Skill 时同时压满 Backend。
async function runWithLimit<T>(
  items: T[],
  limit: number,
  task: (item: T) => Promise<void>,
) {
  let next = 0;
  const runners = Array.from(
    { length: Math.min(limit, items.length) },
    async () => {
      while (next < items.length) {
        const index = next;
        next += 1;
        await task(items[index]);
      }
    },
  );
  await Promise.all(runners);
}

export default function BatchAssessmentDrawer({
  open,
  targets,
  onClose,
  onFinished,
}: {
  open: boolean;
  targets: BatchTarget[];
  onClose: () => void;
  onFinished: (summary: BatchSummary) => void;
}) {
  const intl = useIntl();
  const [readiness, setReadiness] = useState<Readiness>();
  const [checking, setChecking] = useState(false);
  const [mode, setMode] = useState<Mode>('static');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [outcomes, setOutcomes] = useState<Outcome[]>();

  useEffect(() => {
    if (!open) return;
    let active = true;
    setOutcomes(undefined);
    setError('');
    setChecking(true);
    getReadiness()
      .then((data) => {
        if (!active) return;
        setReadiness(data);
        setMode(data.models.length ? 'ai' : 'static');
      })
      .catch(() => {
        if (!active) return;
        setReadiness(undefined);
        setMode('static');
        setError(
          getIntl().formatMessage({
            id: 'component.assetCatalog.batch.readinessFailed',
            defaultMessage: '无法检查模型状态，本次仅使用规则检查',
          }),
        );
      })
      .finally(() => {
        if (active) setChecking(false);
      });
    return () => {
      active = false;
    };
  }, [open]);

  const models = readiness?.models ?? [];
  const modelProfile = readiness?.default_profile || models[0]?.id;
  const done = outcomes !== undefined;

  const start = async () => {
    if (!targets.length || busy) return;
    setBusy(true);
    setError('');
    try {
      const results: Outcome[] = [];
      await runWithLimit(targets, 4, async (target) => {
        try {
          const asset = await getAssessmentAsset(target.id);
          const version = asset.versions.find((item) => item.content_available);
          if (!version) {
            results.push({
              ...target,
              status: 'skipped',
              message: intl.formatMessage({
                id: 'component.assetCatalog.batch.noReadyVersion',
                defaultMessage: '没有内容已就绪的版本',
              }),
            });
            return;
          }
          await createAssessment({
            asset_version_id: version.id,
            static: true,
            ai: mode === 'ai',
            sandbox: false,
            ...(mode === 'ai' && modelProfile
              ? { model_profile: modelProfile }
              : {}),
          });
          results.push({ ...target, status: 'created' });
        } catch (submitError) {
          results.push({
            ...target,
            status: 'failed',
            message: errorMessage(submitError),
          });
        }
      });
      const ordered = targets
        .map((target) => results.find((item) => item.id === target.id))
        .filter((item): item is Outcome => Boolean(item));
      setOutcomes(ordered);
      onFinished({
        created: ordered.filter((item) => item.status === 'created').length,
        skipped: ordered.filter((item) => item.status === 'skipped').length,
        failed: ordered.filter((item) => item.status === 'failed').length,
      });
    } finally {
      setBusy(false);
    }
  };

  const problems = outcomes?.filter((item) => item.status !== 'created') ?? [];
  const createdCount =
    outcomes?.filter((item) => item.status === 'created').length ?? 0;
  const skippedCount =
    outcomes?.filter((item) => item.status === 'skipped').length ?? 0;
  const failedCount =
    outcomes?.filter((item) => item.status === 'failed').length ?? 0;

  return (
    <Drawer
      open={open}
      title={intl.formatMessage({
        id: 'component.assetCatalog.batch.title',
        defaultMessage: '批量检测',
      })}
      onClose={() => !busy && onClose()}
      size={540}
      destroyOnHidden
      mask={{ closable: !busy }}
      footer={
        <Space style={{ width: '100%', justifyContent: 'flex-end' }}>
          <Button onClick={onClose} disabled={busy}>
            {done
              ? intl.formatMessage({
                  id: 'component.assetCatalog.batch.close',
                  defaultMessage: '关闭',
                })
              : intl.formatMessage({
                  id: 'component.assetCatalog.batch.cancel',
                  defaultMessage: '取消',
                })}
          </Button>
          {!done && (
            <Button
              type="primary"
              loading={busy}
              disabled={checking || !targets.length}
              onClick={() => void start()}
            >
              {intl.formatMessage(
                {
                  id: 'component.assetCatalog.batch.createTasks',
                  defaultMessage: '创建 {count} 个检测任务',
                },
                { count: targets.length },
              )}
            </Button>
          )}
        </Space>
      }
    >
      <Typography.Paragraph type="secondary">
        {intl.formatMessage(
          {
            id: 'component.assetCatalog.batch.description',
            defaultMessage:
              '将为选中的 {count} 个 Skill 各创建一条检测任务，使用各自最新可检测的内容版本；内容尚未就绪的 Skill 会自动跳过。',
          },
          { count: targets.length },
        )}
      </Typography.Paragraph>
      {error && (
        <Alert
          type="warning"
          showIcon
          title={error}
          style={{ marginBottom: 16 }}
        />
      )}
      {done ? (
        <>
          <Alert
            type={problems.length ? 'warning' : 'success'}
            showIcon
            title={intl.formatMessage(
              {
                id: 'component.assetCatalog.batch.createdTitle',
                defaultMessage: '成功创建 {count} 个检测任务',
              },
              { count: createdCount },
            )}
            description={intl.formatMessage(
              {
                id: 'component.assetCatalog.batch.outcomeDescription',
                defaultMessage: '跳过 {skipped} 个，失败 {failed} 个',
              },
              { skipped: skippedCount, failed: failedCount },
            )}
            action={
              <Link to="/detection/skills">
                {intl.formatMessage({
                  id: 'component.assetCatalog.batch.viewTasks',
                  defaultMessage: '查看检测任务',
                })}
              </Link>
            }
            style={{ marginBottom: 16 }}
          />
          {problems.length > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              {problems.map((item) => (
                <div key={item.id}>
                  <Space size={8}>
                    <span>{item.name}</span>
                    <Tag color={STATUS_COLOR[item.status]}>
                      {statusLabel(item.status)}
                    </Tag>
                  </Space>
                  {item.message && (
                    <div>
                      <Typography.Text type="secondary">
                        {item.message}
                      </Typography.Text>
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </>
      ) : (
        <>
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'component.assetCatalog.batch.mode',
              defaultMessage: '检测方式',
            })}
          </Typography.Text>
          <Radio.Group
            value={mode}
            disabled={busy || checking}
            onChange={(event) => setMode(event.target.value as Mode)}
            style={{ display: 'block', marginTop: 12 }}
          >
            <Space orientation="vertical" size={12}>
              <Radio value="static">
                {intl.formatMessage({
                  id: 'component.assetCatalog.batch.modeStatic',
                  defaultMessage:
                    '规则检查：危险命令、凭据、敏感路径与指令模式，结果确定且可复现',
                })}
              </Radio>
              <Radio value="ai" disabled={!models.length}>
                {models.length
                  ? intl.formatMessage(
                      {
                        id: 'component.assetCatalog.batch.modeAi',
                        defaultMessage:
                          '规则 + AI 分析：补充语义风险判断，使用 {model}',
                      },
                      {
                        model:
                          models.find((item) => item.id === modelProfile)
                            ?.name ||
                          intl.formatMessage({
                            id: 'component.assetCatalog.batch.defaultModel',
                            defaultMessage: '默认模型',
                          }),
                      },
                    )
                  : intl.formatMessage({
                      id: 'component.assetCatalog.batch.modeAiUnavailable',
                      defaultMessage:
                        '规则 + AI 分析：暂无可用模型',
                    })}
              </Radio>
            </Space>
          </Radio.Group>
          <Typography.Paragraph type="secondary" style={{ marginTop: 16 }}>
            {intl.formatMessage({
              id: 'component.assetCatalog.batch.backgroundNote',
              defaultMessage:
                '任务提交后在后台执行，可关闭此窗口，稍后在检测任务列表查看结果。',
            })}
          </Typography.Paragraph>
        </>
      )}
    </Drawer>
  );
}
