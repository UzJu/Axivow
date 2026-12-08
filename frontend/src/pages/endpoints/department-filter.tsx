import { useIntl } from '@umijs/max';
import { Checkbox, Space, Switch, TreeSelect, Typography } from 'antd';
import { useMemo } from 'react';
import { buildTree } from '@/pages/directory/model';
import type { Department } from '@/services/axivow/departments';

export type DepartmentFilterValue = {
  department_id?: string;
  include_descendants: boolean;
  unassigned: boolean;
};

type DepartmentOption = {
  value: string;
  title: string;
  children?: DepartmentOption[];
};

function departmentOptions(departments: Department[]): DepartmentOption[] {
  const toOption = (
    node: ReturnType<typeof buildTree>[number],
  ): DepartmentOption => ({
    value: node.id,
    title: node.name,
    children: node.children.length
      ? node.children.map(toOption)
      : undefined,
  });
  return buildTree(departments).map(toOption);
}

/**
 * 终端列表的部门筛选：单选部门（可清空）+「包含子部门」开关，
 * 「未归属终端」与部门选择互斥。筛选只影响查询参数，不改变列表缓存语义。
 */
export default function DepartmentFilter({
  departments,
  value,
  onChange,
  loading,
  error,
}: {
  departments: Department[];
  value: DepartmentFilterValue;
  onChange: (value: DepartmentFilterValue) => void;
  loading?: boolean;
  error?: string;
}) {
  const intl = useIntl();
  const options = useMemo(() => departmentOptions(departments), [departments]);

  return (
    <Space wrap size={8}>
      <TreeSelect
        aria-label={intl.formatMessage({
          id: 'pages.endpoints.departmentFilter.ariaLabel',
          defaultMessage: '按部门筛选',
        })}
        placeholder={intl.formatMessage({
          id: 'pages.endpoints.departmentFilter.placeholder',
          defaultMessage: '全部部门',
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
        value={value.unassigned ? undefined : value.department_id}
        disabled={loading}
        notFoundContent={
          error ??
          intl.formatMessage({
            id: 'pages.endpoints.departmentFilter.empty',
            defaultMessage: '暂无部门',
          })
        }
        onChange={(departmentId?: string) =>
          onChange({
            ...value,
            department_id: departmentId || undefined,
            include_descendants: departmentId
              ? value.include_descendants
              : true,
            unassigned: false,
          })
        }
        style={{ width: 200 }}
      />
      {value.department_id && !value.unassigned ? (
        <Space size={4}>
          <Switch
            size="small"
            checked={value.include_descendants}
            onChange={(checked) =>
              onChange({ ...value, include_descendants: checked })
            }
          />
          <Typography.Text>
            {intl.formatMessage({
              id: 'pages.endpoints.departmentFilter.includeChildren',
              defaultMessage: '包含子部门',
            })}
          </Typography.Text>
        </Space>
      ) : null}
      <Checkbox
        checked={value.unassigned}
        onChange={(event) =>
          onChange({
            ...value,
            unassigned: event.target.checked,
            department_id: event.target.checked
              ? undefined
              : value.department_id,
          })
        }
      >
        {intl.formatMessage({
          id: 'pages.endpoints.departmentFilter.unassigned',
          defaultMessage: '未归属终端',
        })}
      </Checkbox>
    </Space>
  );
}
