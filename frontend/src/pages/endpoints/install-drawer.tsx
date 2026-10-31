import {
  CheckCircleOutlined,
  CopyOutlined,
  DownloadOutlined,
  ReloadOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Button,
  Collapse,
  Descriptions,
  Drawer,
  message,
  Segmented,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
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

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    message.success('已复制');
  } catch {
    message.error('复制失败，请手动选择命令');
  }
}

export default function InstallAgentDrawer({ open, onClose }: Props) {
  const [osName, setOsName] = useState('darwin');
  const [arch, setArch] = useState('arm64');
  const [releases, setReleases] = useState<AgentRelease[]>([]);
  const [loading, setLoading] = useState(false);
  const [code, setCode] = useState('');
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
  const unixOneLiner = code
    ? `curl -fsSL ${origin}/api/v1/install/agent.sh | sudo sh -s -- '${code}'`
    : `curl -fsSL ${origin}/api/v1/install/agent.sh | sudo sh`;
  const windowsOneLiner = code
    ? `$env:AXIVOW_ENROLLMENT_CODE='${code}'; irm ${origin}/api/v1/install/agent.ps1 | iex`
    : `irm ${origin}/api/v1/install/agent.ps1 | iex`;
  const command = osName === 'windows' ? windowsOneLiner : unixOneLiner;

  const unixCommands = `# 先下载脚本审阅，再执行（脚本使用本次一次性注册码）
curl -fsSL '${origin}/api/v1/install/agent.sh' -o agent.sh
less agent.sh
sudo sh agent.sh '${code || '<一次性注册码>'}'`;

  const windowsCommands = `# 先下载脚本审阅，再执行（注册码通过进程环境变量传入）
Invoke-WebRequest -Uri '${origin}/api/v1/install/agent.ps1' -OutFile agent.ps1
notepad agent.ps1
$env:AXIVOW_ENROLLMENT_CODE='${code || '<一次性注册码>'}'; powershell -ExecutionPolicy Bypass -File .\\agent.ps1`;

  const manualCommands = osName === 'windows' ? windowsCommands : unixCommands;

  const generateCode = useCallback(async () => {
    setGenerating(true);
    setCode('');
    try {
      const resp = await createEnrollmentToken({ os: osName });
      setCode(resp.code);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '生成注册码失败');
    } finally {
      setGenerating(false);
    }
  }, [osName]);

  const lastGeneratedFor = useRef('');
  useEffect(() => {
    if (!open) {
      lastGeneratedFor.current = '';
      return;
    }
    if (lastGeneratedFor.current === osName) return;
    lastGeneratedFor.current = osName;
    void generateCode();
  }, [open, osName, generateCode]);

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
        if (visible) refresh();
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
                    onClick={() => void copyText(command)}
                  >
                    复制命令
                  </Button>
                </div>
                <pre>{command}</pre>
              </div>

              <div className="install-status">
                <span
                  className={`install-status-dot ${code ? 'is-ok' : ''}`}
                  aria-hidden
                />
                {generating ? (
                  <Text type="secondary">正在生成一次性注册码…</Text>
                ) : code ? (
                  <Text type="secondary">
                    注册码已内联，15 分钟内有效，仅可注册一台设备
                  </Text>
                ) : (
                  <Text type="warning">
                    注册码生成失败，执行时按脚本提示手动输入
                  </Text>
                )}
                <Button
                  type="link"
                  size="small"
                  onClick={() => void generateCode()}
                  loading={generating}
                >
                  重新生成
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
