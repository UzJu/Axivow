import { afterEach, describe, expect, it } from 'vitest';
import { locale } from './app';
import { resolveLocale } from './locale';

afterEach(() => {
  window.localStorage.removeItem('umi_locale');
});

describe('resolveLocale', () => {
  it('没有已保存选择时按浏览器语言归一', () => {
    expect(resolveLocale('zh-CN', null)).toBe('zh-CN');
    expect(resolveLocale('zh-TW', null)).toBe('zh-CN');
    expect(resolveLocale('zh-Hans-CN', null)).toBe('zh-CN');
    expect(resolveLocale('zh', null)).toBe('zh-CN');
    expect(resolveLocale('en-US', null)).toBe('en-US');
    expect(resolveLocale('en-GB', null)).toBe('en-US');
    expect(resolveLocale('en', null)).toBe('en-US');
  });

  it('不支持的语言回退中文默认', () => {
    expect(resolveLocale('ja-JP', null)).toBe('zh-CN');
    expect(resolveLocale('de-DE', null)).toBe('zh-CN');
    expect(resolveLocale(undefined, null)).toBe('zh-CN');
    expect(resolveLocale('', null)).toBe('zh-CN');
  });

  it('用户手动选择的语言优先于浏览器语言', () => {
    expect(resolveLocale('zh-CN', 'en-US')).toBe('en-US');
    expect(resolveLocale('en-GB', 'zh-CN')).toBe('zh-CN');
  });

  it('忽略无法识别或不受支持的已保存值', () => {
    expect(resolveLocale('en-GB', 'ja-JP')).toBe('en-US');
    expect(resolveLocale('zh-CN', 'fr-FR')).toBe('zh-CN');
  });
});

describe('locale.getLocale', () => {
  it('读取 localStorage 中用户手动切换的语言', () => {
    window.localStorage.setItem('umi_locale', 'en-US');
    expect(locale.getLocale()).toBe('en-US');
    window.localStorage.setItem('umi_locale', 'zh-CN');
    expect(locale.getLocale()).toBe('zh-CN');
  });

  it('没有保存选择时返回受支持的语言', () => {
    expect(['zh-CN', 'en-US']).toContain(locale.getLocale());
  });
});
