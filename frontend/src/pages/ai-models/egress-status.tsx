import { Tag, Tooltip } from 'antd';

import type { ModelEgressState } from './service';

const layerLabels: Record<string, string> = {
  config: '配置',
  dns: 'DNS',
  ip_rules: 'IP 规则',
  proxy: '代理',
};

const stateLabels: Record<string, string> = {
  applied: '已应用',
  partial: '部分应用',
  failed: '应用失败',
  unsupported: '不支持',
  off: '未启用',
};

function appliedLayer(egress: ModelEgressState) {
  return (egress.enforcement ?? []).some(
    (layer) => layer.state === 'applied' || layer.state === 'partial',
  );
}

/**
 * Egress status tag. It never renders green without an applied layer: a policy
 * that expects a block but has no enforcement evidence is shown as unenforced.
 */
export default function EgressStatusTag({
  egress,
}: {
  egress?: ModelEgressState;
}) {
  if (!egress) {
    return <Tag>无执行证据</Tag>;
  }
  const layers = (egress.enforcement ?? [])
    .filter((layer) => layer.layer)
    .map(
      (layer) =>
        `${layerLabels[layer.layer] ?? layer.layer}：${
          stateLabels[layer.state] ?? layer.state
        }${layer.reason ? `（${layer.reason}）` : ''}`,
    )
    .join('\n');
  const tooltip = [
    `策略：${egress.expectation || '未知'}`,
    `生效动作：${egress.effective_action || '未知'}`,
    `下发：${egress.delivery_state || '未知'}`,
    layers || '无层状态',
    ...(egress.drift?.length ? [`漂移：${egress.drift.join('、')}`] : []),
  ].join('\n');

  let label = '允许';
  let color: string | undefined;
  if (egress.delivery_state === 'withheld') {
    label = '未下发';
    color = 'default';
  } else if (egress.expectation === 'block' || egress.effective_action === 'block') {
    if (appliedLayer(egress)) {
      label = '已阻断';
      color = 'success';
    } else {
      label = '未生效';
      color = 'error';
    }
  } else if (egress.expectation === 'observe') {
    label = '仅观察';
    color = 'warning';
  }
  return (
    <Tooltip title={<span style={{ whiteSpace: 'pre-line' }}>{tooltip}</span>}>
      <Tag color={color}>{label}</Tag>
    </Tooltip>
  );
}
