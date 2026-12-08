import type { GatewayKey } from '@/services/axivow/gateway';

export type KeyStatus = 'enabled' | 'disabled' | 'expired';

export function keyStatus(key: GatewayKey): KeyStatus {
  if (key.disabled) return 'disabled';
  if (key.expires_at) {
    const d = new Date(key.expires_at);
    if (
      !Number.isNaN(d.getTime()) &&
      d.getFullYear() > 1 &&
      d.getTime() <= Date.now()
    ) {
      return 'expired';
    }
  }
  return 'enabled';
}
