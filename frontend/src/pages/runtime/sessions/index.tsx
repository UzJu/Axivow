import SessionBrowser from './SessionBrowser';

/** Agent 会话浏览器入口；URL 中的 :id 深链也复用同一列表与工作区。 */
export default function RuntimeSessionsPage() {
  return <SessionBrowser />;
}
