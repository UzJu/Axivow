import { request } from '@umijs/max';
import { mutationHeaders } from '@/services/axivow/mutations';

export type SandboxTrigger = 'all' | 'risk_findings';

/** 组织级技能评估设置；source 由服务端派生，客户端不回传。 */
export type SkillAssessmentSettings = {
  auto_enabled: boolean;
  sandbox_enabled: boolean;
  sandbox_trigger: SandboxTrigger;
  sandbox_min_severity: string;
  source: 'yaml' | 'organization';
  updated_at?: string;
};

/** 部署级沙箱队列快照；Worker 全局领取任务，计数跨组织。 */
export type SandboxQueue = {
  queued: number;
  running: number;
  retry_wait: number;
  failed: number;
  deferred: number;
  oldest_queued_seconds: number;
};

export type SkillAssessmentSettingsEnvelope = {
  settings: SkillAssessmentSettings;
  sandbox: {
    configured: boolean;
    /** 队列统计失败时后端省略 queue 并置 true；设置本身仍可正常读写。 */
    queue_error?: boolean;
    /** 部署级沙箱队列（自托管单组织，不按租户拆分）。 */
    queue?: SandboxQueue;
  };
};

export type SkillAssessmentSettingsInput = Pick<
  SkillAssessmentSettings,
  | 'auto_enabled'
  | 'sandbox_enabled'
  | 'sandbox_trigger'
  | 'sandbox_min_severity'
>;

export const getSkillAssessmentSettings = () =>
  request<SkillAssessmentSettingsEnvelope>(
    '/api/v1/skill-assessment-settings',
  );

export async function saveSkillAssessmentSettings(
  body: SkillAssessmentSettingsInput,
) {
  return request<SkillAssessmentSettings>(
    '/api/v1/skill-assessment-settings',
    {
      method: 'PUT',
      headers: await mutationHeaders(),
      data: body,
    },
  );
}
