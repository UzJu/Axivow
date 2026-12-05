import '../tailwind.css';

// 启动占位挂在 body 上、位于 #root 之外，React 挂载不会清掉它。
// 等 #root 真正渲染出内容（页面或路由加载态）后再移除，刷新过程只呈现一个加载画面。
function removeBootPlaceholder() {
  if (typeof document === 'undefined') return;

  const root = document.getElementById('root');
  if (!root || !document.getElementById('axivow-boot')) return;

  // React 会先提交一层空壳容器，再渲染加载态/页面；仅凭子节点会提前移除占位。
  // 以“有可见文本且路由加载态已结束”作为内容就绪的判断：路由仍在校加载时，
  // 启动占位继续全屏显示，避免在布局刚出现、页面内容未就绪时提前淡出。
  const hasContent = () =>
    (root.textContent?.trim().length ?? 0) > 0 &&
    !root.querySelector('.axivow-route-loading');

  const remove = () => {
    const boot = document.getElementById('axivow-boot');
    if (!boot) return;
    if (window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches) {
      boot.remove();
      return;
    }
    // 占位与页面短暂交叉淡出，避免加载画面直接消失造成的跳变。
    boot.style.pointerEvents = 'none';
    boot.style.transition = 'opacity 180ms ease-out';
    boot.style.opacity = '0';
    window.setTimeout(() => boot.remove(), 200);
  };

  if (hasContent()) {
    remove();
    return;
  }

  const observer = new MutationObserver(() => {
    if (hasContent()) {
      observer.disconnect();
      remove();
    }
  });
  observer.observe(root, {
    childList: true,
    subtree: true,
    characterData: true,
  });
}

removeBootPlaceholder();
