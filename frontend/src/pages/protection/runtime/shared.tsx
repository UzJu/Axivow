import { createStyles } from 'antd-style';
import dayjs from 'dayjs';
import {
  type ContentSourceMode,
  type ContentSources,
  defaultJudgmentSettings,
  normalizeJudgmentSettings,
  type RuntimeJudgmentSettings,
} from '@/services/axivow/judgment-settings';

/**
 * 运行时 AI 研判页的共享布局、标签文案与保存差异计算。
 * 页面只展示后端实际支持的配置；执行判定始终由 Backend/端点计算。
 */

export const useRuntimeStyles = createStyles(({ token, css }) => ({
  tabsCard: css`
    border-color: ${token.colorBorderSecondary};
  `,
  sticky: css`
    min-width: 0;
    @media (min-width: 1200px) {
      position: sticky;
      top: 12px;
    }
  `,
  fieldGrid: css`
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 0 16px;
  `,
  helper: css`
    display: block;
    margin-top: 4px;
    font-size: 12px;
    line-height: 1.5;
    color: ${token.colorTextTertiary};
  `,
  previewCard: css`
    border-color: ${token.colorBorderSecondary};
    background: ${token.colorFillQuaternary};
  `,
  tableNote: css`
    margin: 0 0 12px;
    font-size: 12px;
    line-height: 1.55;
    color: ${token.colorTextTertiary};
  `,
  sceneName: css`
    font-weight: 500;
  `,
}));

export function formatUpdatedAt(value?: string) {
  if (!value) return '未上报';
  const time = dayjs(value);
  // Go 的零值时间会序列化为 0001-01-01；它表示“尚未保存”，不是真实时间。
  if (!time.isValid() || time.year() <= 1) return '未上报';
  return time.format('YYYY-MM-DD HH:mm:ss');
}

export const sourceModeLabel: Record<ContentSourceMode, string> = {
  off: '不发送',
  keys_only: '仅键名',
  digest: '仅摘要',
  bounded: '脱敏摘录',
  claims_only: '仅结论',
};

export const sourceModeColor: Record<ContentSourceMode, string | undefined> = {
  off: undefined,
  keys_only: 'cyan',
  digest: 'blue',
  bounded: 'green',
  claims_only: 'purple',
};

export const contentSourceModeOptions = (
  Object.keys(sourceModeLabel) as ContentSourceMode[]
).map((value) => ({ value, label: sourceModeLabel[value] }));

const sourceNames: Record<keyof ContentSources, string> = {
  user_prompt: '用户提示',
  tool_input: '工具输入',
  tool_result: '工具输出',
  memory_excerpt: '会话记忆摘录',
  memory_summary: '记忆摘要',
  rule_observation: '检测观察文本',
};

/** 供行为预览显示模型实际能读到的内容类别。 */
export function contentSourceSummary(
  sources: ContentSources | undefined,
  dataPolicy: RuntimeJudgmentSettings['data_policy'],
) {
  if (dataPolicy === 'metadata_only') {
    return '仅元数据；不发送提示正文，AI 无法判断多轮意图';
  }
  const source = sources ?? defaultJudgmentSettings.content_sources;
  const active = (Object.keys(sourceNames) as (keyof ContentSources)[])
    .filter((key) => source[key] !== 'off')
    .map((key) => `${sourceNames[key]}（${sourceModeLabel[source[key]]}）`);
  return active.length ? `可读取 ${active.join('、')}` : '不发送正文内容';
}

/**
 * 只比较用户可编辑且影响运行的字段；events 固定随保存下发，updated_at 和
 * effective_content_sources 由服务端维护，不参与脏状态判断。
 */
export type SettingsShape = Omit<
  RuntimeJudgmentSettings,
  'events' | 'updated_at' | 'effective_content_sources'
>;

export function settingsShape(
  value: RuntimeJudgmentSettings | undefined,
): SettingsShape {
  const item = normalizeJudgmentSettings(value);
  return {
    enabled: item.enabled,
    async_enabled: item.async_enabled,
    timeout_ms: item.timeout_ms,
    min_confidence: item.min_confidence,
    failure_mode: item.failure_mode,
    risk_block_threshold: item.risk_block_threshold,
    canary_percent: item.canary_percent,
    shadow: item.shadow,
    profile_id: item.profile_id,
    data_policy: item.data_policy,
    context_profile: item.context_profile,
    content_sources: item.content_sources,
    max_events: item.max_events,
    max_input_tokens: item.max_input_tokens,
    session_memory: item.session_memory,
    semantic_detection_enabled: item.semantic_detection_enabled,
    detection_plan: item.detection_plan,
    detection_product_plans: item.detection_product_plans,
  };
}

function sortValue(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(sortValue);
  if (value && typeof value === 'object') {
    const entries = Object.entries(value as Record<string, unknown>)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([key, item]) => [key, sortValue(item)]);
    return Object.fromEntries(entries);
  }
  return value;
}

export function settingsSignature(value: RuntimeJudgmentSettings | undefined) {
  return JSON.stringify(sortValue(settingsShape(value)));
}

export type ImpactChange = {
  key: string;
  title: string;
  detail: string;
  color?: string;
};

/**
 * 保存前差异：只列出会改变真实动作、模型调用范围或数据外发范围的变化。
 * 说明以后端与端点实际执行的语义为准；没有差异时不打断保存。
 */
export function buildImpactChanges(
  previous: RuntimeJudgmentSettings,
  next: RuntimeJudgmentSettings,
): ImpactChange[] {
  const before = normalizeJudgmentSettings(previous);
  const after = normalizeJudgmentSettings(next);
  const changes: ImpactChange[] = [];
  const push = (key: string, title: string, detail: string, color?: string) => {
    changes.push({ key, title, detail, color });
  };

  if (before.shadow !== after.shadow) {
    if (after.shadow) {
      push(
        'shadow',
        '切换到影子模式',
        '模型结论仍会记录，但不再改变真实动作；同步阻断、失败关闭与会话风险阻断都不执行。',
        'gold',
      );
    } else if (after.enabled || after.risk_block_threshold > 0) {
      push(
        'shadow',
        '从影子模式切换到实际执行',
        '满足置信度与失败模式的模型结论将可以参与真实阻断。',
        'red',
      );
    } else {
      push(
        'shadow',
        '关闭影子模式',
        '同步研判与会话风险阻断当前均未启用，暂不改变真实动作；开启任一链路后按新配置执行。',
        'blue',
      );
    }
  }

  if (before.enabled !== after.enabled) {
    if (after.enabled) {
      push(
        'sync',
        '开启同步兜底研判',
        `检测无决策时会在动作执行前调用模型，会话最多等待 ${after.timeout_ms} ms。`,
        'red',
      );
    } else {
      push(
        'sync',
        '关闭同步兜底研判',
        '后续事件不再调用同步模型；已填写的阈值与超时参数保留。',
        undefined,
      );
    }
  }

  if (
    (before.enabled || after.enabled) &&
    before.canary_percent !== after.canary_percent
  ) {
    const widening = after.canary_percent > before.canary_percent;
    const afterScope =
      after.canary_percent === 0 || after.canary_percent === 100
        ? '全量事件'
        : `${after.canary_percent}% 的事件`;
    push(
      'canary',
      widening ? '扩大同步研判灰度' : '缩小同步研判灰度',
      `抽样比例从 ${before.canary_percent}% 调整为 ${after.canary_percent}%，${afterScope}进入同步研判；按事件内容哈希抽样，不是按终端台数。`,
      widening ? 'gold' : undefined,
    );
  }

  if (
    (before.enabled || after.enabled) &&
    before.failure_mode !== after.failure_mode
  ) {
    push(
      'failure',
      after.failure_mode === 'closed'
        ? '失败处理改为失败关闭'
        : '失败处理改为观察',
      after.failure_mode === 'closed'
        ? '模型超时或调用失败时，在原运行时策略为阻断模式且未开启影子时拒绝本次动作。'
        : '模型超时或调用失败时保持原决定，并记录覆盖缺口。',
      after.failure_mode === 'closed' ? 'red' : undefined,
    );
  }

  if (before.risk_block_threshold !== after.risk_block_threshold) {
    const oldValue = before.risk_block_threshold;
    const newValue = after.risk_block_threshold;
    if (oldValue === 0 && newValue > 0) {
      push(
        'risk',
        '启用会话风险阻断',
        `会话风险分达到 ${newValue} 时阻断下一个受控动作；该链路不依赖同步 AI 开关。`,
        'red',
      );
    } else if (oldValue > 0 && newValue === 0) {
      push(
        'risk',
        '关闭会话风险阻断',
        '后续动作不再按会话风险分阻断。',
        undefined,
      );
    } else {
      push(
        'risk',
        '调整会话风险阻断阈值',
        `阈值从 ${oldValue} 调整为 ${newValue}。`,
        newValue > oldValue ? 'gold' : undefined,
      );
    }
  }

  if (before.async_enabled !== after.async_enabled) {
    push(
      'async',
      after.async_enabled ? '开启异步告警研判' : '关闭异步告警研判',
      after.async_enabled
        ? '告警生成后由 Worker 调用模型，只输出研判与处置建议，不改变已发生的运行时动作。'
        : '后续告警不再排入异步研判任务；已有结果保留。',
      'blue',
    );
  }

  if (before.semantic_detection_enabled !== after.semantic_detection_enabled) {
    push(
      'semantic',
      after.semantic_detection_enabled ? '开启语义检测' : '关闭语义检测',
      after.semantic_detection_enabled
        ? '按检测计划运行语义模型；结论是否进入执行链路取决于运行模式。'
        : '后续事件不再运行语义检测模型。',
      'blue',
    );
  } else if (
    after.semantic_detection_enabled &&
    before.detection_plan.mode !== after.detection_plan.mode
  ) {
    const primary = after.detection_plan.mode === 'primary';
    push(
      'semantic-mode',
      primary ? '语义检测切换到 Primary' : '语义检测切换到 Shadow',
      primary
        ? '语义 findings 将进入告警、会话风险与研判执行链路。'
        : '语义 findings 只落库展示，不改变告警、风险分或阻断。',
      primary ? 'red' : undefined,
    );
  }

  if (before.data_policy !== after.data_policy) {
    push(
      'data-policy',
      after.data_policy === 'metadata_only'
        ? '模型上下文改为仅元数据'
        : '模型上下文改为脱敏摘录',
      after.data_policy === 'metadata_only'
        ? '不再向模型发送提示正文，多轮意图判断能力下降。'
        : '允许向模型发送脱敏后的正文摘录，具体字段仍受内容来源配置约束。',
      after.data_policy === 'metadata_only' ? 'gold' : 'blue',
    );
  }

  if (before.session_memory.enabled !== after.session_memory.enabled) {
    push(
      'memory',
      after.session_memory.enabled ? '开启会话记忆' : '关闭会话记忆',
      after.session_memory.enabled
        ? '开始为后续研判采集有界会话记忆；已有会话不会回填。'
        : '不再采集或读取新的记忆快照；已有记忆按数据留存策略清理。',
      'blue',
    );
  }

  if (
    before.session_memory.summary.enabled !==
    after.session_memory.summary.enabled
  ) {
    push(
      'summary',
      after.session_memory.summary.enabled ? '开启语义摘要' : '关闭语义摘要',
      after.session_memory.summary.enabled
        ? 'Worker 将异步生成摘要索引，作为研判上下文的补充。'
        : '后续会话不再生成新的摘要索引。',
      'blue',
    );
  }

  return changes;
}
