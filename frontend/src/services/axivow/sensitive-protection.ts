import { request } from '@umijs/max';
import type {
  SensitiveDetector,
  SensitiveRule as GeneratedSensitiveRule,
} from '@/services/ant-design-pro/api';
import { mutationHeaders } from './mutations';

export type { SensitiveDetector };

/**
 * 控制台专用的敏感信息防护契约。生成端点不包含 capture_original 和已发布
 * 快照，而这两者决定 Agent 实际上报与执行的内容，因此单独维护，避免手工
 * 修改生成文件。
 */
export type SensitiveProtectionMode = 'observe' | 'block';

/** 规则级 mode 由后端保存并在 Gateway 执行时使用；界面不编辑但必须回传。 */
export type SensitiveRule = GeneratedSensitiveRule & {
  mode?: '' | SensitiveProtectionMode;
};

export type SensitiveProtectionSnapshot = {
  revision: number;
  mode: SensitiveProtectionMode;
  status: string;
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
  capture_original: boolean;
};

export type SensitiveProtectionConfig = {
  policy_id: string;
  policy_name: string;
  /** 当前修订（可能是尚未发布的草稿）。 */
  mode: SensitiveProtectionMode;
  status: string;
  current_revision: number;
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
  capture_original: boolean;
  /** 最近一次发布的不可变快照；未发布或不可解析时缺省。 */
  published?: SensitiveProtectionSnapshot | null;
  scope?: { products: string[] };
};

export type SensitiveProtectionSaveResult = {
  policy_id: string;
  revision: number;
  hash: string;
  yaml: string;
};

export async function getSensitiveProtectionConfig() {
  return request<SensitiveProtectionConfig>('/api/v1/sensitive-protection', {
    method: 'GET',
  });
}

export async function saveSensitiveProtectionConfig(body: {
  mode: SensitiveProtectionMode;
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
  capture_original: boolean;
}) {
  return request<SensitiveProtectionSaveResult>(
    '/api/v1/sensitive-protection',
    {
      method: 'PUT',
      data: body,
      headers: await mutationHeaders(),
    },
  );
}

export async function publishSensitiveProtectionConfig(
  mode: SensitiveProtectionMode,
) {
  return request<{ status: string }>('/api/v1/sensitive-protection/publish', {
    method: 'POST',
    data: { mode },
    headers: await mutationHeaders(),
  });
}
