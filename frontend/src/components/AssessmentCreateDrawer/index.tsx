import { CodeOutlined, ExperimentOutlined } from '@ant-design/icons';
import { Link, useAccess } from '@umijs/max';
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
  return candidate?.data?.message || candidate?.message || '操作失败，请重试';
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
        if (active) setError('无法检查模型状态，可稍后重试');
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
          if (active) setError('无法搜索 Skill，请重试');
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
        if (active) setError('内容版本加载失败，请重试');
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
      title="新建检测任务"
      onClose={() => !busy && onClose()}
      size={540}
      destroyOnHidden
      footer={
        <div className={styles.footer}>
          <span className={styles.footerHint}>
            任务提交后在后台执行，可关闭此窗口，稍后在列表查看结果。
          </span>
          <div className={styles.footerActions}>
            <Button onClick={onClose} disabled={busy || checkingModels}>
              取消
            </Button>
            <Button
              type="primary"
              loading={busy}
              disabled={loading || !ready || checkingModels}
              onClick={() => form.submit()}
            >
              创建任务
            </Button>
          </div>
        </div>
      }
    >
      <p className={styles.intro}>
        选择一个 Skill 的内容版本。检测结论会保留文件与行级证据，便于复核。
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
          label="检测对象"
          rules={[{ required: true, message: '请选择 Skill' }]}
        >
          <Select
            disabled={Boolean(assetId)}
            showSearch={{ filterOption: false, onSearch: setQuery }}
            loading={loadingSkills}
            placeholder="搜索 Skill 名称"
            options={
              assetId
                ? [
                    {
                      value: assetId,
                      label: asset ? skillName(asset.name) : '正在加载…',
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
            label="内容版本"
            rules={[{ required: true, message: '请选择可检测的版本' }]}
          >
            <Select
              placeholder="选择内容版本"
              options={asset?.versions.map((item, index) => ({
                value: item.id,
                label: `${versionName(item)}${index === 0 ? ' · 最新采集' : ''}${!item.content_available ? ' · 内容未就绪' : ''}`,
                disabled: !item.content_available,
              }))}
            />
          </Form.Item>
        )}
        {asset && !version?.content_available && (
          <Alert
            type="warning"
            title="内容尚未上传，暂不能检测"
            action={
              <Button
                size="small"
                onClick={() => {
                  setLoading(true);
                  void getAssessmentAsset(asset.id)
                    .then(setAsset)
                    .catch(() => setError('内容刷新失败，请重试'))
                    .finally(() => setLoading(false));
                }}
              >
                刷新
              </Button>
            }
            style={{ marginBottom: 20 }}
          />
        )}
        <Form.Item name="mode" hidden>
          <Input />
        </Form.Item>
        <div className={styles.fieldLabel}>检测方式</div>
        <div
          className={styles.modePicker}
          role="radiogroup"
          aria-label="检测方式"
        >
          {[
            {
              value: 'static',
              icon: <CodeOutlined />,
              title: '规则检查',
              description:
                '危险命令、凭据、敏感路径与指令模式，结果确定且可复现。',
            },
            {
              value: 'ai',
              icon: <ExperimentOutlined />,
              title: '规则 + AI 分析',
              description: models.length
                ? '在规则检查基础上，补充语义风险判断与证据匹配。'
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
                color: 'var(--ant-color-text-secondary)',
                lineHeight: 1.8,
              }}
            >
              使用{' '}
              {models.find((item) => item.id === selectedModel)?.name ||
                '所选模型'}{' '}
              分析 Skill 内容。
            </p>
            <details>
              <summary style={{ cursor: 'pointer', marginBottom: 14 }}>
                高级设置
              </summary>
              <Form.Item
                name="model"
                label="AI 模型"
                rules={[{ required: true, message: '请选择模型' }]}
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
          <p style={{ color: 'var(--ant-color-text-secondary)' }}>
            AI 分析暂不可用。
            {access.canModels ? (
              <Link to="/system/settings">配置模型</Link>
            ) : (
              '请联系管理员配置模型。'
            )}
          </p>
        )}
      </Form>
    </Drawer>
  );
}
