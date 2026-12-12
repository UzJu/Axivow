import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { AuditLedgerEntry } from '@/services/axivow/audit';
import AuditLedgerView from './ledger';

const state = vi.hoisted(() => ({
  permissions: ['audit:read', 'audit:verify', 'audit:export'] as string[],
}));

const api = vi.hoisted(() => ({
  listAuditEvents: vi.fn(),
  verifyAuditChain: vi.fn(),
  exportAudit: vi.fn(),
  listAuditCheckpoints: vi.fn(),
  createAuditCheckpoint: vi.fn(),
  verifyAuditCheckpoint: vi.fn(),
  listAuditLegalHolds: vi.fn(),
  createAuditLegalHold: vi.fn(),
  releaseAuditLegalHold: vi.fn(),
  createAuditExportJob: vi.fn(),
  getAuditExportJob: vi.fn(),
  downloadAuditExportJob: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: { currentUser: { permissions: state.permissions } },
  }),
}));

vi.mock('@/services/axivow/audit', () => api);

function entry(overrides: Partial<AuditLedgerEntry> = {}): AuditLedgerEntry {
  return {
    id: 'e1',
    seq: 1,
    occurred_at: '2026-11-03T12:00:00Z',
    recorded_at: '2026-11-03T12:00:01Z',
    source: 'http',
    actor_type: 'user',
    actor_id: 'u1',
    action: 'endpoint.disable',
    target_type: 'endpoint',
    target_id: 'endpoint-1',
    outcome: 'succeeded',
    hash: '0123456789abcdef',
    prev_hash: '',
    chain_id: 'default',
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  api.listAuditEvents.mockResolvedValue({
    items: [entry()],
    next_cursor: null,
    chain_head: {
      next_seq: 2,
      last_hash: '0123456789abcdef',
      updated_at: '2026-11-03T12:00:01Z',
    },
  });
  api.verifyAuditChain.mockResolvedValue({
    ok: true,
    valid: true,
    checked: 1,
    first_seq: 1,
    last_seq: 1,
    chain_id: 'default',
    head_seq: 1,
    head_hash: '0123456789abcdef',
    verified_at: '2026-11-03T12:05:00Z',
    note: '仅证明链内一致性。',
  });
  api.exportAudit.mockResolvedValue(
    new Blob(['{"seq":1}\n'], { type: 'application/x-ndjson' }),
  );
  api.listAuditCheckpoints.mockResolvedValue({ items: [] });
  api.listAuditLegalHolds.mockResolvedValue({ items: [] });
});

describe('AuditLedgerView', () => {
  it('renders ledger entries and the chain head', async () => {
    render(
      <AntApp>
        <AuditLedgerView />
      </AntApp>,
    );

    await expect.element(page.getByText('endpoint.disable')).toBeVisible();
    await expect.element(page.getByText('#1')).toBeVisible();
    await expect.element(page.getByText('已成功')).toBeVisible();
    expect(api.listAuditEvents).toHaveBeenCalledWith(
      expect.objectContaining({ limit: 30 }),
    );
  });

  it('pages forward through ascending ledger pages without merging', async () => {
    const firstPage = Array.from({ length: 30 }, (_, index) =>
      entry({ id: `e${index + 1}`, seq: index + 1 }),
    );
    api.listAuditEvents
      .mockResolvedValueOnce({
        items: firstPage,
        next_cursor: '30',
        chain_head: {
          next_seq: 31,
          last_hash: '0123456789abcdef',
          updated_at: '2026-11-03T12:00:01Z',
        },
      })
      .mockResolvedValueOnce({
        items: [entry({ id: 'e31', seq: 31, action: 'endpoint.enable' })],
        next_cursor: null,
        chain_head: {
          next_seq: 32,
          last_hash: 'fedcba9876543210',
          updated_at: '2026-11-03T12:01:01Z',
        },
      });
    render(
      <AntApp>
        <AuditLedgerView />
      </AntApp>,
    );

    await expect.element(page.getByText('#1', { exact: true })).toBeVisible();
    const nextButton = await vi.waitFor(() => {
      const el = document.querySelector<HTMLElement>(
        'li.ant-pagination-item[title="2"]',
      );
      if (!el) throw new Error('page 2 button missing');
      return el.querySelector<HTMLElement>('a, button') ?? el;
    });
    nextButton.click();

    await vi.waitFor(() =>
      expect(api.listAuditEvents).toHaveBeenCalledTimes(2),
    );
    expect(api.listAuditEvents.mock.calls[1][0]).toEqual(
      expect.objectContaining({ cursor: '30', limit: 30 }),
    );
    await expect.element(page.getByText('endpoint.enable')).toBeVisible();
    await expect.element(page.getByText('#31', { exact: true })).toBeVisible();
    // 翻页只展示当前页，不再把上一页的结果追加进来。
    expect(page.getByText('#1', { exact: true }).elements()).toHaveLength(0);
  });

  it('runs chain verification and shows the checked range', async () => {
    render(
      <AntApp>
        <AuditLedgerView />
      </AntApp>,
    );

    await page.getByRole('button', { name: /链校验/ }).click();

    await expect.element(page.getByText('校验通过')).toBeVisible();
    await expect.element(page.getByText('已校验')).toBeVisible();
    await expect.element(page.getByText('1 条')).toBeVisible();
    expect(api.verifyAuditChain).toHaveBeenCalledTimes(1);
  });

  it('exports JSONL through a blob download', async () => {
    const createObjectURL = vi
      .spyOn(URL, 'createObjectURL')
      .mockReturnValue('blob:audit');
    const revokeObjectURL = vi
      .spyOn(URL, 'revokeObjectURL')
      .mockImplementation(() => {});
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => {});

    render(
      <AntApp>
        <AuditLedgerView />
      </AntApp>,
    );

    await page.getByRole('button', { name: /导出 JSONL/ }).click();

    await expect
      .element(page.getByText('审计账本 JSONL 已开始下载'))
      .toBeVisible();
    expect(api.exportAudit).toHaveBeenCalledTimes(1);
    const filter = api.exportAudit.mock.calls[0][0] as Record<string, unknown>;
    expect(filter.action).toBeUndefined();
    expect(filter.outcome).toBeUndefined();
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    expect(click).toHaveBeenCalledTimes(1);

    createObjectURL.mockRestore();
    revokeObjectURL.mockRestore();
    click.mockRestore();
  });

  it('hides verify and export when the role lacks the permissions', async () => {
    state.permissions = ['audit:read'];
    render(
      <AntApp>
        <AuditLedgerView />
      </AntApp>,
    );

    await expect.element(page.getByText('#1')).toBeVisible();
    expect(
      page.getByRole('button', { name: /链校验/ }).elements(),
    ).toHaveLength(0);
    expect(
      page.getByRole('button', { name: /导出 JSONL/ }).elements(),
    ).toHaveLength(0);
    state.permissions = ['audit:read', 'audit:verify', 'audit:export'];
  });
});
