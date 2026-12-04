import { Input, Select, Space, Tag } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import { productNames } from '@/components/AIInventory/model';
import {
  quickFilterOf,
  quickFilterPatch,
  type SessionBrowserState,
  type SessionQuickFilter,
  shortId,
} from './browser-model';

type Props = {
  state: SessionBrowserState;
  onChange: (patch: Partial<SessionBrowserState>) => void;
};

const QUICK_FILTERS: Array<{ value: SessionQuickFilter; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'active', label: '进行中' },
  { value: 'ended', label: '已结束' },
  { value: 'risk', label: '有风险' },
  { value: 'gap', label: '有缺口' },
];

const ORDER_OPTIONS = [
  { value: 'recent', label: '最近活动' },
  { value: 'oldest', label: '最早活动' },
];

/** 搜索输入本地保留，300ms 防抖后才写入服务端查询条件。 */
export default function SessionFilters({ state, onChange }: Props) {
  const [query, setQuery] = useState(state.q);
  const queryRef = useRef(state.q);
  const timerRef = useRef<number | undefined>(undefined);
  const onChangeRef = useRef(onChange);

  useEffect(() => {
    onChangeRef.current = onChange;
  }, [onChange]);

  useEffect(() => {
    window.clearTimeout(timerRef.current);
    queryRef.current = state.q;
    setQuery(state.q);
  }, [state.q]);

  useEffect(
    () => () => {
      window.clearTimeout(timerRef.current);
    },
    [],
  );

  const productOptions = useMemo(
    () =>
      Object.entries(productNames).map(([value, label]) => ({
        value,
        label,
      })),
    [],
  );

  const commit = (value: string) => {
    window.clearTimeout(timerRef.current);
    if (value !== queryRef.current) {
      onChangeRef.current({ q: value });
    }
  };

  const handleQueryChange = (value: string) => {
    setQuery(value);
    window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => {
      if (value !== queryRef.current) {
        onChangeRef.current({ q: value });
      }
    }, 300);
  };

  const activeChip = quickFilterOf(state);

  return (
    <div className="session-browser-filters">
      <Input.Search
        allowClear
        aria-label="搜索会话"
        placeholder="搜索标题、会话 ID、终端或用户"
        value={query}
        onChange={(event) => handleQueryChange(event.target.value)}
        onSearch={(value) => commit(value)}
      />

      <div className="session-browser-filters-row">
        <Select
          allowClear
          aria-label="Agent 产品"
          placeholder="全部 Agent 产品"
          showSearch={{ optionFilterProp: 'label' }}
          value={state.product || undefined}
          options={productOptions}
          onChange={(value) => onChange({ product: value ?? '' })}
          style={{ flex: 1, minWidth: 150 }}
        />
        <Select
          aria-label="排序"
          value={state.order}
          options={ORDER_OPTIONS}
          onChange={(value) => onChange({ order: value })}
          style={{ width: 118 }}
        />
      </div>

      <Space className="session-browser-chips" size={[4, 6]} wrap>
        {QUICK_FILTERS.map((filter) => (
          <Tag.CheckableTag
            key={filter.value}
            checked={activeChip === filter.value}
            onChange={() => onChange(quickFilterPatch(filter.value))}
          >
            {filter.label}
          </Tag.CheckableTag>
        ))}
        {state.endpoint ? (
          <Tag
            className="session-browser-endpoint-chip"
            closable
            onClose={() => onChange({ endpoint: '' })}
          >
            终端 {shortId(state.endpoint)}
          </Tag>
        ) : null}
        {state.user ? (
          <Tag
            className="session-browser-endpoint-chip"
            closable
            onClose={() => onChange({ user: '' })}
          >
            用户 {state.user}
          </Tag>
        ) : null}
      </Space>
    </div>
  );
}
