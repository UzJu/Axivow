import { SafetyCertificateOutlined } from '@ant-design/icons';
import { getIntl, useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App,
  Badge,
  Button,
  Radio,
  Space,
  Spin,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { createStyles } from 'antd-style';
import { useCallback, useEffect, useMemo, useState } from 'react';
import HelpTip from '@/components/HelpTip';
import { getPolicyStatus } from '@/services/axivow/gateway';
import { listEndpointsPage } from '@/services/axivow/inventory';
import {
  getSensitiveProtectionConfig,
  publishSensitiveProtectionConfig,
  type SensitiveDetector,
  type SensitiveProtectionMode,
  type SensitiveProtectionSnapshot,
  type SensitiveRule,
  saveSensitiveProtectionConfig,
} from '@/services/axivow/sensitive-protection';
import CaptureTab from './capture-tab';
import DetectorsTab from './detectors-tab';
import { type DraftContent, sameAsPublished, sameContent } from './diff';
import PublishPreview from './publish-preview';
import RulesTab from './rules-tab';
import {
  type EndpointPolicyReceipt,
  type SyncSummary,
  summarizeSync,
  unavailableSync,
} from './sync';
import SyncStatus from './sync-status';

const useStyles = createStyles(({ token, css }) => ({
  page: css`
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding-bottom: 24px;
  `,
  header: css`
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
    padding: 4px 2px 0;
  `,
  headerMain: css`
    min-width: 280px;
    flex: 1;
  `,
  titleRow: css`
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  `,
  icon: css`
    display: grid;
    place-items: center;
    width: 34px;
    height: 34px;
    border-radius: 9px;
    color: ${token.colorPrimary};
    background: ${token.colorPrimaryBg};
    border: 1px solid ${token.colorPrimaryBorder};
    font-size: 18px;
    flex: none;
  `,
  summary: css`
    display: flex;
    flex-wrap: wrap;
    gap: 14px;
    margin-top: 8px;
    color: ${token.colorTextSecondary};
    font-size: 12px;
    font-variant-numeric: tabular-nums;
  `,
  actions: css`
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    flex-wrap: wrap;
  `,
  modeBar: css`
    display: flex;
    align-items: center;
    gap: 12px 20px;
    flex-wrap: wrap;
    padding: 10px 16px;
    background: ${token.colorBgContainer};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
  `,
  panel: css`
    padding: 0 16px 16px;
    background: ${token.colorBgContainer};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;
  `,
}));

type BadgeStatus = 'success' | 'processing' | 'default' | 'error' | 'warning';
type DraftState = { status: BadgeStatus; text: string };

function modeText(mode: SensitiveProtectionMode): string {
  return getIntl().formatMessage(
    mode === 'block'
      ? {
          id: 'pages.protection.sensitiveData.mode.block',
          defaultMessage: '拦截',
        }
      : {
          id: 'pages.protection.sensitiveData.mode.observe',
          defaultMessage: '观察',
        },
  );
}

/**
 * 敏感信息防护：识别分类、运行规则与执行模式由控制台配置，后端保存为
 * 不可变策略版本并随签名快照下发。页面同时展示当前草稿与最近一次发布，
 * 避免把“保存草稿”误认为“已生效”。
 */
export default function SensitiveProtectionPage() {
  const intl = useIntl();
  const { styles } = useStyles();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canDraft = permissions.includes('policies:draft');
  const canPublishObserve = permissions.includes('policies:publish_observe');
  const canPublishBlock = permissions.includes('policies:publish_block');
  const canReadEndpoints = permissions.includes('endpoints:read');

  const [detectors, setDetectors] = useState<SensitiveDetector[]>([]);
  const [rules, setRules] = useState<SensitiveRule[]>([]);
  const [draftMode, setDraftMode] =
    useState<SensitiveProtectionMode>('observe');
  const [captureOriginal, setCaptureOriginal] = useState(false);
  const [published, setPublished] =
    useState<SensitiveProtectionSnapshot | null>(null);
  const [currentRevision, setCurrentRevision] = useState(0);
  const [baseline, setBaseline] = useState<DraftContent | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [publishError, setPublishError] = useState<string | null>(null);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [tab, setTab] = useState('rules');
  const [syncSummary, setSyncSummary] = useState<SyncSummary>(() =>
    unavailableSync(
      'error',
      intl.formatMessage({
        id: 'pages.protection.sensitiveData.syncNotRead',
        defaultMessage: '尚未读取终端同步状态',
      }),
    ),
  );
  const [syncLoading, setSyncLoading] = useState(false);

  const draftContent = useMemo<DraftContent>(
    () => ({
      mode: draftMode,
      detectors,
      rules,
      capture_original: captureOriginal,
    }),
    [draftMode, detectors, rules, captureOriginal],
  );

  const dirty = baseline ? !sameContent(baseline, draftContent) : false;
  const matchesPublished = sameAsPublished(published, draftContent);
  const publishedRevision = published?.revision ?? null;

  const draftState: DraftState = !baseline
    ? {
        status: 'default',
        text: intl.formatMessage({
          id: 'pages.protection.sensitiveData.draft.loading',
          defaultMessage: '加载中',
        }),
      }
    : dirty
      ? {
          status: 'processing',
          text: intl.formatMessage({
            id: 'pages.protection.sensitiveData.draft.unsaved',
            defaultMessage: '有未保存改动',
          }),
        }
      : matchesPublished
        ? {
            status: 'success',
            text: intl.formatMessage({
              id: 'pages.protection.sensitiveData.draft.matchesPublished',
              defaultMessage: '与已发布版本一致',
            }),
          }
        : published
          ? {
              status: 'warning',
              text: intl.formatMessage({
                id: 'pages.protection.sensitiveData.draft.savedPendingPublish',
                defaultMessage: '草稿已保存，待发布',
              }),
            }
          : {
              status: 'default',
              text: intl.formatMessage({
                id: 'pages.protection.sensitiveData.draft.neverPublished',
                defaultMessage: '尚未发布',
              }),
            };

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await getSensitiveProtectionConfig();
      const nextDetectors = data.detectors ?? [];
      const nextRules = data.rules ?? [];
      const nextMode: SensitiveProtectionMode =
        data.mode === 'block' ? 'block' : 'observe';
      const nextCapture = data.capture_original === true;
      setDetectors(nextDetectors);
      setRules(nextRules);
      setDraftMode(nextMode);
      setCaptureOriginal(nextCapture);
      setPublished(data.published ?? null);
      setCurrentRevision(data.current_revision ?? 0);
      setBaseline({
        mode: nextMode,
        detectors: nextDetectors,
        rules: nextRules,
        capture_original: nextCapture,
      });
      setError(null);
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.sensitiveData.loadFailed',
              defaultMessage: '加载敏感信息防护配置失败',
            }),
      );
    } finally {
      setLoading(false);
    }
  }, [intl]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadSync = useCallback(
    async (revision: number | null) => {
      if (!canReadEndpoints) {
        setSyncSummary(unavailableSync('no_permission'));
        return;
      }
      setSyncLoading(true);
      try {
        const receipts: EndpointPolicyReceipt[] = [];
        let cursor: string | null = null;
        let declaredTotal = 0;
        for (let page = 0; page < 20; page += 1) {
          const result = await listEndpointsPage({ cursor, limit: 200 });
          receipts.push(...result.items);
          declaredTotal = result.total;
          cursor = result.next_cursor;
          if (!cursor) break;
        }
        const summary = summarizeSync(receipts, revision);
        if (declaredTotal > receipts.length) {
          summary.total = declaredTotal;
          summary.unreported = declaredTotal - summary.reported;
        }
        setSyncSummary(summary);
      } catch (err) {
        setSyncSummary(
          unavailableSync(
            'error',
            err instanceof Error
              ? err.message
              : intl.formatMessage({
                  id: 'pages.protection.sensitiveData.syncReadFailed',
                  defaultMessage: '读取终端同步状态失败',
                }),
          ),
        );
      } finally {
        setSyncLoading(false);
      }
    },
    [canReadEndpoints, intl],
  );

  useEffect(() => {
    if (loading || error) return;
    void loadSync(publishedRevision);
  }, [loading, error, publishedRevision, loadSync]);

  const builtinCount = useMemo(
    () => detectors.filter((detector) => detector.builtin).length,
    [detectors],
  );
  const enabledCount = useMemo(
    () => detectors.filter((detector) => detector.enabled).length,
    [detectors],
  );
  const canPublish =
    draftMode === 'block' ? canPublishBlock : canPublishObserve;
  const permissionHint =
    draftMode === 'block'
      ? intl.formatMessage({
          id: 'pages.protection.sensitiveData.permissionHint.block',
          defaultMessage:
            '发布拦截需要 policies:publish_block 权限；当前账号可以保存草稿和查看，但不能发布。',
        })
      : intl.formatMessage({
          id: 'pages.protection.sensitiveData.permissionHint.observe',
          defaultMessage:
            '发布观察需要 policies:publish_observe 权限；当前账号可以保存草稿和查看，但不能发布。',
        });

  const persist = async (content: DraftContent) =>
    saveSensitiveProtectionConfig({
      mode: content.mode,
      detectors: content.detectors,
      rules: content.rules,
      capture_original: content.capture_original,
    });

  const saveDraft = async () => {
    if (!canDraft) return;
    setBusy(true);
    try {
      const result = await persist(draftContent);
      setCurrentRevision(result.revision);
      setBaseline(draftContent);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.saveDraftSuccess',
            defaultMessage: '已保存草稿 v{revision}（{hash}）；发布后才会下发',
          },
          { revision: result.revision, hash: result.hash.slice(0, 8) },
        ),
      );
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.sensitiveData.saveFailed',
              defaultMessage: '保存失败',
            }),
      );
    } finally {
      setBusy(false);
    }
  };

  const openPreview = () => {
    setPublishError(null);
    setPreviewOpen(true);
  };

  const publish = async () => {
    if (!canPublish) return;
    setPublishing(true);
    setPublishError(null);
    try {
      const saved = await persist(draftContent);
      setCurrentRevision(saved.revision);
      setBaseline(draftContent);
      const policy = await publishSensitiveProtectionConfig(draftContent.mode);
      const nextStatus =
        policy.status ||
        (draftContent.mode === 'block'
          ? 'block_published'
          : 'observe_published');
      setPublished({
        revision: saved.revision,
        mode: draftContent.mode,
        status: nextStatus,
        detectors: draftContent.detectors,
        rules: draftContent.rules,
        capture_original: draftContent.capture_original,
      });
      setPreviewOpen(false);
      message.success(
        draftContent.mode === 'block'
          ? intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.publishBlockSuccess',
                defaultMessage:
                  '已发布拦截策略 v{revision}；Agent 将在下次策略同步时接收，终端回执见“Agent 同步”',
              },
              { revision: saved.revision },
            )
          : intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.publishObserveSuccess',
                defaultMessage:
                  '已发布观察策略 v{revision}；只记录命中，不改变运行时行为',
              },
              { revision: saved.revision },
            ),
      );
      // Gateway 规则快照已刷新，但签名 Bundle 仍需在「模型与路由」显式发布；
      // 读取 dirty 状态避免把“已发布策略”误当成数据面已生效。
      void getPolicyStatus()
        .then((status) => {
          if (status.dirty) {
            message.warning(
              intl.formatMessage({
                id: 'pages.protection.sensitiveData.gatewayPendingPublish',
                defaultMessage:
                  'AI Gateway 检测规则已更新但尚未发布，请在「AI Gateway → 模型与路由」发布后生效',
              }),
            );
          }
        })
        .catch(() => {
          // 网关状态读取失败不影响策略发布结果。
        });
    } catch (err) {
      const text =
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.sensitiveData.publishFailed',
              defaultMessage: '发布失败',
            });
      setPublishError(text);
      message.error(text);
    } finally {
      setPublishing(false);
    }
  };

  const saveRule = (rule: SensitiveRule) => {
    setRules((previous) => {
      const exists = previous.some((candidate) => candidate.id === rule.id);
      return exists
        ? previous.map((candidate) =>
            candidate.id === rule.id ? rule : candidate,
          )
        : [...previous, rule];
    });
  };

  const removeRules = (ids: string[]) => {
    setRules((previous) => previous.filter((rule) => !ids.includes(rule.id)));
  };

  const saveDetector = (detector: SensitiveDetector) => {
    setDetectors((previous) => {
      const exists = previous.some(
        (candidate) => candidate.category === detector.category,
      );
      return exists
        ? previous.map((candidate) =>
            candidate.category === detector.category ? detector : candidate,
          )
        : [...previous, detector];
    });
  };

  const toggleDetector = (category: string, enabled: boolean) => {
    setDetectors((previous) =>
      previous.map((detector) =>
        detector.category === category ? { ...detector, enabled } : detector,
      ),
    );
  };

  const removeDetector = (category: string) => {
    setDetectors((previous) =>
      previous.filter((detector) => detector.category !== category),
    );
  };

  if (error) {
    return (
      <Alert
        type="error"
        showIcon
        title={intl.formatMessage({
          id: 'pages.protection.sensitiveData.loadFailed',
          defaultMessage: '加载敏感信息防护配置失败',
        })}
        description={
          <Space orientation="vertical" size={8}>
            <span>{error}</span>
            <Button size="small" onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.retry',
                defaultMessage: '重试',
              })}
            </Button>
          </Space>
        }
      />
    );
  }

  const modeDescription =
    draftMode === 'block'
      ? intl.formatMessage({
          id: 'pages.protection.sensitiveData.modeDescription.block',
          defaultMessage: '在 AI Gateway 拦截或改写；端点只观察上报。',
        })
      : intl.formatMessage({
          id: 'pages.protection.sensitiveData.modeDescription.observe',
          defaultMessage: '只记录，不拦截。',
        });

  return (
    <Spin spinning={loading}>
      <div className={styles.page}>
        <header className={styles.header}>
          <div className={styles.headerMain}>
            <div className={styles.titleRow}>
              <span className={styles.icon} aria-hidden>
                <SafetyCertificateOutlined />
              </span>
              <Typography.Title level={4} style={{ margin: 0 }}>
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.title',
                  defaultMessage: '敏感信息防护',
                })}
              </Typography.Title>
              <Tag
                color={
                  published
                    ? published.mode === 'block'
                      ? 'red'
                      : 'blue'
                    : 'default'
                }
              >
                {published
                  ? published.mode === 'block'
                    ? intl.formatMessage({
                        id: 'pages.protection.sensitiveData.publishedBlock',
                        defaultMessage: '已发布拦截',
                      })
                    : intl.formatMessage({
                        id: 'pages.protection.sensitiveData.publishedObserve',
                        defaultMessage: '已发布观察',
                      })
                  : intl.formatMessage({
                      id: 'pages.protection.sensitiveData.unpublished',
                      defaultMessage: '未发布',
                    })}
              </Tag>
              <Typography.Text
                type="secondary"
                style={{ fontVariantNumeric: 'tabular-nums' }}
              >
                {intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.version',
                    defaultMessage: '版本 {revision}',
                  },
                  { revision: publishedRevision ?? '—' },
                )}
              </Typography.Text>
              {currentRevision > 0 && currentRevision !== publishedRevision ? (
                <Tag>
                  {intl.formatMessage(
                    {
                      id: 'pages.protection.sensitiveData.draftVersion',
                      defaultMessage: '草稿 v{revision}',
                    },
                    { revision: currentRevision },
                  )}
                </Tag>
              ) : null}
              <Badge status={draftState.status} text={draftState.text} />
              {published && draftMode !== published.mode ? (
                <Tag color="orange">
                  {intl.formatMessage(
                    {
                      id: 'pages.protection.sensitiveData.draftTarget',
                      defaultMessage: '草稿目标：{mode}',
                    },
                    { mode: modeText(draftMode) },
                  )}
                </Tag>
              ) : null}
            </div>
            <div className={styles.summary}>
              <span>
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.summary.builtin',
                  defaultMessage: '内置分类',
                })}{' '}
                <strong>{builtinCount}</strong>
              </span>
              <span>
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.summary.custom',
                  defaultMessage: '自定义',
                })}{' '}
                <strong>{detectors.length - builtinCount}</strong>
              </span>
              <span>
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.summary.enabled',
                  defaultMessage: '参与匹配',
                })}{' '}
                <strong>{enabledCount}</strong>
              </span>
              <span>
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.summary.rules',
                  defaultMessage: '运行规则',
                })}{' '}
                <strong>{rules.length}</strong>
              </span>
            </div>
          </div>
          <div className={styles.actions}>
            <SyncStatus
              summary={syncSummary}
              loading={syncLoading}
              publishedRevision={publishedRevision}
              onRefresh={() => void loadSync(publishedRevision)}
            />
            <Button onClick={saveDraft} loading={busy} disabled={!canDraft}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.saveDraft',
                defaultMessage: '保存草稿',
              })}
            </Button>
            <Button type="primary" onClick={openPreview} disabled={!canDraft}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.checkAndPublish',
                defaultMessage: '检查并发布',
              })}
            </Button>
          </div>
        </header>

        <section className={styles.modeBar}>
          <Space size={10} wrap>
            <Space size={4}>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.draftMode',
                  defaultMessage: '草稿执行模式',
                })}
              </Typography.Text>
              <HelpTip
                title={modeDescription}
                label={intl.formatMessage({
                  id: 'pages.protection.sensitiveData.modeHelpLabel',
                  defaultMessage: '执行模式说明',
                })}
              />
            </Space>
            <Radio.Group
              size="small"
              optionType="button"
              buttonStyle="solid"
              value={draftMode}
              disabled={!canDraft}
              onChange={(event) => setDraftMode(event.target.value)}
            >
              <Radio.Button value="observe">
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.mode.observeOnly',
                  defaultMessage: '观察 · 仅记录',
                })}
              </Radio.Button>
              <Radio.Button value="block">
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.mode.blockAction',
                  defaultMessage: '拦截 · 执行动作',
                })}
              </Radio.Button>
            </Radio.Group>
          </Space>
          {!canDraft ? (
            <Tag>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.readonly',
                defaultMessage: '只读：缺少 policies:draft',
              })}
            </Tag>
          ) : null}
        </section>

        <section className={styles.panel}>
          <Tabs
            size="small"
            activeKey={tab}
            onChange={setTab}
            items={[
              {
                key: 'rules',
                label: intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.tab.rules',
                    defaultMessage: '运行规则 {count}',
                  },
                  { count: rules.length },
                ),
                children: (
                  <RulesTab
                    rules={rules}
                    detectors={detectors}
                    published={published}
                    draftMode={draftMode}
                    canDraft={canDraft}
                    builtinCount={builtinCount}
                    enabledCount={enabledCount}
                    onSave={saveRule}
                    onRemove={(id) => removeRules([id])}
                    onOpenDetectors={() => setTab('detectors')}
                  />
                ),
              },
              {
                key: 'detectors',
                label: intl.formatMessage(
                  {
                    id: 'pages.protection.sensitiveData.tab.detectors',
                    defaultMessage: '识别分类 {count}',
                  },
                  { count: detectors.length },
                ),
                children: (
                  <DetectorsTab
                    detectors={detectors}
                    rules={rules}
                    canDraft={canDraft}
                    onSaveDetector={saveDetector}
                    onToggleDetector={toggleDetector}
                    onRemoveDetector={removeDetector}
                    onRemoveRules={removeRules}
                  />
                ),
              },
              {
                key: 'capture',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.tab.capture',
                  defaultMessage: '采集设置',
                }),
                children: (
                  <CaptureTab
                    captureOriginal={captureOriginal}
                    published={published}
                    canDraft={canDraft}
                    onChange={setCaptureOriginal}
                  />
                ),
              },
            ]}
          />
        </section>
      </div>

      <PublishPreview
        open={previewOpen}
        draftMode={draftMode}
        draftDetectors={detectors}
        draftRules={rules}
        draftCapture={captureOriginal}
        published={published}
        currentRevision={currentRevision}
        canPublish={canPublish}
        permissionHint={permissionHint}
        publishing={publishing}
        publishError={publishError}
        syncSummary={syncSummary}
        syncLoading={syncLoading}
        onRefreshSync={() => void loadSync(publishedRevision)}
        onClose={() => {
          setPreviewOpen(false);
          setPublishError(null);
        }}
        onPublish={() => void publish()}
      />
    </Spin>
  );
}
