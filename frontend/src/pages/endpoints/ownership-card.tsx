import {
  ApartmentOutlined,
  QuestionCircleOutlined,
  UserOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type Department,
  type EndpointOwner,
  listDepartments,
} from '@/services/axivow/departments';
import type { EndpointRow } from '@/services/axivow/inventory';
import AssignDepartmentModal, { AssignOwnerModal } from './ownership-modals';

function departmentPathLabel(endpoint: EndpointRow) {
  if (!endpoint.department) return '';
  const path = endpoint.department.path ?? [];
  return path.length
    ? path.map((node) => node.name).join(' / ')
    : endpoint.department.name;
}

export function EndpointOwnerCell({
  endpoint,
  canUpdate,
  onEdit,
}: {
  endpoint: EndpointRow;
  canUpdate: boolean;
  onEdit: () => void;
}) {
  const intl = useIntl();
  if (!endpoint.owner?.name) {
    return canUpdate ? (
      <Button
        type="link"
        size="small"
        onClick={(event) => {
          event.stopPropagation();
          onEdit();
        }}
      >
        {intl.formatMessage({
          id: 'pages.endpoints.owner.notRegistered',
          defaultMessage: '未登记',
        })}
      </Button>
    ) : (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.endpoints.owner.notRegistered',
          defaultMessage: '未登记',
        })}
      </Typography.Text>
    );
  }

  const content = (
    <span className="endpoint-owner-cell">
      <b>{endpoint.owner.name}</b>
      {endpoint.owner.account ? <span>{endpoint.owner.account}</span> : null}
    </span>
  );
  return canUpdate ? (
    <Button
      type="link"
      size="small"
      onClick={(event) => {
        event.stopPropagation();
        onEdit();
      }}
    >
      {content}
    </Button>
  ) : (
    content
  );
}

export function EndpointDepartmentCell({
  endpoint,
  canUpdate,
  onAssign,
}: {
  endpoint: EndpointRow;
  canUpdate: boolean;
  onAssign: () => void;
}) {
  const intl = useIntl();
  const label = departmentPathLabel(endpoint);
  if (label) {
    return (
      <Tooltip title={label}>
        <span className="endpoint-department-path">{label}</span>
      </Tooltip>
    );
  }
  return (
    <Space size={4}>
      <Tag color="orange" icon={<WarningOutlined />}>
        {intl.formatMessage({
          id: 'pages.endpoints.department.unassigned',
          defaultMessage: '未归属',
        })}
      </Tag>
      {canUpdate ? (
        <Button
          type="link"
          size="small"
          onClick={(event) => {
            event.stopPropagation();
            onAssign();
          }}
        >
          {intl.formatMessage({
            id: 'pages.endpoints.department.assign',
            defaultMessage: '指派',
          })}
        </Button>
      ) : null}
    </Space>
  );
}

export type EndpointOwnershipCardProps = {
  endpoint: EndpointRow;
  /** 已知部门树时由页面传入，避免详情抽屉再次请求。 */
  departments?: Department[];
  onChanged: () => void;
};

/**
 * 终端详情抽屉中的用户名与部门归属卡片。
 * 用户名即员工姓名，不是 Axivow 登录账号；归属只用于组织治理与筛选。
 */
export default function EndpointOwnershipCard({
  endpoint,
  departments: providedDepartments,
  onChanged,
}: EndpointOwnershipCardProps) {
  const intl = useIntl();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canUpdate = permissions.includes('endpoints:update');
  const [departments, setDepartments] = useState<Department[]>(
    providedDepartments ?? [],
  );
  const [ownerOpen, setOwnerOpen] = useState(false);
  const [departmentOpen, setDepartmentOpen] = useState(false);

  useEffect(() => {
    if (providedDepartments) {
      setDepartments(providedDepartments);
      return;
    }
    let active = true;
    listDepartments()
      .then((result) => {
        if (active) setDepartments(result.items);
      })
      .catch((error) => {
        if (active)
          message.error(
            apiErrorMessage(
              error,
              intl.formatMessage({
                id: 'pages.endpoints.owner.departmentsLoadFailed',
                defaultMessage: '部门树加载失败',
              }),
            ),
          );
      });
    return () => {
      active = false;
    };
  }, [providedDepartments, message]);

  const departmentLabel = departmentPathLabel(endpoint);
  const owner: EndpointOwner | null = endpoint.owner ?? null;

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Card
        size="small"
        title={
          <Space size={6}>
            <UserOutlined />
            {intl.formatMessage({
              id: 'pages.endpoints.owner.cardTitle',
              defaultMessage: '归属信息',
            })}
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.endpoints.owner.cardTooltip',
                defaultMessage:
                  '用户名即员工姓名，不是登录账号；归属只用于组织治理与筛选，不改变终端可见范围、策略执行或权限。',
              })}
            >
              <QuestionCircleOutlined
                style={{ color: 'var(--ant-color-text-tertiary)' }}
              />
            </Tooltip>
          </Space>
        }
      >
        <Space size={24} wrap>
          <Space size={8}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.endpoints.owner.label',
                defaultMessage: '用户名',
              })}
            </Typography.Text>
            {owner ? (
              <span className="ownership-current">
                <b>{owner.name}</b>
                {owner.account ? <span>{owner.account}</span> : null}
              </span>
            ) : (
              <Tag color="orange" icon={<WarningOutlined />}>
                {intl.formatMessage({
                  id: 'pages.endpoints.owner.notRegistered',
                  defaultMessage: '未登记',
                })}
              </Tag>
            )}
            {canUpdate ? (
              <Button
                size="small"
                type="link"
                onClick={() => setOwnerOpen(true)}
              >
                {owner
                  ? intl.formatMessage({
                      id: 'pages.endpoints.owner.changeOwner',
                      defaultMessage: '更改用户名',
                    })
                  : intl.formatMessage({
                      id: 'pages.endpoints.owner.registerOwner',
                      defaultMessage: '登记用户名',
                    })}
              </Button>
            ) : null}
          </Space>

          <Space size={8}>
            <ApartmentOutlined />
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.endpoints.owner.departmentLabel',
                defaultMessage: '归属部门',
              })}
            </Typography.Text>
            {departmentLabel ? (
              <Typography.Text>{departmentLabel}</Typography.Text>
            ) : (
              <Tag color="orange" icon={<WarningOutlined />}>
                {intl.formatMessage({
                  id: 'pages.endpoints.department.unassigned',
                  defaultMessage: '未归属',
                })}
              </Tag>
            )}
            {canUpdate ? (
              <Button
                size="small"
                type="link"
                onClick={() => setDepartmentOpen(true)}
              >
                {departmentLabel
                  ? intl.formatMessage({
                      id: 'pages.endpoints.owner.changeDepartment',
                      defaultMessage: '更改部门',
                    })
                  : intl.formatMessage({
                      id: 'pages.endpoints.owner.assignDepartment',
                      defaultMessage: '指派部门',
                    })}
              </Button>
            ) : null}
          </Space>
        </Space>
      </Card>

      <AssignOwnerModal
        open={ownerOpen}
        endpointIds={[endpoint.id]}
        initialOwner={owner}
        onClose={() => setOwnerOpen(false)}
        onAssigned={onChanged}
      />
      <AssignDepartmentModal
        open={departmentOpen}
        endpointIds={[endpoint.id]}
        departments={departments}
        onClose={() => setDepartmentOpen(false)}
        onAssigned={onChanged}
      />
      {departmentOpen && departments.length === 0 ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.owner.noDepartmentsTitle',
            defaultMessage: '没有可选部门',
          })}
          description={intl.formatMessage({
            id: 'pages.endpoints.owner.noDepartmentsDesc',
            defaultMessage:
              '请先在「系统管理 → 组织目录」创建部门，再指派终端归属。',
          })}
        />
      ) : null}
    </Space>
  );
}
