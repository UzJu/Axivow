import { CodeOutlined, ExperimentOutlined } from '@ant-design/icons';
import { getIntl, Link, useAccess, useIntl } from '@umijs/max';
import { Alert, Button, Drawer, Form, Input, Select, Skeleton } from 'antd';
import { useEffect, useState } from 'react';
import {
  readinessReason,
  versionName,
} from '@/pages/skills/detail/presentation';
import type { Asset } from '@/services/ant-design-pro/api';
import type {
  AssessmentAsset,
  Readiness,
  Run,
} from '@/services/axivow/assessments';
import {
  createAssessment,
  getAssessmentAsset,
  getReadiness,
  searchSkills,
} from '@/services/axivow/assessments';
import styles from './style.module.less';

export function skillName(name: string) {
  const cleaned = name.replace(/^(codex:)?skill:/, '');
  return cleaned.split('/').filter(Boolean).at(-1) || cleaned;
}
const messageOf = (error: unknown) => {
  const candidate = error as { data?: { message?: string }; message?: string };
  return (
    candidate?.data?.message ||
    candidate?.message ||
    getIntl().formatMessage({
      id: 'component.assessmentCreateDrawer.operationFailed',
      defaultMessage: '操作失败，请重试',
    })
  );
};
export default function AssessmentCreateDrawer({
  open,
  assetId,
  versionId: initialVersion,
  onClose,
  onCreated,
}: {
  open: boolean;
  assetId?: string;
  versionId?: string;
  onClose: () => void;
  onCreated: (run: Run) => void;
}) {
  const intl = useIntl();
  const access = useAccess();
  const [form] = Form.useForm<{
    asset: string;
    version: string;
    mode: string;
    model?: string;
  }>();
  const selected = Form.useWatch('asset', form);
  const mode = Form.useWatch('mode', form);
  const versionId = Form.useWatch('version', form);
  const selectedModel = Form.useWatch('model', form);
  const [asset, setAsset] = useState<AssessmentAsset>();
  const [skills, setSkills] = useState<Asset[]>([]);
  const [readiness, setReadiness] = useState<Readiness>();
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(false);
  const [loadingSkills, setLoadingSkills] = useState(false);
  const [busy, setBusy] = useState(false);
  const [checkingModels, setCheckingModels] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => {
    if (!open) return;
    let active = true;
    form.resetFields();
    setAsset(undefined);
    setReadiness(undefined);
    setCheckingModels(true);
    setQuery('');
    setError('');
    form.setFieldsValue({ asset: assetId, mode: 'static' });
    void getReadiness()
      .then((data) => {
        if (!active) return;
        setReadiness(data);
        form.setFieldsValue({
          mode: data.models.length ? 'ai' : 'static',
          model: data.default_profile || data.models[0]?.id,
        });
      })
      .catch(() => {
        if (active)
          setError(
            getIntl().formatMessage({
              id: 'component.assessmentCreateDrawer.readinessFailed',
              defaultMessage: '无法检查模型状态，可稍后重试',
            }),
          );
      })
      .finally(() => {
        if (active) setCheckingModels(false);
      });
    return () => {
      active = false;
    };
  }, [open, assetId, form]);
  useEffect(() => {
    if (!open || assetId) return;
    let active = true;
    const timer = setTimeout(() => {
      setLoadingSkills(true);
      void searchSkills(query)
        .then((data) => {
          if (active) setSkills(data.items);
        })
        .catch(() => {
          if (active)
            setError(
              getIntl().formatMessage({
                id: 'component.assessmentCreateDrawer.searchFailed',
                defaultMessage: '无法搜索 Skill，请重试',
              }),
            );
        })
        .finally(() => {
          if (active) setLoadingSkills(false);
        });
    }, 250);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [open, assetId, query]);
  useEffect(() => {
    if (!open || !selected) return;
    let active = true;
    setLoading(true);
    setAsset(undefined);
    form.setFieldValue('version', undefined);
    void getAssessmentAsset(selected)
      .then((data) => {
        if (!active) return;
        setAsset(data);
        form.setFieldValue(
          'version',
          data.versions.find((v) => v.id === initialVersion)?.id ||
            data.versions[0]?.id,
        );
      })
      .catch(() => {
        if (active)
          setError(
            getIntl().formatMessage({
              id: 'component.assessmentCreateDrawer.versionLoadFailed',
              defaultMessage: '内容版本加载失败，请重试',
            }),
          );
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open, selected, initialVersion, form]);
  const version = asset?.versions.find((item) => item.id === versionId);
  const ready = Boolean(version?.content_available);
  const models = readiness?.models ?? [];
  const start = async (values: {
    version: string;
    mode: string;
    model?: string;
  }) => {
    if (!ready) return;
    setBusy(true);
    setError('');
    try {
      const run = await createAssessment({
        asset_version_id: values.version,
        static: true,
        ai: values.mode === 'ai',
        model_profile: values.model,
        sandbox: false,
      });
      onCreated(run);
      onClose();
    } catch (error) {
      setError(messageOf(error));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Drawer
      open={open}
      title={intl.formatMessage({
        id: 'component.assessmentCreateDrawer.title',
        defaultMessage: '新建检测任务',
      })}
      onClose={() => !busy && onClose()}
      size={540}
      destroyOnHidden
      footer={
        <div className={styles.footer}>
          <span className={styles.footerHint}>
            {intl.formatMessage({
              id: 'component.assessmentCreateDrawer.backgroundNote',
              defaultMessage:
                '任务提交后在后台执行，可关闭此窗口，稍后在列表查看结果。',
            })}
          </span>
          <div className={styles.footerActions}>
            <Button onClick={onClose} disabled={busy || checkingModels}>
              {intl.formatMessage({
                id: 'component.assessmentCreateDrawer.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button
              type="primary"
              loading={busy}
              disabled={loading || !ready || checkingModels}
              onClick={() => form.submit()}
            >
              {intl.formatMessage({
                id: 'component.assessmentCreateDrawer.create',
                defaultMessage: '创建任务',
              })}
            </Button>
          </div>
        </div>
      }
    >
      <p className={styles.intro}>
        {intl.formatMessage({
          id: 'component.assessmentCreateDrawer.intro',
          defaultMessage:
            '选择一个 Skill 的内容版本。检测结论会保留文件与行级证据，便于复核。',
        })}
      </p>
      {error && (
        <Alert
          type="error"
          title={error}
          showIcon
          style={{ marginBottom: 20 }}
        />
      )}
      <Form
        form={form}
        layout="vertical"
        onFinish={start}
        disabled={busy || checkingModels}
      >
        <Form.Item
          name="asset"
          label={intl.formatMessage({
            id: 'component.assessmentCreateDrawer.assetLabel',
            defaultMessage: '检测对象',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'component.assessmentCreateDrawer.assetRequired',
                defaultMessage: '请选择 Skill',
              }),
            },
          ]}
        >
          <Select
            disabled={Boolean(assetId)}
            showSearch={{ filterOption: false, onSearch: setQuery }}
            loading={loadingSkills}
            placeholder={intl.formatMessage({
              id: 'component.assessmentCreateDrawer.assetPlaceholder',
              defaultMessage: '搜索 Skill 名称',
            })}
            options={
              assetId
                ? [
                    {
                      value: assetId,
                      label: asset
                        ? skillName(asset.name)
                        : intl.formatMessage({
                            id: 'component.assessmentCreateDrawer.loading',
                            defaultMessage: '正在加载…',
                          }),
                    },
                  ]
                : skills.map((item) => ({
                    value: item.id,
                    label: skillName(item.name),
                  }))
            }
          />
        </Form.Item>
        {loading ? (
          <Skeleton active paragraph={{ rows: 2 }} />
        ) : (
          <Form.Item
            name="version"
            label={intl.formatMessage({
              id: 'component.assessmentCreateDrawer.versionLabel',
              defaultMessage: '内容版本',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'component.assessmentCreateDrawer.versionRequired',
                  defaultMessage: '请选择可检测的版本',
                }),
              },
            ]}
          >
            <Select
              placeholder={intl.formatMessage({
                id: 'component.assessmentCreateDrawer.versionPlaceholder',
                defaultMessage: '选择内容版本',
              })}
              options={asset?.versions.map((item, index) => ({
                value: item.id,
                label: `${versionName(item)}${
                  index === 0
                    ? intl.formatMessage({
                        id: 'component.assessmentCreateDrawer.latestVersionSuffix',
                        defaultMessage: ' · 最新采集',
                      })
                    : ''
                }${
                  !item.content_available
                    ? intl.formatMessage({
                        id: 'component.assessmentCreateDrawer.notReadySuffix',
                        defaultMessage: ' · 内容未就绪',
                      })
                    : ''
                }`,
                disabled: !item.content_available,
              }))}
            />
          </Form.Item>
        )}
        {asset && !version?.content_available && (
          <Alert
            type="warning"
            title={intl.formatMessage({
              id: 'component.assessmentCreateDrawer.contentNotUploaded',
              defaultMessage: '内容尚未上传，暂不能检测',
            })}
            action={
              <Button
                size="small"
                onClick={() => {
                  setLoading(true);
                  void getAssessmentAsset(asset.id)
                    .then(setAsset)
                    .catch(() =>
                      setError(
                        getIntl().formatMessage({
                          id: 'component.assessmentCreateDrawer.refreshFailed',
                          defaultMessage: '内容刷新失败，请重试',
                        }),
                      ),
                    )
                    .finally(() => setLoading(false));
                }}
              >
                {intl.formatMessage({
                  id: 'component.assessmentCreateDrawer.refresh',
                  defaultMessage: '刷新',
                })}
              </Button>
            }
            style={{ marginBottom: 20 }}
          />
        )}
        <Form.Item name="mode" hidden>
          <Input />
        </Form.Item>
        <div className={styles.fieldLabel}>
          {intl.formatMessage({
            id: 'component.assessmentCreateDrawer.mode',
            defaultMessage: '检测方式',
          })}
        </div>
        <div
          className={styles.modePicker}
          role="radiogroup"
          aria-label={intl.formatMessage({
            id: 'component.assessmentCreateDrawer.mode',
            defaultMessage: '检测方式',
          })}
        >
          {[
            {
              value: 'static',
              icon: <CodeOutlined />,
              title: intl.formatMessage({
                id: 'component.assessmentCreateDrawer.modeStaticTitle',
                defaultMessage: '规则检查',
              }),
              description: intl.formatMessage({
                id: 'component.assessmentCreateDrawer.modeStaticDescription',
                defaultMessage:
                  '危险命令、凭据、敏感路径与指令模式，结果确定且可复现。',
              }),
            },
            {
              value: 'ai',
              icon: <ExperimentOutlined />,
              title: intl.formatMessage({
                id: 'component.assessmentCreateDrawer.modeAiTitle',
                defaultMessage: '规则 + AI 分析',
              }),
              description: models.length
                ? intl.formatMessage({
                    id: 'component.assessmentCreateDrawer.modeAiDescription',
                    defaultMessage:
                      '在规则检查基础上，补充语义风险判断与证据匹配。',
                  })
                : readinessReason(readiness),
            },
          ].map((option) => {
            const disabled = option.value === 'ai' && !models.length;
            const selected = mode === option.value;
            return (
              <label
                key={option.value}
                className={`${styles.modeOption} ${
                  selected ? styles.modeSelected : ''
                } ${disabled ? styles.modeDisabled : ''}`}
              >
                <input
                  className={styles.modeRadio}
                  type="radio"
                  name="assessment-mode"
                  value={option.value}
                  checked={selected}
                  disabled={disabled || busy || checkingModels}
                  onChange={() => form.setFieldValue('mode', option.value)}
                />
                <span className={styles.modeIcon}>{option.icon}</span>
                <span className={styles.modeText}>
                  <strong>{option.title}</strong>
                  <small>{option.description}</small>
                </span>
                <span className={styles.radioDot} aria-hidden="true" />
              </label>
            );
          })}
        </div>
        {mode === 'ai' && (
          <>
            <p
              style={{
                color: 'var(--ant-color-text-secondary, #606874)',
                lineHeight: 1.8,
              }}
            >
              {intl.formatMessage(
                {
                  id: 'component.assessmentCreateDrawer.modelNote',
                  defaultMessage: '使用 {model} 分析 Skill 内容。',
                },
                {
                  model:
                    models.find((item) => item.id === selectedModel)?.name ||
                    intl.formatMessage({
                      id: 'component.assessmentCreateDrawer.selectedModel',
                      defaultMessage: '所选模型',
                    }),
                },
              )}
            </p>
            <details>
              <summary style={{ cursor: 'pointer', marginBottom: 14 }}>
                {intl.formatMessage({
                  id: 'component.assessmentCreateDrawer.advanced',
                  defaultMessage: '高级设置',
                })}
              </summary>
              <Form.Item
                name="model"
                label={intl.formatMessage({
                  id: 'component.assessmentCreateDrawer.modelLabel',
                  defaultMessage: 'AI 模型',
                })}
                rules={[
                  {
                    required: true,
                    message: intl.formatMessage({
                      id: 'component.assessmentCreateDrawer.modelRequired',
                      defaultMessage: '请选择模型',
                    }),
                  },
                ]}
              >
                <Select
                  options={models.map((item) => ({
                    value: item.id,
                    label: item.name,
                  }))}
                />
              </Form.Item>
            </details>
          </>
        )}
        {!models.length && (
          <p style={{ color: 'var(--ant-color-text-secondary, #606874)' }}>
            {intl.formatMessage({
              id: 'component.assessmentCreateDrawer.aiUnavailable',
              defaultMessage: 'AI 分析暂不可用。',
            })}
            {access.canModels ? (
              <Link to="/system/settings">
                {intl.formatMessage({
                  id: 'component.assessmentCreateDrawer.configureModels',
                  defaultMessage: '配置模型',
                })}
              </Link>
            ) : (
              intl.formatMessage({
                id: 'component.assessmentCreateDrawer.contactAdmin',
                defaultMessage: '请联系管理员配置模型。',
              })
            )}
          </p>
        )}
      </Form>
    </Drawer>
  );
}
