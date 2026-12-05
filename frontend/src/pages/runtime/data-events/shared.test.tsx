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

it('已知事件与分类使用中文名称，未知值保留原文', () => {
  expect(eventName('session.append')).toBe('会话追加（Mods）');
  expect(eventName('unknown.event')).toBe('unknown.event');
  expect(categoryLabel('secret.api_key')).toBe('API 密钥');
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
