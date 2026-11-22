import { Typography } from 'antd';

/** Version is evidence, not prose: monospace, with a v-prefix only when numeric. */
export function AgentVersion({ version }: { version?: string }) {
  if (!version) return <Typography.Text type="secondary">—</Typography.Text>;
  return (
    <span className="endpoint-version">
      {/^\d/.test(version) ? `v${version}` : version}
    </span>
  );
}

/**
 * 目标版本来自进行中的升级计划，不代表端点已经升级；
 * 只有实际版本与目标一致才标记“已确认”。
 */
export function TargetVersion({
  actual,
  target,
}: {
  actual?: string;
  target?: string | null;
}) {
  if (!target) return <Typography.Text type="secondary">—</Typography.Text>;
  const confirmed = actual === target;
  return (
    <span className="endpoint-version">
      {/^\d/.test(target) ? `v${target}` : target}
      <Typography.Text
        type={confirmed ? 'success' : 'secondary'}
        style={{ marginInlineStart: 6, fontSize: 12 }}
      >
        {confirmed ? '已确认' : '下发中'}
      </Typography.Text>
    </span>
  );
}
