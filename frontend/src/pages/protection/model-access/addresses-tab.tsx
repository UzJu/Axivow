import {
  CheckCircleOutlined,
  CloudServerOutlined,
  EyeOutlined,
  InfoCircleOutlined,
  LinkOutlined,
  PlusOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Button,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useMemo } from 'react';
import {
  addressClassLabel,
  addressClassTone,
} from '@/components/AIInventory/address-class';
import {
  addressRuleInfo,
  collectionSource,
  deliveryStatus,
  executionStatus,
  productLabelOf,
  rulePortsText,
  ruleScopeText,
  type StatusInfo,
} from './helpers';
import type { EgressRule, ModelAddressEntry } from './service';
import { useModelAccessStyles } from './styles';

type Props = {
  entries: ModelAddressEntry[];
  total: number;
  page: number;
  pageSize: number;
  loading: boolean;
  error: string;
  search: string;
  truncated: boolean;
  canRead: boolean;
  canDraft: boolean;
  rules: EgressRule[];
  baselineRules: EgressRule[];
  onSearchChange: (value: string) => void;
  onPageChange: (page: number) => void;
  onPageSizeChange: (size: number) => void;
  onOpenAddress: (entry: ModelAddressEntry) => void;
  onAddRule: (entry: ModelAddressEntry | null) => void;
};

function statusIcon(key: string) {
  if (key === 'blocked' || key === 'partial-block') return <StopOutlined />;
  if (key === 'unenforced') return <WarningOutlined />;
  if (key === 'observe') return <EyeOutlined />;
  if (key === 'allowed') return <LinkOutlined />;
  if (key === 'delivered') return <CloudServerOutlined />;
  if (key === 'withheld' || key === 'partial') return <CloudServerOutlined />;
  if (key === 'none' || key === 'unreported') return <InfoCircleOutlined />;
  return <InfoCircleOutlined />;
}

function StatusTag({ info }: { info: StatusInfo }) {
  return (
    <Tooltip
      title={<span style={{ whiteSpace: 'pre-line' }}>{info.detail}</span>}
    >
      <Tag color={info.color} icon={statusIcon(info.key)}>
        {info.label}
      </Tag>
    </Tooltip>
  );
}

export default function AddressesTab({
  entries,
  total,
  page,
  pageSize,
  loading,
  error,
  search,
  truncated,
  canRead,
  canDraft,
  rules,
  baselineRules,
  onSearchChange,
  onPageChange,
  onPageSizeChange,
  onOpenAddress,
  onAddRule,
}: Props) {
  const { styles } = useModelAccessStyles();

  const empty = useMemo(
    () => (
      <div className={styles.empty}>
        <div className={styles.emptyTitle}>
          {search ? '没有匹配的地址' : '尚未采集到模型地址'}
        </div>
        <span>
          {search
            ? '调整搜索词，或清空筛选查看全部地址。'
            : '终端上报模型使用后，这里会列出地址、上报 Agent、规则覆盖和出口证据。'}
        </span>
        <Space size={8}>
          {search ? (
            <Button onClick={() => onSearchChange('')}>清空搜索</Button>
          ) : null}
          <Button
            icon={<PlusOutlined />}
            disabled={!canDraft}
            onClick={() => onAddRule(null)}
          >
            手动添加阻断规则
          </Button>
        </Space>
      </div>
    ),
    [search, canDraft, onAddRule, onSearchChange, styles],
  );

  if (!canRead) {
    return (
      <Alert
        type="warning"
        showIcon
        title="缺少 assets:read 权限"
        description="当前账号无法读取已采集的模型地址。阻断规则仍可在“阻断规则”中手动维护，校验与发布权限独立于资产读取权限。"
        style={{ marginBottom: 12 }}
      />
    );
  }

  return (
    <>
      <div className={styles.toolbar}>
        <div className={styles.toolbarMain}>
          <div className={styles.toolbarTitle}>已采集的模型地址</div>
          <div className={styles.toolbarHint}>
            按 host:port
            聚合终端上报的地址。下发与执行列只展示端点出口证据；未上报不等于可访问，也不等于未下发。
          </div>
        </div>
        <div className={styles.toolbarActions}>
          <Input.Search
            allowClear
            className={styles.search}
            placeholder="搜索地址、模型或 Agent"
            aria-label="搜索模型地址"
            value={search}
            onChange={(event) => onSearchChange(event.target.value)}
            onSearch={onSearchChange}
          />
          <Select
            className={styles.pageSize}
            aria-label="每页地址数"
            value={pageSize}
            options={[
              { value: 20, label: '20 个 / 页' },
              { value: 50, label: '50 个 / 页' },
              { value: 100, label: '100 个 / 页' },
            ]}
            onChange={onPageSizeChange}
          />
        </div>
      </div>

      {error ? (
        <Alert
          type="error"
          showIcon
          title={error}
          style={{ marginBottom: 12 }}
        />
      ) : null}

      <Table<ModelAddressEntry>
        size="small"
        rowKey={(entry) => `${entry.host}:${entry.port}`}
        dataSource={entries}
        loading={loading}
        locale={{ emptyText: empty }}
        rowClassName={styles.rowClickable}
        scroll={{ x: 1080 }}
        onRow={(entry) => ({
          onClick: () => onOpenAddress(entry),
        })}
        pagination={{
          current: page,
          pageSize,
          total,
          showSizeChanger: false,
          hideOnSinglePage: true,
          showTotal: (value) => `共 ${value} 个地址`,
          onChange: onPageChange,
        }}
        columns={[
          {
            title: '模型地址',
            key: 'address',
            width: 250,
            render: (_, entry) => {
              const source = collectionSource(entry);
              return (
                <div className={styles.address}>
                  <span className={styles.addressHost}>
                    <Typography.Link
                      className={styles.link}
                      onClick={(event) => {
                        event.stopPropagation();
                        onOpenAddress(entry);
                      }}
                    >
                      {entry.host}:{entry.port}
                    </Typography.Link>
                  </span>
                  <span className={styles.addressAux}>
                    {source.label} · {source.value}
                  </span>
                  {entry.model_count > 1 ? (
                    <span className={styles.addressAux}>
                      {entry.model_count} 个模型身份
                    </span>
                  ) : null}
                </div>
              );
            },
          },
          {
            title: '分类',
            key: 'class',
            width: 96,
            render: (_, entry) => (
              <Tag color={addressClassTone(entry)}>
                {addressClassLabel(entry.address_class)}
              </Tag>
            ),
          },
          {
            title: '上报终端 / Agent',
            key: 'products',
            width: 176,
            render: (_, entry) => (
              <div className={styles.stack}>
                <div className={styles.tags}>
                  {entry.products.length > 0 ? (
                    entry.products
                      .slice(0, 3)
                      .map((product) => (
                        <Tag key={product}>{productLabelOf(product)}</Tag>
                      ))
                  ) : (
                    <span className={styles.muted}>未上报 Agent</span>
                  )}
                  {entry.products.length > 3 ? (
                    <Tag>+{entry.products.length - 3}</Tag>
                  ) : null}
                </div>
                <span className={styles.cellNote}>
                  {entry.egress?.endpoint_count
                    ? `${entry.egress.endpoint_count} 台终端有出口证据`
                    : '终端数尚未上报'}
                </span>
              </div>
            ),
          },
          {
            title: '阻断规则',
            key: 'rule',
            width: 172,
            render: (_, entry) => {
              const info = addressRuleInfo(rules, baselineRules, entry);
              if (info.state === 'none') {
                return <span className={styles.muted}>未配置</span>;
              }
              const icon =
                info.state === 'block' ? (
                  <StopOutlined />
                ) : info.state === 'allow' ? (
                  <CheckCircleOutlined />
                ) : (
                  <EyeOutlined />
                );
              const label =
                info.state === 'block'
                  ? '已配置阻断'
                  : info.state === 'allow'
                    ? '已配置放行'
                    : '仅观察';
              const color =
                info.state === 'block'
                  ? 'red'
                  : info.state === 'allow'
                    ? 'green'
                    : 'blue';
              return (
                <div className={styles.stack}>
                  <Tooltip
                    title={
                      <div>
                        {info.rules.map((rule) => {
                          const scope = ruleScopeText(rule);
                          return (
                            <div key={rule.id}>
                              {rule.id}：{rule.hosts.join('、')} · 端口{' '}
                              {rulePortsText(rule)} · {scope.endpoints} ·{' '}
                              {scope.products}
                            </div>
                          );
                        })}
                      </div>
                    }
                  >
                    <span className={styles.tags}>
                      <Tag color={color} icon={icon}>
                        {label}
                      </Tag>
                      {info.draft ? <Tag color="orange">草稿</Tag> : null}
                      {info.rules.length > 1 ? (
                        <Tag>+{info.rules.length - 1}</Tag>
                      ) : null}
                    </span>
                  </Tooltip>
                  {!info.coversObservedProduct ? (
                    <span className={styles.cellNote}>
                      <WarningOutlined /> 规则未覆盖已上报 Agent
                    </span>
                  ) : null}
                </div>
              );
            },
          },
          {
            title: '终端下发',
            key: 'delivery',
            width: 140,
            render: (_, entry) => (
              <StatusTag info={deliveryStatus(entry.egress)} />
            ),
          },
          {
            title: '执行结果',
            key: 'execution',
            width: 158,
            render: (_, entry) => (
              <StatusTag info={executionStatus(entry.egress)} />
            ),
          },
          {
            title: '操作',
            key: 'action',
            width: 88,
            fixed: 'right',
            render: (_, entry) => {
              const info = addressRuleInfo(rules, baselineRules, entry);
              if (info.rules.length > 0) {
                return (
                  <Button
                    size="small"
                    type="link"
                    onClick={(event) => {
                      event.stopPropagation();
                      onOpenAddress(entry);
                    }}
                  >
                    查看规则
                  </Button>
                );
              }
              return (
                <Button
                  size="small"
                  type="link"
                  danger
                  disabled={!canDraft}
                  onClick={(event) => {
                    event.stopPropagation();
                    onAddRule(entry);
                  }}
                >
                  添加阻断
                </Button>
              );
            },
          },
        ]}
      />
      {truncated ? (
        <Typography.Text className={styles.cellNote}>
          地址清单基于前 2000 个模型身份，可能不是完整清单。
        </Typography.Text>
      ) : null}
    </>
  );
}
