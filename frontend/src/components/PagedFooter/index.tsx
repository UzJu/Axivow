import { useIntl } from '@umijs/max';
import { Pagination } from 'antd';
import type { CSSProperties } from 'react';
import type { PagedListState } from '@/hooks/usePagedList';

/**
 * antd Pagination footer for cursor-paged lists. The list APIs only return a
 * next cursor, so the page count comes from the server's `total` when known;
 * otherwise it grows one page ahead of what has been loaded.
 */
export function PagedFooter<T>({
  list,
  pageSize,
  totalUnit,
  style,
}: {
  list: PagedListState<T>;
  pageSize: number;
  /** Unit for the known total, e.g. `台终端` renders `共 16 台终端`. */
  totalUnit?: string;
  style?: CSSProperties;
}) {
  const intl = useIntl();
  const total =
    list.total ??
    (list.page - 1) * pageSize + list.items.length + (list.hasNext ? 1 : 0);
  return (
    <Pagination
      style={style}
      current={list.page}
      pageSize={pageSize}
      total={total}
      showTotal={
        totalUnit && list.total !== undefined
          ? (count) =>
              intl.formatMessage(
                {
                  id: 'component.pagedFooter.total',
                  defaultMessage: '共 {count} {unit}',
                },
                { count, unit: totalUnit },
              )
          : undefined
      }
      showLessItems
      showSizeChanger={false}
      size="small"
      onChange={(page) => void list.goTo(page)}
    />
  );
}
