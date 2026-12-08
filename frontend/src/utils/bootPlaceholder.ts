const BOOT_ID = 'axivow-boot';
const ROUTE_LOADING_CLASS = 'axivow-route-loading';

/**
 * 移除 public/scripts/loading.js 注入的启动占位。
 *
 * 占位挂在 body 上、位于 #root 之外，React 挂载不会清掉它。loading.js 是异步脚本，
 * 占位可能在 React 渲染前后的任意时刻插入：初始化时检查一次、或只观察 #root，
 * 都会漏掉“占位晚于初始化才插入”的顺序，导致已渲染的页面被全屏占位永久盖住。
 * 因此同时观察 #root 内容和 body 中的占位插入，两者都就绪后才移除。
 */
export function removeBootPlaceholder(): void {
  if (typeof document === 'undefined') return;

  const root = document.getElementById('root');
  if (!root) return;

  // React 会先提交一层空壳容器，再渲染加载态/页面；仅凭子节点会提前移除占位。
  // 以“有可见文本且路由加载态已结束”作为内容就绪的判断：路由仍在校加载时，
  // 启动占位继续全屏显示，避免在布局刚出现、页面内容未就绪时提前淡出。
  const hasContent = () =>
    (root.textContent?.trim().length ?? 0) > 0 &&
    !root.querySelector(`.${ROUTE_LOADING_CLASS}`);

  const boot = () => document.getElementById(BOOT_ID);

  const remove = () => {
    const el = boot();
    if (!el) return;
    if (window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches) {
      el.remove();
      return;
    }
    // 占位与页面短暂交叉淡出，避免加载画面直接消失造成的跳变。
    el.style.pointerEvents = 'none';
    el.style.transition = 'opacity 180ms ease-out';
    el.style.opacity = '0';
    window.setTimeout(() => el.remove(), 200);
  };

  let rootObserver: MutationObserver;
  let bootObserver: MutationObserver | undefined;

  const finishIfReady = () => {
    if (!boot() || !hasContent()) return;
    rootObserver.disconnect();
    bootObserver?.disconnect();
    remove();
  };

  rootObserver = new MutationObserver(finishIfReady);
  rootObserver.observe(root, {
    childList: true,
    subtree: true,
    characterData: true,
  });

  if (!boot()) {
    bootObserver = new MutationObserver(finishIfReady);
    bootObserver.observe(document.body ?? document.documentElement, {
      childList: true,
    });
    // loading.js 会延迟 load 事件；load 之后不会再有占位插入，空等时停止观察。
    window.addEventListener(
      'load',
      () => {
        if (boot()) return;
        rootObserver.disconnect();
        bootObserver?.disconnect();
      },
      { once: true },
    );
  }

  finishIfReady();
}
