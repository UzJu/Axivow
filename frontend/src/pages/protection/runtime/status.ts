import type { RuntimeJudgmentSettings } from '@/services/axivow/judgment-settings';

export type ProtectionState =
  | 'off'
  | 'async'
  | 'sync'
  | 'sync_async'
  | 'protect';

type ProtectionInput = Pick<
  RuntimeJudgmentSettings,
  'semantic_detection_enabled' | 'async_enabled' | 'enabled' | 'shadow'
> & {
  detection_plan: Pick<RuntimeJudgmentSettings['detection_plan'], 'mode'>;
};

/**
 * 控制台只回答三个问题：异步研判是否开启、同步研判是否开启、同步研判能否拦截。
 * 其余调度与计划参数属于内部细节。
 */
export function protectionState(values: ProtectionInput): ProtectionState {
  if (!values.semantic_detection_enabled) return 'off';
  if (values.enabled) {
    if (!values.shadow && values.detection_plan.mode === 'primary')
      return 'protect';
    return values.async_enabled ? 'sync_async' : 'sync';
  }
  return values.async_enabled ? 'async' : 'off';
}
