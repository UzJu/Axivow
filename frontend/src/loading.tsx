import { useIntl } from '@umijs/max';
import { useState } from 'react';

// 与 public/scripts/loading.js 的启动占位保持同一套视觉：
// 样式由该脚本注入 head 的 #axivow-boot-style 提供。
const Loading: React.FC = () => {
  const intl = useIntl();
  // 刷新时 body 上的启动占位会持续显示到页面渲染，这里再渲染一份会让入场动画
  // 从透明重新开始，视觉上像又加载了一次；启动占位移除后才负责后续路由切换。
  const [bootVisible] = useState(
    () =>
      typeof document !== 'undefined' &&
      Boolean(document.getElementById('axivow-boot')),
  );

  if (bootVisible) {
    return null;
  }

  return (
    <div className="axv-boot" role="status" aria-live="polite">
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
        <p className="axv-boot__status">
          {intl.formatMessage({
            id: 'common.loadingConsole',
            defaultMessage: '正在加载控制台…',
          })}
        </p>
      </div>
    </div>
  );
};

export default Loading;
