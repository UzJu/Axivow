import { App as AntApp } from 'antd';
import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SessionTrace } from '@/services/axivow/runtime';
import CoverageView from './CoverageView';
import type { SessionDetail } from './types';

const detail: SessionDetail = {
  session: {
    id: 'session-1',
    shortId: 'sess-1',
    title: '测试会话',
    product: 'claude-code',
    productVersion: '2.1.316',
    terminalId: 'endpoint-1',
    terminalName: 'dev-box',
    terminalStatus: 'online',
    terminalLastReportAt: '2026-12-10T00:02:00.000Z',
    osUser: 'dev',
    status: 'active',
    startedAt: '2026-12-10T00:00:00.000Z',
    lastEventAt: '2026-12-10T00:02:00.000Z',
    riskCount: 0,
    blockedCount: 0,
    anomalyCount: 0,
    rawEventCount: 5,
    unrecognizedCount: 0,
    summary: '',
  },
  turns: [],
  judgments: [],
  coverage: [
    {
      key: 'hook:PreToolUse',
      source: 'PreToolUse',
      state: 'reported',
      rawCount: 2,
      lastReportAt: '2026-12-10T00:01:00.000Z',
    },
    {
      key: 'hook:SessionStart',
      source: 'SessionStart',
      state: 'not-triggered',
      rawCount: 0,
    },
    {
      key: 'profile',
      source: 'Trace Profile',
      state: 'not-reported',
      note: '该产品尚未声明 Trace Profile，无法生成覆盖矩阵。',
    },
  ],
  trace: {} as SessionTrace,
  lastRefreshedAt: '2026-12-10T00:02:00.000Z',
};

describe('CoverageView', () => {
  it('未触发事件不计入采集缺口，也不出现在采集状态表中', async () => {
    await render(
      <AntApp>
        <CoverageView detail={detail} />
      </AntApp>,
    );

    await expect
      .element(
        page.getByText('另有 1 个已注册事件本会话未触发，不计入采集缺口。'),
      )
      .toBeVisible();
    expect(page.getByText('SessionStart').query()).toBeNull();
    await expect.element(page.getByText('Trace Profile')).toBeVisible();
  });

  it('不再用告警横幅解释采集状态', async () => {
    await render(
      <AntApp>
        <CoverageView detail={detail} />
      </AntApp>,
    );

    expect(
      page.getByText('采集不完整，无法据此判断会话安全').query(),
    ).toBeNull();
    expect(page.getByText('当前会话的数据源都已上报').query()).toBeNull();
  });
});
