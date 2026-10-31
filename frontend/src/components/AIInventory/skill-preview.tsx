import { Link, request } from '@umijs/max';
import {
  Alert,
  Button,
  Drawer,
  Empty,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';

type PreviewFile = {
  path: string;
  size: number;
  content?: string;
  truncated?: boolean;
  binary?: boolean;
};

type Preview = {
  asset_id: string;
  sha256: string;
  files: PreviewFile[];
  truncated: boolean;
};

function fileName(path: string) {
  return path.split('/').filter(Boolean).pop() ?? path;
}

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

/**
 * Read-only preview of the uploaded Skill archive. The backend returns bounded
 * text files; binary entries are listed without content.
 */
export function SkillPreviewDrawer({
  assetId,
  name,
  open,
  onClose,
}: {
  assetId?: string;
  name: string;
  open: boolean;
  onClose: () => void;
}) {
  const [data, setData] = useState<Preview | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (!open || !assetId) return;
    let active = true;
    setLoading(true);
    setError('');
    setData(null);
    request<Preview>(`/api/v1/assets/${assetId}/content?format=preview`)
      .then((resp) => {
        if (active) setData(resp);
      })
      .catch((err) => {
        if (active)
          setError(err instanceof Error ? err.message : 'Skill 内容加载失败');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open, assetId]);

  const files = data?.files ?? [];
  const textFiles = files.filter(
    (file) => !file.binary && typeof file.content === 'string',
  );
  const defaultKey =
    textFiles.find((file) => /SKILL\.md$/i.test(file.path))?.path ??
    textFiles[0]?.path ??
    'files';

  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={
        <Space size={8}>
          <span>{name}</span>
          <Tag>Skill</Tag>
        </Space>
      }
      size="large"
      styles={{ wrapper: { width: 'min(960px, 100vw)' } }}
    >
      {loading && (
        <div className="skill-preview-state">
          <Spin />
        </div>
      )}
      {!loading && error && <Alert type="error" showIcon title={error} />}
      {!loading && !error && files.length === 0 && (
        <Empty description="该 Skill 还没有上传内容；Agent 上传后即可在这里查看。" />
      )}
      {!loading && !error && files.length > 0 && (
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          <Space wrap size={12}>
            <Typography.Text type="secondary">
              {files.length} 个文件
            </Typography.Text>
            <Typography.Text type="secondary" className="inventory-mono">
              {data?.sha256.slice(0, 12)}
            </Typography.Text>
            {data?.truncated && <Tag color="orange">预览已截断</Tag>}
            {assetId && (
              <Link to={`/skills/${assetId}`}>
                <Button size="small" type="link">
                  查看检测结果
                </Button>
              </Link>
            )}
          </Space>
          <Tabs
            defaultActiveKey={defaultKey}
            items={[
              ...textFiles.map((file) => ({
                key: file.path,
                label: fileName(file.path),
                children: (
                  <pre className="skill-preview-code">
                    {file.content}
                    {file.truncated ? '\n…（文件较大，预览已截断）' : ''}
                  </pre>
                ),
              })),
              {
                key: 'files',
                label: `全部文件 · ${files.length}`,
                children: (
                  <Table<PreviewFile>
                    size="small"
                    rowKey="path"
                    dataSource={files}
                    pagination={false}
                    columns={[
                      {
                        title: '路径',
                        dataIndex: 'path',
                        render: (value) => (
                          <span className="inventory-mono">{value}</span>
                        ),
                      },
                      {
                        title: '大小',
                        width: 110,
                        render: (_, file) => formatSize(file.size),
                      },
                      {
                        title: '类型',
                        width: 100,
                        render: (_, file) =>
                          file.binary ? <Tag>二进制</Tag> : <Tag>文本</Tag>,
                      },
                    ]}
                  />
                ),
              },
            ]}
          />
        </Space>
      )}
    </Drawer>
  );
}
