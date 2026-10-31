import { Typography } from 'antd';
import type { SensitiveExcerpt } from '@/services/ant-design-pro/api';

export function categoryColor(category: string) {
  if (category.startsWith('secret.')) return 'red';
  if (category.startsWith('credential.')) return 'volcano';
  if (category.startsWith('pii.')) return 'geekblue';
  return 'purple';
}

export function categoryTone(category?: string) {
  if (!category) return 'other';
  if (category.startsWith('secret.')) return 'danger';
  if (category.startsWith('credential.')) return 'warn';
  if (category.startsWith('pii.')) return 'info';
  return 'other';
}

/** 将脱敏占位符渲染为醒目标记；其余文本是端点上保留下来的安全上下文。 */
export function RedactedText({
  text,
  inline = false,
}: {
  text: string;
  inline?: boolean;
}) {
  let offset = 0;
  const parts = text.split(/(\[已脱敏:[^\]]+\])/g).map((part) => {
    const key = `${offset}:${part.length}`;
    offset += part.length;
    return { part, key };
  });
  const content = parts.map(({ part, key }) => {
    const match = part.match(/^\[已脱敏:([^\]]+)\]$/);
    if (match) {
      return (
        <mark key={key} className="dlp-redaction">
          <span>已脱敏</span>
          {match[1]}
        </mark>
      );
    }
    return <span key={key}>{part}</span>;
  });
  if (inline) {
    return <span className="dlp-excerpt dlp-excerpt--inline">{content}</span>;
  }
  return (
    <Typography.Paragraph className="dlp-excerpt">
      {content}
    </Typography.Paragraph>
  );
}

function clip(text: string, limit: number) {
  if (text.length <= limit) return text;
  return `${text.slice(0, limit)}…`;
}

export function InlineExcerpt({ excerpt }: { excerpt?: SensitiveExcerpt }) {
  if (!excerpt?.text) {
    return (
      <span className="dlp-excerpt-empty">
        仅上报分类，旧版 Agent 没有提供字段级片段
      </span>
    );
  }
  return (
    <span className="dlp-excerpt-line">
      <span className="dlp-field">{excerpt.field}</span>
      <RedactedText text={clip(excerpt.text, 220)} inline />
    </span>
  );
}
