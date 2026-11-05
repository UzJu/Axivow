export function formatCount(n?: number): string {
  if (n == null || Number.isNaN(n)) return '—';
  if (n >= 1e9) return `${(n / 1e9).toFixed(2).replace(/\.?0+$/, '')}B`;
  if (n >= 1e6) return `${(n / 1e6).toFixed(2).replace(/\.?0+$/, '')}M`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1).replace(/\.0$/, '')}K`;
  return String(n);
}

export function formatDuration(ms?: number): string {
  if (ms == null || ms <= 0) return '—';
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`;
  return `${ms}ms`;
}

export function formatTime(value?: string): string {
  if (!value) return '—';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function decisionLabel(decision?: string): {
  text: string;
  color: string;
} {
  switch ((decision || '').toLowerCase()) {
    case 'allow':
    case 'pass':
      return { text: '放行', color: 'green' };
    case 'redact':
      return { text: '脱敏', color: 'blue' };
    case 'alert':
      return { text: '告警', color: 'orange' };
    case 'block':
    case 'blocked':
      return { text: '阻断', color: 'red' };
    case 'observe':
      return { text: '仅记录', color: 'default' };
    default:
      return { text: decision || '—', color: 'default' };
  }
}
