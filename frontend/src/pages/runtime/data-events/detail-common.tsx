import { Flex, Tag, Tooltip, Typography } from 'antd';
import type { ReactNode } from 'react';
import type { SensitiveExcerpt } from '@/services/ant-design-pro/api';
import type { SensitiveSpan } from '@/services/axivow/sensitive-events';
import {
  categoryColor,
  categoryLabel,
  type SensitiveEventView,
} from './shared';

export type EvidenceRow = {
  key: string;
  category?: string;
  field: string;
  count: number;
  spans?: SensitiveSpan[];
  excerpt?: SensitiveExcerpt;
};

export function buildEvidence(event: SensitiveEventView): EvidenceRow[] {
  const excerptByField = new Map(
    event.excerpts.map((excerpt) => [excerpt.field, excerpt]),
  );
  const rows: EvidenceRow[] = event.detections.map((detection, index) => ({
    key: `detection-${index}-${detection.field}-${detection.category}`,
    category: detection.category,
    field: detection.field,
    count: detection.count || 1,
    spans: detection.spans,
    excerpt: excerptByField.get(detection.field),
  }));
  const detectionFields = new Set(rows.map((row) => row.field));
  event.excerpts.forEach((excerpt, index) => {
    if (detectionFields.has(excerpt.field)) return;
    rows.push({
      key: `excerpt-${index}-${excerpt.field}`,
      field: excerpt.field,
      count: 0,
      excerpt,
    });
  });
  return rows;
}

export function revealKey(field: string, category: string) {
  return `${field}\u0000${category}`;
}

export function CategoryTag({ category }: { category?: string }) {
  if (!category) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  return (
    <Tooltip title={category}>
      <Tag color={categoryColor(category)}>{categoryLabel(category)}</Tag>
    </Tooltip>
  );
}

export function DetailSection({
  title,
  extra,
  children,
}: {
  title: ReactNode;
  extra?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Flex vertical gap={8}>
      <Flex justify="space-between" align="baseline" gap={12} wrap>
        {title}
        {extra}
      </Flex>
      {children}
    </Flex>
  );
}
