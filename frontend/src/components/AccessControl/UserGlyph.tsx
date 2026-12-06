import type { CSSProperties } from 'react';
import { roleAccent } from './roleMeta';

type Props = {
  role?: string;
  size?: number;
  className?: string;
};

/**
 * 账号头像：默认使用 Axivow 标志 + 角色色浅底。图标是装饰性的，名字始终在旁展示。
 */
export function UserGlyph({ role, size = 34, className }: Props) {
  return (
    <span
      className={`access-avatar ${className ?? ''}`}
      style={
        {
          '--role-accent': roleAccent(role ?? ''),
          width: size,
          height: size,
          padding: Math.round(size * 0.16),
        } as CSSProperties
      }
    >
      <img src="/logo-mark.webp" alt="" loading="lazy" />
    </span>
  );
}
