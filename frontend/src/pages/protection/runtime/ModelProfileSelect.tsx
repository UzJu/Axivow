import { useIntl } from '@umijs/max';
import { Input, Select } from 'antd';
import { useEffect, useState } from 'react';
import {
  listModelProfileReferences,
  type ModelProfileReference,
} from '@/services/axivow/references';

/**
 * 选择可引用的模型 Profile，替代手填 Profile ID。
 *
 * 数据来自 references 目录（references:read），与模型配置管理权限分离；
 * 读取失败时降级为自由输入，避免已有配置无法保存。
 */

const cache = new Map<'text' | 'embedding', Promise<ModelProfileReference[]>>();

function loadProfiles(
  kind: 'text' | 'embedding',
): Promise<ModelProfileReference[]> {
  let promise = cache.get(kind);
  if (!promise) {
    promise = listModelProfileReferences(kind, { silent: true })
      .then((page) => page.items ?? [])
      .catch((error: unknown) => {
        // 失败不缓存，下次挂载重试。
        cache.delete(kind);
        throw error;
      });
    cache.set(kind, promise);
  }
  return promise;
}

type ProfilesState = {
  profiles?: ModelProfileReference[];
  failed: boolean;
};

function useModelProfiles(kind: 'text' | 'embedding'): ProfilesState {
  const [state, setState] = useState<ProfilesState>({ failed: false });
  useEffect(() => {
    let active = true;
    loadProfiles(kind).then(
      (profiles) => {
        if (active) setState({ profiles, failed: false });
      },
      () => {
        if (active) setState({ failed: true });
      },
    );
    return () => {
      active = false;
    };
  }, [kind]);
  return state;
}

export function ModelProfileSelect({
  kind = 'text',
  value,
  onChange,
  disabled,
  placeholder,
}: {
  /** embedding 只列出 kind=embedding 的 Profile，text 只列出文本模型。 */
  kind?: 'text' | 'embedding';
  value?: string;
  onChange?: (value: string | undefined) => void;
  disabled?: boolean;
  placeholder?: string;
}) {
  const intl = useIntl();
  const { profiles, failed } = useModelProfiles(kind);
  const defaultLabel = intl.formatMessage({
    id: 'pages.protection.runtime.modelProfile.defaultModel',
    defaultMessage: '系统默认模型',
  });

  if (failed) {
    return (
      <Input
        allowClear
        disabled={disabled}
        value={value}
        placeholder={intl.formatMessage({
          id: 'pages.protection.runtime.modelProfile.loadFailedPlaceholder',
          defaultMessage: '无法读取模型 Profile 目录，可手动填写 Profile ID',
        })}
        onChange={(event) => onChange?.(event.target.value || undefined)}
      />
    );
  }

  const defaultMark = intl.formatMessage({
    id: 'pages.protection.runtime.modelProfile.defaultMark',
    defaultMessage: '（默认）',
  });
  const options = (profiles ?? []).map((profile) => ({
    value: profile.id,
    label: `${profile.name || profile.id} · ${profile.model}${profile.default ? defaultMark : ''}`,
  }));

  // 已保存但已从模型配置中移除的 Profile 仍需可见，否则用户会误以为未设置。
  if (value && !options.some((option) => option.value === value)) {
    options.unshift({
      value,
      label: intl.formatMessage(
        {
          id: 'pages.protection.runtime.modelProfile.missingProfile',
          defaultMessage: '{value}（未在模型配置中）',
        },
        { value },
      ),
    });
  }

  return (
    <Select
      allowClear
      showSearch={{ optionFilterProp: ['label', 'value'] }}
      disabled={disabled}
      loading={!profiles}
      value={value || undefined}
      placeholder={placeholder ?? defaultLabel}
      options={options}
      notFoundContent={
        profiles
          ? intl.formatMessage(
              kind === 'embedding'
                ? {
                    id: 'pages.protection.runtime.modelProfile.noEmbedding',
                    defaultMessage:
                      '暂无 embedding Profile，请先在「系统设置 → 模型配置」添加',
                  }
                : {
                    id: 'pages.protection.runtime.modelProfile.noText',
                    defaultMessage:
                      '暂无文本模型 Profile，请先在「系统设置 → 模型配置」添加',
                  },
            )
          : intl.formatMessage({
              id: 'pages.protection.runtime.modelProfile.loading',
              defaultMessage: '正在读取模型 Profile 目录',
            })
      }
      onChange={(next) => onChange?.(next)}
    />
  );
}
