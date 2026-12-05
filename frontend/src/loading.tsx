import { useIntl } from '@umijs/max';
import { Flex, Spin, Typography } from 'antd';
import { useState } from 'react';

// 刷新时由 body 上的启动占位负责全屏品牌加载；这里只负责站内路由切换，
// 必须在内容区内轻量显示，不能再用 fixed 全屏覆盖，否则切菜单会像整页刷新。
const Loading: React.FC = () => {
  const intl = useIntl();
  // 启动占位仍在时只留一个隐藏标记：让占位等到路由页面内容真正挂载后再退场，
  // 否则会在布局菜单刚渲染、页面内容还没出来时就淡出，露出未完成的控制台。
  const [bootVisible] = useState(
    () =>
      typeof document !== 'undefined' &&
      Boolean(document.getElementById('axivow-boot')),
  );

  if (bootVisible) {
    return <div className="axivow-route-loading" style={{ display: 'none' }} />;
  }

  return (
    <Flex
      className="axivow-route-loading"
      vertical
      align="center"
      justify="center"
      gap={14}
      style={{ minHeight: '60vh', padding: 24 }}
    >
      <Flex align="center" gap={10}>
        <img
          src="/logo-mark.webp"
          alt=""
          width={30}
          height={30}
          style={{
            borderRadius: 8,
            boxShadow:
              '0 0 0 1px rgba(76, 141, 255, 0.28), 0 6px 16px rgba(37, 99, 235, 0.2)',
          }}
        />
        <Typography.Text strong style={{ fontSize: 16 }}>
          Axivow
        </Typography.Text>
      </Flex>
      <Spin size="small" />
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {intl.formatMessage({
          id: 'common.loadingConsole',
          defaultMessage: '正在加载控制台…',
        })}
      </Typography.Text>
    </Flex>
  );
};

export default Loading;
