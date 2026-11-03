import { Card, Space, Typography } from 'antd';

export default function GatewayRoutesPage() {
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Title level={3} style={{ margin: 0 }}>
        模型与路由
      </Typography.Title>
      <Typography.Text type="secondary">
        Provider、路由与 streamingProfile 由控制面 Bundle 下发；当前版本先提供只读视图。
      </Typography.Text>
      <Card title="路由">
        <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
          尚未从控制面加载路由。发布 Bundle 后此处展示 Host、Path、协议、Provider 与
          experience/strict 流式策略。
        </Typography.Paragraph>
      </Card>
    </Space>
  );
}
