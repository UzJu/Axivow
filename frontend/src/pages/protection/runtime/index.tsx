import { SafetyCertificateOutlined } from '@ant-design/icons';
import { useModel } from '@umijs/max';
import { SecurityPage } from '@/components/SecurityPage';
import DetectionQualityCard from '@/pages/runtime/detection-quality';
import DetectionRolloutCard from '@/pages/runtime/detection-rollout';
import JudgmentSettingsCard from './JudgmentSettingsCard';

/**
 * 运行时安全设置：AI 语义检测计划、同步兜底与告警研判，以及检测质量。
 * 规则目录和规则执行模式已移除；告警由 AI 检测产生。
 */
export default function RuntimeProtectionPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canEdit = permissions.includes('policies:draft');

  return (
    <SecurityPage
      icon={<SafetyCertificateOutlined />}
      title="运行时安全"
      subtitle="配置 AI 语义检测、同步兜底与告警研判，并查看灰度实验与检测质量。"
      meta={
        <>
          <span>
            {canEdit
              ? '可编辑灰度与研判（policies:draft）'
              : '只读：缺少 policies:draft'}
          </span>
          <span>执行判定与提升门禁由 Backend 计算</span>
        </>
      }
    >
      <DetectionRolloutCard canEdit={canEdit} />
      <DetectionQualityCard />
      <JudgmentSettingsCard canEdit={canEdit} />
    </SecurityPage>
  );
}
