import { request, useIntl } from '@umijs/max';
import { Select } from 'antd';
import { useEffect, useMemo, useState } from 'react';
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

type ModelSources = { configured: string[]; used: string[] };

let optionsPromise: Promise<ModelSources> | null = null;

function loadOptions(): Promise<ModelSources> {
  optionsPromise ??= Promise.all([
    listModelProfileReferences('text', { silent: true }).catch(() => null),
    request<{ items: GatewayModelUsage[] }>('/api/v1/gateway/usage/models', {
      skipErrorHandler: true,
    }).catch(() => null),
  ]).then(([references, usage]) => {
    const configured = new Set<string>();
    for (const profile of references?.items ?? []) {
      if (profile.model) configured.add(profile.model);
    }
    const used = new Set<string>();
    for (const item of usage?.items ?? []) {
      if (!item.model || configured.has(item.model) || used.has(item.model)) {
        continue;
      }
      used.add(item.model);
    }
    return { configured: [...configured], used: [...used] };
  });
  return optionsPromise;
}

export function AllowedModelsSelect({
  value,
  onChange,
  disabled,
  placeholder,
}: {
  value?: string[];
  onChange?: (value: string[]) => void;
  disabled?: boolean;
  placeholder?: string;
}) {
  const intl = useIntl();
  const [sources, setSources] = useState<ModelSources>();
  useEffect(() => {
    let active = true;
    loadOptions().then(
      (next) => {
        if (active) setSources(next);
      },
      () => {
        if (active) setSources({ configured: [], used: [] });
      },
    );
    return () => {
      active = false;
    };
  }, []);
  const groups = useMemo<OptionGroup[]>(() => {
    const next: OptionGroup[] = [];
    if (sources?.configured.length) {
      next.push({
        label: intl.formatMessage({
          id: 'pages.gateway.apps.allowedModels.configured',
          defaultMessage: '系统模型配置',
        }),
        options: sources.configured.map((model) => ({
          value: model,
          label: model,
        })),
      });
    }
    if (sources?.used.length) {
      next.push({
        label: intl.formatMessage({
          id: 'pages.gateway.apps.allowedModels.usage',
          defaultMessage: '网关历史使用',
        }),
        options: sources.used.map((model) => ({ value: model, label: model })),
      });
    }
    return next;
  }, [sources, intl]);
  return (
    <Select
      mode="tags"
      allowClear
      disabled={disabled}
      loading={!sources}
      value={value}
      tokenSeparators={[',']}
      placeholder={
        placeholder ??
        intl.formatMessage({
          id: 'pages.gateway.apps.allowedModels.placeholder',
          defaultMessage: '选择或输入模型名；留空表示全部',
        })
      }
      options={groups}
      notFoundContent={intl.formatMessage({
        id: 'pages.gateway.apps.allowedModels.notFound',
        defaultMessage: '输入模型名后按回车添加',
      })}
      onChange={(next) => onChange?.(next)}
    />
  );
}
