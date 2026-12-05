import { beforeEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import AssessmentCreateDrawer from './index';

const api = vi.hoisted(() => ({
  createAssessment: vi.fn(),
  getAssessmentAsset: vi.fn(),
  getReadiness: vi.fn(),
  searchSkills: vi.fn(),
}));
vi.mock('@/services/axivow/assessments', () => api);
const formatMessage = (
  { defaultMessage, id }: { defaultMessage?: string; id: string },
  values?: Record<string, string | number>,
) => {
  let text = defaultMessage ?? id;
  if (values) {
    for (const [key, value] of Object.entries(values)) {
      text = text.replaceAll(`{${key}}`, String(value));
    }
  }
  return text;
};
const intl = { formatMessage };

vi.mock('@umijs/max', () => ({
  useAccess: () => ({ canModels: true }),
  useIntl: () => intl,
  getIntl: () => intl,
  getLocale: () => 'zh-CN',
  Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}));
beforeEach(() => {
  vi.clearAllMocks();
  api.getReadiness.mockResolvedValue({
    static: true,
    ai: true,
    sandbox: false,
    default_profile: 'general',
    models: [{ id: 'general', name: '通用模型', provider: 'enterprise' }],
  });
  api.getAssessmentAsset.mockResolvedValue({
    id: 'skill-1',
    name: 'skill:review',
    versions: [
      {
        id: 'version-1',
        version: 'v1',
        content_hash: 'abc',
        content_available: true,
      },
    ],
  });
  api.createAssessment.mockResolvedValue({
    id: 'task-1',
    state: 'queued',
    asset_version_id: 'version-1',
    detectors: ['static', 'ai'],
  });
});
it('creates a task in place without navigating to a report automatically', async () => {
  const before = window.location.href;
  const created = vi.fn();
  const closed = vi.fn();
  await render(
    <AssessmentCreateDrawer
      open
      assetId="skill-1"
      onClose={closed}
      onCreated={created}
    />,
  );
  const submit = page.getByRole('button', { name: '创建任务', exact: true });
  await expect.element(submit).toBeEnabled();
  await expect
    .element(page.getByText('使用 通用模型 分析 Skill 内容。'))
    .toBeVisible();
  await submit.click();
  await expect.poll(() => api.createAssessment.mock.calls.length).toBe(1);
  expect(api.createAssessment).toHaveBeenCalledWith({
    asset_version_id: 'version-1',
    static: true,
    ai: true,
    model_profile: 'general',
    sandbox: false,
  });
  expect(created).toHaveBeenCalledWith(
    expect.objectContaining({ id: 'task-1' }),
  );
  expect(closed).toHaveBeenCalled();
  expect(window.location.href).toBe(before);
});
it('blocks task creation until complete content is available', async () => {
  api.getAssessmentAsset.mockResolvedValue({
    id: 'skill-1',
    name: 'skill:review',
    versions: [
      {
        id: 'version-1',
        version: 'v1',
        content_hash: 'abc',
        content_available: false,
      },
    ],
  });
  await render(
    <AssessmentCreateDrawer
      open
      assetId="skill-1"
      onClose={vi.fn()}
      onCreated={vi.fn()}
    />,
  );
  await expect
    .element(page.getByText('内容尚未上传，暂不能检测'))
    .toBeVisible();
  await expect
    .element(page.getByRole('button', { name: '创建任务', exact: true }))
    .toBeDisabled();
  expect(api.createAssessment).not.toHaveBeenCalled();
});
