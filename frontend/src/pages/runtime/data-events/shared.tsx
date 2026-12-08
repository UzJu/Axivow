import { getIntl, useIntl } from '@umijs/max';
import { Flex, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import type { SensitiveExcerpt } from '@/services/ant-design-pro/api';
import type {
  SensitiveEventRecord,
  SensitiveSpan,
} from '@/services/axivow/sensitive-events';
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

/** 后端返回的敏感事件还包含资产/工具投影，生成类型尚未列出。 */
export type SensitiveEventView = SensitiveEventRecord & {
  asset_id?: string;
  asset_version_id?: string;
  tool_name?: string;
  tool_input_skill?: string;
};

function categoryLabels(): Record<string, string> {
  return {
    'pii.email': msg('category.piiEmail', '邮箱'),
    'pii.phone': msg('category.piiPhone', '手机号'),
    'pii.cn_id': msg('category.piiCnId', '身份证号'),
    'pii.credit_card': msg('category.piiCreditCard', '银行卡号'),
    'pii.us_ssn': msg('category.piiUsSsn', '美国社保号'),
    'pii.passport': msg('category.piiPassport', '护照号'),
    'secret.api_key': msg('category.secretApiKey', 'API 密钥'),
    'secret.private_key': msg('category.secretPrivateKey', '私钥'),
    'secret.jwt': msg('category.secretJwt', 'JWT 令牌'),
    'secret.connection_string': msg(
      'category.secretConnectionString',
      '连接字符串',
    ),
    'secret.basic_auth': msg('category.secretBasicAuth', 'Basic 认证头'),
    'secret.bearer_token': msg('category.secretBearerToken', 'Bearer 令牌'),
    'credential.password': msg('category.credentialPassword', '密码'),
    'credential.token': msg('category.credentialToken', '令牌'),
    'cloud.aws_access_key': msg(
      'category.cloudAwsAccessKey',
      'AWS 访问密钥 ID',
    ),
    'cloud.aws_secret_key': msg('category.cloudAwsSecretKey', 'AWS 密钥'),
    'cloud.gcp_api_key': msg('category.cloudGcpApiKey', 'Google Cloud API Key'),
    'cloud.gcp_oauth_secret': msg(
      'category.cloudGcpOauthSecret',
      'Google OAuth 密钥',
    ),
    'cloud.azure_storage_key': msg(
      'category.cloudAzureStorageKey',
      'Azure 存储密钥',
    ),
    'cloud.aliyun_access_key': msg(
      'category.cloudAliyunAccessKey',
      '阿里云 AccessKey',
    ),
    'cloud.tencent_secret_id': msg(
      'category.cloudTencentSecretId',
      '腾讯云 SecretId',
    ),
    'cloud.volcengine_access_key': msg(
      'category.cloudVolcengineAccessKey',
      '火山引擎 AccessKey',
    ),
    'cloud.github_token': msg('category.cloudGithubToken', 'GitHub 令牌'),
    'cloud.gitlab_token': msg('category.cloudGitlabToken', 'GitLab 令牌'),
    'cloud.slack_token': msg('category.cloudSlackToken', 'Slack 令牌'),
    'cloud.stripe_key': msg('category.cloudStripeKey', 'Stripe 密钥'),
    'cloud.digitalocean_token': msg(
      'category.cloudDigitaloceanToken',
      'DigitalOcean 令牌',
    ),
    'cloud.huggingface_token': msg(
      'category.cloudHuggingfaceToken',
      'Hugging Face 令牌',
    ),
    'cloud.npm_token': msg('category.cloudNpmToken', 'npm 令牌'),
    'cloud.sendgrid_key': msg('category.cloudSendgridKey', 'SendGrid 密钥'),
    'cloud.shopify_token': msg('category.cloudShopifyToken', 'Shopify 令牌'),
    'finance.iban': msg('category.financeIban', 'IBAN 账号'),
    'finance.swift_bic': msg('category.financeSwiftBic', 'SWIFT/BIC'),
    'finance.crypto_wallet': msg(
      'category.financeCryptoWallet',
      '加密钱包地址',
    ),
  };
}

export function categoryLabel(value: string) {
  return categoryLabels()[value] ?? value;
}

const TAG_COLORS: Record<SeverityTone, string> = {
  danger: 'red',
  warn: 'orange',
  info: 'blue',
  other: 'purple',
};

export function categoryColor(value?: string) {
  return TAG_COLORS[severityTone(severityOf(value))];
}

export function riskColor(categories: string[]) {
  return TAG_COLORS[severityTone(eventSeverity(categories))];
}

function eventLabels(): Record<string, string> {
  return {
    UserPromptSubmit: msg('event.userPromptSubmit', '用户提交提示词'),
    PreToolUse: msg('event.preToolUse', '工具调用前'),
    PostToolUse: msg('event.postToolUse', '工具调用后'),
    PostToolUseFailure: msg('event.postToolUseFailure', '工具调用失败'),
    SessionStart: msg('event.sessionStart', '会话开始'),
    SessionEnd: msg('event.sessionEnd', '会话结束'),
    Stop: msg('event.stop', '对话停止'),
    SubagentStop: msg('event.subagentStop', '子 Agent 停止'),
    Notification: msg('event.notification', '通知'),
    'session.append': msg('event.sessionAppend', '会话追加（Mods）'),
    'session.start': msg('event.sessionStartMods', '会话开始（Mods）'),
    'session.end': msg('event.sessionEndMods', '会话结束（Mods）'),
    'session.measure': msg('event.sessionMeasure', '会话计量（Mods）'),
    'turn.start': msg('event.turnStart', '对话轮次开始（Mods）'),
    'turn.step': msg('event.turnStep', '对话轮次步骤（Mods）'),
    'turn.complete': msg('event.turnComplete', '对话轮次完成（Mods）'),
    'tool.call': msg('event.toolCall', '工具调用（Mods）'),
    'tool.describe': msg('event.toolDescribe', '工具描述（Mods）'),
    'tool.check': msg('event.toolCheck', '工具检查（Mods）'),
    'agent.offer': msg('event.agentOffer', '子 Agent 提议（Mods）'),
    'attribution.text': msg('event.attributionText', '归属信息文本（Mods）'),
    'prompt.submit': msg('event.promptSubmit', '提示词提交（Mods）'),
    'prompt.section': msg('event.promptSection', '提示词片段（Mods）'),
    'prompt.context': msg('event.promptContext', '提示词上下文（Mods）'),
    'prompt.attachment': msg('event.promptAttachment', '提示词附件（Mods）'),
    'prompt.compose': msg('event.promptCompose', '提示词组装（Mods）'),
    ModsPromptSubmit: msg('event.promptSubmit', '提示词提交（Mods）'),
    ModsPromptSection: msg('event.promptSection', '提示词片段（Mods）'),
    ModsPromptContext: msg('event.promptContext', '提示词上下文（Mods）'),
    ModsPromptAttachment: msg('event.promptAttachment', '提示词附件（Mods）'),
    ModsPromptCompose: msg('event.promptCompose', '提示词组装（Mods）'),
    ModsToolCall: msg('event.toolCall', '工具调用（Mods）'),
    ModsToolDescribe: msg('event.toolDescribe', '工具描述（Mods）'),
    ModsToolCheck: msg('event.toolCheck', '工具检查（Mods）'),
    ModsTurnStart: msg('event.turnStart', '对话轮次开始（Mods）'),
    ModsTurnStep: msg('event.turnStep', '对话轮次步骤（Mods）'),
    ModsTurnComplete: msg('event.turnComplete', '对话轮次完成（Mods）'),
    ModsAgentSpawn: msg('event.agentSpawn', '子 Agent 启动（Mods）'),
    ModsSessionUsage: msg('event.sessionUsage', '会话用量（Mods）'),
  };
}

export function eventName(value: string) {
  return eventLabels()[value] ?? value;
}

/** Claude Code Mods 的官方事件名；未归一化的 lowercase 事件仍按 Mods 归类。 */
const MODS_EVENTS = new Set([
  'turn.start',
  'turn.step',
  'turn.complete',
  'session.start',
  'session.end',
  'session.append',
  'session.measure',
  'prompt.submit',
  'prompt.section',
  'prompt.context',
  'prompt.attachment',
  'prompt.compose',
  'tool.call',
  'tool.check',
  'tool.describe',
  'agent.offer',
  'attribution.text',
  'command.describe',
  'settings.read',
  'fs.read',
  'fs.list',
  'fs.ancestors',
  'process.run',
  'telemetry.log',
  'clock.after',
  'env.get',
  'session.authorize',
  'session.cwd',
  'session.id',
  'session.repo',
  'session.root',
  'session.version',
  'store.get',
  'store.set',
  'ui.log',
]);

const HOOK_EVENTS = new Set([
  'SessionStart',
  'Setup',
  'InstructionsLoaded',
  'UserPromptSubmit',
  'UserPromptExpansion',
  'MessageDisplay',
  'PreToolUse',
  'PermissionRequest',
  'PostToolUse',
  'PostToolUseFailure',
  'PostToolBatch',
  'PermissionDenied',
  'Notification',
  'SubagentStart',
  'SubagentStop',
  'TaskCreated',
  'TaskCompleted',
  'Stop',
  'StopFailure',
  'TeammateIdle',
  'ConfigChange',
  'CwdChanged',
  'DirectoryAdded',
  'FileChanged',
  'WorktreeCreate',
  'WorktreeRemove',
  'PreCompact',
  'PostCompact',
  'PreModelSwitch',
  'PostModelSwitch',
  'SessionEnd',
  'Elicitation',
  'ElicitationResult',
]);

/** 事件名的前缀与已注册事件表足以区分采集入口，无需额外后端字段。 */
export function collectionSource(nativeName: string, agentProduct?: string) {
  if (nativeName.startsWith('Mods')) return msg('source.mods', 'Mods 插件');
  if (
    agentProduct?.toLowerCase().includes('claude') &&
    MODS_EVENTS.has(nativeName)
  ) {
    return msg('source.mods', 'Mods 插件');
  }
  if (HOOK_EVENTS.has(nativeName)) return msg('source.hook', 'Settings Hook');
  return msg('source.native', '原生事件上报');
}

export function shortId(id?: string) {
  if (!id) return '—';
  return id.length > 12 ? id.slice(0, 8) : id;
}

export function formatTime(value?: string) {
  return value ? dayjs(value).format('YYYY-MM-DD HH:mm:ss') : '—';
}

/** 命中偏移的可读摘要：最多列出 3 处，其余用总数概括。 */
export function spanSummary(spans: SensitiveSpan[]) {
  if (!spans.length) return '';
  const separator = msg('common.listSeparator', '、');
  const shown = spans
    .slice(0, 3)
    .map((span) => `${span.start}–${span.end}`)
    .join(separator);
  return spans.length > 3
    ? msg('spanSummary.many', '字符 {shown} 等 {count} 处', {
        shown,
        count: spans.length,
      })
    : msg('spanSummary.one', '字符 {shown}', { shown });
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
  const intl = useIntl();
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
        <span
          key={key}
          className="ev-redaction"
          title={
            product
              ? intl.formatMessage(
                  {
                    id: 'pages.runtime.dataEvents.redactedByProduct',
                    defaultMessage: '由 {product} 在端点脱敏',
                  },
                  { product },
                )
              : intl.formatMessage({
                  id: 'pages.runtime.dataEvents.redactedAtEndpoint',
                  defaultMessage: '端点脱敏',
                })
          }
        >
          {product && !inline ? (
            <span className="ev-redaction__product">{product}</span>
          ) : null}
          <span className="ev-redaction__label">
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.redactedLabel',
              defaultMessage: '已脱敏',
            })}
          </span>
          {match[1]}
        </span>
      );
    }
    return <span key={key}>{part}</span>;
  });
  if (inline) {
    return <span className="ev-excerpt">{content}</span>;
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
  return `${start ? '…' : ''}${text.slice(start, start + limit)}${
    start + limit < text.length ? '…' : ''
  }`;
}

export function InlineExcerpt({
  excerpt,
  product,
}: {
  excerpt?: SensitiveExcerpt;
  product?: string;
}) {
  const intl = useIntl();
  if (!excerpt?.text) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.runtime.dataEvents.legacyNoExcerpt',
          defaultMessage: '仅上报分类，旧版 Agent 没有提供字段级片段',
        })}
      </Typography.Text>
    );
  }
  return (
    <Flex gap={6} align="flex-start" className="ev-excerpt-line">
      <Tag style={{ marginInlineEnd: 0 }}>
        {excerpt.field ||
          intl.formatMessage({
            id: 'pages.runtime.dataEvents.eventContent',
            defaultMessage: '事件内容',
          })}
      </Tag>
      <span className="ev-excerpt--clamp">
        <RedactedText
          text={clip(excerpt.text.replace(/\s+/g, ' ').trim(), 220)}
          product={product}
          inline
        />
      </span>
    </Flex>
  );
}

function msg(
  key: string,
  defaultMessage: string,
  values?: Record<string, string | number>,
) {
  return getIntl().formatMessage(
    { id: `pages.runtime.dataEvents.${key}`, defaultMessage },
    values,
  );
}
