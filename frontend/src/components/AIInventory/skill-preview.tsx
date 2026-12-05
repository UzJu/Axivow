import {
  CodeOutlined,
  FileImageOutlined,
  FileMarkdownOutlined,
  FileOutlined,
  FileTextOutlined,
  FolderOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { getIntl, request, useIntl } from '@umijs/max';
import type { TreeDataNode } from 'antd';
import { Alert, Drawer, Empty, Input, Spin, Tag, Tree, Typography } from 'antd';
import { type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';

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

const { DirectoryTree } = Tree;

const CODE_EXTENSIONS = new Set([
  'bash',
  'c',
  'cpp',
  'go',
  'h',
  'java',
  'js',
  'jsx',
  'php',
  'ps1',
  'py',
  'pyi',
  'rb',
  'rs',
  'sh',
  'sql',
  'toml',
  'ts',
  'tsx',
]);

const IMAGE_EXTENSIONS = new Set([
  'bmp',
  'gif',
  'ico',
  'jpeg',
  'jpg',
  'png',
  'svg',
  'webp',
]);

function fileName(path: string) {
  return path.split('/').filter(Boolean).pop() ?? path;
}

function fileExtension(path: string) {
  const name = fileName(path);
  const dot = name.lastIndexOf('.');
  return dot > 0 ? name.slice(dot + 1).toLowerCase() : '';
}

/** SKILL.md 是 Agent 加载的入口文件，在树中固定排第一并标记。 */
function isEntryFile(path: string) {
  return /^skill\.md$/i.test(fileName(path));
}

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

function fileIcon(file: PreviewFile): ReactNode {
  if (isEntryFile(file.path)) {
    return <FileMarkdownOutlined style={{ color: 'var(--inv-codex)' }} />;
  }
  const ext = fileExtension(file.path);
  if (file.binary) {
    return IMAGE_EXTENSIONS.has(ext) ? <FileImageOutlined /> : <FileOutlined />;
  }
  if (ext === 'md' || ext === 'mdx') return <FileMarkdownOutlined />;
  if (CODE_EXTENSIONS.has(ext)) return <CodeOutlined />;
  return <FileTextOutlined />;
}

type FileTreeNode = Omit<TreeDataNode, 'children' | 'title'> & {
  title: string;
  children?: FileTreeNode[];
  file?: PreviewFile;
  path?: string;
  entry?: boolean;
};

type DirNode = {
  path: string;
  dirs: Map<string, DirNode>;
  files: PreviewFile[];
};

function fileNode(file: PreviewFile): FileTreeNode {
  return {
    key: `file:${file.path}`,
    title: fileName(file.path),
    isLeaf: true,
    icon: fileIcon(file),
    file,
    path: file.path,
    entry: isEntryFile(file.path),
  };
}

function sortFiles(files: PreviewFile[]) {
  return [...files].sort((a, b) => {
    const entryDelta =
      Number(isEntryFile(b.path)) - Number(isEntryFile(a.path));
    if (entryDelta !== 0) return entryDelta;
    return fileName(a.path).localeCompare(fileName(b.path));
  });
}

/**
 * 把后端返回的扁平文件路径还原成目录树。只有一层包裹目录（如
 * `skill-creator/...`）时收起该层，抽屉标题已经说明了 Skill 名称。
 */
function buildFileTree(files: PreviewFile[]): FileTreeNode[] {
  const root: DirNode = { path: '', dirs: new Map(), files: [] };
  for (const file of files) {
    const segments = file.path.split('/').filter(Boolean);
    segments.pop(); // 文件名不属于目录层级
    let dir = root;
    for (const segment of segments) {
      let child = dir.dirs.get(segment);
      if (!child) {
        child = {
          path: dir.path ? `${dir.path}/${segment}` : segment,
          dirs: new Map(),
          files: [],
        };
        dir.dirs.set(segment, child);
      }
      dir = child;
    }
    dir.files.push(file);
  }

  const toNodes = (dir: DirNode): FileTreeNode[] => {
    const dirNodes = [...dir.dirs.values()]
      .sort((a, b) => a.path.localeCompare(b.path))
      .map((child) => ({
        key: `dir:${child.path}`,
        title: fileName(child.path),
        icon: <FolderOutlined />,
        selectable: false,
        children: toNodes(child),
      }));
    return [...dirNodes, ...sortFiles(dir.files).map(fileNode)];
  };

  let nodes = toNodes(root);
  while (nodes.length === 1 && nodes[0].children?.length) {
    nodes = nodes[0].children;
  }
  return nodes;
}

function renderTreeNode(node: TreeDataNode): ReactNode {
  const data = node as FileTreeNode;
  if (!data.file) return data.title;
  return (
    <span className="skill-tree-file">
      <span className="skill-tree-name" title={data.file.path}>
        {data.title}
      </span>
      {data.entry && (
        <span className="skill-tree-entry">
          {getIntl().formatMessage({
            id: 'component.aiInventory.skillPreview.entry',
            defaultMessage: '入口',
          })}
        </span>
      )}
      <span className="skill-tree-size">{formatSize(data.file.size)}</span>
    </span>
  );
}

export type SkillPreviewHighlight = {
  file: string;
  line?: number | null;
} | null;

/**
 * Read-only preview of one Skill archive version. The backend returns bounded
 * UTF-8 text files; binary entries are listed without content. Line numbers
 * are rendered client-side, and a finding location can be highlighted.
 */
export function SkillContentPanel({
  assetId,
  contentHash,
  highlight,
  height,
}: {
  assetId?: string;
  /** Immutable content hash; omitted means the asset's current version. */
  contentHash?: string;
  highlight?: SkillPreviewHighlight;
  height?: number | string;
}) {
  const intl = useIntl();
  const [data, setData] = useState<Preview | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [selectedPath, setSelectedPath] = useState('');
  const [fileQuery, setFileQuery] = useState('');
  const hitRef = useRef<HTMLLIElement | null>(null);

  useEffect(() => {
    if (!assetId) return;
    let active = true;
    setLoading(true);
    setError('');
    setData(null);
    setSelectedPath('');
    const params = new URLSearchParams({ format: 'preview' });
    if (contentHash) params.set('content_hash', contentHash);
    request<Preview>(`/api/v1/assets/${assetId}/content?${params}`)
      .then((resp) => {
        if (active) setData(resp);
      })
      .catch((err) => {
        if (active)
          setError(
            err instanceof Error
              ? err.message
              : intl.formatMessage({
                  id: 'component.aiInventory.skillPreview.loadFailed',
                  defaultMessage: 'Skill 内容加载失败',
                }),
          );
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [assetId, contentHash]);

  const files = useMemo(() => data?.files ?? [], [data]);
  const fileSearch = useDebouncedValue(fileQuery, 300).trim().toLowerCase();
  const visibleFiles = useMemo(
    () =>
      fileSearch
        ? files.filter((file) => file.path.toLowerCase().includes(fileSearch))
        : files,
    [files, fileSearch],
  );
  const treeData = useMemo(() => buildFileTree(visibleFiles), [visibleFiles]);
  const defaultPath =
    files.find((file) => isEntryFile(file.path) && !file.binary)?.path ??
    files.find((file) => !file.binary)?.path ??
    files[0]?.path ??
    '';
  // 发现定位优先：命中文件存在时直接打开它；用户仍可在文件树中切换。
  const highlightedFile =
    highlight && files.some((file) => file.path === highlight.file)
      ? highlight.file
      : '';
  useEffect(() => {
    if (highlightedFile) setSelectedPath(highlightedFile);
  }, [highlightedFile, data]);
  const activePath =
    selectedPath && files.some((file) => file.path === selectedPath)
      ? selectedPath
      : highlightedFile || defaultPath;
  const activeFile = files.find((file) => file.path === activePath) ?? null;

  const hitLine =
    highlight &&
    activeFile &&
    activeFile.path === highlight.file &&
    typeof highlight.line === 'number'
      ? highlight.line
      : undefined;
  const lines = useMemo(
    () => (activeFile?.content ?? '').split('\n'),
    [activeFile],
  );
  const hitOutOfRange =
    typeof hitLine === 'number' && (hitLine < 1 || hitLine > lines.length);
  const missingFile = highlight?.file
    ? !files.some((file) => file.path === highlight.file)
    : false;

  useEffect(() => {
    if (!hitRef.current) return;
    const handle = requestAnimationFrame(() => {
      hitRef.current?.scrollIntoView({ block: 'center' });
    });
    return () => cancelAnimationFrame(handle);
  }, [activePath, hitLine, data]);

  return (
    <div className="skill-preview-layout" style={{ height }}>
      {(missingFile || hitOutOfRange) && (
        <div className="skill-preview-meta">
          {missingFile && (
            <Tag color="orange">
              {intl.formatMessage({
                id: 'component.aiInventory.skillPreview.fileMissing',
                defaultMessage: '报告中记录的文件不在该版本归档内',
              })}
            </Tag>
          )}
          {hitOutOfRange && (
            <Tag color="orange">
              {intl.formatMessage({
                id: 'component.aiInventory.skillPreview.lineOutOfRange',
                defaultMessage: '报告行号超出文件范围',
              })}
            </Tag>
          )}
        </div>
      )}
      {loading && (
        <div className="skill-preview-state">
          <Spin />
        </div>
      )}
      {!loading && error && <Alert type="error" showIcon title={error} />}
      {!loading && !error && files.length === 0 && (
        <Empty
          description={intl.formatMessage({
            id: 'component.aiInventory.skillPreview.empty',
            defaultMessage:
              '该 Skill 版本还没有可预览内容；Agent 上传后即可查看。',
          })}
        />
      )}
      {!loading && !error && files.length > 0 && (
        <>
          <div className="skill-preview-meta">
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'component.aiInventory.skillPreview.fileCount',
                  defaultMessage: '{count} 个文件',
                },
                { count: files.length },
              )}
            </Typography.Text>
            <Typography.Text type="secondary" className="inventory-mono">
              {data?.sha256.slice(0, 12)}
            </Typography.Text>
            {data?.truncated && (
              <Tag color="orange">
                {intl.formatMessage({
                  id: 'component.aiInventory.skillPreview.truncated',
                  defaultMessage: '预览已截断',
                })}
              </Tag>
            )}
          </div>
          <div className="skill-preview-body">
            <aside className="skill-preview-side">
              <Input
                aria-label={intl.formatMessage({
                  id: 'component.aiInventory.skillPreview.searchAria',
                  defaultMessage: '搜索文件',
                })}
                prefix={<SearchOutlined />}
                placeholder={intl.formatMessage({
                  id: 'component.aiInventory.skillPreview.searchPlaceholder',
                  defaultMessage: '搜索文件路径',
                })}
                allowClear
                value={fileQuery}
                onChange={(event) => setFileQuery(event.target.value)}
                style={{ marginBottom: 8 }}
              />
              {visibleFiles.length === 0 ? (
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'component.aiInventory.skillPreview.noMatchingFiles',
                    defaultMessage: '没有匹配的文件',
                  })}
                </Typography.Text>
              ) : (
                <DirectoryTree
                  showIcon
                  blockNode
                  defaultExpandAll
                  height={height ? undefined : 520}
                  selectedKeys={activePath ? [`file:${activePath}`] : []}
                  onSelect={(_, info) => {
                    const node = info.node as FileTreeNode;
                    if (node.path) setSelectedPath(node.path);
                  }}
                  titleRender={renderTreeNode}
                  treeData={treeData}
                />
              )}
            </aside>
            <section className="skill-preview-main">
              {activeFile ? (
                <>
                  <div className="skill-preview-filebar">
                    <span
                      className="skill-preview-path inventory-mono"
                      title={activeFile.path}
                    >
                      {activeFile.path}
                    </span>
                    <span className="skill-preview-filesize inventory-mono">
                      {formatSize(activeFile.size)}
                    </span>
                    {activeFile.binary && (
                      <Tag>
                        {intl.formatMessage({
                          id: 'component.aiInventory.skillPreview.binary',
                          defaultMessage: '二进制',
                        })}
                      </Tag>
                    )}
                    {activeFile.truncated && (
                      <Tag color="orange">
                        {intl.formatMessage({
                          id: 'component.aiInventory.skillPreview.truncatedTag',
                          defaultMessage: '已截断',
                        })}
                      </Tag>
                    )}
                  </div>
                  {activeFile.binary ? (
                    <Empty
                      className="skill-preview-binary"
                      description={intl.formatMessage({
                        id: 'component.aiInventory.skillPreview.binaryNoPreview',
                        defaultMessage: '二进制文件不支持预览',
                      })}
                    />
                  ) : (
                    <div
                      className="skill-preview-scroll"
                      key={`${activeFile.path}:${contentHash ?? ''}`}
                    >
                      <ol
                        className="skill-code-lines"
                        aria-label={intl.formatMessage(
                          {
                            id: 'component.aiInventory.skillPreview.fileContentAria',
                            defaultMessage: '{path} 文件内容',
                          },
                          { path: activeFile.path },
                        )}
                      >
                        {lines.map((line, index) => {
                          const number = index + 1;
                          const hit = number === hitLine;
                          return (
                            <li
                              key={number}
                              ref={hit ? hitRef : undefined}
                              className={`skill-code-line${hit ? ' is-hit' : ''}`}
                            >
                              <span className="skill-line-no" aria-hidden>
                                {number}
                              </span>
                              <span className="skill-line-text">
                                {line || ' '}
                              </span>
                            </li>
                          );
                        })}
                      </ol>
                      {activeFile.truncated && (
                        <Typography.Text type="secondary">
                          {intl.formatMessage({
                            id: 'component.aiInventory.skillPreview.fileTruncated',
                            defaultMessage:
                              '文件较大，预览已截断；行号只覆盖已返回内容。',
                          })}
                        </Typography.Text>
                      )}
                    </div>
                  )}
                </>
              ) : (
                <Empty
                  className="skill-preview-binary"
                  description={intl.formatMessage({
                    id: 'component.aiInventory.skillPreview.selectFile',
                    defaultMessage: '在左侧选择一个文件查看内容',
                  })}
                />
              )}
            </section>
          </div>
        </>
      )}
    </div>
  );
}

/**
 * Standalone drawer wrapper kept for views that open a Skill preview directly
 * (endpoint inventory). The asset detail drawer embeds `SkillContentPanel`
 * inside its 内容 tab instead of nesting another drawer.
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
  return (
    <Drawer
      open={open}
      onClose={onClose}
      rootClassName="skill-preview-drawer"
      title={
        <span className="skill-preview-title">
          <span>{name}</span>
          <Tag>Skill</Tag>
        </span>
      }
      size="large"
      styles={{
        wrapper: { width: 'min(1080px, 100vw)' },
        body: {
          padding: 0,
          overflow: 'hidden',
          display: 'flex',
          flexDirection: 'column',
        },
      }}
    >
      <SkillContentPanel assetId={assetId} />
    </Drawer>
  );
}
