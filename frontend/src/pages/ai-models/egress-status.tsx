import { getIntl, useIntl } from '@umijs/max';
import { Tag, Tooltip } from 'antd';

import type { ModelEgressState } from './service';

const layerLabels: Record<string, { id: string; defaultMessage: string }> = {
  config: { id: 'pages.models.egress.layer.config', defaultMessage: '配置' },
  dns: { id: 'pages.models.egress.layer.dns', defaultMessage: 'DNS' },
  ip_rules: {
    id: 'pages.models.egress.layer.ipRules',
    defaultMessage: 'IP 规则',
  },
  proxy: { id: 'pages.models.egress.layer.proxy', defaultMessage: '代理' },
};

const stateLabels: Record<string, { id: string; defaultMessage: string }> = {
  applied: { id: 'pages.models.egress.state.applied', defaultMessage: '已应用' },
  partial: {
    id: 'pages.models.egress.state.partial',
    defaultMessage: '部分应用',
  },
  failed: {
    id: 'pages.models.egress.state.failed',
    defaultMessage: '应用失败',
  },
  unsupported: {
    id: 'pages.models.egress.state.unsupported',
    defaultMessage: '不支持',
  },
  off: { id: 'pages.models.egress.state.off', defaultMessage: '未启用' },
};

function layerLabel(layer: string): string {
  const message = layerLabels[layer];
  return message
    ? getIntl().formatMessage(message)
    : layer;
}

function stateLabel(state: string): string {
  const message = stateLabels[state];
  return message
    ? getIntl().formatMessage(message)
    : state;
}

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
  const intl = useIntl();
  if (!egress) {
    return (
      <Tag>
        {intl.formatMessage({
          id: 'pages.models.egress.noEvidence',
          defaultMessage: '无执行证据',
        })}
      </Tag>
    );
  }
  const layers = (egress.enforcement ?? [])
    .filter((layer) => layer.layer)
    .map(
      (layer) =>
        `${layerLabel(layer.layer)}：${stateLabel(layer.state)}${
          layer.reason ? `（${layer.reason}）` : ''
        }`,
    )
    .join('\n');
  const unknown = intl.formatMessage({
    id: 'pages.models.egress.unknown',
    defaultMessage: '未知',
  });
  const tooltip = [
    intl.formatMessage(
      {
        id: 'pages.models.egress.policy',
        defaultMessage: '策略：{value}',
      },
      { value: egress.expectation || unknown },
    ),
    intl.formatMessage(
      {
        id: 'pages.models.egress.effectiveAction',
        defaultMessage: '生效动作：{value}',
      },
      { value: egress.effective_action || unknown },
    ),
    intl.formatMessage(
      {
        id: 'pages.models.egress.delivery',
        defaultMessage: '下发：{value}',
      },
      { value: egress.delivery_state || unknown },
    ),
    layers ||
      intl.formatMessage({
        id: 'pages.models.egress.noLayerState',
        defaultMessage: '无层状态',
      }),
    ...(egress.drift?.length
      ? [
          intl.formatMessage(
            {
              id: 'pages.models.egress.drift',
              defaultMessage: '漂移：{value}',
            },
            { value: egress.drift.join('、') },
          ),
        ]
      : []),
  ].join('\n');

  let label = intl.formatMessage({
    id: 'pages.models.egress.allowed',
    defaultMessage: '允许',
  });
  let color: string | undefined;
  if (egress.delivery_state === 'withheld') {
    label = intl.formatMessage({
      id: 'pages.models.egress.withheld',
      defaultMessage: '未下发',
    });
    color = 'default';
  } else if (egress.expectation === 'block' || egress.effective_action === 'block') {
    if (appliedLayer(egress)) {
      label = intl.formatMessage({
        id: 'pages.models.egress.blocked',
        defaultMessage: '已阻断',
      });
      color = 'success';
    } else {
      label = intl.formatMessage({
        id: 'pages.models.egress.notEffective',
        defaultMessage: '未生效',
      });
      color = 'error';
    }
  } else if (egress.expectation === 'observe') {
    label = intl.formatMessage({
      id: 'pages.models.egress.observeOnly',
      defaultMessage: '仅观察',
    });
    color = 'warning';
  }
  return (
    <Tooltip title={<span style={{ whiteSpace: 'pre-line' }}>{tooltip}</span>}>
      <Tag color={color}>{label}</Tag>
    </Tooltip>
  );
}
