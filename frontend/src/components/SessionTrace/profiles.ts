import type { ProfileEvent, SessionTrace, TraceProfile } from './types';

export type ProfileEventMatch = {
  profile: TraceProfile;
  event: ProfileEvent;
};

/**
 * 选出与当前会话 Agent 产品匹配的 trace profile。
 * 没有 profile 或产品不匹配时返回空数组。
 */
export function selectProfiles(trace: SessionTrace): TraceProfile[] {
  const profiles = trace.trace_profiles ?? [];
  const product = trace.session?.agent_product;
  if (!product) {
    return [];
  }
  return profiles.filter((profile) => profile.agent_product === product);
}

/**
 * 按原生事件名查找 profile 中的事件声明。
 * 先精确匹配；找不到时退化为大小写不敏感匹配。
 */
export function lookupEvent(
  profiles: TraceProfile[],
  nativeEventName: string,
): ProfileEventMatch | undefined {
  if (!nativeEventName) {
    return undefined;
  }
  for (const profile of profiles) {
    for (const event of profile.events ?? []) {
      if (event.name === nativeEventName) {
        return { profile, event };
      }
    }
  }
  const lower = nativeEventName.toLowerCase();
  for (const profile of profiles) {
    for (const event of profile.events ?? []) {
      if (event.name.toLowerCase() === lower) {
        return { profile, event };
      }
    }
  }
  return undefined;
}
