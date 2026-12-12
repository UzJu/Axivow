import { useIntl } from '@umijs/max';
import { Flex, Typography } from 'antd';
import type { EndpointOwner } from '@/services/ant-design-pro/api';

/** 「姓名（账号）」；未登记返回 null。 */
export function endpointOwnerText(owner?: EndpointOwner | null): string | null {
  if (!owner?.name) return null;
  return owner.account ? `${owner.name}（${owner.account}）` : owner.name;
}

function shortId(id?: string) {
  if (!id) return '';
  return id.length > 8 ? id.slice(0, 8) : id;
}

type Props = {
  hostname?: string;
  endpointId?: string;
  owner?: EndpointOwner | null;
  /** inline：单行「主机名 · 归属」；stacked：主机名一行、归属人第二行。 */
  layout?: 'inline' | 'stacked';
  /** 主机名缺失时的回退文本；缺省显示端点短 ID。 */
  hostnameFallback?: string;
  className?: string;
};

/**
 * 统一的端点身份展示：主机名 + 组织登记的归属人。
 * 归属人未登记时明确显示「未登记」，不省略该行——否则观测者无法区分
 * “这台机器没有归属人”与“页面没带这个字段”。
 */
export default function EndpointIdentity({
  hostname,
  endpointId,
  owner,
  layout = 'stacked',
  hostnameFallback,
  className,
}: Props) {
  const intl = useIntl();
  const displayHostname = hostname || hostnameFallback || shortId(endpointId);
  const ownerText = endpointOwnerText(owner);
  const attribution = ownerText
    ? intl.formatMessage(
        {
          id: 'component.endpointIdentity.owner',
          defaultMessage: '归属：{owner}',
        },
        { owner: ownerText },
      )
    : intl.formatMessage({
        id: 'component.endpointIdentity.unregistered',
        defaultMessage: '归属：未登记',
      });

  if (layout === 'inline') {
    // 主机名保留为独立文本节点：既有测试与外部定位都按完整主机名匹配。
    return (
      <span className={className} title={endpointId}>
        <span>{displayHostname}</span>
        {' · '}
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {attribution}
        </Typography.Text>
      </span>
    );
  }

  return (
    <Flex vertical gap={0} className={className}>
      <Typography.Text strong>{displayHostname}</Typography.Text>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {attribution}
      </Typography.Text>
    </Flex>
  );
}
