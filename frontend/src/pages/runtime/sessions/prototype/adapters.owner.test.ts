import { describe, expect, it } from 'vitest';
import type { RuntimeEndpoint } from '@/services/axivow/runtime';
import type { SessionPageItem } from '../types';
import { toSessionListItem, toTerminal } from './adapters';

const endpoint = {
  id: 'ep-1',
  hostname: 'macos-aixvow',
  os: 'darwin',
  architecture: 'arm64',
  status: 'online',
  owner: { name: '张三', account: 'zhangsan' },
} as RuntimeEndpoint;

function sessionItem(
  overrides: Partial<SessionPageItem> = {},
): SessionPageItem {
  return {
    id: 's1',
    endpoint_id: 'ep-1',
    os_user_id: 'kye',
    agent_instance_id: 'a1',
    agent_product: 'claude-code',
    status: 'active',
    started_at: '2026-12-10T00:00:00Z',
    ...overrides,
  };
}

describe('terminal ownership projection', () => {
  it('优先使用会话行归属人，缺失时回退到终端列表的归属人', () => {
    expect(
      toSessionListItem(
        sessionItem({ endpoint_owner: { name: '李四', account: '' } }),
        endpoint,
      ).terminalOwner,
    ).toEqual({ name: '李四', account: '' });
    expect(toSessionListItem(sessionItem(), endpoint).terminalOwner).toEqual({
      name: '张三',
      account: 'zhangsan',
    });
  });

  it('两端都没有归属人时保持 null，交给页面显示“未登记”', () => {
    expect(toSessionListItem(sessionItem()).terminalOwner).toBeNull();
  });

  it('终端看板模型携带终端归属人', () => {
    expect(toTerminal(endpoint, []).owner).toEqual({
      name: '张三',
      account: 'zhangsan',
    });
  });
});
