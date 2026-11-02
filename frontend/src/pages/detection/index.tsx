import MCPPage from '@/pages/mcp';

/**
 * MCP 检测入口复用 AI BOM 的 MCP 资产视图：当前平台尚未提供独立的 MCP
 * 静态检测任务，直接展示真实的 Server、版本、终端分布与调用观测，避免用
 * “尚未开放”的空页面掩盖已有数据。
 */
export default function MCPDetectionPage() {
  return <MCPPage />;
}
