import { useModel } from '@umijs/max';
import DetectionQualityCard from '@/pages/runtime/detection-quality';
import DetectionRolloutCard from '@/pages/runtime/detection-rollout';
import JudgmentSettingsCard from './JudgmentSettingsCard';
import './style.less';

/**
 * 运行时安全设置：AI 语义检测计划、同步兜底与告警研判，以及检测质量。
 * 规则目录和规则执行模式已移除；告警由 AI 检测产生。
 */
export default function RuntimeProtectionPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canEdit = permissions.includes('policies:draft');

  return (
    <div className="runtime-protection">
      <header className="runtime-protection__header">
        <div className="runtime-protection__heading">
          <h1>运行时安全</h1>
          <p>配置 AI 语义检测、同步兜底与告警研判，并查看检测质量。</p>
        </div>
      </header>
      <DetectionRolloutCard canEdit={canEdit} />
      <DetectionQualityCard />
      <JudgmentSettingsCard canEdit={canEdit} />
    </div>
  );
}
