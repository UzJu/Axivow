import { useIntl } from '@umijs/max';
import { Flex, Spin, Typography } from 'antd';
import { useState } from 'react';

// 刷新时由 body 上的启动占位负责全屏品牌加载，这里只补位 React 阶段的加载：
// - 登录成功进入控制台等“应用框架尚未渲染”的切换：全屏品牌页（与启动占位同一套 .axv-boot）；
// - 站内菜单切换：布局已存在，只在内容区显示紧凑加载，避免整页被人为覆盖。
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

  const status = intl.formatMessage({
    id: 'common.loadingConsole',
    defaultMessage: '正在加载控制台…',
  });

  const inApp =
    typeof document !== 'undefined' &&
    Boolean(document.querySelector('.ant-pro-layout'));

  if (!inApp) {
    return (
      <div
        className="axv-boot axivow-route-loading"
        role="status"
        aria-live="polite"
      >
        <div className="axv-boot__scan" aria-hidden="true" />
        <div className="axv-boot__core">
          <div className="axv-boot__brand">
            <img
              className="axv-boot__mark"
              src="/logo-mark.webp"
              alt=""
              width={46}
              height={46}
            />
            <span className="axv-boot__name">Axivow</span>
          </div>
          <p className="axv-boot__eyebrow">AI AGENT SECURITY</p>
          <div className="axv-boot__track" aria-hidden="true">
            <span className="axv-boot__bar" />
          </div>
          <p className="axv-boot__status">{status}</p>
        </div>
      </div>
    );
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
        {status}
      </Typography.Text>
    </Flex>
  );
};

export default Loading;
