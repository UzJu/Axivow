import { PlusOutlined, RocketOutlined } from '@ant-design/icons';
import { useModel, useNavigate } from '@umijs/max';
import { Alert, Button, Select, Space, Table, Typography } from 'antd';
import { useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { type AgentRollout, listRollouts } from '@/services/axivow/rollouts';
import CreateWizard from './create-wizard';
import {
  formatWindow,
  ROLLOUT_STATUS_LABELS,
  ROLLOUT_STATUS_ORDER,
} from './model';
import { RolloutStatusTag } from './status';

const PAGE_SIZE = 10;

const EMPTY = <Typography.Text type="secondary">—</Typography.Text>;

export default function RolloutsPage() {
  const navigate = useNavigate();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制按钮可见性；写操作授权由 Backend 重新校验。
  const canUpdate = permissions.includes('endpoints:update');
  const [status, setStatus] = useState<string>();
  const [wizardOpen, setWizardOpen] = useState(false);

  const list = usePagedList<AgentRollout>({
    key: status ?? '',
    fetcher: (cursor) => listRollouts({ cursor, limit: PAGE_SIZE, status }),
  });

  return (
    <>
      <PageHeading
        icon={<RocketOutlined />}
        title="升级计划"
        subtitle="按设备组分波次灰度下发 Agent 新版本；波次与目标进度在计划详情查看"
        actions={
          canUpdate ? (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setWizardOpen(true)}
            >
              创建升级计划
            </Button>
          ) : undefined
        }
      />
      <Space wrap>
        <Select
          aria-label="计划状态"
          placeholder="全部状态"
          allowClear
          value={status}
          onChange={setStatus}
          style={{ width: 160 }}
          options={ROLLOUT_STATUS_ORDER.map((value) => ({
            value,
            label: ROLLOUT_STATUS_LABELS[value],
          }))}
        />
      </Space>
      {list.error && (
        <Alert
          type="error"
          showIcon
          title="升级计划加载失败"
          description={`${pagedFailureNote(list.error, list.lastSuccessAt)}当前列表不完整，不代表没有更多计划。`}
          action={
            <Button size="small" onClick={list.reload}>
              重试
            </Button>
          }
        />
      )}
      {/* 列表接口不返回波次和 target_counts，这里只渲染列表字段，缺失值显示占位。 */}
      <Table<AgentRollout>
        rowKey="id"
        loading={list.loading}
        dataSource={list.items}
        pagination={false}
        scroll={{ x: 1280 }}
        locale={{
          emptyText: list.error ? '加载失败，暂无数据' : '还没有升级计划',
        }}
        columns={[
          {
            title: '目标版本',
            dataIndex: 'target_version',
            width: 130,
            render: (value: string) => `v${value}`,
          },
          {
            title: '状态',
            dataIndex: 'status',
            width: 120,
            render: (value: AgentRollout['status']) => (
              <RolloutStatusTag status={value} />
            ),
          },
          {
            title: '回滚版本',
            dataIndex: 'rollback_version',
            width: 120,
            render: (value?: string) => (value ? `v${value}` : EMPTY),
          },
          {
            title: '计划窗口',
            width: 280,
            render: (_, record) =>
              formatWindow(record.window_start, record.window_end),
          },
          {
            title: '创建人',
            dataIndex: 'created_by',
            width: 140,
            render: (value?: string) => value || EMPTY,
          },
          {
            title: '创建时间',
            dataIndex: 'created_at',
            width: 180,
            render: (value: string) => new Date(value).toLocaleString(),
          },
          {
            title: '暂停原因',
            dataIndex: 'pause_reason',
            width: 220,
            render: (value?: string) => value || EMPTY,
          },
          {
            title: '操作',
            width: 90,
            render: (_, record) => (
              <Button
                type="link"
                size="small"
                onClick={() => navigate(`/inventory/rollouts/${record.id}`)}
              >
                查看
              </Button>
            ),
          },
        ]}
      />
      <Space style={{ marginTop: 12 }}>
        <Button size="small" disabled={!list.hasPrev} onClick={list.prev}>
          上一页
        </Button>
        <Button size="small" disabled={!list.hasNext} onClick={list.next}>
          下一页
        </Button>
        <Typography.Text type="secondary">
          第 {list.page} 页
          {list.total === undefined ? '' : ` · 共 ${list.total} 个计划`}
        </Typography.Text>
      </Space>
      <CreateWizard
        open={wizardOpen}
        onClose={() => setWizardOpen(false)}
        onCreated={(rollout) => navigate(`/inventory/rollouts/${rollout.id}`)}
      />
    </>
  );
}
