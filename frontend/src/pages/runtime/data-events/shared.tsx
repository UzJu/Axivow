import { Typography } from 'antd';
import type { SensitiveExcerpt } from '@/services/ant-design-pro/api';
import {
  eventSeverity,
  type Severity,
  type SeverityTone,
  severityLabel,
  severityOf,
  severityTone,
} from '@/utils/sensitive-severity';

export {
  eventSeverity,
  type Severity,
  severityLabel,
  severityOf,
  severityTone,
};

export type CategoryTone = SeverityTone;

export function categoryTone(category?: string): CategoryTone {
  return severityTone(severityOf(category));
}

/** 将脱敏占位符渲染为醒目标记；其余文本是端点上保留下来的安全上下文。 */
export function RedactedText({
  text,
  product,
  inline = false,
}: {
  text: string;
  product?: string;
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
        <mark
          key={key}
          className="ev-redaction"
          title={product ? `由 ${product} 在端点脱敏` : '端点脱敏'}
        >
          {product && !inline ? (
            <span className="ev-redaction__product">{product}</span>
          ) : null}
          <span className="ev-redaction__label">已脱敏</span>
          {match[1]}
        </mark>
      );
    }
    return <span key={key}>{part}</span>;
  });
  if (inline) {
    return <span className="ev-excerpt ev-excerpt--inline">{content}</span>;
  }
  return (
    <Typography.Paragraph className="ev-excerpt">
      {content}
    </Typography.Paragraph>
  );
}

function clip(text: string, limit: number) {
  if (text.length <= limit) return text;
  const hit = text.indexOf('[已脱敏:');
  const start = hit > limit - 70 ? Math.max(0, hit - 65) : 0;
  return `${start ? '…' : ''}${text.slice(start, start + limit)}${start + limit < text.length ? '…' : ''}`;
}

export function InlineExcerpt({
  excerpt,
  product,
}: {
  excerpt?: SensitiveExcerpt;
  product?: string;
}) {
  if (!excerpt?.text) {
    return (
      <span className="ev-excerpt-empty">
        仅上报分类，旧版 Agent 没有提供字段级片段
      </span>
    );
  }
  return (
    <span className="ev-excerpt-line">
      <span className="ev-field">{excerpt.field}</span>
      <RedactedText
        text={clip(excerpt.text.replace(/\s+/g, ' ').trim(), 220)}
        product={product}
        inline
      />
    </span>
  );
}

export function categoryLabel(value: string) {
  return (
    (
      {
        'pii.email': '邮箱',
        'pii.phone': '手机号',
        'secret.api_key': 'API 密钥',
        'credential.password': '密码',
      } as Record<string, string>
    )[value] ?? value
  );
}
export function eventName(value: string) {
  return (
    (
      {
        UserPromptSubmit: '用户提交提示词',
        'prompt.attachment': '提示词附件',
        'attribution.text': '归属信息文本',
      } as Record<string, string>
    )[value] ?? value
  );
}
