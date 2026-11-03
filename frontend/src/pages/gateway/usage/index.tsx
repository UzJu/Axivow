import { Card, Col, Row, Space, Statistic, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { getUsage } from '@/services/axivow/gateway';

type Usage = { requests: number; tokens: number; ttft_ms: number; blocked: number };

export default function GatewayUsagePage() {
  const [u, setU] = useState<Usage>({ requests: 0, tokens: 0, ttft_ms: 0, blocked: 0 });
  useEffect(() => {
    getUsage()
      .then(setU)
      .catch(() => setU({ requests: 0, tokens: 0, ttft_ms: 0, blocked: 0 }));
  }, []);
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Title level={3} style={{ margin: 0 }}>
        用量与健康
      </Typography.Title>
      <Typography.Text type="secondary">
        请求量、Token、成本，以及延迟分解、检测覆盖与流水线健康。
      </Typography.Text>
      <Row gutter={[16, 16]}>
        <Col span={6}><Card><Statistic title="请求数" value={u.requests} /></Card></Col>
        <Col span={6}><Card><Statistic title="Token" value={u.tokens} /></Card></Col>
        <Col span={6}><Card><Statistic title="TTFT (ms)" value={u.ttft_ms} /></Card></Col>
        <Col span={6}><Card><Statistic title="阻断" value={u.blocked} /></Card></Col>
      </Row>
    </Space>
  );
}
