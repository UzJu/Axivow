import {
  AppleOutlined,
  CopyOutlined,
  DownloadOutlined,
  KeyOutlined,
  LinuxOutlined,
  ReloadOutlined,
  UploadOutlined,
  WarningOutlined,
  WindowsOutlined,
} from '@ant-design/icons';
import { useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Collapse,
  Descriptions,
  Drawer,
  Segmented,
  Space,
  Tag,
  Tooltip,
  TreeSelect,
  Typography,
  Upload,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { AgentRelease } from '@/services/ant-design-pro/api';
import { listAgentReleases } from '@/services/ant-design-pro/api';
import type { Department } from '@/services/axivow/departments';
import { listDepartments } from '@/services/axivow/departments';
import {
  getInstallSettings,
  publishAgentReleaseBundle,
  rotateInstallKey,
} from './service';
import './install-drawer.less';

const { Text } = Typography;

const OS_OPTIONS = [
  {
    value: 'darwin',
    label: 'macOS',
    icon: (
      <span aria-hidden="true">
        <AppleOutlined />
      </span>
    ),
  },
  {
    value: 'linux',
    label: 'Linux',
    icon: (
      <span aria-hidden="true">
        <LinuxOutlined />
      </span>
    ),
  },
  {
    value: 'windows',
    label: 'Windows',
    icon: (
      <span aria-hidden="true">
        <WindowsOutlined />
      </span>
    ),
  },
];

const ARCH_OPTIONS = [
  { value: 'arm64', label: 'arm64' },
  { value: 'amd64', label: 'x86_64' },
];

interface Props {
  open: boolean;
  onClose: () => void;
}

export default function InstallAgentDrawer({ open, onClose }: Props) {
  const intl = useIntl();
  const { message } = App.useApp();
  const commandRef = useRef<HTMLPreElement>(null);
  const { initialState } = useModel('@@initialState');
  const canPublish =
    initialState?.currentUser?.permissions?.includes('agent_releases:write') ??
    false;
  const canRotateKey =
    initialState?.currentUser?.permissions?.includes('install_keys:write') ??
    false;
  const [osName, setOsName] = useState('darwin');
  const [arch, setArch] = useState('arm64');
  const [releases, setReleases] = useState<AgentRelease[]>([]);
  const [loading, setLoading] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [installKey, setInstallKey] = useState('');
  const [keyPrefix, setKeyPrefix] = useState('');
  const [keyLoading, setKeyLoading] = useState(false);
  const [keyError, setKeyError] = useState('');
  const [rotating, setRotating] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [departmentId, setDepartmentId] = useState<string | undefined>();
  const [departmentName, setDepartmentName] = useState('');
  const [departments, setDepartments] = useState<Department[]>([]);
  const [departmentError, setDepartmentError] = useState('');

  const loadInstallSettings = useCallback(async (deptId?: string) => {
    setKeyLoading(true);
    setKeyError('');
    try {
      const settings = await getInstallSettings(deptId);
      setInstallKey(settings.key);
      setKeyPrefix(settings.prefix);
      setDepartmentName(settings.department_name ?? '');
    } catch (err) {
      setKeyError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.endpoints.install.loadKeyFailed',
              defaultMessage: '加载安装密钥失败',
            }),
      );
    } finally {
      setKeyLoading(false);
    }
  }, [intl]);

  const loadDepartments = useCallback(async () => {
    setDepartmentError('');
    try {
      const response = await listDepartments();
      setDepartments(response.items);
    } catch (err) {
      setDepartmentError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.endpoints.install.departmentLoadFailed',
              defaultMessage: '加载部门失败',
            }),
      );
    }
  }, [intl]);

  const departmentTree = useMemo(() => {
    const byParent = new Map<string | null, Department[]>();
    for (const department of departments) {
      const siblings = byParent.get(department.parent_id) ?? [];
      siblings.push(department);
      byParent.set(department.parent_id, siblings);
    }
    type TreeNode = { value: string; title: string; children: TreeNode[] };
    const build = (parent: string | null): TreeNode[] =>
      (byParent.get(parent) ?? []).map((department) => ({
        value: department.id,
        title: department.name,
        children: build(department.id),
      }));
    return build(null);
  }, [departments]);

  const rotateKey = async () => {
    setRotating(true);
    try {
      const settings = await rotateInstallKey(departmentId);
      setInstallKey(settings.key);
      setKeyPrefix(settings.prefix);
      setDepartmentName(settings.department_name ?? '');
      message.success(
        intl.formatMessage({
          id: 'pages.endpoints.install.keyRotated',
          defaultMessage: '安装密钥已轮换，旧密钥立即失效',
        }),
      );
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.endpoints.install.rotateKeyFailed',
              defaultMessage: '轮换安装密钥失败',
            }),
      );
    } finally {
      setRotating(false);
    }
  };

  const refresh = () => {
    setLoading(true);
    setLoadError('');
    listAgentReleases()
      .then((data) => setReleases(data.items))
      .catch((err: unknown) =>
        setLoadError(
          err instanceof Error
            ? err.message
            : intl.formatMessage({
                id: 'pages.endpoints.install.loadReleasesFailed',
                defaultMessage: '加载发布信息失败',
              }),
        ),
      )
      .finally(() => setLoading(false));
  };

  const publishBundle = async (file: File) => {
    setPublishing(true);
    try {
      const resp = await publishAgentReleaseBundle(file);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.endpoints.install.publishSuccess',
            defaultMessage: '已发布 {count} 个制品',
          },
          { count: resp.published.length },
        ),
      );
      refresh();
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.endpoints.install.publishFailed',
              defaultMessage: '发布制品失败',
            }),
      );
    } finally {
      setPublishing(false);
    }
  };

  const release = useMemo(
    () => releases.find((r) => r.os === osName && r.arch === arch),
    [releases, osName, arch],
  );

  useEffect(() => {
    if (!releases.length) return;
    if (releases.some((r) => r.os === osName && r.arch === arch)) return;
    const fallback = releases.find((r) => r.os === osName);
    if (fallback) setArch(fallback.arch);
  }, [releases, osName, arch]);

  // 打开抽屉即加载发布信息、部门树和当前范围的安装密钥；用户不需要点击生成。
  useEffect(() => {
    if (!open) return;
    refresh();
    void loadDepartments();
    // refresh 每次渲染重新创建，只应随 open 触发一次。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, loadDepartments]);

  // 切换部门后重新获取该部门专属的安装密钥并重建命令。
  useEffect(() => {
    if (!open) return;
    void loadInstallSettings(departmentId);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, departmentId]);

  const downloadUrl = release
    ? `/api/v1/agent-releases/${release.version}/${release.os}/${release.arch}`
    : '';
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  // 部署命令内嵌可复用安装密钥；打开抽屉即自动获取，用户不需要生成或输入。
  const unixOneLiner = installKey
    ? `curl -fsSL ${origin}/api/v1/install/agent.sh | sudo sh -s -- --install-key ${installKey}`
    : `curl -fsSL ${origin}/api/v1/install/agent.sh | sudo sh`;
  const windowsOneLiner = installKey
    ? `irm ${origin}/api/v1/install/agent.ps1?download=1 -OutFile agent.ps1\npowershell -ExecutionPolicy Bypass -File .\\agent.ps1 -InstallKey ${installKey}`
    : `irm ${origin}/api/v1/install/agent.ps1 | iex`;
  const command = osName === 'windows' ? windowsOneLiner : unixOneLiner;

  const reviewComment = installKey
    ? intl.formatMessage({
        id: 'pages.endpoints.install.reviewCommandWithKey',
        defaultMessage: '# 先下载脚本审阅，再执行（命令已包含安装密钥）',
      })
    : intl.formatMessage({
        id: 'pages.endpoints.install.reviewCommand',
        defaultMessage: '# 先下载脚本审阅，再执行',
      });

  const unixCommands = installKey
    ? `${reviewComment}
curl -fsSL '${origin}/api/v1/install/agent.sh' -o agent.sh
less agent.sh
sudo sh agent.sh --install-key ${installKey}`
    : `${reviewComment}
curl -fsSL '${origin}/api/v1/install/agent.sh' -o agent.sh
less agent.sh
sudo sh agent.sh`;

  // download=1 让脚本带 UTF-8 BOM：Windows PowerShell 5.1 对无 BOM 的 .ps1
  // 按系统 ANSI 代码页解码，中文提示会乱码并导致解析失败。
  const windowsCommands = installKey
    ? `${reviewComment}
Invoke-WebRequest -Uri '${origin}/api/v1/install/agent.ps1?download=1' -OutFile agent.ps1
notepad agent.ps1
powershell -ExecutionPolicy Bypass -File .\\agent.ps1 -InstallKey ${installKey}`
    : `${reviewComment}
Invoke-WebRequest -Uri '${origin}/api/v1/install/agent.ps1?download=1' -OutFile agent.ps1
notepad agent.ps1
powershell -ExecutionPolicy Bypass -File .\\agent.ps1`;

  const manualCommands = osName === 'windows' ? windowsCommands : unixCommands;

  const copyCommand = useCallback(
    async (text: string) => {
      // HTTPS 或 localhost 是安全上下文，剪贴板 API 可可靠写入。
      if (
        typeof window !== 'undefined' &&
        window.isSecureContext &&
        navigator.clipboard?.writeText
      ) {
        try {
          await navigator.clipboard.writeText(text);
          message.success(
            intl.formatMessage({
              id: 'pages.endpoints.install.copied',
              defaultMessage: '已复制',
            }),
          );
          return;
        } catch {
          // 继续退化到选区方式。
        }
      }
      // HTTP 局域网访问不是安全上下文：浏览器会禁止程序化写剪贴板，
      // execCommand 也可能“返回成功但没有写入”。这里改为选中命令本身，
      // 由用户按系统复制快捷键完成，保证复制内容就是命令。
      const pre = commandRef.current;
      const selection =
        typeof window === 'undefined' ? null : window.getSelection();
      if (pre && selection) {
        const range = document.createRange();
        range.selectNodeContents(pre);
        selection.removeAllRanges();
        selection.addRange(range);
        message.info(
          intl.formatMessage({
            id: 'pages.endpoints.install.selectionHint',
            defaultMessage: '已选中命令，请按 Ctrl+C（macOS 为 Cmd+C）复制',
          }),
        );
        return;
      }
      message.error(
        intl.formatMessage({
          id: 'pages.endpoints.install.selectManually',
          defaultMessage: '请手动选择命令后复制',
        }),
      );
    },
    [message, intl],
  );

  // 构建来源只作信息展示：本地构建仅校验 SHA-256 完整性，不代表也已启用
  // 供应链签名（公钥、脚本与制品同源时签名不构成额外信任）。
  const isLocalBuild = release?.signing_identity === 'local-unsigned';

  return (
    <Drawer
      title={
        <div className="install-title">
          <span>
            {intl.formatMessage({
              id: 'pages.endpoints.install.title',
              defaultMessage: '注册并安装 Agent',
            })}
          </span>
          <small>
            {intl.formatMessage({
              id: 'pages.endpoints.install.subtitle',
              defaultMessage: '一条命令完成下载、校验、安装与注册',
            })}
          </small>
        </div>
      }
      open={open}
      onClose={onClose}
      size="large"
      styles={{ wrapper: { width: 'min(780px, 100vw)' } }}
    >
      <div className="install-sheet">
        <section className="install-block">
          <header className="install-block-head">
            <div className="install-step-label">
              <span>01</span>
              {intl.formatMessage({
                id: 'pages.endpoints.install.stepPlatform',
                defaultMessage: '选择平台',
              })}
            </div>
            <h2>
              {intl.formatMessage({
                id: 'pages.endpoints.install.platformHeading',
                defaultMessage: '平台与架构',
              })}
            </h2>
            <p>
              {intl.formatMessage({
                id: 'pages.endpoints.install.platformDesc',
                defaultMessage:
                  '制品按平台和架构发布；安装脚本会在目标机器上自动识别系统与架构。',
              })}
            </p>
          </header>

          <div className="install-platform-row">
            <div className="install-field">
              <span>
                {intl.formatMessage({
                  id: 'pages.endpoints.install.devicePlatform',
                  defaultMessage: '设备平台',
                })}
              </span>
              <Segmented
                className="install-platform-control"
                size="large"
                value={osName}
                onChange={(value) => setOsName(String(value))}
                options={OS_OPTIONS}
              />
            </div>
            {osName !== 'windows' && (
              <div className="install-field">
                <span>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.arch',
                    defaultMessage: '架构',
                  })}
                </span>
                <Segmented
                  size="large"
                  value={arch}
                  onChange={(value) => setArch(String(value))}
                  options={ARCH_OPTIONS}
                />
              </div>
            )}
            <div className="install-field">
              <span>
                {intl.formatMessage({
                  id: 'pages.endpoints.install.department',
                  defaultMessage: '部门',
                })}
              </span>
              <TreeSelect
                allowClear
                treeDefaultExpandAll
                value={departmentId}
                onChange={(value?: string) =>
                  setDepartmentId(value || undefined)
                }
                treeData={departmentTree}
                placeholder={intl.formatMessage({
                  id: 'pages.endpoints.install.departmentPlaceholder',
                  defaultMessage: '不指定部门（组织级）',
                })}
                style={{ minWidth: 240 }}
              />
              <span className="install-enroll-hint">
                {intl.formatMessage({
                  id: 'pages.endpoints.install.departmentHint',
                  defaultMessage:
                    '安装后设备自动归入该部门；归属不改变权限与策略。',
                })}
              </span>
            </div>
          </div>

          {departmentError ? (
            <Alert
              type="error"
              showIcon
              style={{ marginTop: 12 }}
              title={intl.formatMessage({
                id: 'pages.endpoints.install.departmentLoadFailed',
                defaultMessage: '加载部门失败',
              })}
              description={departmentError}
              action={
                <Button size="small" onClick={() => void loadDepartments()}>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.retry',
                    defaultMessage: '重试',
                  })}
                </Button>
              }
            />
          ) : null}

          <div className="install-releasebar">
            <div className="install-release-state">
              {release ? (
                <>
                  <b>v{release.version}</b>
                  <Tag color={isLocalBuild ? 'default' : 'blue'}>
                    {isLocalBuild
                      ? intl.formatMessage({
                          id: 'pages.endpoints.install.localBuild',
                          defaultMessage: '本地构建',
                        })
                      : intl.formatMessage({
                          id: 'pages.endpoints.install.releaseBuild',
                          defaultMessage: '发布构建',
                        })}
                  </Tag>
                  <span className="install-release-target">
                    {release.os} / {release.arch}
                  </span>
                </>
              ) : (
                <Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.noArtifact',
                    defaultMessage: '当前平台暂无可用制品',
                  })}
                </Text>
              )}
            </div>
            <div className="install-release-actions">
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.endpoints.install.refreshReleases',
                  defaultMessage: '刷新发布信息',
                })}
              >
                <Button
                  type="text"
                  size="small"
                  icon={<ReloadOutlined />}
                  onClick={refresh}
                  loading={loading}
                  aria-label={intl.formatMessage({
                    id: 'pages.endpoints.install.refreshReleases',
                    defaultMessage: '刷新发布信息',
                  })}
                />
              </Tooltip>
              {canPublish ? (
                <Upload
                  accept=".tar.gz,.tgz,.gz,application/gzip"
                  showUploadList={false}
                  disabled={publishing}
                  beforeUpload={(file) => {
                    void publishBundle(file);
                    return Upload.LIST_IGNORE;
                  }}
                >
                  <Tooltip
                    title={intl.formatMessage({
                      id: 'pages.endpoints.install.uploadBundleTooltip',
                      defaultMessage:
                        '上传发布包（tar.gz，包含 release-index.yaml 与制品）',
                    })}
                  >
                    <Button
                      type="text"
                      size="small"
                      icon={<UploadOutlined />}
                      loading={publishing}
                      aria-label={intl.formatMessage({
                        id: 'pages.endpoints.install.uploadBundle',
                        defaultMessage: '上传发布包',
                      })}
                    />
                  </Tooltip>
                </Upload>
              ) : null}
            </div>
          </div>

          {loadError && <Alert type="error" showIcon title={loadError} />}

          {!loading && !release ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage(
                {
                  id: 'pages.endpoints.install.notPublishedTitle',
                  defaultMessage: '本部署尚未发布 {os}/{arch} 制品',
                },
                { os: osName, arch },
              )}
              description={
                canPublish
                  ? intl.formatMessage({
                      id: 'pages.endpoints.install.notPublishedAdminDesc',
                      defaultMessage:
                        '上传由发布流水线生成的 tar.gz 发布包（包含 release-index.yaml 与制品），校验通过后即可安装。',
                    })
                  : intl.formatMessage({
                      id: 'pages.endpoints.install.notPublishedUserDesc',
                      defaultMessage:
                        '请由平台管理员上传发布包或随部署交付制品，然后刷新。',
                    })
              }
              action={
                canPublish ? (
                  <Upload
                    accept=".tar.gz,.tgz,.gz,application/gzip"
                    showUploadList={false}
                    disabled={publishing}
                    beforeUpload={(file) => {
                      void publishBundle(file);
                      return Upload.LIST_IGNORE;
                    }}
                  >
                    <Button
                      size="small"
                      icon={<UploadOutlined />}
                      loading={publishing}
                    >
                      {intl.formatMessage({
                        id: 'pages.endpoints.install.uploadBundle',
                        defaultMessage: '上传发布包',
                      })}
                    </Button>
                  </Upload>
                ) : undefined
              }
            />
          ) : (
            <>
              <div className="install-step-label install-step-gap">
                <span>02</span>
                {intl.formatMessage({
                  id: 'pages.endpoints.install.stepExecute',
                  defaultMessage: '执行安装',
                })}
              </div>
              <div className="install-command">
                <div className="install-command-bar">
                  <span>
                    {osName === 'windows'
                      ? intl.formatMessage({
                          id: 'pages.endpoints.install.adminPowerShell',
                          defaultMessage: '管理员 PowerShell',
                        })
                      : intl.formatMessage({
                          id: 'pages.endpoints.install.terminal',
                          defaultMessage: '终端',
                        })}
                  </span>
                  <Button
                    size="small"
                    type="primary"
                    icon={<CopyOutlined />}
                    disabled={keyLoading || Boolean(keyError) || !installKey}
                    onClick={() => void copyCommand(command)}
                  >
                    {intl.formatMessage({
                      id: 'pages.endpoints.install.copyCommand',
                      defaultMessage: '复制命令',
                    })}
                  </Button>
                </div>
                <pre ref={commandRef}>{command}</pre>
              </div>

              <div className="install-enroll">
                <div className="install-enroll-main">
                  <span className="install-enroll-title">
                    {intl.formatMessage({
                      id: 'pages.endpoints.install.installKey',
                      defaultMessage: '安装密钥',
                    })}
                  </span>
                  <span className="install-enroll-hint">
                    {keyLoading
                      ? intl.formatMessage({
                          id: 'pages.endpoints.install.keyLoading',
                          defaultMessage: '正在加载安装密钥…',
                        })
                      : keyError
                        ? keyError
                        : installKey
                          ? intl.formatMessage(
                              {
                                id: 'pages.endpoints.install.keyIncluded',
                                defaultMessage:
                                  'axik_{prefix}… · 不限台数 · 已内嵌到命令',
                              },
                              { prefix: keyPrefix },
                            )
                          : intl.formatMessage({
                              id: 'pages.endpoints.install.keyUnavailable',
                              defaultMessage: '安装密钥不可用',
                            })}
                  </span>
                  <span className="install-enroll-hint">
                    {departmentId
                      ? intl.formatMessage(
                          {
                            id: 'pages.endpoints.install.departmentScope',
                            defaultMessage: '部门：{name}',
                          },
                          { name: departmentName || departmentId },
                        )
                      : intl.formatMessage({
                          id: 'pages.endpoints.install.orgScope',
                          defaultMessage: '组织级',
                        })}
                  </span>
                </div>
                {canRotateKey ? (
                  <Button
                    icon={<KeyOutlined />}
                    onClick={() => void rotateKey()}
                    loading={rotating}
                  >
                    {intl.formatMessage({
                      id: 'pages.endpoints.install.rotateKey',
                      defaultMessage: '轮换密钥',
                    })}
                  </Button>
                ) : null}
              </div>

              {keyError ? (
                <Alert
                  type="warning"
                  showIcon
                  style={{ marginTop: 12 }}
                  title={intl.formatMessage({
                    id: 'pages.endpoints.install.keyUnavailableTitle',
                    defaultMessage: '安装密钥暂不可用',
                  })}
                  description={keyError}
                />
              ) : null}

              <div className="install-status">
                <span
                  className={`install-status-dot ${installKey ? 'is-ok' : ''}`}
                  aria-hidden
                />
                <Text type="secondary">
                  {keyLoading
                    ? intl.formatMessage({
                        id: 'pages.endpoints.install.preparingCommand',
                        defaultMessage: '正在准备部署命令…',
                      })
                    : installKey
                      ? intl.formatMessage({
                          id: 'pages.endpoints.install.keyReusableHint',
                          defaultMessage:
                            '同一条命令可用于多台设备；重装或升级会复用已有设备，不会新增设备记录。',
                        })
                      : intl.formatMessage({
                          id: 'pages.endpoints.install.keyUnavailableHint',
                          defaultMessage:
                            '安装密钥不可用时无法生成部署命令。',
                        })}
                </Text>
              </div>
            </>
          )}
        </section>

        <section className="install-block is-secondary">
          <header className="install-block-head">
            <div className="install-step-label">
              <span>03</span>
              {intl.formatMessage({
                id: 'pages.endpoints.install.stepAfter',
                defaultMessage: '安装后',
              })}
            </div>
            <h2>
              {intl.formatMessage({
                id: 'pages.endpoints.install.verifyHeading',
                defaultMessage: '确认设备上线',
              })}
            </h2>
          </header>

          <ol className="install-steps">
            <li>
              <span className="install-step-index">01</span>
              <div>
                <b>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.stepDeviceAppears',
                    defaultMessage: '设备出现在终端列表',
                  })}
                </b>
                <p>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.stepDeviceAppearsDesc',
                    defaultMessage: '约 10 秒内状态变为 online。',
                  })}
                </p>
              </div>
            </li>
            <li>
              <span className="install-step-index">02</span>
              <div>
                <b>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.stepVerifyAssets',
                    defaultMessage: '核对资产与版本',
                  })}
                </b>
                <p>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.stepVerifyAssetsDesc',
                    defaultMessage:
                      '进入终端详情，确认资产、发现范围与 Agent 版本已上报。',
                  })}
                </p>
              </div>
            </li>
            <li className="is-warning">
              <span className="install-step-index">
                <WarningOutlined />
              </span>
              <div>
                <b>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.stepFda',
                    defaultMessage: 'macOS 完全磁盘访问权限',
                  })}
                </b>
                <p>
                  {intl.formatMessage({
                    id: 'pages.endpoints.install.stepFdaDesc',
                    defaultMessage:
                      '项目位于 Desktop / Documents / Downloads 时，为 axivow-agent 授予完全磁盘访问权限，否则项目文件会进入当前缺口。',
                  })}
                </p>
              </div>
            </li>
          </ol>

          <Collapse
            ghost
            className="install-verify"
            items={[
              {
                key: 'verify',
                label: intl.formatMessage({
                  id: 'pages.endpoints.install.verifyCollapse',
                  defaultMessage: '验证与排查：制品、脚本与系统权限',
                }),
                children: (
                  <Space
                    orientation="vertical"
                    size={16}
                    style={{ width: '100%' }}
                  >
                    <div>
                      <Text strong>
                        {intl.formatMessage({
                          id: 'pages.endpoints.install.currentArtifact',
                          defaultMessage: '当前制品',
                        })}
                      </Text>
                      {release ? (
                        <Descriptions
                          size="small"
                          column={1}
                          style={{ marginTop: 8 }}
                          items={[
                            {
                              key: 'version',
                              label: intl.formatMessage({
                                id: 'pages.endpoints.install.version',
                                defaultMessage: '版本',
                              }),
                              children: `${release.version} · ${release.os}/${release.arch}`,
                            },
                            {
                              key: 'signing',
                              label: intl.formatMessage({
                                id: 'pages.endpoints.install.buildSource',
                                defaultMessage: '构建来源',
                              }),
                              children: isLocalBuild
                                ? intl.formatMessage({
                                    id: 'pages.endpoints.install.localBuild',
                                    defaultMessage: '本地构建',
                                  })
                                : intl.formatMessage(
                                    {
                                      id: 'pages.endpoints.install.releaseBuildWithIdentity',
                                      defaultMessage:
                                        '发布构建（{identity}）',
                                    },
                                    { identity: release.signing_identity },
                                  ),
                            },
                            {
                              key: 'sha',
                              label: 'SHA-256',
                              children: (
                                <Text
                                  code
                                  copyable={{ text: release.file_sha256 }}
                                >
                                  {release.file_sha256}
                                </Text>
                              ),
                            },
                          ]}
                        />
                      ) : (
                        <Text type="secondary">
                          {intl.formatMessage({
                            id: 'pages.endpoints.install.noPublishedArtifact',
                            defaultMessage: '当前平台暂无已发布制品',
                          })}
                        </Text>
                      )}
                      {release && isLocalBuild && (
                        <Alert
                          type="info"
                          showIcon
                          style={{ marginTop: 8 }}
                          title={intl.formatMessage({
                            id: 'pages.endpoints.install.localBuildNote',
                            defaultMessage:
                              '本地构建制品仅校验 SHA-256 完整性，未使用发布签名；适合开发与测试，对外分发建议使用发布流水线制品。',
                          })}
                        />
                      )}
                      <Space style={{ marginTop: 8 }} wrap>
                        <Button
                          icon={<DownloadOutlined />}
                          disabled={!release}
                          href={downloadUrl || undefined}
                          target="_blank"
                        >
                          {intl.formatMessage({
                            id: 'pages.endpoints.install.manualDownload',
                            defaultMessage: '手动下载制品',
                          })}
                        </Button>
                        <Text type="secondary">
                          {intl.formatMessage({
                            id: 'pages.endpoints.install.manualDownloadHint',
                            defaultMessage:
                              '一键命令已包含下载，通常无需手动下载。',
                          })}
                        </Text>
                      </Space>
                    </div>

                    <div>
                      <Text strong>
                        {intl.formatMessage({
                          id: 'pages.endpoints.install.reviewThenRun',
                          defaultMessage: '审阅脚本后执行',
                        })}
                      </Text>
                      <pre className="install-commands">{manualCommands}</pre>
                    </div>

                    <Text type="secondary">
                      {intl.formatMessage({
                        id: 'pages.endpoints.install.manualAcceptanceNote',
                        defaultMessage:
                          '安装、系统权限、升级与卸载需在目标机器人工验收，参见 docs/operations/agent-manual-test.md。',
                      })}
                    </Text>
                  </Space>
                ),
              },
            ]}
          />
        </section>
      </div>
    </Drawer>
  );
}
