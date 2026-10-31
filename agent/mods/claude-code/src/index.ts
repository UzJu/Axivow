// Axivow Claude Code Mods adapter — TypeScript entry.
//
// Claude Code 实际加载的是 hooks/register.js（官方 hooks module）；本文件只
// 保留类型化入口并 re-export 同一实现，避免两份事件注册逻辑漂移。
// 事件清单、API 事件脱敏和 re-entry 守卫见 hooks/register.js。

import { register as registerHooks } from '../hooks/register.js';

interface HookFailure {
  kind?: string;
  message?: string;
}

type HookNext = ((event: unknown) => Promise<unknown>) & {
  called?: boolean;
  error?: HookFailure;
};

type Hook = ($: unknown, e: any, next: HookNext) => Promise<unknown>;
type GeneratorHook = ($: unknown, e: any, next: any) => AsyncGenerator<unknown, unknown, unknown>;

interface Registration {
  catch(handler: Hook): Registration;
}

export interface On {
  (event: string, hook: Hook): Registration;
  (event: string, matcher: Record<string, unknown>, hook: Hook): Registration;
  (event: string, hook: GeneratorHook): Registration;
}

export interface RegisterOptions {
  classicFallback?: boolean;
}

export function register(on: On, options?: RegisterOptions): void {
  registerHooks(on, options);
}
