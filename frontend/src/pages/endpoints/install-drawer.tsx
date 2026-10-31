import {
  Alert,
  Button,
  Collapse,
  Drawer,
  message,
  Segmented,
  Select,
  Space,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { AgentRelease } from '@/services/ant-design-pro/api';
import {
  createEnrollmentToken,
  listAgentReleases,
} from '@/services/ant-design-pro/api';

const { Paragraph, Text } = Typography;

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

  const generateCode = useCallback(async () => {
    setGenerating(true);
    try {
      const resp = await createEnrollmentToken({ os: osName });
      setCode(resp.code);
      message.success('已生成一次性注册码（已包含在安装命令中）');
    } catch (err) {
      message.error(err instanceof Error ? err.message : '生成注册码失败');
    } finally {
      setGenerating(false);
    }
  }, [osName]);

  // 打开抽屉或切换平台时自动生成一次性注册码，让上方命令始终是可复制即用的完整命令。
  const lastGeneratedFor = useRef('');
  useEffect(() => {
    if (!open) {
      lastGeneratedFor.current = '';
      return;
    }
    if (lastGeneratedFor.current === osName) {
      return;
    }
    lastGeneratedFor.current = osName;
    void generateCode();
  }, [open, osName, generateCode]);

  const unixCommands = `# 先下载脚本审阅，再执行（脚本使用下面的一次性注册码）
curl -fsSL '${origin}/api/v1/install/agent.sh' -o agent.sh
less agent.sh
sudo sh agent.sh '${code || '<一次性注册码>'}'`;

  const windowsCommands = `# 先下载脚本审阅，再执行（注册码通过进程环境变量传入）
Invoke-WebRequest -Uri '${origin}/api/v1/install/agent.ps1' -OutFile agent.ps1
notepad agent.ps1
$env:AXIVOW_ENROLLMENT_CODE='${code || '<一次性注册码>'}'; powershell -ExecutionPolicy Bypass -File .\\agent.ps1`;

  return (
    <Drawer
      title="注册并安装 Agent"
      open={open}
      onClose={onClose}
      size="large"
      afterOpenChange={(visible) => {
        if (visible) refresh();
      }}
      extra={
        <Button onClick={refresh} loading={loading}>
          刷新发布信息
        </Button>
      }
    >
      <Space direction="vertical" size={16} style={{ display: 'flex' }}>
        <Space wrap>
          <Text>设备平台：</Text>
          <Select
            value={osName}
            onChange={setOsName}
            options={OS_OPTIONS}
            style={{ width: 140 }}
          />
          <Segmented
            value={arch}
            onChange={(v) => setArch(String(v))}
            options={ARCH_OPTIONS}
          />
        </Space>

        {loadError ? <Alert type="error" showIcon title={loadError} /> : null}

        <Alert
          type="success"
          showIcon
          title="一条命令自动下载、校验、安装并注册（推荐）"
          description="命令会在目标机检测系统与架构，下载已发布制品并校验 SHA-256，安装二进制与系统服务，然后提示粘贴一次性注册码完成注册。"
        />
        <Tabs
          defaultActiveKey={osName === 'windows' ? 'win' : 'unix'}
          items={[
            {
              key: 'unix',
              label: 'macOS / Linux',
              children: (
                <>
                  <Paragraph
                    code
                    copyable={{ text: unixOneLiner }}
                    style={{ marginBottom: 8 }}
                  >
                    {unixOneLiner}
                  </Paragraph>
                  <Text type="secondary">
                    生成注册码后，命令会自动带上本次一次性注册码；命令只能使用一次，请勿分享或长期保存。
                  </Text>
                </>
              ),
            },
            {
              key: 'win',
              label: 'Windows',
              children: (
                <>
                  <Paragraph
                    code
                    copyable={{ text: windowsOneLiner }}
                    style={{ marginBottom: 8 }}
                  >
                    {windowsOneLiner}
                  </Paragraph>
                  <Text type="secondary">
                    在管理员 PowerShell
                    中执行；生成注册码后命令会通过进程环境变量携带本次一次性注册码。
                  </Text>
                </>
              ),
            },
          ]}
        />
        <Space direction="vertical" size={4}>
          <Space wrap>
            <Button onClick={generateCode} loading={generating}>
              重新生成注册码
            </Button>
            <Text type="secondary">
              打开抽屉会自动生成一次性注册码并写入上方命令；命令使用后或过期时可重新生成。
            </Text>
          </Space>
          <Text type="secondary">
            注册后平台为该 Agent
            生成独立令牌，仅保存在端点本机（0600），控制台不回显。
          </Text>
        </Space>

        {release ? (
          <Alert
            type="success"
            showIcon
            title={`已发布 Agent ${release.version}（${release.os}/${release.arch}）`}
            description={
              <Space direction="vertical" size={4}>
                <Text type="secondary">
                  签名身份：{release.signing_identity}
                </Text>
                <Text type="secondary">
                  SHA-256：
                  <Text code copyable={{ text: release.file_sha256 }}>
                    {release.file_sha256}
                  </Text>
                </Text>
                {release.signing_identity === 'local-unsigned' ? (
                  <Text type="warning">
                    该制品为本地构建，未签名；生产发布必须使用签名制品。
                  </Text>
                ) : null}
              </Space>
            }
          />
        ) : (
          <Alert
            type="warning"
            showIcon
            title="当前部署未发布该平台制品"
            description="请在发布流水线执行 scripts/package-agent.sh 并把制品与 release-index.yaml 放入 Backend 的 agent_releases 目录后刷新。未发布时无法提供下载。"
          />
        )}

        <Space wrap>
          <Button
            type="primary"
            disabled={!release}
            href={downloadUrl || undefined}
            target="_blank"
          >
            下载 Agent
          </Button>
        </Space>

        {code ? (
          <Alert
            type="info"
            showIcon
            title="一次性注册码（已包含在上方安装命令中；仅显示一次，15 分钟内有效，仅可注册一台设备）"
            description={
              <Paragraph
                code
                copyable={{ text: code }}
                style={{ marginBottom: 0 }}
              >
                {code}
              </Paragraph>
            }
          />
        ) : null}

        <Collapse
          ghost
          items={[
            {
              key: 'manual',
              label: '审阅脚本后执行（等价于一键命令）',
              children: (
                <Tabs
                  defaultActiveKey={osName === 'windows' ? 'windows' : 'unix'}
                  items={[
                    {
                      key: 'unix',
                      label: 'macOS / Linux',
                      children: (
                        <Paragraph>
                          <pre className="install-commands">{unixCommands}</pre>
                        </Paragraph>
                      ),
                    },
                    {
                      key: 'windows',
                      label: 'Windows',
                      children: (
                        <Paragraph>
                          <pre className="install-commands">
                            {windowsCommands}
                          </pre>
                        </Paragraph>
                      ),
                    },
                  ]}
                />
              ),
            },
          ]}
        />

        <Alert
          type="info"
          showIcon
          title="安装、系统权限、升级与卸载需在目标机器上人工执行并验收"
          description="控制台只负责发放一次性注册码与提供签名制品；Agent 安装后是否在线、Hook 是否生效、阻断是否真实执行，需要在 macOS / Windows / Linux 实机按 docs/operations/agent-manual-test.md 验证。"
        />
        <Tag color="blue">
          注册后设备会出现在「端点」列表，状态、心跳与能力矩阵以 Agent 上报为准
        </Tag>
      </Space>
    </Drawer>
  );
}
