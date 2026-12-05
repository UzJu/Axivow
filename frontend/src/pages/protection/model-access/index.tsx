import {
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App,
  Badge,
  Button,
  Spin,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import AddressDrawer from './address-drawer';
import AddressesTab from './addresses-tab';
import {
  normalizeLayerModes,
  policyHasBlock,
  policySignature,
  statusMeta,
} from './helpers';
import PublishModal from './publish-modal';
import RuleDrawer from './rule-drawer';
import RulesTab from './rules-tab';
import {
  type EgressPolicyDoc,
  type EgressPolicyResponse,
  type EgressRule,
  type EgressSummary,
  getEgressPolicy,
  getEgressSummary,
  listModelAddresses,
  type ModelAddressEntry,
  publishEgressPolicy,
  saveEgressPolicyDocument,
  validateEgressPolicyDocument,
} from './service';
import SettingsDrawer from './settings-drawer';
import { useModelAccessStyles } from './styles';

type RuleEditor = {
  mode: 'create' | 'edit';
  rule: EgressRule | null;
  entry: ModelAddressEntry | null;
};

function clonePolicy(policy: EgressPolicyDoc): EgressPolicyDoc {
  return {
    ...policy,
    notice: policy.notice ? { ...policy.notice } : undefined,
    rules: policy.rules.map((rule) => ({
      ...rule,
      hosts: [...(rule.hosts ?? [])],
      ports: [...(rule.ports ?? [])],
      address_classes: rule.address_classes
        ? [...rule.address_classes]
        : undefined,
      products: rule.products ? [...rule.products] : undefined,
      endpoints: rule.endpoints ? [...rule.endpoints] : undefined,
      processes: rule.processes ? [...rule.processes] : undefined,
    })),
    enforcement: { ...policy.enforcement },
  };
}

export default function ModelAccessPage() {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canDraft = permissions.includes('policies:draft');
  const canPublishObserve = permissions.includes('policies:publish_observe');
  const canPublishBlock = permissions.includes('policies:publish_block');
  const canReadAssets = permissions.includes('assets:read');

  const [data, setData] = useState<EgressPolicyResponse | null>(null);
  const [policy, setPolicy] = useState<EgressPolicyDoc | null>(null);
  const [baseline, setBaseline] = useState<EgressPolicyDoc | null>(null);
  const [published, setPublished] = useState<EgressPolicyDoc | null>(null);
  const [publishedRevision, setPublishedRevision] = useState(0);
  const [origin, setOrigin] = useState<EgressPolicyDoc | null>(null);
  const [originRevision, setOriginRevision] = useState(0);
  const [summary, setSummary] = useState<EgressSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [error, setError] = useState('');
  const [check, setCheck] = useState<{ ok: boolean; text: string } | null>(
    null,
  );
  const [tab, setTab] = useState('addresses');

  const [addresses, setAddresses] = useState<ModelAddressEntry[]>([]);
  const [addressTotal, setAddressTotal] = useState(0);
  const [addressAllTotal, setAddressAllTotal] = useState(0);
  const [addressPage, setAddressPage] = useState(1);
  const [addressPageSize, setAddressPageSize] = useState(20);
  const [addressSearch, setAddressSearch] = useState('');
  const [addressLoading, setAddressLoading] = useState(false);
  const [addressError, setAddressError] = useState('');
  const [addressesTruncated, setAddressesTruncated] = useState(false);
  const [lookupEpoch, setLookupEpoch] = useState(0);
  const debouncedAddressSearch = useDebouncedValue(addressSearch, 300);

  const [ruleEditor, setRuleEditor] = useState<RuleEditor | null>(null);
  const [addressDetail, setAddressDetail] = useState<ModelAddressEntry | null>(
    null,
  );
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [publishOpen, setPublishOpen] = useState(false);
  const [publishMode, setPublishMode] = useState<'observe' | 'block'>(
    'observe',
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [response, summaryResponse] = await Promise.all([
        getEgressPolicy(),
        canReadAssets ? getEgressSummary().catch(() => null) : null,
      ]);
      const normalized = normalizeLayerModes(clonePolicy(response.policy));
      const publishedPolicy = response.published
        ? normalizeLayerModes(clonePolicy(response.published.policy))
        : null;
      const publishedRev =
        response.published?.revision ?? response.published_revision ?? 0;
      setData(response);
      setPolicy(normalized);
      setBaseline(clonePolicy(normalized));
      setPublished(publishedPolicy);
      setPublishedRevision(publishedRev);
      // Publish diff is against the document agents currently receive, not the
      // page-load draft. A never-published policy has no rules to diff from.
      setOrigin(
        publishedPolicy
          ? clonePolicy(publishedPolicy)
          : { ...clonePolicy(normalized), rules: [] },
      );
      setOriginRevision(publishedRev);
      setSummary(summaryResponse);
      setCheck(null);
      setLookupEpoch((value) => value + 1);
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.loadFailed',
              defaultMessage: '加载模型访问控制策略失败',
            }),
      );
    } finally {
      setLoading(false);
    }
  }, [canReadAssets, intl]);

  useEffect(() => {
    void load();
  }, [load]);

  const fetchAddresses = useCallback(
    async (page: number, limit: number, query: string) => {
      if (!canReadAssets) {
        setAddresses([]);
        setAddressTotal(0);
        return;
      }
      setAddressLoading(true);
      try {
        const response = await listModelAddresses({ page, limit, query });
        setAddresses(response.items ?? []);
        setAddressTotal(response.total);
        if (!query.trim()) setAddressAllTotal(response.total);
        setAddressPage(response.page || page);
        setAddressesTruncated(response.truncated);
        setAddressError('');
      } catch {
        setAddressError(
          intl.formatMessage({
            id: 'pages.protection.modelAccess.addressesLoadFailed',
            defaultMessage: '加载模型地址失败。',
          }),
        );
      } finally {
        setAddressLoading(false);
      }
    },
    [canReadAssets, intl],
  );

  useEffect(() => {
    if (!canReadAssets) return;
    void fetchAddresses(1, addressPageSize, debouncedAddressSearch);
  }, [canReadAssets, addressPageSize, debouncedAddressSearch, fetchAddresses]);

  const refresh = () => {
    void load();
    void fetchAddresses(addressPage, addressPageSize, debouncedAddressSearch);
    setLookupEpoch((value) => value + 1);
  };

  const rules = useMemo(() => policy?.rules ?? [], [policy]);
  const baselineRules = useMemo(() => baseline?.rules ?? [], [baseline]);
  const dirty = Boolean(
    policy && baseline && policySignature(policy) !== policySignature(baseline),
  );
  const matchesPublished = Boolean(
    policy &&
      published &&
      policySignature(policy) === policySignature(published),
  );
  const savedDraft = Boolean(
    policy && published && !dirty && !matchesPublished,
  );
  const canEditRules = canDraft && Boolean(policy);
  const blockRuleCount = rules.filter((rule) => rule.action === 'block').length;
  const status = statusMeta[data?.status ?? ''] ?? {
    label:
      data?.status ||
      intl.formatMessage({
        id: 'pages.protection.modelAccess.status.loading',
        defaultMessage: '加载中',
      }),
    color: 'default',
  };
  const canOpenPublish = canPublishObserve || canPublishBlock;
  const blockAllowed = Boolean(
    policy &&
      policyHasBlock(policy) &&
      policy.default_action !== 'block' &&
      canPublishBlock,
  );

  const openCreateRule = (entry: ModelAddressEntry | null) => {
    if (!policy) {
      message.warning(
        intl.formatMessage({
          id: 'pages.protection.modelAccess.policyNotLoaded',
          defaultMessage: '策略尚未加载，暂时无法编辑规则',
        }),
      );
      return;
    }
    if (!canDraft) {
      message.warning(
        intl.formatMessage({
          id: 'pages.protection.modelAccess.draftPermissionRequired',
          defaultMessage: '缺少 policies:draft 权限，无法编辑规则',
        }),
      );
      return;
    }
    setAddressDetail(null);
    setRuleEditor({ mode: 'create', rule: null, entry });
  };

  const openEditRule = (rule: EgressRule) => {
    if (!canEditRules) {
      message.warning(
        intl.formatMessage({
          id: 'pages.protection.modelAccess.draftPermissionRequired',
          defaultMessage: '缺少 policies:draft 权限，无法编辑规则',
        }),
      );
      return;
    }
    setAddressDetail(null);
    setRuleEditor({ mode: 'edit', rule, entry: null });
  };

  const applyRule = async (rule: EgressRule) => {
    if (!policy) {
      throw new Error(
        intl.formatMessage({
          id: 'pages.protection.modelAccess.policyNotLoadedShort',
          defaultMessage: '策略尚未加载',
        }),
      );
    }
    const originalID =
      ruleEditor?.mode === 'edit' ? ruleEditor.rule?.id : undefined;
    const rest = policy.rules.filter(
      (candidate) => candidate.id !== originalID,
    );
    if (rest.some((candidate) => candidate.id === rule.id)) {
      throw new Error(
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.ruleNameExists',
            defaultMessage: '规则名称 {id} 已存在，请换一个名称',
          },
          { id: rule.id },
        ),
      );
    }
    const candidate = normalizeLayerModes({
      ...policy,
      rules: [...rest, rule],
    });
    const result = await validateEgressPolicyDocument(candidate);
    const validated = normalizeLayerModes(result.policy);
    setPolicy(validated);
    setCheck({
      ok: true,
      text: intl.formatMessage({
        id: 'pages.protection.modelAccess.ruleAddedNotSaved',
        defaultMessage: '规则已加入草稿 · 尚未保存到服务端',
      }),
    });
    setRuleEditor(null);
    message.success(
      originalID
        ? intl.formatMessage({
            id: 'pages.protection.modelAccess.ruleModified',
            defaultMessage: '规则已修改，尚未保存草稿',
          })
        : intl.formatMessage({
            id: 'pages.protection.modelAccess.ruleAdded',
            defaultMessage: '规则已加入草稿，尚未保存',
          }),
    );
  };

  const removeRule = (rule: EgressRule) => {
    const existedInBaseline = baselineRules.some(
      (candidate) => candidate.id === rule.id,
    );
    setPolicy((current) =>
      current
        ? {
            ...current,
            rules: current.rules.filter(
              (candidate) => candidate.id !== rule.id,
            ),
          }
        : current,
    );
    setCheck(null);
    message.success(
      existedInBaseline
        ? intl.formatMessage(
            {
              id: 'pages.protection.modelAccess.ruleRemovedFromDraft',
              defaultMessage:
                '已从草稿移除 {id}；发布前终端仍执行当前已发布策略',
            },
            { id: rule.id },
          )
        : intl.formatMessage(
            {
              id: 'pages.protection.modelAccess.draftRuleRemoved',
              defaultMessage: '已移除草稿规则 {id}',
            },
            { id: rule.id },
          ),
    );
  };

  const persist = useCallback(
    async (target: EgressPolicyDoc) => {
      const saved = await saveEgressPolicyDocument(
        target,
        data?.revision || undefined,
      );
      setData((current) =>
        current
          ? {
              ...current,
              policy_id: saved.policy_id || current.policy_id,
              revision: saved.revision,
            }
          : current,
      );
      return saved;
    },
    [data?.revision],
  );

  const onValidate = async () => {
    if (!policy) return;
    setBusy(true);
    try {
      const result = await validateEgressPolicyDocument(policy);
      const validated = normalizeLayerModes(result.policy);
      setPolicy(validated);
      setCheck({
        ok: true,
        text: result.has_block
          ? intl.formatMessage({
              id: 'pages.protection.modelAccess.validate.hasBlock',
              defaultMessage:
                '校验通过 · 包含阻断规则；发布为观察时不会实际阻断',
            })
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.validate.noBlock',
              defaultMessage: '校验通过 · 不包含阻断规则',
            }),
      });
      message.success(
        intl.formatMessage({
          id: 'pages.protection.modelAccess.validate.success',
          defaultMessage: '策略校验通过',
        }),
      );
    } catch (err) {
      const text =
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.validate.invalid',
              defaultMessage: '策略内容无效',
            });
      setCheck({ ok: false, text });
      message.error(text);
    } finally {
      setBusy(false);
    }
  };

  const onSave = async () => {
    if (!policy) return;
    if (!canDraft) return;
    if (!dirty) {
      message.info(
        intl.formatMessage({
          id: 'pages.protection.modelAccess.save.noChanges',
          defaultMessage: '当前内容与已保存修订一致',
        }),
      );
      return;
    }
    setBusy(true);
    try {
      const saved = await persist(policy);
      setBaseline(clonePolicy(policy));
      setCheck({
        ok: true,
        text: intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.save.draftSavedCheck',
            defaultMessage: '草稿已保存为修订 #{revision}，尚未发布',
          },
          { revision: saved.revision },
        ),
      });
      setLookupEpoch((value) => value + 1);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.save.draftSaved',
            defaultMessage:
              '草稿已保存为修订 #{revision}；发布后才会下发到终端',
          },
          { revision: saved.revision },
        ),
      );
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.save.failed',
              defaultMessage: '保存失败',
            }),
      );
    } finally {
      setBusy(false);
    }
  };

  const openPublish = () => {
    if (!policy) return;
    const preferred = data?.mode === 'block' ? 'block' : 'observe';
    const mode =
      preferred === 'block' && blockAllowed
        ? 'block'
        : canPublishObserve
          ? 'observe'
          : 'block';
    setPublishMode(mode);
    setPublishOpen(true);
  };

  const onPublish = async () => {
    if (!policy) return;
    setPublishing(true);
    try {
      const result = await validateEgressPolicyDocument(policy);
      const nextPolicy = normalizeLayerModes(result.policy);
      setPolicy(nextPolicy);
      let revision = data?.revision ?? 0;
      const changed =
        !baseline || policySignature(nextPolicy) !== policySignature(baseline);
      if (changed || !revision) {
        const saved = await persist(nextPolicy);
        revision = saved.revision;
        setBaseline(clonePolicy(nextPolicy));
      }
      await publishEgressPolicy(revision, publishMode);
      setPublishOpen(false);
      setCheck(null);
      const readiness = data?.delivery_readiness;
      const deliveryNote =
        readiness && readiness.total > 0 && readiness.supported === 0
          ? intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.deliveryNote',
                defaultMessage:
                  '；当前 0/{total} 台终端可接收出口策略，规则会被扣留',
              },
              { total: readiness.total },
            )
          : '';
      message.success(
        publishMode === 'block'
          ? intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.blockSuccess',
                defaultMessage:
                  '控制台已发布阻断策略修订 #{revision}{note}；终端下发与实际阻断以回执为准',
              },
              { revision, note: deliveryNote },
            )
          : intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.publish.observeSuccess',
                defaultMessage:
                  '控制台已发布观察策略修订 #{revision}{note}；只记录执行证据，不阻断访问',
              },
              { revision, note: deliveryNote },
            ),
      );
      await load();
      void fetchAddresses(addressPage, addressPageSize, debouncedAddressSearch);
    } catch (err) {
      const text =
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.publish.failed',
              defaultMessage: '发布失败',
            });
      setCheck({ ok: false, text });
      message.error(text);
    } finally {
      setPublishing(false);
    }
  };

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
                  id: 'pages.protection.modelAccess.title',
                  defaultMessage: '模型访问控制',
                })}
              </Typography.Title>
              <Tag color={status.color}>{status.label}</Tag>
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.protection.modelAccess.publishedRevisionHelp',
                  defaultMessage:
                    '终端当前接收的已发布修订。保存草稿只更新最新修订，不会改变这里；终端实际收到的版本以回执为准。',
                })}
              >
                <Typography.Text type="secondary" className={styles.version}>
                  {publishedRevision
                    ? intl.formatMessage(
                        {
                          id: 'pages.protection.modelAccess.publishedRevision',
                          defaultMessage: '已发布修订 #{revision}',
                        },
                        { revision: publishedRevision },
                      )
                    : intl.formatMessage({
                        id: 'pages.protection.modelAccess.unpublished',
                        defaultMessage: '尚未发布',
                      })}
                </Typography.Text>
              </Tooltip>
              <Badge
                status={
                  loading
                    ? 'default'
                    : dirty
                      ? 'processing'
                      : savedDraft
                        ? 'warning'
                        : 'success'
                }
                text={
                  loading
                    ? intl.formatMessage({
                        id: 'pages.protection.modelAccess.state.loading',
                        defaultMessage: '正在加载',
                      })
                    : dirty
                      ? intl.formatMessage({
                          id: 'pages.protection.modelAccess.state.unsaved',
                          defaultMessage: '有未保存修改',
                        })
                      : !data
                        ? intl.formatMessage({
                            id: 'pages.protection.modelAccess.state.notLoaded',
                            defaultMessage: '尚未加载',
                          })
                        : !publishedRevision
                          ? intl.formatMessage({
                              id: 'pages.protection.modelAccess.unpublished',
                              defaultMessage: '尚未发布',
                            })
                          : savedDraft
                            ? intl.formatMessage({
                                id: 'pages.protection.modelAccess.state.savedPendingPublish',
                                defaultMessage: '草稿已保存，待发布',
                              })
                            : intl.formatMessage({
                                id: 'pages.protection.modelAccess.state.matchesPublished',
                                defaultMessage: '与已发布版本一致',
                              })
                }
              />
              {data?.revision && data.revision !== publishedRevision ? (
                <Tooltip
                  title={intl.formatMessage({
                    id: 'pages.protection.modelAccess.latestRevisionHelp',
                    defaultMessage: '组织最新修订；可能包含尚未发布的草稿。',
                  })}
                >
                  <span className={styles.muted}>
                    {intl.formatMessage(
                      {
                        id: 'pages.protection.modelAccess.latestRevision',
                        defaultMessage: '最新修订 #{revision}',
                      },
                      { revision: data.revision },
                    )}
                  </span>
                </Tooltip>
              ) : null}
              {!canDraft ? (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.readonly',
                    defaultMessage: '只读',
                  })}
                </Tag>
              ) : null}
            </div>
            <Typography.Text className={styles.subtitle}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.subtitle',
                defaultMessage:
                  '查看终端上报的模型地址，或手动添加域名，按终端和 Agent 产品配置访问阻断。',
              })}
            </Typography.Text>
          </div>
          <div className={styles.actions}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              disabled={!canEditRules}
              onClick={() => openCreateRule(null)}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addBlockRule',
                defaultMessage: '添加阻断规则',
              })}
            </Button>
            <Button
              icon={<SettingOutlined />}
              disabled={!policy}
              onClick={() => setSettingsOpen(true)}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.globalSettings',
                defaultMessage: '全局设置',
              })}
            </Button>
            <Button
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={refresh}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
          </div>
        </header>

        {error ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.protection.modelAccess.loadError',
              defaultMessage: '无法加载模型访问控制策略',
            })}
            description={error}
            action={
              <Button size="small" onClick={() => void load()}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.retry',
                  defaultMessage: '重试',
                })}
              </Button>
            }
          />
        ) : null}

        <section
          className={styles.summary}
          aria-label={intl.formatMessage({
            id: 'pages.protection.modelAccess.summaryAria',
            defaultMessage: '模型访问控制摘要',
          })}
        >
          <div className={styles.summaryItem}>
            <div className={styles.summaryLabel}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.summary.collected',
                defaultMessage: '已采集地址',
              })}
            </div>
            <div className={styles.summaryValueRow}>
              <span className={styles.summaryValue}>
                {addressLoading && addresses.length === 0
                  ? '—'
                  : canReadAssets
                    ? addressAllTotal
                    : '—'}
              </span>
              <span className={styles.summaryUnit}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.summary.addressesUnit',
                  defaultMessage: '个',
                })}
              </span>
            </div>
            <div className={styles.summaryNote}>
              {canReadAssets
                ? addressesTruncated
                  ? intl.formatMessage({
                      id: 'pages.protection.modelAccess.summary.truncated',
                      defaultMessage: '基于前 2000 个模型身份，可能不完整',
                    })
                  : intl.formatMessage({
                      id: 'pages.protection.modelAccess.summary.aggregated',
                      defaultMessage: '按 host:port 聚合终端上报地址',
                    })
                : intl.formatMessage({
                    id: 'pages.protection.modelAccess.summary.missingAssetsRead',
                    defaultMessage: '缺少 assets:read 权限',
                  })}
            </div>
          </div>
          <div className={styles.summaryItem}>
            <div className={styles.summaryLabel}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.summary.blockRules',
                defaultMessage: '当前策略阻断规则',
              })}
            </div>
            <div className={styles.summaryValueRow}>
              <span className={styles.summaryValue}>{blockRuleCount}</span>
              <span className={styles.summaryUnit}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.summary.rulesUnit',
                  defaultMessage: '条',
                })}
              </span>
            </div>
            <div className={styles.summaryNote}>
              {intl.formatMessage(
                {
                  id: 'pages.protection.modelAccess.summary.rulesNote',
                  defaultMessage: '共 {count} 条规则 · 终端实际版本以回执为准',
                },
                { count: rules.length },
              )}
            </div>
          </div>
        </section>

        <section className={styles.panel}>
          <Tabs
            size="small"
            activeKey={tab}
            onChange={setTab}
            tabBarExtraContent={{
              right: (
                <div className={styles.tabExtra}>
                  {check ? (
                    <Typography.Text
                      className={`${styles.check} ${
                        check.ok ? styles.checkOk : styles.checkBad
                      }`}
                      title={check.text}
                    >
                      {check.text}
                    </Typography.Text>
                  ) : null}
                  <Button
                    size="small"
                    onClick={() => void onValidate()}
                    loading={busy}
                    disabled={!policy}
                  >
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.validate.button',
                      defaultMessage: '校验',
                    })}
                  </Button>
                  <Button
                    size="small"
                    onClick={() => void onSave()}
                    loading={busy}
                    disabled={!canDraft || !dirty}
                  >
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.saveDraft',
                      defaultMessage: '保存草稿',
                    })}
                  </Button>
                  <Button
                    size="small"
                    type="primary"
                    disabled={!canOpenPublish || !policy}
                    onClick={openPublish}
                  >
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.publishButton',
                      defaultMessage: '发布…',
                    })}
                  </Button>
                </div>
              ),
            }}
            items={[
              {
                key: 'addresses',
                label: intl.formatMessage({
                  id: 'pages.protection.modelAccess.tab.addresses',
                  defaultMessage: '模型地址',
                }),
                children: (
                  <AddressesTab
                    entries={addresses}
                    total={addressTotal}
                    page={addressPage}
                    pageSize={addressPageSize}
                    loading={addressLoading || loading}
                    error={addressError}
                    search={addressSearch}
                    truncated={addressesTruncated}
                    canRead={canReadAssets}
                    canDraft={canEditRules}
                    rules={rules}
                    baselineRules={baselineRules}
                    publishedAt={data?.published?.published_at}
                    readiness={data?.delivery_readiness}
                    onSearchChange={(value) => {
                      setAddressSearch(value);
                      setAddressPage(1);
                    }}
                    onPageChange={(page) => {
                      setAddressPage(page);
                      void fetchAddresses(
                        page,
                        addressPageSize,
                        debouncedAddressSearch,
                      );
                    }}
                    onPageSizeChange={(size) => {
                      setAddressPageSize(size);
                      setAddressPage(1);
                    }}
                    onOpenAddress={setAddressDetail}
                    onAddRule={openCreateRule}
                  />
                ),
              },
              {
                key: 'rules',
                label: intl.formatMessage({
                  id: 'pages.protection.modelAccess.tab.rules',
                  defaultMessage: '阻断规则',
                }),
                children: (
                  <RulesTab
                    active={tab === 'rules'}
                    rules={rules}
                    baselineRules={baselineRules}
                    loading={loading}
                    canDraft={canEditRules}
                    canReadAddresses={canReadAssets}
                    defaultAction={policy?.default_action ?? 'allow'}
                    lookupEpoch={lookupEpoch}
                    onAdd={() => openCreateRule(null)}
                    onEdit={openEditRule}
                    onRemove={removeRule}
                  />
                ),
              },
            ]}
          />
        </section>
      </div>

      <RuleDrawer
        open={Boolean(ruleEditor)}
        initial={ruleEditor?.rule ?? null}
        entry={ruleEditor?.entry ?? null}
        existingRules={rules}
        baselineRules={baselineRules}
        canDraft={canEditRules}
        onClose={() => setRuleEditor(null)}
        onSubmit={applyRule}
      />

      <AddressDrawer
        entry={addressDetail}
        rules={rules}
        baselineRules={baselineRules}
        canDraft={canEditRules}
        publishedAt={data?.published?.published_at}
        onClose={() => setAddressDetail(null)}
        onAddRule={(entry) => {
          setAddressDetail(null);
          openCreateRule(entry);
        }}
        onEditRule={(rule) => {
          setAddressDetail(null);
          openEditRule(rule);
        }}
      />

      <SettingsDrawer
        open={settingsOpen}
        policy={policy}
        summary={summary}
        dirty={dirty}
        canDraft={canDraft}
        canOpenPublish={canOpenPublish}
        busy={busy}
        check={check}
        onClose={() => setSettingsOpen(false)}
        onChange={(patch) => {
          setPolicy((current) =>
            current ? { ...current, ...patch } : current,
          );
          setCheck(null);
        }}
        onEnforcement={(patch) => {
          setPolicy((current) =>
            current
              ? {
                  ...current,
                  enforcement: { ...current.enforcement, ...patch },
                }
              : current,
          );
          setCheck(null);
        }}
        onValidate={() => void onValidate()}
        onSave={() => void onSave()}
        onPublish={openPublish}
      />

      <PublishModal
        open={publishOpen}
        policy={policy}
        origin={origin}
        originRevision={originRevision}
        summary={summary}
        data={data}
        mode={publishMode}
        canPublishObserve={canPublishObserve}
        canPublishBlock={canPublishBlock}
        busy={publishing}
        onModeChange={setPublishMode}
        onClose={() => setPublishOpen(false)}
        onPublish={() => void onPublish()}
      />
    </Spin>
  );
}
