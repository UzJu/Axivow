import { request } from '@umijs/max';
import { Select } from 'antd';
import { useEffect, useState } from 'react';
import type { GatewayModelUsage } from '@/services/axivow/gateway';
import { listModelProfileReferences } from '@/services/axivow/references';

/**
 * 允许模型多选：选项来自可引用的文本模型 Profile 与网关历史用量，
 * 同时保留任意模型名输入，因为上游模型名不一定已纳入配置。
 * 两个来源读取失败时只显示空选项，tags 模式仍可正常录入。
 */

type OptionGroup = {
  label: string;
  options: { value: string; label: string }[];
};

let optionsPromise: Promise<OptionGroup[]> | null = null;

function loadOptions(): Promise<OptionGroup[]> {
  optionsPromise ??= Promise.all([
    listModelProfileReferences('text', { silent: true }).catch(() => null),
    request<{ items: GatewayModelUsage[] }>('/api/v1/gateway/usage/models', {
      skipErrorHandler: true,
    }).catch(() => null),
  ]).then(([references, usage]) => {
    const groups: OptionGroup[] = [];
    const configured = new Set<string>();
    for (const profile of references?.items ?? []) {
      if (profile.model) configured.add(profile.model);
    }
    if (configured.size > 0) {
      groups.push({
        label: '系统模型配置',
        options: [...configured].map((model) => ({
          value: model,
          label: model,
        })),
      });
    }
    const used = new Set<string>();
    for (const item of usage?.items ?? []) {
      if (!item.model || configured.has(item.model) || used.has(item.model)) {
        continue;
      }
      used.add(item.model);
    }
    if (used.size > 0) {
      groups.push({
        label: '网关历史使用',
        options: [...used].map((model) => ({ value: model, label: model })),
      });
    }
    return groups;
  });
  return optionsPromise;
}

export function AllowedModelsSelect({
  value,
  onChange,
  disabled,
}: {
  value?: string[];
  onChange?: (value: string[]) => void;
  disabled?: boolean;
}) {
  const [groups, setGroups] = useState<OptionGroup[]>();
  useEffect(() => {
    let active = true;
    loadOptions().then(
      (next) => {
        if (active) setGroups(next);
      },
      () => {
        if (active) setGroups([]);
      },
    );
    return () => {
      active = false;
    };
  }, []);
  return (
    <Select
      mode="tags"
      allowClear
      disabled={disabled}
      loading={!groups}
      value={value}
      tokenSeparators={[',']}
      placeholder="选择或输入模型名；留空表示全部"
      options={groups ?? []}
      notFoundContent="输入模型名后按回车添加"
      onChange={(next) => onChange?.(next)}
    />
  );
}
