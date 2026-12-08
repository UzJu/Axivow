import { describe, expect, it } from 'vitest';
import { coverageRowReason } from './CoveragePanel';

describe('coverageRowReason', () => {
  it('suppresses profile package.json survey errors on observed event rows', () => {
    const cap = {
      agent_product: 'deepseek-harness',
      capability: 'hook:observe:tool/call',
      state: 'unknown',
      reason:
        '无法读取 profile package.json：open C:\\Users\\test\\.dsh\\profiles\\web\\package.json: The system cannot find the file specified.',
    };
    expect(coverageRowReason(3, cap)).toBe(
      '已在会话中观测到（当前未关联到对应 profile 能力状态）',
    );
    expect(coverageRowReason(0, cap)).toBe('配置档案未初始化');
  });

  it('distinguishes observed vs unobserved when capability is absent', () => {
    expect(coverageRowReason(2, undefined)).toBe(
      '已在会话中观测到（端点未上报该事件能力）',
    );
    expect(coverageRowReason(0, undefined)).toBe('端点未上报该事件能力');
  });
});
