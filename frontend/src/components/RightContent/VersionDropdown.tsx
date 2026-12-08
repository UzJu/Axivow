import { ForkOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import type { MenuProps } from 'antd';
import { Button } from 'antd';
import HeaderDropdown from '../HeaderDropdown';
import useHeaderActionStyles from './style';

const versionItems: MenuProps['items'] = [
  { key: 'https://github.com/UzJu/Axivow/releases', label: 'GitHub Releases' },
];

const onVersionClick: MenuProps['onClick'] = ({ key }) => {
  window.open(key, '_blank', 'noopener,noreferrer');
};

export const VersionDropdown: React.FC = () => {
  const intl = useIntl();
  const { styles } = useHeaderActionStyles();
  return (
    <HeaderDropdown
      placement="bottomRight"
      arrow
      menu={{
        selectedKeys: [],
        onClick: onVersionClick,
        items: versionItems,
        style: { minWidth: 100 },
      }}
    >
      <Button
        type="text"
        className={styles.action}
        aria-label={intl.formatMessage({
          id: 'component.rightContent.versionHistory',
          defaultMessage: '历史版本',
        })}
      >
        <ForkOutlined />
      </Button>
    </HeaderDropdown>
  );
};
