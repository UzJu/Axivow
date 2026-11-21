import type { ReactNode } from 'react';
export function Link({ to, children }: { to: string; children: ReactNode }) {
  return <a href={to}>{children}</a>;
}
export function useAccess() {
  return {};
}
export function useModel() {
  return {};
}
export function useSearchParams() {
  return [new URLSearchParams(), () => {}] as const;
}
export function useParams() {
  return {} as Record<string, string | undefined>;
}
export function useNavigate() {
  return () => {};
}
export const history = {
  location: { pathname: '/', search: '', hash: '' },
  push: () => {},
  replace: () => {},
};
export function request(): never {
  throw new Error(
    'Mock the API at its service boundary in browser component tests',
  );
}
