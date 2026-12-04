import {
  CheckCircleOutlined,
  CopyOutlined,
  DownloadOutlined,
  ReloadOutlined,
  WarningOutlined,
} from '@ant-design/icons';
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
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import type { AgentRelease } from '@/services/ant-design-pro/api';
import {
  createEnrollmentToken,
  listAgentReleases,
} from '@/services/ant-design-pro/api';
import './install-drawer.less';

const { Text } = Typography;

const OS_OPTIONS = [
  { value: 'darwin', label: 'macOS' },
  { value: 'linux', label: 'Linux' },
  { value: 'windows', label: 'Windows' },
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
  const { message } = App.useApp();
  const [osName, setOsName] = useState('darwin');
  const [arch, setArch] = useState('arm64');
  const [releases, setReleases] = useState<AgentRelease[]>([]);
  const [loading, setLoading] = useState(false);
  const [code, setCode] = useState('');
  const [codeOs, setCodeOs] = useState('');
  const [generating, setGenerating] = useState(false);
  const [loadError, setLoadError] = useState('');

  const refresh = () => {
    setLoading(true);
    setLoadError('');
    listAgentReleases()
      .then((data) => setReleases(data.items))
      .catch((err: unknown) =>
        setLoadError(err instanceof Error ? err.message : '加载发布信息失败'),
      )
      .finally(() => setLoading(false));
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

  const downloadUrl = release
    ? `/api/v1/agent-releases/${release.version}/${release.os}/${release.arch}`
    : '';
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  const activeCode = codeOs === osName ? code : '';
  // 注册码不进入命令：脚本在终端隐藏回显读取，避免出现在 shell 历史、
  // 进程列表或 PowerShell 环境变量中。
  const unixOneLiner = `curl -fsSL ${origin}/api/v1/install/agent.sh | sudo sh`;
  const windowsOneLiner = `irm ${origin}/api/v1/install/agent.ps1 | iex`;
  const command = osName === 'windows' ? windowsOneLiner : unixOneLiner;

  const unixCommands = `# 先下载脚本审阅，再执行（脚本会在终端隐藏回显读取一次性注册码）
curl -fsSL '${origin}/api/v1/install/agent.sh' -o agent.sh
less agent.sh
sudo sh agent.sh`;

  // download=1 让脚本带 UTF-8 BOM：Windows PowerShell 5.1 对无 BOM 的 .ps1
  // 按系统 ANSI 代码页解码，中文提示会乱码并导致解析失败。
  const windowsCommands = `# 先下载脚本审阅，再执行（脚本用 Read-Host 隐藏回显读取一次性注册码）
Invoke-WebRequest -Uri '${origin}/api/v1/install/agent.ps1?download=1' -OutFile agent.ps1
notepad agent.ps1
powershell -ExecutionPolicy Bypass -File .\\agent.ps1`;

  const manualCommands = osName === 'windows' ? windowsCommands : unixCommands;

  const copyCommand = useCallback(
    async (text: string) => {
      try {
        await navigator.clipboard.writeText(text);
        message.success('已复制');
      } catch {
        message.error('复制失败，请手动选择命令');
      }
    },
    [message],
  );

  const generateCode = useCallback(async () => {
    setGenerating(true);
    try {
      const resp = await createEnrollmentToken({ os: osName });
      setCode(resp.code);
      setCodeOs(osName);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '生成注册码失败');
    } finally {
      setGenerating(false);
    }
  }, [message, osName]);

  const signed = release && release.signing_identity !== 'local-unsigned';

  return (
    <Drawer
      title={
        <div className="install-title">
          <span>注册并安装 Agent</span>
          <small>一条命令完成下载、校验、安装与注册</small>
        </div>
      }
      open={open}
      onClose={onClose}
      size="large"
      styles={{ wrapper: { width: 'min(780px, 100vw)' } }}
      afterOpenChange={(visible) => {
        if (visible) {
          refresh();
          return;
        }
        setCode('');
        setCodeOs('');
      }}
    >
      <div className="install-sheet">
        <section className="install-block">
          <header className="install-block-head">
            <span className="install-eyebrow">安装</span>
            <h2>选择平台，复制命令</h2>
            <p>
              脚本会自动检测系统与架构，下载已发布制品并校验 SHA-256，
              完成二进制、系统服务与一次性注册。
            </p>
          </header>

          <div className="install-toolbar">
            <div className="install-field">
              <span>设备平台</span>
              <Segmented
                value={osName}
                onChange={(value) => setOsName(String(value))}
                options={OS_OPTIONS}
              />
            </div>
            {osName !== 'windows' && (
              <div className="install-field">
                <span>架构</span>
                <Segmented
                  value={arch}
                  onChange={(value) => setArch(String(value))}
                  options={ARCH_OPTIONS}
                />
              </div>
            )}
            <div className="install-release">
              {release ? (
                <>
                  <b>v{release.version}</b>
                  <Tag color={signed ? 'green' : 'orange'}>
                    {signed ? '已签名' : '本地未签名'}
                  </Tag>
                </>
              ) : (
                <Text type="secondary">无可用制品</Text>
              )}
              <Button
                type="text"
                size="small"
                icon={<ReloadOutlined />}
                onClick={refresh}
                loading={loading}
                aria-label="刷新发布信息"
              />
            </div>
          </div>

          {loadError && <Alert type="error" showIcon title={loadError} />}

          {!loading && !release ? (
            <Alert
              type="warning"
              showIcon
              title={`当前部署未发布 ${osName}/${arch} 制品`}
              description="请先运行 scripts/package-agent.sh，并把制品与 release-index.yaml 放入 Backend 的 agent-releases 目录，然后刷新。"
            />
          ) : (
            <>
              <div className="install-command">
                <div className="install-command-bar">
                  <span>
                    {osName === 'windows' ? '管理员 PowerShell' : '终端'}
                  </span>
                  <Button
                    size="small"
                    type="primary"
                    icon={<CopyOutlined />}
                    disabled={generating}
                    onClick={() => void copyCommand(command)}
                  >
                    复制命令
                  </Button>
                </div>
                <pre>{command}</pre>
              </div>

              {activeCode ? (
                <Space style={{ marginTop: 12 }} wrap>
                  <Text type="secondary">
                    一次性注册码（安装脚本会提示粘贴）：
                  </Text>
                  <Text code copyable={{ text: activeCode }}>
                    {activeCode}
                  </Text>
                </Space>
              ) : null}

              {code && codeOs !== osName ? (
                <Alert
                  type="info"
                  showIcon
                  title="先前生成的注册码仍然有效"
                  description="切换平台不会作废已生成的注册码。当前命令还没有包含注册码，需要此平台的命令时再生成。"
                  style={{ marginTop: 12 }}
                />
              ) : null}

              <div className="install-status">
                <span
                  className={`install-status-dot ${code ? 'is-ok' : ''}`}
                  aria-hidden
                />
                {generating ? (
                  <Text type="secondary">正在生成一次性注册码…</Text>
                ) : activeCode ? (
                  <Text type="secondary">
                    注册码已单独显示，不会写入安装命令或环境变量；安装脚本会在终端隐藏输入。15
                    分钟内有效，仅可注册一台设备。重新生成不会作废尚未使用的注册码。
                  </Text>
                ) : code ? (
                  <Text type="secondary">
                    当前平台还没有生成注册码。先前的注册码在过期前仍然有效。
                  </Text>
                ) : (
                  <Text type="secondary">
                    生成注册码后，复制命令并在目标机器执行，按提示粘贴注册码。注册码 15
                    分钟内有效，仅可注册一台设备。
                  </Text>
                )}
                <Button
                  type="link"
                  size="small"
                  onClick={() => void generateCode()}
                  loading={generating}
                >
                  {code && codeOs === osName ? '重新生成' : '生成注册码'}
                </Button>
              </div>
            </>
          )}
        </section>

        <section className="install-block is-secondary">
          <header className="install-block-head">
            <span className="install-eyebrow">安装后</span>
            <h2>确认设备上线</h2>
          </header>

          <ul className="install-checklist">
            <li>
              <CheckCircleOutlined />约 10 秒内，设备出现在「终端」列表并显示
              online。
            </li>
            <li>
              <CheckCircleOutlined />
              进入终端详情，确认资产、发现范围与 Agent 版本已上报。
            </li>
            <li>
              <WarningOutlined />
              macOS 项目位于 Desktop / Documents / Downloads 时，为 axivow-agent
              授予完全磁盘访问权限，否则项目文件会进入当前缺口。
            </li>
          </ul>

          <Collapse
            ghost
            className="install-verify"
            items={[
              {
                key: 'verify',
                label: '验证与排查：制品、脚本与系统权限',
                children: (
                  <Space
                    orientation="vertical"
                    size={16}
                    style={{ width: '100%' }}
                  >
                    <div>
                      <Text strong>当前制品</Text>
                      {release ? (
                        <Descriptions
                          size="small"
                          column={1}
                          style={{ marginTop: 8 }}
                          items={[
                            {
                              key: 'version',
                              label: '版本',
                              children: `${release.version} · ${release.os}/${release.arch}`,
                            },
                            {
                              key: 'signing',
                              label: '签名身份',
                              children: release.signing_identity,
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
                        <Text type="secondary">当前平台暂无已发布制品</Text>
                      )}
                      {release && !signed && (
                        <Alert
                          type="warning"
                          showIcon
                          style={{ marginTop: 8 }}
                          title="该制品为本地构建，未签名；生产发布必须使用签名制品。"
                        />
                      )}
                      <Space style={{ marginTop: 8 }} wrap>
                        <Button
                          icon={<DownloadOutlined />}
                          disabled={!release}
                          href={downloadUrl || undefined}
                          target="_blank"
                        >
                          手动下载制品
                        </Button>
                        <Text type="secondary">
                          一键命令已包含下载，通常无需手动下载。
                        </Text>
                      </Space>
                    </div>

                    <div>
                      <Text strong>审阅脚本后执行</Text>
                      <pre className="install-commands">{manualCommands}</pre>
                    </div>

                    <Text type="secondary">
                      安装、系统权限、升级与卸载需在目标机器人工验收，参见
                      docs/operations/agent-manual-test.md。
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
