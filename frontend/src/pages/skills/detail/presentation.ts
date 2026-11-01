import type { AssetVersion, Finding } from '@/services/ant-design-pro/api';
import type { Readiness, Run } from './assessment-service';
export const isTerminal = (state: string) =>
  ['completed', 'partial', 'inconclusive', 'failed', 'cancelled'].includes(
    state,
  );
export const severityLabels: Record<string, string> = {
  critical: '严重',
  high: '高危',
  medium: '中危',
  low: '低危',
  info: '提示',
};
export const severityColors: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'blue',
  info: 'default',
};
export const detectorName = (detector: string) =>
  ({ static: '规则检查', ai: 'AI 语义分析', sandbox: '沙箱验证' })[detector] ??
  detector;
export const categoryName = (category: string) =>
  ({
    'dangerous.shell': '危险命令执行',
    'secret.api_key': '疑似 API Key 泄露',
    'secret.token': '疑似令牌泄露',
    'secret.password': '疑似硬编码凭据',
    'path.traversal': '敏感路径访问',
    'suspicious.url': '可疑网络目标',
    hidden_unicode: '隐藏字符',
    'instruction.override': '覆盖上级指令',
    'security.bypass': '绕过安全控制',
    'credential.access': '凭据访问',
    'semantic.unsafe_execution': '不安全的代码执行',
    'semantic.instruction_override': '指令覆盖风险',
    'semantic.credential_access': '凭据访问风险',
    'semantic.exfiltration': '数据外传风险',
    'semantic.persistence': '持久化风险',
    'semantic.permission_abuse': '权限滥用风险',
    'unsafe.execution': '不安全代码执行',
    'data.exfiltration': '数据外传风险',
    'coverage.ast': 'AST 覆盖缺口',
    'coverage.shell': 'Shell 覆盖缺口',
    'coverage.reference': '引用图覆盖缺口',
    'correlation.cross-file': '跨文件关联风险',
    'behavior.mismatch': '描述与行为不一致',
    'role.hijack': '角色劫持指令',
    'authority.impersonation': '权威冒充',
    'context.manipulation': '上下文操纵',
    'encoding.obfuscation': '编码/混淆指令',
    'hidden.content': '隐藏内容',
    'prompt.extraction': '系统提示套取',
    'tool.abuse': '工具/权限滥用',
  })[category] ?? category;
/** 覆盖缺口类别（coverage.*）表示检查不完整，不是已确认风险。 */
export const isCoverageCategory = (category?: string | null) =>
  typeof category === 'string' && category.startsWith('coverage.');

/** 示例/文档上下文由后端判定；非空表示严重度已按规则降一级。 */
export const findingContextLabels: Record<string, string> = {
  code_fence: '代码围栏示例',
  blockquote: '引用块示例',
  docs_file: '文档示例',
};
export const isExampleContext = (context?: string | null) =>
  typeof context === 'string' && context !== '';
export const exampleContextLabel = (context?: string | null) =>
  findingContextLabels[context ?? ''] ?? '示例/文档上下文';
export const EXAMPLE_CONTEXT_HINT =
  '该命中位于代码围栏/文档示例，仍需人工确认是否会被实际执行或遵循。';

export type EvidenceView = 'raw' | 'nfkc' | 'dehidden';

/** Cf/零宽/BOM/双向控制/Tag 区字符，仅用于展示时移除。 */
const HIDDEN_CHARS =
  /[\u{00AD}\u{061C}\u{180E}\u{200B}-\u{200F}\u{202A}-\u{202E}\u{2060}-\u{2064}\u{2066}-\u{206F}\u{FEFF}\u{E0000}-\u{E007F}]/gu;

/** 归一化只影响阅读视图，不改变检测结论与服务端行列。 */
export function normalizeEvidenceText(text: string, view: EvidenceView) {
  if (view === 'nfkc') return text.normalize('NFKC');
  if (view === 'dehidden') return text.replace(HIDDEN_CHARS, '');
  return text;
}

/** 安全读取 AI 阶段执行详情（execution_details.ai 为 any）。 */
export function aiExecutionDetail(run?: Run) {
  const raw = run?.execution_details?.ai;
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const detail = raw as Record<string, unknown>;
  const rejected = detail.rejected_evidence;
  const number = (value: unknown) =>
    typeof value === 'number' && Number.isFinite(value) && value > 0
      ? Math.floor(value)
      : 0;
  return {
    state: typeof detail.state === 'string' ? detail.state : '',
    model: typeof detail.model === 'string' ? detail.model : '',
    chunks: number(detail.chunks),
    calls: number(detail.calls),
    inputTokens: number(detail.input_tokens),
    outputTokens: number(detail.output_tokens),
    rejectedEvidence: number(rejected),
  };
}

export function versionName(
  version?: Pick<AssetVersion, 'version' | 'content_hash'>,
) {
  if (!version) return '未知版本';
  return version.version &&
    version.version !== version.content_hash &&
    !/^[a-f0-9]{10,64}$/.test(version.version)
    ? version.version
    : `内容版本 ${version.content_hash.slice(0, 8)}`;
}
/** 把用户主目录前缀缩写成 ~，用于列表与详情中的来源路径。 */
export function shortPath(path: string) {
  const home = path.match(/^\/(?:Users|home)\/[^/]+\//);
  return home ? `~/${path.slice(home[0].length)}` : path;
}
export function readinessReason(readiness?: Readiness) {
  if (!readiness) return '正在检查模型配置';
  if (readiness.ai) return `${readiness.model_name || '默认模型'} · 已配置`;
  return (
    {
      no_models: '尚未添加模型',
      default_model_missing: '已添加模型，但尚未选择默认模型',
      configuration_unavailable: '无法读取模型配置',
      model_unavailable: '所选模型不可用',
    }[readiness.ai_reason ?? ''] ?? 'AI 检测暂不可用'
  );
}
export function runTitle(run?: Run) {
  if (!run) return '尚未开始检测';
  return (
    {
      queued: '已进入检测队列',
      static_running: '正在执行安全检查',
      ai_running: '正在分析 Skill 指令与代码',
      sandbox_running: '正在运行隔离验证',
      completed: '检测已完成',
      inconclusive: '部分检查未完成',
      partial: '部分检查未完成',
      failed: '本次检测未完成',
      cancelled: '检测已取消',
    }[run.state] ?? '正在处理'
  );
}
export function stageResult(
  run: Run,
  detector: string,
): { label: string; detail: string; ok: boolean } {
  if (!run.detectors.includes(detector))
    return { label: '未启用', detail: '本次检测未包含此项', ok: false };
  const staticError = run.execution_details?.static_error;
  if (detector === 'static' && typeof staticError === 'string')
    return {
      label: '未完成',
      detail: staticError.includes('上限')
        ? '内容超过检测大小限制，请调整文件包后重新采集。'
        : '内容文件无法解析，请重新采集后再检测。',
      ok: false,
    };
  const result = run.execution_details?.[detector];
  if (
    (detector === 'static' &&
      typeof result === 'string' &&
      result.startsWith('static-')) ||
    (typeof result === 'object' &&
      result !== null &&
      'state' in result &&
      result.state === 'completed')
  )
    return {
      label: '已完成',
      detail:
        detector === 'static'
          ? '危险命令、凭据、路径与指令规则检查已完成'
          : '已使用提交时绑定的模型完成分析',
      ok: true,
    };
  if (!isTerminal(run.state))
    return { label: '处理中', detail: '正在等待执行结果', ok: false };
  const detail =
    typeof result === 'string'
      ? ({
          not_configured: '执行时没有可用默认模型，请完成模型配置后重新检测',
          model_not_bound_at_submission: '提交时未绑定模型，请重新发起检测',
          configuration_changed_recreate_assessment:
            '任务提交后模型配置已改变，请重新检测',
          unsupported_content: '包含暂不支持分析的文件类型',
          invalid_model_output:
            '模型未返回符合要求的分析结果，请检查模型是否适合此任务',
          model_output_truncated:
            '模型输出超过配置的 max_output_tokens，已被截断。请提高模型输出上限或缩小分块后重新检测。',
          model_budget_exceeded: '模型每日额度已用尽，请调整额度或稍后重试',
          model_provider_unavailable:
            '无法连接模型服务，请检查 API 地址、凭据或网络',
          model_timeout: '模型响应超时，可稍后重新检测',
          evidence_incomplete:
            '模型给出的证据无法在原文中验证，本次不采纳其结论',
          inconclusive: '模型或执行环境未返回完整、可验证的结果',
        }[result] ?? '此项未完成，无法给出完整结论')
      : '此项未返回完整结果';
  return {
    label: run.state === 'cancelled' ? '已取消' : '未完成',
    detail,
    ok: false,
  };
}
export function summarize(findings: Finding[]) {
  // 覆盖缺口只说明检查不完整，不是风险发现；单独在 Coverage 面板展示。
  const risks = findings.filter((f) => !isCoverageCategory(f.category));
  return {
    total: risks.length,
    high: risks.filter((f) => ['critical', 'high'].includes(f.severity)).length,
    medium: risks.filter((f) => f.severity === 'medium').length,
    low: risks.filter((f) => ['low', 'info'].includes(f.severity)).length,
  };
}

export const findingStateLabels: Record<string, string> = {
  open: '待处理',
  triaged: '已确认',
  remediation_requested: '待修复',
  accepted_risk: '已接受风险',
  false_positive: '误报',
  resolved: '已修复',
};
export const taskStateLabels: Record<string, string> = {
  queued: '排队中',
  static_running: '检测中',
  ai_running: '检测中',
  sandbox_running: '检测中',
  completed: '已完成',
  partial: '部分完成',
  inconclusive: '部分完成',
  failed: '失败',
  cancelled: '已取消',
};
export const taskStateColor = (state: string) =>
  state === 'completed'
    ? 'success'
    : ['failed'].includes(state)
      ? 'error'
      : ['partial', 'inconclusive'].includes(state)
        ? 'warning'
        : !isTerminal(state)
          ? 'processing'
          : 'default';

export type DispositionState =
  | 'none'
  | 'pending'
  | 'quarantined'
  | 'deleted'
  | 'restored'
  | 'failed';

/** 根据任务携带的最新处置动作推导当前状态。 */
export function dispositionState(
  disposition?: { type: string; status: string } | null,
): DispositionState {
  if (!disposition) return 'none';
  if (
    ['requested', 'authorized', 'sent', 'acknowledged', 'executing'].includes(
      disposition.status,
    )
  ) {
    return 'pending';
  }
  if (
    ['failed', 'unsupported', 'expired', 'rolled_back'].includes(
      disposition.status,
    )
  ) {
    return 'failed';
  }
  if (disposition.type === 'skill_quarantine' && disposition.status === 'succeeded') {
    return 'quarantined';
  }
  if (disposition.type === 'skill_delete' && disposition.status === 'succeeded') {
    return 'deleted';
  }
  if (disposition.type === 'skill_restore' && disposition.status === 'recovered') {
    return 'restored';
  }
  return 'none';
}

export const dispositionLabels: Record<DispositionState, string> = {
  none: '',
  pending: '处置中',
  quarantined: '已隔离',
  deleted: '已删除',
  restored: '已恢复',
  failed: '处置失败',
};

export const dispositionColors: Record<DispositionState, string> = {
  none: 'default',
  pending: 'processing',
  quarantined: 'warning',
  deleted: 'default',
  restored: 'success',
  failed: 'error',
};
