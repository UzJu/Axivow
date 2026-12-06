import { expect, it } from 'vitest';
import {
  categoryLabel,
  collectionSource,
  eventName,
  shortId,
  spanSummary,
} from './shared';

it('把 Claude Code Mods 事件识别为 Mods 插件', () => {
  expect(collectionSource('session.append', 'claude-code')).toBe('Mods 插件');
  expect(collectionSource('ModsPromptAttachment', 'claude-code')).toBe(
    'Mods 插件',
  );
  expect(collectionSource('UserPromptSubmit', 'claude-code')).toBe(
    'Settings Hook',
  );
  expect(collectionSource('session.append', 'other-agent')).toBe(
    '原生事件上报',
  );
});

/** 与 backend/internal/dlp 的内置分类清单保持一致，防止新增分类漏配名称。 */
const builtinCategories = [
  'secret.private_key',
  'secret.jwt',
  'secret.api_key',
  'secret.connection_string',
  'secret.basic_auth',
  'secret.bearer_token',
  'cloud.aws_access_key',
  'cloud.aws_secret_key',
  'cloud.gcp_api_key',
  'cloud.gcp_oauth_secret',
  'cloud.azure_storage_key',
  'cloud.aliyun_access_key',
  'cloud.tencent_secret_id',
  'cloud.volcengine_access_key',
  'cloud.github_token',
  'cloud.gitlab_token',
  'cloud.slack_token',
  'cloud.stripe_key',
  'cloud.digitalocean_token',
  'cloud.huggingface_token',
  'cloud.npm_token',
  'cloud.sendgrid_key',
  'cloud.shopify_token',
  'credential.password',
  'finance.iban',
  'finance.swift_bic',
  'finance.crypto_wallet',
  'pii.cn_id',
  'pii.phone',
  'pii.credit_card',
  'pii.us_ssn',
  'pii.passport',
];

it('已知事件与分类使用中文名称，未知值保留原文', () => {
  expect(eventName('session.append')).toBe('会话追加（Mods）');
  expect(eventName('unknown.event')).toBe('unknown.event');
  for (const category of builtinCategories) {
    expect(categoryLabel(category), category).not.toBe(category);
  }
  expect(categoryLabel('cloud.aws_access_key')).toBe('AWS 访问密钥 ID');
  expect(categoryLabel('custom.category')).toBe('custom.category');
});

it('同名终端可用短 ID 区分', () => {
  expect(shortId('464ec164-1111-2222-3333-444455556666')).toBe('464ec164');
  expect(shortId('ep1')).toBe('ep1');
  expect(shortId('')).toBe('—');
});

it('命中偏移显示为字符区间，超过三处用总数概括', () => {
  expect(
    spanSummary([
      { start: 12, end: 24 },
      { start: 30, end: 42 },
    ]),
  ).toBe('字符 12–24、30–42');
  expect(
    spanSummary([
      { start: 1, end: 2 },
      { start: 3, end: 4 },
      { start: 5, end: 6 },
      { start: 7, end: 8 },
    ]),
  ).toBe('字符 1–2、3–4、5–6 等 4 处');
  expect(spanSummary([])).toBe('');
});
