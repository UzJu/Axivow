import type { ReactNode } from 'react';
import { Space, Typography } from 'antd';

export interface PageFrameProps {
  title: string;
  description?: string;
  children: ReactNode;
}

export function PageFrame({ title, description, children }: PageFrameProps) {
  return (
    <Space direction="vertical" size={24} style={{ display: 'flex' }}>
      <div>
        <Typography.Title level={2} style={{ margin: 0 }}>
          {title}
        </Typography.Title>
        {description ? <Typography.Paragraph type="secondary">{description}</Typography.Paragraph> : null}
      </div>
      {children}
    </Space>
  );
}
