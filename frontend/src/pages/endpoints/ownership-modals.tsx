import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Checkbox,
  Descriptions,
  Input,
  Modal,
  Space,
  TreeSelect,
  Typography,
} from 'antd';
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
import type { EndpointDepartmentRef } from '@/services/axivow/inventory';

type DepartmentOption = {
  value: string;
  title: string;
  children?: DepartmentOption[];
};

function departmentOptions(departments: Department[]): DepartmentOption[] {
  const toOption = (node: ReturnType<typeof buildTree>[number]): DepartmentOption => ({
    value: node.id,
    title: node.name,
    children: node.children.length
      ? node.children.map(toOption)
      : undefined,
  });
  return buildTree(departments).map(toOption);
}

function failureLabel(result: AssignmentResult) {
  return getIntl().formatMessage(
    {
      id: 'pages.endpoints.assignment.failureLabel',
      defaultMessage: '{updated} 台成功，{failed} 台失败',
    },
    { updated: result.updated, failed: result.failed.length },
  );
}

function AssignmentFailures({ result }: { result: AssignmentResult }) {
  const intl = useIntl();
  if (result.failed.length === 0) return null;
  return (
    <Alert
      type="error"
      showIcon
      className="ownership-alert"
      title={intl.formatMessage(
        {
          id: 'pages.endpoints.assignment.partialFailure',
          defaultMessage: '部分终端处理失败：{summary}',
        },
        { summary: failureLabel(result) },
      )}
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
  /** 单台终端时传入当前归属；批量时不传。 */
  currentDepartment?: EndpointDepartmentRef | null;
  departments: Department[];
  onClose: () => void;
  onAssigned: () => void;
};

/** 批量/单台指派部门；部分失败保留成功项并允许只重试失败项。 */
export default function AssignDepartmentModal({
  open,
  endpointIds,
  currentDepartment,
  departments,
  onClose,
  onAssigned,
}: AssignDepartmentModalProps) {
  const intl = useIntl();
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
    ? intl.formatMessage({
        id: 'pages.endpoints.department.unassigned',
        defaultMessage: '未归属',
      })
    : targetDepartment
      ? pathLabel(targetDepartment)
      : intl.formatMessage({
          id: 'pages.endpoints.assignment.notSelected',
          defaultMessage: '尚未选择',
        });

  const currentLabel =
    currentDepartment === undefined
      ? null
      : currentDepartment === null
        ? intl.formatMessage({
            id: 'pages.endpoints.department.unassigned',
            defaultMessage: '未归属',
          })
        : currentDepartment.path?.length
          ? currentDepartment.path.map((node) => node.name).join(' / ')
          : currentDepartment.name;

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
          intl.formatMessage(
            {
              id: 'pages.endpoints.assignment.departmentSuccess',
              defaultMessage: '已指派 {updated} 台终端到 {target}',
            },
            {
              updated: response.updated,
              target: targetLabel,
            },
          ),
        );
        onClose();
      } else {
        message.warning(
          intl.formatMessage(
            {
              id: 'pages.endpoints.assignment.departmentPartial',
              defaultMessage: '已指派 {updated} 台，{failed} 台失败',
            },
            { updated: response.updated, failed: response.failed.length },
          ),
        );
      }
    } catch (caught) {
      setError(
        apiErrorMessage(
          caught,
          intl.formatMessage({
            id: 'pages.endpoints.assignment.departmentError',
            defaultMessage: '批量指派失败',
          }),
        ),
      );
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
          ? intl.formatMessage(
              {
                id: 'pages.endpoints.assignment.batchDepartmentTitle',
                defaultMessage: '批量指派 {count} 台终端',
              },
              { count: endpointIds.length },
            )
          : intl.formatMessage({
              id: 'pages.endpoints.assignment.departmentTitle',
              defaultMessage: '指派部门',
            })
      }
      okText={intl.formatMessage({
        id: 'pages.endpoints.assignment.okAssign',
        defaultMessage: '确认指派',
      })}
      cancelText={intl.formatMessage({
        id: 'common.action.cancel',
        defaultMessage: '取消',
      })}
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
          title={intl.formatMessage({
            id: 'pages.endpoints.assignment.assignFailed',
            defaultMessage: '指派失败',
          })}
          description={error}
        />
      ) : null}
      {result ? <AssignmentFailures result={result} /> : null}
      <Descriptions
        size="small"
        column={1}
        style={{ marginBottom: 12 }}
        items={[
          ...(currentLabel !== null
            ? [
                {
                  key: 'current',
                  label: intl.formatMessage({
                    id: 'pages.endpoints.assignment.currentDepartment',
                    defaultMessage: '当前归属',
                  }),
                  children: currentLabel,
                },
              ]
            : []),
          {
            key: 'target',
            label: intl.formatMessage({
              id: 'pages.endpoints.assignment.targetDepartment',
              defaultMessage: '目标部门',
            }),
            children: targetLabel,
          },
        ]}
      />
      <Typography.Text type="secondary" style={{ display: 'block' }}>
        {endpointIds.length > 1
          ? intl.formatMessage({
              id: 'pages.endpoints.assignment.assignDescMulti',
              defaultMessage:
                '会覆盖这些终端当前的部门归属；部分失败不会回滚已成功的终端。',
            })
          : intl.formatMessage({
              id: 'pages.endpoints.assignment.assignDescSingle',
              defaultMessage: '指派只改变组织归属，不影响 Agent 状态。',
            })}
      </Typography.Text>
      <Space
        orientation="vertical"
        size="small"
        style={{ width: '100%', marginTop: 12 }}
      >
        <TreeSelect
          aria-label={intl.formatMessage({
            id: 'pages.endpoints.assignment.targetDepartmentAria',
            defaultMessage: '目标部门',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.assignment.selectDepartment',
            defaultMessage: '选择部门',
          })}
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
          {intl.formatMessage({
            id: 'pages.endpoints.assignment.setUnassigned',
            defaultMessage: '置为未归属（清空部门归属）',
          })}
        </Checkbox>
      </Space>
      {result && result.failed.length > 0 ? (
        <Button
          size="small"
          onClick={() =>
            void run(result.failed.map((failure) => failure.endpoint_id))
          }
        >
          {intl.formatMessage({
            id: 'pages.endpoints.assignment.retryFailed',
            defaultMessage: '重试失败项',
          })}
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
  const intl = useIntl();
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
        setError(
          intl.formatMessage({
            id: 'pages.endpoints.owner.nameRequired',
            defaultMessage: '请输入用户名',
          }),
        );
        return;
      }
      if (owner.name.length > 64) {
        setError(
          intl.formatMessage({
            id: 'pages.endpoints.owner.nameTooLong',
            defaultMessage: '姓名不能超过 64 个字符',
          }),
        );
        return;
      }
      if (owner.account.length > 64) {
        setError(
          intl.formatMessage({
            id: 'pages.endpoints.owner.accountTooLong',
            defaultMessage: '账号/工号不能超过 64 个字符',
          }),
        );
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
            ? intl.formatMessage(
                {
                  id: 'pages.endpoints.owner.clearSuccess',
                  defaultMessage: '已清空 {updated} 台终端的用户名',
                },
                { updated: response.updated },
              )
            : intl.formatMessage(
                {
                  id: 'pages.endpoints.owner.setSuccess',
                  defaultMessage: '已将 {updated} 台终端的用户名设为 {name}',
                },
                { updated: response.updated, name: owner.name },
              ),
        );
        onClose();
      } else {
        message.warning(
          intl.formatMessage(
            {
              id: 'pages.endpoints.owner.partialSuccess',
              defaultMessage: '已处理 {updated} 台，{failed} 台失败',
            },
            { updated: response.updated, failed: response.failed.length },
          ),
        );
      }
    } catch (caught) {
      setError(
        apiErrorMessage(
          caught,
          intl.formatMessage({
            id: 'pages.endpoints.owner.bulkError',
            defaultMessage: '批量设置用户名失败',
          }),
        ),
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      title={
        endpointIds.length > 1
          ? intl.formatMessage(
              {
                id: 'pages.endpoints.owner.batchTitle',
                defaultMessage: '批量登记用户名（{count} 台）',
              },
              { count: endpointIds.length },
            )
          : intl.formatMessage({
              id: 'pages.endpoints.owner.changeTitle',
              defaultMessage: '更改用户名',
            })
      }
      okText={
        clear
          ? intl.formatMessage({
              id: 'pages.endpoints.owner.clearOk',
              defaultMessage: '清空用户名',
            })
          : intl.formatMessage({
              id: 'pages.endpoints.owner.saveOk',
              defaultMessage: '保存用户名',
            })
      }
      cancelText={intl.formatMessage({
        id: 'common.action.cancel',
        defaultMessage: '取消',
      })}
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
          title={intl.formatMessage({
            id: 'pages.endpoints.owner.saveFailed',
            defaultMessage: '保存失败',
          })}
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
            {intl.formatMessage(
              {
                id: 'pages.endpoints.owner.setTarget',
                defaultMessage: '将 {count} 台终端的用户名设为：{name}',
              },
              {
                count: endpointIds.length,
                name: clear
                  ? intl.formatMessage({
                      id: 'pages.endpoints.owner.notRegistered',
                      defaultMessage: '未登记',
                    })
                  : name.trim() ||
                    intl.formatMessage({
                      id: 'pages.endpoints.owner.notFilled',
                      defaultMessage: '未填写',
                    }),
              },
            )}
          </span>
        }
        description={
          endpointIds.length > 1
            ? intl.formatMessage({
                id: 'pages.endpoints.owner.descMulti',
                defaultMessage: '会覆盖这些终端当前的用户名；用户名允许重名。',
              })
            : intl.formatMessage({
                id: 'pages.endpoints.owner.descSingle',
                defaultMessage: '用户名与部门归属相互独立。',
              })
        }
      />
      <Space orientation="vertical" size="small" style={{ width: '100%' }}>
        <label htmlFor="endpoint-owner-name">
          {intl.formatMessage({
            id: 'pages.endpoints.owner.nameLabel',
            defaultMessage: '用户名（员工姓名）',
          })}
        </label>
        <Input
          id="endpoint-owner-name"
          aria-label={intl.formatMessage({
            id: 'pages.endpoints.owner.nameLabel',
            defaultMessage: '用户名（员工姓名）',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.owner.namePlaceholder',
            defaultMessage: '例如：李晨',
          })}
          maxLength={64}
          value={name}
          disabled={clear}
          onChange={(event) => setName(event.target.value)}
        />
        <label htmlFor="endpoint-owner-account">
          {intl.formatMessage({
            id: 'pages.endpoints.owner.accountLabel',
            defaultMessage: '账号 / 工号（可选）',
          })}
        </label>
        <Input
          id="endpoint-owner-account"
          aria-label={intl.formatMessage({
            id: 'pages.endpoints.owner.accountLabel',
            defaultMessage: '账号 / 工号（可选）',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.owner.accountPlaceholder',
            defaultMessage: '例如：lichen 或 E1024',
          })}
          maxLength={64}
          value={account}
          disabled={clear}
          onChange={(event) => setAccount(event.target.value)}
        />
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.endpoints.owner.hint',
            defaultMessage: '用户名即员工姓名，用于展示与找人，不是登录账号。',
          })}
        </Typography.Text>
        <Checkbox
          checked={clear}
          onChange={(event) => setClear(event.target.checked)}
        >
          {intl.formatMessage({
            id: 'pages.endpoints.owner.clearCheckbox',
            defaultMessage: '清空用户名（置为未登记）',
          })}
        </Checkbox>
      </Space>
      {result && result.failed.length > 0 ? (
        <Button
          size="small"
          onClick={() =>
            void run(result.failed.map((failure) => failure.endpoint_id))
          }
        >
          {intl.formatMessage({
            id: 'pages.endpoints.assignment.retryFailed',
            defaultMessage: '重试失败项',
          })}
        </Button>
      ) : null}
    </Modal>
  );
}
