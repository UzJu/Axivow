import { BookOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Button, Tooltip } from 'antd';
import React from 'react';
import { LangDropdown } from './LangDropdown';
import useHeaderActionStyles from './style';
import { VersionDropdown } from './VersionDropdown';

export const DocLink: React.FC = () => {
  const intl = useIntl();
  const { styles } = useHeaderActionStyles();
  const label = intl.formatMessage({
    id: 'component.rightContent.docLink',
    defaultMessage: '使用文档',
  });
  return (
    <Tooltip title={label}>
      <Button
        type="text"
        className={styles.action}
        icon={<BookOutlined />}
        aria-label={label}
        onClick={() => {
          window.open(
            'https://github.com/UzJu/Axivow/tree/main/docs',
            '_blank',
            'noopener,noreferrer',
          );
        }}
      />
    </Tooltip>
  );
};

export { LangDropdown, VersionDropdown };
