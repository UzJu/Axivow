/**
 * 首屏加载占位
 * 在 umi.js 执行、React 挂载前展示 Axivow 品牌启动页，避免刷新时白屏。
 *
 * 占位挂在 body 上而不是 #root 里：React 挂载时会清空 #root，若占位在其内部，
 * 会被提前移除并露出空白，随后路由加载态再出现，形成“两次加载”的割裂感。
 * 样式注入到 head 并保留，src/loading.tsx 复用同一套 .axv-boot 视觉。
 */
(() => {
  const STYLE_ID = 'axivow-boot-style';
  const BOOT_ID = 'axivow-boot';

  const STYLE = `
        html,
        body,
        #root {
          height: 100%;
          margin: 0;
          padding: 0;
        }

        .axv-boot {
          position: fixed;
          inset: 0;
          z-index: 9999;
          display: flex;
          align-items: center;
          justify-content: center;
          overflow: hidden;
          color: #0b1633;
          background-color: #f6f8fc;
          background-image:
            radial-gradient(640px 360px at 50% 42%, rgba(76, 141, 255, 0.14), transparent 72%),
            linear-gradient(rgba(16, 36, 78, 0.05) 1px, transparent 1px),
            linear-gradient(90deg, rgba(16, 36, 78, 0.05) 1px, transparent 1px);
          background-size: auto, 44px 44px, 44px 44px;
          font-family:
            AlibabaSans, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto,
            'Helvetica Neue', Arial, sans-serif;
          -webkit-font-smoothing: antialiased;
        }

        .axv-boot__scan {
          position: absolute;
          top: -20%;
          left: 0;
          width: 100%;
          height: 1px;
          pointer-events: none;
          background: linear-gradient(
            90deg,
            transparent,
            rgba(76, 141, 255, 0.55),
            transparent
          );
          box-shadow: 0 0 24px 6px rgba(76, 141, 255, 0.16);
          animation: axv-scan 4.2s ease-in-out infinite;
        }

        .axv-boot__core {
          position: relative;
          z-index: 1;
          display: flex;
          flex-direction: column;
          align-items: center;
          text-align: center;
          animation: axv-rise 0.55s cubic-bezier(0.22, 0.61, 0.36, 1) both;
        }

        .axv-boot__brand {
          display: flex;
          align-items: center;
          gap: 14px;
        }

        .axv-boot__mark {
          width: 46px;
          height: 46px;
          border-radius: 12px;
          box-shadow:
            0 0 0 1px rgba(76, 141, 255, 0.32),
            0 12px 32px rgba(37, 99, 235, 0.26);
        }

        .axv-boot__name {
          font-size: 22px;
          font-weight: 600;
          line-height: 1;
          letter-spacing: -0.01em;
        }

        /* letter-spacing 会在末尾留出空隙，text-indent 抵消后保持视觉居中。 */
        .axv-boot__eyebrow {
          margin: 16px 0 0;
          font-size: 10px;
          font-weight: 600;
          letter-spacing: 0.32em;
          text-indent: 0.32em;
          color: #5b8cff;
        }

        .axv-boot__track {
          position: relative;
          width: 200px;
          height: 2px;
          margin-top: 30px;
          overflow: hidden;
          border-radius: 999px;
          background: rgba(11, 22, 51, 0.12);
        }

        .axv-boot__bar {
          position: absolute;
          top: 0;
          left: 0;
          width: 45%;
          height: 100%;
          border-radius: inherit;
          background: linear-gradient(90deg, rgba(59, 130, 246, 0) 0%, #3b82f6 45%, #2dd4bf 100%);
          animation: axv-slide 1.4s cubic-bezier(0.45, 0, 0.55, 1) infinite;
        }

        .axv-boot__status {
          margin: 14px 0 0;
          font-size: 12px;
          letter-spacing: 0.06em;
          color: #6b7a99;
        }

        html[data-theme='dark'] .axv-boot {
          color: #fff;
          background-color: #0a1226;
          background-image:
            radial-gradient(640px 360px at 50% 42%, rgba(76, 141, 255, 0.22), transparent 72%),
            linear-gradient(rgba(125, 180, 255, 0.07) 1px, transparent 1px),
            linear-gradient(90deg, rgba(125, 180, 255, 0.07) 1px, transparent 1px);
        }

        html[data-theme='dark'] .axv-boot__mark {
          box-shadow:
            0 0 0 1px rgba(125, 180, 255, 0.35),
            0 12px 32px rgba(37, 99, 235, 0.4);
        }

        html[data-theme='dark'] .axv-boot__eyebrow {
          color: #7db4ff;
        }

        html[data-theme='dark'] .axv-boot__track {
          background: rgba(255, 255, 255, 0.14);
        }

        html[data-theme='dark'] .axv-boot__status {
          color: rgba(255, 255, 255, 0.55);
        }

        html[data-theme='dark'] .axv-boot__scan {
          background: linear-gradient(
            90deg,
            transparent,
            rgba(125, 180, 255, 0.6),
            transparent
          );
          box-shadow: 0 0 24px 6px rgba(125, 180, 255, 0.2);
        }

        @keyframes axv-rise {
          from {
            opacity: 0;
            transform: translateY(12px);
          }
          to {
            opacity: 1;
            transform: none;
          }
        }

        @keyframes axv-scan {
          from {
            transform: translateY(0);
            opacity: 0;
          }
          12% {
            opacity: 1;
          }
          80% {
            opacity: 1;
          }
          to {
            transform: translateY(130vh);
            opacity: 0;
          }
        }

        @keyframes axv-slide {
          from {
            transform: translateX(-110%);
          }
          to {
            transform: translateX(260%);
          }
        }

        @media (prefers-reduced-motion: reduce) {
          .axv-boot__scan {
            display: none;
          }

          .axv-boot__core {
            animation: none;
          }

          .axv-boot__bar {
            width: 100%;
            opacity: 0.45;
            transform: none;
            animation: none;
          }
        }
  `;

  const MARKUP = `
        <div class="axv-boot__scan" aria-hidden="true"></div>
        <div class="axv-boot__core">
          <div class="axv-boot__brand">
            <img
              class="axv-boot__mark"
              src="/logo-mark.webp"
              alt=""
              width="46"
              height="46"
            />
            <span class="axv-boot__name">Axivow</span>
          </div>
          <p class="axv-boot__eyebrow">AI AGENT SECURITY</p>
          <div class="axv-boot__track" aria-hidden="true">
            <span class="axv-boot__bar"></span>
          </div>
          <p class="axv-boot__status">正在加载控制台…</p>
        </div>
  `;

  const mount = () => {
    if (!document.body) {
      return 'pending';
    }

    // 样式始终注入：src/loading.tsx 在登录成功等过渡中复用同一套 .axv-boot 视觉，
    // 即使本次跳过启动占位（应用已渲染）也要保证样式存在。
    if (!document.getElementById(STYLE_ID)) {
      const style = document.createElement('style');
      style.id = STYLE_ID;
      style.textContent = STYLE;
      document.head.appendChild(style);
    }

    if (document.getElementById(BOOT_ID)) {
      return 'done';
    }
    // 应用已经渲染出内容时不再展示占位，避免覆盖可用页面。
    const root = document.querySelector('#root');
    if (root && root.innerHTML !== '') {
      return 'done';
    }

    const boot = document.createElement('div');
    boot.id = BOOT_ID;
    boot.className = 'axv-boot';
    boot.setAttribute('role', 'status');
    boot.setAttribute('aria-live', 'polite');
    boot.innerHTML = MARKUP;
    document.body.appendChild(boot);
    return 'done';
  };

  // 异步脚本可能先于 <body> 执行；umi.js 又是同步脚本，会推迟 DOMContentLoaded。
  // 因此不依赖 DOMContentLoaded，而是等 body 出现后再挂载。
  if (mount() === 'pending') {
    const observer = new MutationObserver(() => {
      if (mount() !== 'pending') {
        observer.disconnect();
      }
    });
    observer.observe(document.documentElement, {
      childList: true,
      subtree: true,
    });
  }
})();
