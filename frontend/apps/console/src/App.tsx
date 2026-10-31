import { Layout, Menu, Tag, Typography } from 'antd';
import { NavLink, Navigate, Route, Routes, useLocation } from 'react-router';
import { PageFrame } from '@axivow/ui';

const sections = [
  { key: '/overview', label: '安全总览' },
  { key: '/agents', label: 'AI Agent 资产' },
  { key: '/runtime', label: '运行时事件' },
  { key: '/components', label: 'Skill 与集成' },
];

function PlaceholderPage({ title }: { title: string }) {
  return (
    <PageFrame title={title} description="页面骨架已就绪，业务数据将在连接 Backend API 后接入。">
      <div className="empty-panel">
        <Typography.Text type="secondary">当前为前端脚手架，尚未加载企业数据。</Typography.Text>
      </div>
    </PageFrame>
  );
}

export default function App() {
  const location = useLocation();
  const selectedKey = sections.some((section) => section.key === location.pathname)
    ? location.pathname
    : '/overview';

  return (
    <Layout className="console-layout">
      <Layout.Sider className="console-sider" width={240} breakpoint="lg" collapsedWidth={72}>
        <div className="brand-lockup">
          <span className="brand-mark">A</span>
          <div className="brand-copy">
            <Typography.Text strong>Axivow</Typography.Text>
            <Typography.Text type="secondary">AI 安全平台</Typography.Text>
          </div>
        </div>
        <Menu
          mode="inline"
          selectedKeys={[selectedKey]}
          items={sections.map((section) => ({
            key: section.key,
            label: <NavLink to={section.key}>{section.label}</NavLink>,
          }))}
        />
        <div className="sider-footer">
          <Tag color="blue">首批适配 Claude Code</Tag>
          <Typography.Text type="secondary">通用 AI Agent 架构</Typography.Text>
        </div>
      </Layout.Sider>
      <Layout>
        <Layout.Header className="console-header">
          <Typography.Text type="secondary">企业安全控制台</Typography.Text>
          <Typography.Text type="secondary">自托管实例</Typography.Text>
        </Layout.Header>
        <Layout.Content className="console-content">
          <Routes>
            <Route path="/" element={<Navigate to="/overview" replace />} />
            <Route path="/overview" element={<PlaceholderPage title="安全总览" />} />
            <Route path="/agents" element={<PlaceholderPage title="AI Agent 资产" />} />
            <Route path="/runtime" element={<PlaceholderPage title="运行时事件" />} />
            <Route path="/components" element={<PlaceholderPage title="Skill 与集成" />} />
            <Route path="*" element={<Navigate to="/overview" replace />} />
          </Routes>
        </Layout.Content>
      </Layout>
    </Layout>
  );
}
