import { useIntl } from '@umijs/max';

// 与 public/scripts/loading.js 的启动占位保持同一套视觉：
// 样式由该脚本注入 head 的 #axivow-boot-style 提供，刷新时两段加载在视觉上是同一个画面。
const Loading: React.FC = () => {
  const intl = useIntl();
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
