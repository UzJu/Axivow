import type { theme } from 'antd';
import type { TraceNodeKind } from './types';

type Token = ReturnType<typeof theme.useToken>['token'];

function preset(token: Token, name: string, fallback: string) {
  const value = (token as unknown as Record<string, string>)[name];
  return value || fallback;
}

export function traceKindColor(kind: TraceNodeKind, token: Token): string {
  switch (kind) {
    case 'session':
      return token.colorPrimary;
    case 'turn':
      return token.colorInfo;
    case 'tool':
      return token.colorWarning;
    case 'subagent':
      return preset(token, 'magenta', token.colorInfo);
    case 'policy':
      return token.colorError;
    case 'event':
      return token.colorTextTertiary;
    default:
      return token.colorBorder;
  }
}

export function traceStatusColor(
  status: string | undefined,
  token: Token,
): string {
  switch (status) {
    case 'ok':
      return token.colorSuccess;
    case 'error':
      return token.colorError;
    case 'interrupted':
      return token.colorWarning;
    case 'incomplete':
      return token.colorTextTertiary;
    case 'running':
      return token.colorInfo;
    default:
      return token.colorTextTertiary;
  }
}

export function fidelityColor(
  fidelity: string | undefined,
  token: Token,
): string {
  switch (fidelity) {
    case 'L3':
      return token.colorSuccess;
    case 'L2':
      return token.colorInfo;
    case 'L1':
      return token.colorTextTertiary;
    default:
      return token.colorBorder;
  }
}
