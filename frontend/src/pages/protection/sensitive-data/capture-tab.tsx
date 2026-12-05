import { Descriptions, Form, Space, Switch, Tag, Typography } from 'antd';
import type { SensitiveProtectionSnapshot } from '@/services/axivow/sensitive-protection';

type Props = {
  captureOriginal: boolean;
  published: SensitiveProtectionSnapshot | null;
  canDraft: boolean;
  onChange: (checked: boolean) => void;
};

/**
 * 采集设置：原文样本开关属于发布内容，保存草稿不会改变当前已发布版本。
 */
export default function CaptureTab({
  captureOriginal,
  published,
  canDraft,
  onChange,
}: Props) {
  const publishedValue = published ? published.capture_original : null;
  const differs = published !== null && publishedValue !== captureOriginal;

  return (
    <Space orientation="vertical" size={16} style={{ display: 'flex' }}>
      <Descriptions
        size="small"
        column={3}
        items={[
          {
            key: 'published',
            label: '当前已发布',
            children:
              publishedValue === null ? (
                <Tag>尚未发布</Tag>
              ) : (
                <Tag color={publishedValue ? 'orange' : 'default'}>
                  {publishedValue ? '开启' : '关闭'}
                </Tag>
              ),
          },
          {
            key: 'draft',
            label: '草稿',
            children: (
              <Tag color={captureOriginal ? 'orange' : 'default'}>
                {captureOriginal ? '开启' : '关闭'}
              </Tag>
            ),
          },
          {
            key: 'state',
            label: '状态',
            children: differs ? (
              <Tag color="warning">草稿变更，待发布</Tag>
            ) : (
              <Typography.Text type="secondary">
                {published ? '与已发布一致' : '尚未创建已发布版本'}
              </Typography.Text>
            ),
          },
        ]}
      />

      {!published ? (
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          尚未发布：Agent 使用内置分类并默认采集原文；发布后以本页设置为准。
        </Typography.Paragraph>
      ) : null}

      <Form layout="vertical" disabled={!canDraft}>
        <Form.Item
          label="采集命中原文样本"
          extra="命中时最多采集 512 字节原文，明文写入事件存储；发布后生效。"
        >
          <Space size={12} align="center">
            <Switch
              checked={captureOriginal}
              onChange={onChange}
              aria-label="采集命中原文样本"
            />
            <Typography.Text>
              {captureOriginal
                ? '开启：上报截断原文样本'
                : '关闭：只上报脱敏后内容'}
            </Typography.Text>
          </Space>
        </Form.Item>
      </Form>

      {differs ? (
        <Typography.Paragraph style={{ marginBottom: 0 }}>
          <Typography.Text strong type="warning">
            当前已发布版本仍为「{publishedValue ? '开启' : '关闭'}」
          </Typography.Text>
          <br />
          <Typography.Text type="secondary">
            发布后才下发；发布成功不等于终端已应用。
          </Typography.Text>
        </Typography.Paragraph>
      ) : null}

      <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
        仅 dlp:reveal 可查看原文，查看写审计；保留期跟随事件存储。
      </Typography.Paragraph>
    </Space>
  );
}
