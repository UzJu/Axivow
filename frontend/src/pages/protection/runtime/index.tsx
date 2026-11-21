import { SafetyCertificateOutlined } from '@ant-design/icons';
import { useModel } from '@umijs/max';
import { SecurityPage } from '@/components/SecurityPage';
import JudgmentSettingsCard from './JudgmentSettingsCard';

/**
 * 运行时安全设置：AI 语义检测、同步兜底与告警研判。
 * 灰度实验、检测质量与规则执行入口已移除；告警由 AI 检测产生。
 */
export default function RuntimeProtectionPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canEdit = permissions.includes('policies:draft');

  return (
    <SecurityPage
      icon={<SafetyCertificateOutlined />}
      title="运行时策略"
      subtitle="配置 AI 语义检测、同步兜底与告警研判。"
      meta={
        <>
          <span>
            {canEdit
              ? '可编辑研判设置（policies:draft）'
              : '只读：缺少 policies:draft'}
          </span>
          <span>执行判定由 Backend 计算</span>
        </>
      }
    >
      <JudgmentSettingsCard canEdit={canEdit} />
    </SecurityPage>
  );
}
