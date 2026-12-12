import { useModel } from '@umijs/max';
import { ProtectionSettings } from './ProtectionSettings';

/**
 * 安全防护 → 运行时策略：运行时检测配置页。
 * 页面写 async_enabled、shadow_enabled 与可选的 blocking_enabled；
 * 保存权限仍由 Backend 校验。
 */
export default function RuntimeProtectionPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canEdit = permissions.includes('policies:draft');

  return <ProtectionSettings canEdit={canEdit} />;
}
