const SUPPORTED_LOCALES = ['zh-CN', 'en-US'];

/**
 * 把浏览器语言归一到控制台支持的语言：
 * zh（含 zh-TW、zh-Hans 等变体）→ zh-CN，en（含 en-GB 等变体）→ en-US，
 * 其他语言回退默认中文。用户手动切换过的语言（localStorage）优先。
 */
export function resolveLocale(
  browserLanguage: string | undefined,
  storedLocale: string | null,
): string {
  if (storedLocale && SUPPORTED_LOCALES.includes(storedLocale)) {
    return storedLocale;
  }
  if (/^zh\b/i.test(browserLanguage ?? '')) return 'zh-CN';
  if (/^en\b/i.test(browserLanguage ?? '')) return 'en-US';
  return 'zh-CN';
}
