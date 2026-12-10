import {
  ApiOutlined,
  QuestionCircleOutlined,
  SafetyCertificateOutlined,
  SaveOutlined,
} from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  App,
  Button,
  Descriptions,
  Flex,
  Space,
  Switch,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { PageHeading, SectionCard } from '@/components/SecurityPage';
import { buildErrorMessage } from '@/requestErrorConfig';
import {
  getProtectionSettings,
  type ProtectionRoute,
  type RuntimeJudgmentSettings,
  saveProtectionSettings,
} from '@/services/axivow/judgment-settings';
const MODE_LABELS = {
  disabled: '未启用',
  shadow: '影子运行',
  active: '正式发布',
} as const;

const MODE_COLORS: Record<string, string | undefined> = {
  disabled: undefined,
  shadow: 'gold',
  active: 'green',
};

const BLOCKING_LABELS = {
  off: '未启用',
  observe: '观察',
  block: '拦截',
} as const;

const BLOCKING_COLORS: Record<string, string | undefined> = {
  off: undefined,
  observe: 'gold',
  block: 'green',
};

// 后端原因码是稳定契约；未知码不直接展示给用户。
const BLOCKING_REASON_LABELS: Record<string, string> = {
  blocking_disabled: '同步研判未启用',
  semantic_detection_disabled: '语义检测未启用',
  sync_shadow_mode: '同步研判处于影子模式',
  detection_plan_shadow: '检测计划为影子模式',
};

function blockingFromSettings(item?: RuntimeJudgmentSettings): boolean {
  if (item?.route?.blocking_state) {
    return item.route.blocking_state === 'block';
  }
  return Boolean(
    item?.enabled && !item.shadow && item.detection_plan?.mode === 'primary',
  );
}

function blockingStateOf(
  route: ProtectionRoute | undefined,
  item?: RuntimeJudgmentSettings,
): keyof typeof BLOCKING_LABELS {
  if (route?.blocking_state) return route.blocking_state;
  if (item?.enabled) {
    return blockingFromSettings(item) ? 'block' : 'observe';
  }
  return 'off';
}

function blockingReasonText(
  route: ProtectionRoute | undefined,
  state: keyof typeof BLOCKING_LABELS,
): string {
  if (state === 'block') return '同步研判命中风险的动作为「拦截」';
  if (state === 'off') return '同步研判未启用，动作不会被拦截';
  const labels = (route?.blocking_reasons ?? [])
    .map((code) => BLOCKING_REASON_LABELS[code])
    .filter(Boolean);
  if (labels.length > 0) return labels.join('；');
  return '同步研判只记录结论，不拦截动作';
}

/**
 * 运行时检测：异步检测与告警发布、同步自动拦截两个能力共用一次保存。
 * 拦截状态由服务端派生；页面只提交用户实际改动的字段，避免隐式改写
 * 旧配置（例如历史「同步观察」配置在只改异步开关时被关闭）。
 */
export function ProtectionSettings({ canEdit }: { canEdit: boolean }) {
  const { message } = App.useApp();
  const [settings, setSettings] = useState<RuntimeJudgmentSettings>();
  const [asyncEnabled, setAsyncEnabled] = useState(true);
  const [shadowEnabled, setShadowEnabled] = useState(true);
  const [blockingEnabled, setBlockingEnabled] = useState(false);
  const [savedBlocking, setSavedBlocking] = useState(false);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();

  const load = useCallback(async () => {
    setLoading(true);
    setError(undefined);
    try {
      const value = await getProtectionSettings();
      const blocking = blockingFromSettings(value);
      setSettings(value);
      setAsyncEnabled(Boolean(value.async_enabled));
      setShadowEnabled(Boolean(value.shadow_enabled));
      setBlockingEnabled(blocking);
      setSavedBlocking(blocking);
    } catch (err) {
      setError(buildErrorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const dirty =
    settings != null &&
    (asyncEnabled !== Boolean(settings.async_enabled) ||
      shadowEnabled !== Boolean(settings.shadow_enabled) ||
      blockingEnabled !== savedBlocking);

  const save = async () => {
    setSaving(true);
    setError(undefined);
    try {
      const saved = await saveProtectionSettings({
        async_enabled: asyncEnabled,
        shadow_enabled: shadowEnabled,
        // 只有用户改了拦截开关才提交，未改动时让服务端保留旧字段。
        blocking_enabled:
          blockingEnabled !== savedBlocking ? blockingEnabled : undefined,
        settings_version: settings?.settings_version,
      });
      const blocking = blockingFromSettings(saved);
      setSettings(saved);
      setAsyncEnabled(Boolean(saved.async_enabled));
      setShadowEnabled(Boolean(saved.shadow_enabled));
      setBlockingEnabled(blocking);
      setSavedBlocking(blocking);
      void message.success('运行时检测配置已保存');
    } catch (err) {
      setError(buildErrorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const route = settings?.route;
  const mode =
    route?.mode ??
    (asyncEnabled ? (shadowEnabled ? 'shadow' : 'active') : 'disabled');
  const blockingState = blockingStateOf(route, settings);

  return (
    <>
      <PageHeading
        icon={<SafetyCertificateOutlined />}
        title="运行时检测"
        subtitle="配置后台检测、告警发布与动作执行前的自动拦截；模型与策略参数仍由各自入口管理。"
        actions={
          <Button
            type="primary"
            icon={<SaveOutlined />}
            disabled={!canEdit || !dirty || loading}
            loading={saving}
            onClick={() => void save()}
          >
            保存
          </Button>
        }
      />

      <SectionCard
        title="检测与拦截"
        subtitle="异步检测在后台运行，不阻塞动作；自动拦截依赖同步研判，会在动作执行前调用模型。"
        loading={loading}
      >
        <Flex vertical gap={20}>
          <Space size={12} align="center" wrap>
            <Switch
              checked={asyncEnabled}
              disabled={!canEdit || loading || saving}
              onChange={setAsyncEnabled}
            />
            <Typography.Text strong>异步检测</Typography.Text>
            <Tooltip title="开启后在后台生成确定性事实、检测结论和复核结果；端点独立策略与此处无关。">
              <QuestionCircleOutlined style={{ color: 'rgba(0,0,0,0.45)' }} />
            </Tooltip>
          </Space>
          <Space size={12} align="center" wrap>
            <Switch
              checked={shadowEnabled}
              disabled={!canEdit || loading || saving || !asyncEnabled}
              onChange={setShadowEnabled}
            />
            <Typography.Text strong>影子模式</Typography.Text>
            <Tooltip title="只影响异步检测的告警发布：开启时正常检测、复核与展示结论，但不发正式告警或外部通知；关闭后，只有符合发布规则与人工确认门槛的新结果会发告警。历史影子结论不补发。">
              <QuestionCircleOutlined style={{ color: 'rgba(0,0,0,0.45)' }} />
            </Tooltip>
          </Space>
          {!asyncEnabled ? (
            <Typography.Text type="secondary">
              异步检测关闭时影子开关不可用，原偏好会保留，下次开启时继续生效。
            </Typography.Text>
          ) : null}
          <Space size={12} align="center" wrap>
            <Switch
              checked={blockingEnabled}
              disabled={!canEdit || loading || saving}
              onChange={setBlockingEnabled}
            />
            <Typography.Text strong>自动拦截</Typography.Text>
            <Tooltip title="开启会启用同步 AI 研判与语义检测，并把检测计划切换为正式模式；命中风险的动作为「拦截」。关闭会停用同步 AI 研判，不再自动拦截；异步检测与告警不受影响。">
              <QuestionCircleOutlined style={{ color: 'rgba(0,0,0,0.45)' }} />
            </Tooltip>
          </Space>
          <Typography.Text type="secondary">
            拦截由端点同步研判执行，需要端点在线且能力支持；关闭后检测计划模式保持不变。
          </Typography.Text>
          {error ? (
            <Typography.Text type="danger">{error}</Typography.Text>
          ) : null}
        </Flex>
      </SectionCard>

      <SectionCard
        title="实际生效状态"
        subtitle="由服务端根据当前设置、检测计划与模型授权派生。"
        extra={
          <Link to="/system/settings">
            <Space size={6}>
              <ApiOutlined />
              组织模型管理
            </Space>
          </Link>
        }
      >
        <Descriptions
          column={1}
          size="small"
          items={[
            {
              key: 'mode',
              label: '检测与告警',
              children: (
                <Space size={8} wrap>
                  <Tag color={MODE_COLORS[mode]}>{MODE_LABELS[mode]}</Tag>
                  <Typography.Text type="secondary">
                    {mode === 'disabled'
                      ? '不产生新的检测或复核任务'
                      : mode === 'shadow'
                        ? '检测与展示正常，正式告警被抑制'
                        : '符合发布规则的新结果会发送正式告警'}
                  </Typography.Text>
                </Space>
              ),
            },
            {
              key: 'blocking',
              label: '自动拦截',
              children: (
                <Space size={8} wrap>
                  <Tag color={BLOCKING_COLORS[blockingState]}>
                    {BLOCKING_LABELS[blockingState]}
                  </Tag>
                  <Typography.Text type="secondary">
                    {blockingReasonText(route, blockingState)}
                  </Typography.Text>
                </Space>
              ),
            },
            ...(blockingState === 'block' && route && !route.model_authorized
              ? [
                  {
                    key: 'blocking-model',
                    label: '拦截提示',
                    children: (
                      <Typography.Text type="secondary">
                        模型未授权时语义复核进入人工队列，拦截可能不会触发。
                      </Typography.Text>
                    ),
                  },
                ]
              : []),
            {
              key: 'model',
              label: '模型数据授权',
              children: (
                <Typography.Text>
                  {route?.model_authorized
                    ? '已授权：模型只接收检测结论内的有界证据'
                    : '未授权：事实与结论保留在本地，语义复核进入人工队列'}
                </Typography.Text>
              ),
            },
            {
              key: 'version',
              label: '配置版本',
              children: (
                <Typography.Text>
                  {route?.settings_version ?? settings?.settings_version ?? 1}
                </Typography.Text>
              ),
            },
          ]}
        />
      </SectionCard>
    </>
  );
}
