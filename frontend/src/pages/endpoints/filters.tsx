import { useIntl } from '@umijs/max';
import { Input, Select, Space, Typography } from 'antd';
import { productName } from '@/components/AIInventory/model';
import { pathLabel } from '@/pages/directory/model';
import type { Department } from '@/services/axivow/departments';
import DepartmentFilter, {
  type DepartmentFilterValue,
} from './department-filter';
import { osNames, statusColor, statusLabels } from './model';

export default function EndpointFilters({
  query,
  onQueryChange,
  os,
  onOSChange,
  status,
  onStatusChange,
  product,
  onProductChange,
  productOptions,
  departments,
  ownershipFilter,
  onOwnershipFilterChange,
  departmentsLoading,
  departmentsError,
}: {
  query: string;
  onQueryChange: (value: string) => void;
  os?: string;
  onOSChange: (value: string | undefined) => void;
  status?: string;
  onStatusChange: (value: string | undefined) => void;
  product?: string;
  onProductChange: (value: string | undefined) => void;
  productOptions: string[];
  departments: Department[];
  ownershipFilter: DepartmentFilterValue;
  onOwnershipFilterChange: (value: DepartmentFilterValue) => void;
  departmentsLoading: boolean;
  departmentsError: string;
}) {
  const intl = useIntl();
  const selectedDepartment = departments.find(
    (department) => department.id === ownershipFilter.department_id,
  );
  const ownershipFilterSummary = ownershipFilter.unassigned
    ? intl.formatMessage({
        id: 'pages.endpoints.departmentFilter.unassigned',
        defaultMessage: '未归属终端',
      })
    : selectedDepartment
      ? `${pathLabel(selectedDepartment)}${
          ownershipFilter.include_descendants
            ? intl.formatMessage({
                id: 'pages.endpoints.filter.includeChildrenSuffix',
                defaultMessage: '（含子部门）',
              })
            : ''
        }`
      : '';

  return (
    <Space wrap className="inventory-filters">
      <Input
        aria-label={intl.formatMessage({
          id: 'pages.endpoints.filter.searchAria',
          defaultMessage: '搜索终端及资产',
        })}
        placeholder={intl.formatMessage({
          id: 'pages.endpoints.filter.searchPlaceholder',
          defaultMessage: '搜索终端、用户名、Agent 或路径',
        })}
        allowClear
        value={query}
        onChange={(e) => onQueryChange(e.target.value)}
        style={{ width: 280 }}
      />
      <Select
        aria-label={intl.formatMessage({
          id: 'pages.endpoints.filter.osAria',
          defaultMessage: '操作系统',
        })}
        placeholder={intl.formatMessage({
          id: 'pages.endpoints.filter.osPlaceholder',
          defaultMessage: '全部系统',
        })}
        allowClear
        value={os}
        onChange={onOSChange}
        options={Object.entries(osNames).map(([value, label]) => ({
          value,
          label,
        }))}
        style={{ width: 130 }}
      />
      <Select
        aria-label={intl.formatMessage({
          id: 'pages.endpoints.filter.statusAria',
          defaultMessage: '终端状态',
        })}
        placeholder={intl.formatMessage({
          id: 'pages.endpoints.filter.statusPlaceholder',
          defaultMessage: '全部状态',
        })}
        allowClear
        value={status}
        onChange={onStatusChange}
        options={Object.keys(statusColor).map((value) => ({
          value,
          label: statusLabels[value]
            ? intl.formatMessage(statusLabels[value])
            : value,
        }))}
        style={{ width: 130 }}
      />
      <Select
        aria-label={intl.formatMessage({
          id: 'pages.endpoints.filter.productAria',
          defaultMessage: '筛选 AI Agent',
        })}
        placeholder={intl.formatMessage({
          id: 'pages.endpoints.filter.productPlaceholder',
          defaultMessage: '全部 AI Agent',
        })}
        allowClear
        value={product}
        onChange={onProductChange}
        options={productOptions.map((value) => ({
          value,
          label: productName(value),
        }))}
        style={{ width: 160 }}
      />
      <DepartmentFilter
        departments={departments}
        value={ownershipFilter}
        onChange={onOwnershipFilterChange}
        loading={departmentsLoading}
        error={departmentsError}
      />
      {ownershipFilterSummary ? (
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.endpoints.filter.current',
              defaultMessage: '当前筛选：{summary}',
            },
            { summary: ownershipFilterSummary },
          )}
        </Typography.Text>
      ) : null}
    </Space>
  );
}
