import { request } from '@umijs/max';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/ant-design-pro/api';
import { mutationHeaders } from './mutations';

/**
 * 控制台专用的敏感信息防护契约。生成端点不包含 capture_original，而该开关
 * 直接决定 Agent 是否上报命中原文，因此单独维护，避免手工修改生成文件。
 */
export type SensitiveProtectionConfig = {
  policy_id: string;
  policy_name: string;
  mode: 'observe' | 'block';
  status: string;
  current_revision: number;
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
  capture_original: boolean;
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
  mode: 'observe' | 'block';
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
  mode: 'observe' | 'block',
) {
  return request<{ status: string }>('/api/v1/sensitive-protection/publish', {
    method: 'POST',
    data: { mode },
    headers: await mutationHeaders(),
  });
}
