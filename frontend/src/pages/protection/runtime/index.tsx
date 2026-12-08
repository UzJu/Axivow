import { useModel } from '@umijs/max';
import { JudgmentSettingsWorkspace } from './JudgmentSettingsWorkspace';

/**
 * 安全防护 → 运行时策略：AI 研判配置页。
 * 保存写权限仍由 Backend 校验；本页只根据 permissions 控制可编辑性。
 */
export default function RuntimeProtectionPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canEdit = permissions.includes('policies:draft');

  return <JudgmentSettingsWorkspace canEdit={canEdit} />;
}
