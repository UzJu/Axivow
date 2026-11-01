import { describe, expect, it } from 'vitest';
import type { AssetVersion, Finding } from '@/services/ant-design-pro/api';
import type { Run } from './assessment-service';
import {
  isTerminal,
  stageResult,
  summarize,
  versionName,
} from './presentation';

describe('Assessment report meaning', () => {
  it('keeps partial AI results separate from completed static coverage', () => {
    const run = {
      id: 'run',
      asset_version_id: 'version',
      attempt: 1,
      created_at: '2026-11-01T00:00:00Z',
      state: 'inconclusive',
      detectors: ['static', 'ai'],
      execution_details: { static: 'static-0.2.0', ai: 'not_configured' },
    } as Run;
    expect(stageResult(run, 'static').ok).toBe(true);
    expect(stageResult(run, 'ai').ok).toBe(false);
    expect(stageResult(run, 'ai').detail).toContain('默认模型');
  });
  it('does not call unsupported or unfinished stages complete', () => {
    const run = {
      id: 'run',
      asset_version_id: 'version',
      attempt: 1,
      created_at: '2026-11-01T00:00:00Z',
      state: 'static_running',
      detectors: ['static'],
      execution_details: {},
    } as Run;
    expect(stageResult(run, 'static').label).toBe('处理中');
    expect(stageResult(run, 'ai').label).toBe('未启用');
    expect(isTerminal('inconclusive')).toBe(true);
    expect(isTerminal('ai_running')).toBe(false);
  });
  it('avoids duplicated hashes disguised as version names', () => {
    const version = {
      version: 'ae89b7b203d0',
      content_hash: 'ae89b7b203d002b8',
    } as AssetVersion;
    expect(versionName(version)).toBe('内容版本 ae89b7b2');
  });
  it('counts severity explicitly without a made-up security score', () => {
    const findings = [
      { severity: 'critical' },
      { severity: 'high' },
      { severity: 'medium' },
      { severity: 'info' },
    ] as Finding[];
    expect(summarize(findings)).toEqual({
      total: 4,
      high: 2,
      medium: 1,
      low: 1,
    });
    const withCoverage = [
      ...findings,
      { severity: 'low', category: 'coverage.ast' },
    ] as Finding[];
    expect(summarize(withCoverage)).toEqual({
      total: 4,
      high: 2,
      medium: 1,
      low: 1,
    });
  });
});
