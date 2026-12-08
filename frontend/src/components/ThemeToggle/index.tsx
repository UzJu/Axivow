import { MoonOutlined, SunOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Segmented } from 'antd';
import { type ThemeMode, useThemeMode } from '@/theme';

/**
 * 侧栏底部主题切换：浅色 / 深色。仅图标，避免挤压账号信息。
 */
export default function ThemeToggle() {
  const intl = useIntl();
  const { mode, setMode } = useThemeMode();

  return (
    <Segmented<ThemeMode>
      size="small"
      aria-label={intl.formatMessage({
        id: 'component.themeToggle.switchLabel',
        defaultMessage: '切换界面主题',
      })}
      value={mode}
      onChange={setMode}
      options={[
        {
          value: 'light',
          icon: <SunOutlined />,
          tooltip: intl.formatMessage({
            id: 'component.themeToggle.light',
            defaultMessage: '浅色主题',
          }),
        },
        {
          value: 'dark',
          icon: <MoonOutlined />,
          tooltip: intl.formatMessage({
            id: 'component.themeToggle.dark',
            defaultMessage: '深色主题',
          }),
        },
      ]}
    />
  );
}
