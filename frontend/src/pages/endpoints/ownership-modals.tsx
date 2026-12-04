import { Alert, App, Button, Checkbox, Input, Modal, Space, TreeSelect, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { buildTree, pathLabel } from '@/pages/directory/model';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type AssignmentResult,
  type Department,
  type EndpointOwner,
  bulkAssignDepartments,
  bulkAssignOwners,
} from '@/services/axivow/departments';

type DepartmentOption = {
  value: string;
  title: string;
  children?: DepartmentOption[];
};

function departmentOptions(departments: Department[]): DepartmentOption[] {
  const toOption = (node: ReturnType<typeof buildTree>[number]): DepartmentOption => ({
    value: node.id,
    title: pathLabel(node),
    children: node.children.length
      ? node.children.map(toOption)
      : undefined,
  });
  return buildTree(departments).map(toOption);
}

function failureLabel(result: AssignmentResult) {
  return `${result.updated} 台成功，${result.failed.length} 台失败`;
}

function AssignmentFailures({ result }: { result: AssignmentResult }) {
  if (result.failed.length === 0) return null;
  return (
    <Alert
      type="error"
      showIcon
      className="ownership-alert"
      title={`部分终端处理失败：${failureLabel(result)}`}
      description={
        <ul className="ownership-failure-list">
          {result.failed.map((failure) => (
            <li key={failure.endpoint_id}>
              {failure.endpoint_id}：{failure.message || failure.code}
            </li>
          ))}
        </ul>
      }
    />
  );
}

export type AssignDepartmentModalProps = {
  open: boolean;
  endpointIds: string[];
  departments: Department[];
  onClose: () => void;
  onAssigned: () => void;
};

/** 批量/单台指派部门；部分失败保留成功项并允许只重试失败项。 */
export default function AssignDepartmentModal({
  open,
  endpointIds,
  departments,
  onClose,
  onAssigned,
}: AssignDepartmentModalProps) {
  const { message } = App.useApp();
  const [target, setTarget] = useState<string | undefined>(undefined);
  const [toUnassigned, setToUnassigned] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<AssignmentResult | null>(null);

  useEffect(() => {
    if (!open) return;
    setTarget(undefined);
    setToUnassigned(false);
    setSubmitting(false);
    setError('');
    setResult(null);
  }, [open]);

  const options = useMemo(() => departmentOptions(departments), [departments]);
  const targetDepartment = departments.find((item) => item.id === target);
  const targetLabel = toUnassigned
    ? '未归属'
    : targetDepartment
      ? pathLabel(targetDepartment)
      : '尚未选择';

  const run = async (ids: string[]) => {
    if (ids.length === 0) return;
    setSubmitting(true);
    setError('');
    try {
      const response = await bulkAssignDepartments(
        ids,
        toUnassigned ? null : (target ?? null),
      );
      setResult(response);
      onAssigned();
      if (response.failed.length === 0) {
        message.success(
          `已指派 ${response.updated} 台终端到 ${
            toUnassigned ? '未归属' : targetLabel
          }`,
        );
        onClose();
      } else {
        message.warning(
          `已指派 ${response.updated} 台，${response.failed.length} 台失败`,
        );
      }
    } catch (caught) {
      setError(apiErrorMessage(caught, '批量指派失败'));
    } finally {
      setSubmitting(false);
    }
  };

  const disabled = !toUnassigned && target === undefined;

  return (
    <Modal
      open={open}
      title={
        endpointIds.length > 1
          ? `批量指派 ${endpointIds.length} 台终端`
          : '指派部门'
      }
      okText="确认指派"
      cancelText="取消"
      confirmLoading={submitting}
      okButtonProps={{ disabled }}
      destroyOnHidden
      onCancel={() => {
        if (!submitting) onClose();
      }}
      onOk={() => void run(endpointIds)}
    >
      {error ? (
        <Alert
          type="error"
          showIcon
          className="ownership-alert"
          title="指派失败"
          description={error}
        />
      ) : null}
      {result ? <AssignmentFailures result={result} /> : null}
      <Alert
        type="info"
        showIcon
        className="ownership-alert"
        title={
          <span>
            将 {endpointIds.length} 台终端指派到：<b>{targetLabel}</b>
          </span>
        }
        description={
          endpointIds.length > 1
            ? '会覆盖这些终端当前的部门归属；部分失败不会回滚已成功的终端。'
            : '指派只改变组织归属，不影响 Agent 状态。'
        }
      />
      <Space orientation="vertical" size="small" style={{ width: '100%' }}>
        <TreeSelect
          aria-label="目标部门"
          placeholder="选择部门"
          allowClear
          showSearch={{
            filterTreeNode: (inputValue, node) =>
              String(node.title ?? '')
                .toLowerCase()
                .includes(inputValue.toLowerCase()),
          }}
          treeDefaultExpandAll
          treeData={options}
          value={toUnassigned ? undefined : target}
          onChange={(value) => setTarget(value)}
          disabled={toUnassigned}
          style={{ width: '100%' }}
        />
        <Checkbox
          checked={toUnassigned}
          onChange={(event) => setToUnassigned(event.target.checked)}
        >
          置为未归属（清空部门归属）
        </Checkbox>
      </Space>
      {result && result.failed.length > 0 ? (
        <Button
          size="small"
          onClick={() =>
            void run(result.failed.map((failure) => failure.endpoint_id))
          }
        >
          重试失败项
        </Button>
      ) : null}
    </Modal>
  );
}

export type AssignOwnerModalProps = {
  open: boolean;
  endpointIds: string[];
  initialOwner?: EndpointOwner | null;
  onClose: () => void;
  onAssigned: () => void;
};

/** 批量/单台登记用户名；用户名即员工姓名，不是 Axivow 登录账号。 */
export function AssignOwnerModal({
  open,
  endpointIds,
  initialOwner,
  onClose,
  onAssigned,
}: AssignOwnerModalProps) {
  const { message } = App.useApp();
  const [name, setName] = useState('');
  const [account, setAccount] = useState('');
  const [clear, setClear] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<AssignmentResult | null>(null);

  useEffect(() => {
    if (!open) return;
    setName(initialOwner?.name ?? '');
    setAccount(initialOwner?.account ?? '');
    setClear(false);
    setSubmitting(false);
    setError('');
    setResult(null);
  }, [open, initialOwner]);

  const run = async (ids: string[]) => {
    if (ids.length === 0) return;
    setError('');
    const owner: EndpointOwner = clear
      ? { name: '', account: '' }
      : { name: name.trim(), account: account.trim() };
    if (!clear) {
      if (!owner.name) {
        setError('请输入用户名');
        return;
      }
      if (owner.name.length > 64) {
        setError('姓名不能超过 64 个字符');
        return;
      }
      if (owner.account.length > 64) {
        setError('账号/工号不能超过 64 个字符');
        return;
      }
    }
    setSubmitting(true);
    try {
      const response = await bulkAssignOwners(ids, owner);
      setResult(response);
      onAssigned();
      if (response.failed.length === 0) {
        message.success(
          clear
            ? `已清空 ${response.updated} 台终端的用户名`
            : `已将 ${response.updated} 台终端的用户名设为 ${owner.name}`,
        );
        onClose();
      } else {
        message.warning(
          `已处理 ${response.updated} 台，${response.failed.length} 台失败`,
        );
      }
    } catch (caught) {
      setError(apiErrorMessage(caught, '批量设置用户名失败'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      title={
        endpointIds.length > 1
          ? `批量登记用户名（${endpointIds.length} 台）`
          : '更改用户名'
      }
      okText={clear ? '清空用户名' : '保存用户名'}
      cancelText="取消"
      confirmLoading={submitting}
      destroyOnHidden
      onCancel={() => {
        if (!submitting) onClose();
      }}
      onOk={() => void run(endpointIds)}
    >
      {error ? (
        <Alert
          type="error"
          showIcon
          className="ownership-alert"
          title="保存失败"
          description={error}
        />
      ) : null}
      {result ? <AssignmentFailures result={result} /> : null}
      <Alert
        type="info"
        showIcon
        className="ownership-alert"
        title={
          <span>
            将 {endpointIds.length} 台终端的用户名设为：
            <b>{clear ? '未登记' : name.trim() || '未填写'}</b>
          </span>
        }
        description={
          endpointIds.length > 1
            ? '会覆盖这些终端当前的用户名；用户名允许重名。'
            : '用户名与部门归属相互独立。'
        }
      />
      <Space orientation="vertical" size="small" style={{ width: '100%' }}>
        <label htmlFor="endpoint-owner-name">用户名（员工姓名）</label>
        <Input
          id="endpoint-owner-name"
          aria-label="用户名（员工姓名）"
          placeholder="例如：李晨"
          maxLength={64}
          value={name}
          disabled={clear}
          onChange={(event) => setName(event.target.value)}
        />
        <label htmlFor="endpoint-owner-account">账号 / 工号（可选）</label>
        <Input
          id="endpoint-owner-account"
          aria-label="账号 / 工号（可选）"
          placeholder="例如：lichen 或 E1024"
          maxLength={64}
          value={account}
          disabled={clear}
          onChange={(event) => setAccount(event.target.value)}
        />
        <Typography.Text type="secondary">
          用户名即员工姓名，用于展示与找人，不是登录账号。
        </Typography.Text>
        <Checkbox
          checked={clear}
          onChange={(event) => setClear(event.target.checked)}
        >
          清空用户名（置为未登记）
        </Checkbox>
      </Space>
      {result && result.failed.length > 0 ? (
        <Button
          size="small"
          onClick={() =>
            void run(result.failed.map((failure) => failure.endpoint_id))
          }
        >
          重试失败项
        </Button>
      ) : null}
    </Modal>
  );
}
