/**
 * crypto.randomUUID 只在安全上下文（HTTPS 或 localhost）可用。通过内网 IP 以
 * HTTP 访问控制台时它是 undefined，直接调用会让提交在序列化请求体之前抛
 * TypeError。crypto.getRandomValues 不受安全上下文限制，作为首选回退；
 * 极旧环境再退到 Math.random，保证 idempotency_key 始终存在。
 */
export function randomUUID(): string {
  const source = globalThis.crypto;
  if (source && typeof source.randomUUID === 'function') {
    return source.randomUUID();
  }
  const bytes = new Uint8Array(16);
  if (source && typeof source.getRandomValues === 'function') {
    source.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  // RFC 9562 UUID v4：版本位固定为 4，variant 位固定为 10xx。
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
  return [
    hex.slice(0, 8),
    hex.slice(8, 12),
    hex.slice(12, 16),
    hex.slice(16, 20),
    hex.slice(20),
  ].join('-');
}
