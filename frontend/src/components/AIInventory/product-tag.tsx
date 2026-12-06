import { RobotOutlined } from '@ant-design/icons';
import { Avatar, Tooltip } from 'antd';
import { agentIcons } from './icons';
import { type GroupInstallState, productLabel } from './model';

function productClass(product?: string) {
  return product
    ? `is-${product.replace(/[^a-z0-9-]/gi, '-')}`
    : 'is-unattributed';
}

export function ProductTag({
  product,
  installState,
}: {
  product?: string;
  installState?: GroupInstallState;
}) {
  const icon = product ? agentIcons[product] : undefined;
  const isConfigOnly = installState === 'config-only';
  const isUnreadable = installState === 'install-unreadable';
  const stateClass = isConfigOnly
    ? 'is-config-only'
    : isUnreadable
      ? 'is-install-unreadable'
      : '';
  const tag = (
    <span
      className={`inventory-product-tag ${productClass(product)} ${stateClass}`.trim()}
    >
      {icon ? (
        <Avatar
          size={14}
          shape="square"
          src={icon.url}
          alt=""
          style={{ background: '#fff', borderRadius: 3, flex: 'none' }}
        />
      ) : (
        <RobotOutlined className="inventory-product-icon" />
      )}
      <span className="inventory-product-label">{productLabel(product)}</span>
      {isConfigOnly && (
        <span className="inventory-product-state">仅配置</span>
      )}
      {isUnreadable && (
        <span className="inventory-product-state">待核验</span>
      )}
    </span>
  );
  if (isConfigOnly) {
    return (
      <Tooltip title="仅检测到配置文件或组件，未检测到主程序安装">
        {tag}
      </Tooltip>
    );
  }
  if (isUnreadable) {
    return (
      <Tooltip title="安装证据不可读或受限，无法确认是否已安装">
        {tag}
      </Tooltip>
    );
  }
  return tag;
}
