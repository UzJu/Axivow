import { useIntl } from '@umijs/max';
import { Input, Select } from 'antd';
import { useEffect, useState } from 'react';
import {
  type AgentReference,
  type EndpointReference,
  listAgentReferences,
  listEndpointReferences,
  listUserReferences,
  type UserReference,
} from '@/services/axivow/references';

/**
 * 选择已注册资源（端点、Agent 实例、用户）的下拉，替代手填 ID。
 *
 * 数据来自 references 目录（references:read），与各资源的管理接口分离；
 * 读取失败时降级为自由输入，避免已有配置无法保存。成功后按模块缓存一次
 * 结果，同一页面多个下拉不会重复请求。
 */

type SelectOption = { value: string; label: string };
type OptionGroup = { label: string; options: SelectOption[] };

export type RefSelectProps = {
  value?: string;
  onChange?: (value: string | undefined) => void;
  disabled?: boolean;
  placeholder?: string;
};

let agentsPromise: Promise<AgentReference[]> | null = null;

function loadAgents(): Promise<AgentReference[]> {
  agentsPromise ??= listAgentReferences({ silent: true })
    .then((page) => page.items ?? [])
    .catch((error: unknown) => {
      agentsPromise = null;
      throw error;
    });
  return agentsPromise;
}

let usersPromise: Promise<UserReference[]> | null = null;

function loadUsers(): Promise<UserReference[]> {
  usersPromise ??= listUserReferences({ silent: true })
    .then((page) => page.items ?? [])
    .catch((error: unknown) => {
      usersPromise = null;
      throw error;
    });
  return usersPromise;
}

let endpointsPromise: Promise<EndpointReference[]> | null = null;

function loadEndpoints(): Promise<EndpointReference[]> {
  endpointsPromise ??= listEndpointReferences({ silent: true })
    .then((page) => page.items ?? [])
    .catch((error: unknown) => {
      endpointsPromise = null;
      throw error;
    });
  return endpointsPromise;
}

function useResource<T>(loader: () => Promise<T>): {
  data?: T;
  failed: boolean;
} {
  const [state, setState] = useState<{ data?: T; failed: boolean }>({
    failed: false,
  });
  useEffect(() => {
    let active = true;
    loader().then(
      (data) => {
        if (active) setState({ data, failed: false });
      },
      () => {
        if (active) setState({ failed: true });
      },
    );
    return () => {
      active = false;
    };
  }, [loader]);
  return state;
}

function FallbackIdInput({
  value,
  onChange,
  disabled,
  placeholder,
}: RefSelectProps & { placeholder: string }) {
  return (
    <Input
      allowClear
      disabled={disabled}
      value={value}
      placeholder={placeholder}
      onChange={(event) => onChange?.(event.target.value || undefined)}
    />
  );
}

/** 保留已保存但未匹配到列表的 ID，避免展示空白导致误以为未设置。 */
function withCurrent(
  options: SelectOption[],
  value: string | undefined,
  missingLabel: string,
): SelectOption[] {
  if (value && !options.some((option) => option.value === value)) {
    return [{ value, label: `${value}${missingLabel}` }, ...options];
  }
  return options;
}

const selectProps = {
  allowClear: true,
  showSearch: { optionFilterProp: ['label', 'value'] as string[] },
} as const;

export function EndpointSelect({
  value,
  onChange,
  disabled,
  placeholder,
}: RefSelectProps) {
  const intl = useIntl();
  const { data: endpoints, failed } = useResource(loadEndpoints);
  if (failed) {
    return (
      <FallbackIdInput
        value={value}
        onChange={onChange}
        disabled={disabled}
        placeholder={intl.formatMessage({
          id: 'component.resourceSelect.endpoint.fallbackPlaceholder',
          defaultMessage: '无法读取端点引用目录，可手动填写 ID',
        })}
      />
    );
  }
  const options = (endpoints ?? []).map((endpoint) => ({
    value: endpoint.id,
    label: endpoint.hostname
      ? `${endpoint.hostname} · ${endpoint.id}`
      : endpoint.id,
  }));
  return (
    <Select
      {...selectProps}
      disabled={disabled}
      loading={!endpoints}
      value={value || undefined}
      placeholder={
        placeholder ??
        intl.formatMessage({
          id: 'component.resourceSelect.endpoint.placeholder',
          defaultMessage: '选择端点',
        })
      }
      options={withCurrent(
        options,
        value,
        intl.formatMessage({
          id: 'component.resourceSelect.endpoint.unmatched',
          defaultMessage: '（未匹配到端点）',
        }),
      )}
      notFoundContent={
        endpoints
          ? intl.formatMessage({
              id: 'component.resourceSelect.endpoint.empty',
              defaultMessage: '暂无端点',
            })
          : intl.formatMessage({
              id: 'component.resourceSelect.endpoint.loading',
              defaultMessage: '正在读取端点引用目录',
            })
      }
      onChange={(next) => onChange?.(next)}
    />
  );
}

/**
 * Agent 标识既可能是事件上报的 agent_instance_id，也可能是端点 Agent 的
 * installation_id，因此分组列出两种来源。
 */
export function AgentInstanceSelect({
  value,
  onChange,
  disabled,
  placeholder,
}: RefSelectProps) {
  const intl = useIntl();
  const { data: agents, failed } = useResource(loadAgents);
  if (failed) {
    return (
      <FallbackIdInput
        value={value}
        onChange={onChange}
        disabled={disabled}
        placeholder={intl.formatMessage({
          id: 'component.resourceSelect.agent.fallbackPlaceholder',
          defaultMessage: '无法读取 Agent 引用目录，可手动填写 ID',
        })}
      />
    );
  }
  const list: OptionGroup[] = [];
  const instances = (agents ?? [])
    .filter((agent) => agent.type === 'instance')
    .map((agent) => ({
      value: agent.id,
      label: `${agent.product || intl.formatMessage({ id: 'component.resourceSelect.agent.unknownProduct', defaultMessage: '未知产品' })} · ${agent.id}`,
    }));
  if (instances.length > 0) {
    list.push({
      label: intl.formatMessage({
        id: 'component.resourceSelect.agent.instanceGroup',
        defaultMessage: '已观测 Agent 实例',
      }),
      options: instances,
    });
  }
  const installations = (agents ?? [])
    .filter((agent) => agent.type === 'installation')
    .map((agent) => ({
      value: agent.id,
      label: agent.hostname
        ? `${agent.hostname} · ${intl.formatMessage({ id: 'component.resourceSelect.agent.installationLabel', defaultMessage: '安装 {id}' }, { id: agent.id })}`
        : intl.formatMessage(
            {
              id: 'component.resourceSelect.agent.installationLabel',
              defaultMessage: '安装 {id}',
            },
            { id: agent.id },
          ),
    }));
  if (installations.length > 0) {
    list.push({
      label: intl.formatMessage({
        id: 'component.resourceSelect.agent.installationGroup',
        defaultMessage: '端点 Agent 安装 ID',
      }),
      options: installations,
    });
  }
  const known = list.some((group) =>
    group.options.some((option) => option.value === value),
  );
  if (value && !known) {
    list.unshift({
      label: intl.formatMessage({
        id: 'component.resourceSelect.agent.currentGroup',
        defaultMessage: '当前值',
      }),
      options: [
        {
          value,
          label: `${value}${intl.formatMessage({ id: 'component.resourceSelect.agent.unmatched', defaultMessage: '（未匹配到实例）' })}`,
        },
      ],
    });
  }
  return (
    <Select
      {...selectProps}
      disabled={disabled}
      loading={!agents}
      value={value || undefined}
      placeholder={
        placeholder ??
        intl.formatMessage({
          id: 'component.resourceSelect.agent.placeholder',
          defaultMessage: '选择 Agent 实例 / 安装 ID',
        })
      }
      options={list}
      notFoundContent={
        agents
          ? intl.formatMessage({
              id: 'component.resourceSelect.agent.empty',
              defaultMessage: '暂无已注册的 Agent',
            })
          : intl.formatMessage({
              id: 'component.resourceSelect.agent.loading',
              defaultMessage: '正在读取 Agent 引用目录',
            })
      }
      onChange={(next) => onChange?.(next)}
    />
  );
}

export function UserSelect({
  value,
  onChange,
  disabled,
  placeholder,
}: RefSelectProps) {
  const intl = useIntl();
  const { data: users, failed } = useResource(loadUsers);
  if (failed) {
    return (
      <FallbackIdInput
        value={value}
        onChange={onChange}
        disabled={disabled}
        placeholder={intl.formatMessage({
          id: 'component.resourceSelect.user.fallbackPlaceholder',
          defaultMessage: '无法读取用户引用目录，可手动填写用户 ID',
        })}
      />
    );
  }
  const options = (users ?? []).map((user) => ({
    value: user.id,
    label: `${user.display_name || user.username} · ${user.username}${user.disabled ? intl.formatMessage({ id: 'component.resourceSelect.user.disabled', defaultMessage: '（已停用）' }) : ''}`,
  }));
  return (
    <Select
      {...selectProps}
      disabled={disabled}
      loading={!users}
      value={value || undefined}
      placeholder={
        placeholder ??
        intl.formatMessage({
          id: 'component.resourceSelect.user.placeholder',
          defaultMessage: '选择用户',
        })
      }
      options={withCurrent(
        options,
        value,
        intl.formatMessage({
          id: 'component.resourceSelect.user.unmatched',
          defaultMessage: '（未匹配到用户）',
        }),
      )}
      notFoundContent={
        users
          ? intl.formatMessage({
              id: 'component.resourceSelect.user.empty',
              defaultMessage: '暂无用户',
            })
          : intl.formatMessage({
              id: 'component.resourceSelect.user.loading',
              defaultMessage: '正在读取用户引用目录',
            })
      }
      onChange={(next) => onChange?.(next)}
    />
  );
}
