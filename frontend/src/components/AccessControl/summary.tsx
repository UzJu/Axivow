import type { ReactNode } from 'react';

export type SummaryItem = {
  label: string;
  value: ReactNode;
  note?: string;
};

/**
 * 访问控制页的概要条：一条表面、竖向发丝线分隔，不堆叠卡片。
 */
export function AccessSummary({ items }: { items: SummaryItem[] }) {
  return (
    <dl className="access-summary">
      {items.map((item) => (
        <div className="access-metric" key={item.label}>
          <dt>{item.label}</dt>
          <dd>{item.value}</dd>
          {item.note ? <small>{item.note}</small> : null}
        </div>
      ))}
    </dl>
  );
}
