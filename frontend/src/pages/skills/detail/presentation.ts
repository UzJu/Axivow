import { getIntl } from '@umijs/max';
import type { AssetVersion, Finding } from '@/services/ant-design-pro/api';
import type { Readiness, Run } from './assessment-service';
export const isTerminal = (state: string) =>
  ['completed', 'partial', 'inconclusive', 'failed', 'cancelled'].includes(
    state,
  );
export const severityLabels: Record<string, string> = {
  get critical() {
    return getIntl().formatMessage({
      id: 'component.assetRisk.level.critical',
      defaultMessage: '严重',
    });
  },
  get high() {
    return getIntl().formatMessage({
      id: 'component.assetRisk.level.high',
      defaultMessage: '高危',
    });
  },
  get medium() {
    return getIntl().formatMessage({
      id: 'component.assetRisk.level.medium',
      defaultMessage: '中危',
    });
  },
  get low() {
    return getIntl().formatMessage({
      id: 'component.assetRisk.level.low',
      defaultMessage: '低危',
    });
  },
  get info() {
    return getIntl().formatMessage({
      id: 'component.assetRisk.level.info',
      defaultMessage: '提示',
    });
  },
};
export const severityColors: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'blue',
  info: 'default',
};
const detectorMessages: Record<string, { id: string; defaultMessage: string }> =
  {
    static: {
      id: 'pages.skillTasks.detector.static',
      defaultMessage: '规则检查',
    },
    ai: {
      id: 'pages.skillTasks.detector.ai',
      defaultMessage: 'AI 语义分析',
    },
    sandbox: {
      id: 'pages.skillTasks.detector.sandbox',
      defaultMessage: '沙箱验证',
    },
  };
export const detectorName = (detector: string) => {
  const message = detectorMessages[detector];
  return message ? getIntl().formatMessage(message) : detector;
};

const categoryMessages: Record<string, { id: string; defaultMessage: string }> =
  {
    'dangerous.shell': {
      id: 'pages.skillTasks.category.dangerousShell',
      defaultMessage: '危险命令执行',
    },
    'secret.api_key': {
      id: 'pages.skillTasks.category.secretApiKey',
      defaultMessage: '疑似 API Key 泄露',
    },
    'secret.token': {
      id: 'pages.skillTasks.category.secretToken',
      defaultMessage: '疑似令牌泄露',
    },
    'secret.password': {
      id: 'pages.skillTasks.category.secretPassword',
      defaultMessage: '疑似硬编码凭据',
    },
    'path.traversal': {
      id: 'pages.skillTasks.category.pathTraversal',
      defaultMessage: '敏感路径访问',
    },
    'suspicious.url': {
      id: 'pages.skillTasks.category.suspiciousUrl',
      defaultMessage: '可疑网络目标',
    },
    hidden_unicode: {
      id: 'pages.skillTasks.category.hiddenUnicode',
      defaultMessage: '隐藏字符',
    },
    'instruction.override': {
      id: 'pages.skillTasks.category.instructionOverride',
      defaultMessage: '覆盖上级指令',
    },
    'security.bypass': {
      id: 'pages.skillTasks.category.securityBypass',
      defaultMessage: '绕过安全控制',
    },
    'credential.access': {
      id: 'pages.skillTasks.category.credentialAccess',
      defaultMessage: '凭据访问',
    },
    'semantic.unsafe_execution': {
      id: 'pages.skillTasks.category.semanticUnsafeExecution',
      defaultMessage: '不安全的代码执行',
    },
    'semantic.instruction_override': {
      id: 'pages.skillTasks.category.semanticInstructionOverride',
      defaultMessage: '指令覆盖风险',
    },
    'semantic.credential_access': {
      id: 'pages.skillTasks.category.semanticCredentialAccess',
      defaultMessage: '凭据访问风险',
    },
    'semantic.exfiltration': {
      id: 'pages.skillTasks.category.semanticExfiltration',
      defaultMessage: '数据外传风险',
    },
    'semantic.persistence': {
      id: 'pages.skillTasks.category.semanticPersistence',
      defaultMessage: '持久化风险',
    },
    'semantic.permission_abuse': {
      id: 'pages.skillTasks.category.semanticPermissionAbuse',
      defaultMessage: '权限滥用风险',
    },
    'unsafe.execution': {
      id: 'pages.skillTasks.category.unsafeExecution',
      defaultMessage: '不安全代码执行',
    },
    'data.exfiltration': {
      id: 'pages.skillTasks.category.dataExfiltration',
      defaultMessage: '数据外传风险',
    },
    'coverage.ast': {
      id: 'pages.skillTasks.category.coverageAst',
      defaultMessage: 'AST 覆盖缺口',
    },
    'coverage.shell': {
      id: 'pages.skillTasks.category.coverageShell',
      defaultMessage: 'Shell 覆盖缺口',
    },
    'coverage.reference': {
      id: 'pages.skillTasks.category.coverageReference',
      defaultMessage: '引用图覆盖缺口',
    },
    'correlation.cross-file': {
      id: 'pages.skillTasks.category.correlationCrossFile',
      defaultMessage: '跨文件关联风险',
    },
    'behavior.mismatch': {
      id: 'pages.skillTasks.category.behaviorMismatch',
      defaultMessage: '描述与行为不一致',
    },
    'role.hijack': {
      id: 'pages.skillTasks.category.roleHijack',
      defaultMessage: '角色劫持指令',
    },
    'authority.impersonation': {
      id: 'pages.skillTasks.category.authorityImpersonation',
      defaultMessage: '权威冒充',
    },
    'context.manipulation': {
      id: 'pages.skillTasks.category.contextManipulation',
      defaultMessage: '上下文操纵',
    },
    'encoding.obfuscation': {
      id: 'pages.skillTasks.category.encodingObfuscation',
      defaultMessage: '编码/混淆指令',
    },
    'hidden.content': {
      id: 'pages.skillTasks.category.hiddenContent',
      defaultMessage: '隐藏内容',
    },
    'prompt.extraction': {
      id: 'pages.skillTasks.category.promptExtraction',
      defaultMessage: '系统提示套取',
    },
    'tool.abuse': {
      id: 'pages.skillTasks.category.toolAbuse',
      defaultMessage: '工具/权限滥用',
    },
  };
export const categoryName = (category: string) => {
  const message = categoryMessages[category];
  return message ? getIntl().formatMessage(message) : category;
};
/** 覆盖缺口类别（coverage.*）表示检查不完整，不是已确认风险。 */
export const isCoverageCategory = (category?: string | null) =>
  typeof category === 'string' && category.startsWith('coverage.');

/** 示例/文档上下文由后端判定；非空表示严重度已按规则降一级。 */
export const findingContextLabels: Record<string, string> = {
  get code_fence() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.context.codeFence',
      defaultMessage: '代码围栏示例',
    });
  },
  get blockquote() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.context.blockquote',
      defaultMessage: '引用块示例',
    });
  },
  get docs_file() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.context.docsFile',
      defaultMessage: '文档示例',
    });
  },
};
export const isExampleContext = (context?: string | null) =>
  typeof context === 'string' && context !== '';
export const exampleContextLabel = (context?: string | null) =>
  findingContextLabels[context ?? ''] ??
  getIntl().formatMessage({
    id: 'pages.skillTasks.context.fallback',
    defaultMessage: '示例/文档上下文',
  });
export const exampleContextHint = () =>
  getIntl().formatMessage({
    id: 'pages.skillTasks.context.hint',
    defaultMessage:
      '该命中位于代码围栏/文档示例，仍需人工确认是否会被实际执行或遵循。',
  });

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
  if (!version)
    return getIntl().formatMessage({
      id: 'pages.skillTasks.version.unknown',
      defaultMessage: '未知版本',
    });
  return version.version &&
    version.version !== version.content_hash &&
    !/^[a-f0-9]{10,64}$/.test(version.version)
    ? version.version
    : getIntl().formatMessage(
        {
          id: 'pages.skillTasks.version.contentVersion',
          defaultMessage: '内容版本 {hash}',
        },
        { hash: version.content_hash.slice(0, 8) },
      );
}
/** 把用户主目录前缀缩写成 ~，用于列表与详情中的来源路径。 */
export function shortPath(path: string) {
  const home = path.match(/^\/(?:Users|home)\/[^/]+\//);
  return home ? `~/${path.slice(home[0].length)}` : path;
}
export function readinessReason(readiness?: Readiness) {
  const intl = getIntl();
  if (!readiness)
    return intl.formatMessage({
      id: 'pages.skillTasks.readiness.checking',
      defaultMessage: '正在检查模型配置',
    });
  if (readiness.ai)
    return intl.formatMessage(
      {
        id: 'pages.skillTasks.readiness.configured',
        defaultMessage: '{model} · 已配置',
      },
      {
        model:
          readiness.model_name ||
          intl.formatMessage({
            id: 'pages.skillTasks.readiness.defaultModel',
            defaultMessage: '默认模型',
          }),
      },
    );
  const reasonMessages: Record<string, { id: string; defaultMessage: string }> =
    {
      no_models: {
        id: 'pages.skillTasks.readiness.noModels',
        defaultMessage: '尚未添加模型',
      },
      default_model_missing: {
        id: 'pages.skillTasks.readiness.defaultModelMissing',
        defaultMessage: '已添加模型，但尚未选择默认模型',
      },
      configuration_unavailable: {
        id: 'pages.skillTasks.readiness.configurationUnavailable',
        defaultMessage: '无法读取模型配置',
      },
      model_unavailable: {
        id: 'pages.skillTasks.readiness.modelUnavailable',
        defaultMessage: '所选模型不可用',
      },
    };
  const message = reasonMessages[readiness.ai_reason ?? ''];
  return message
    ? intl.formatMessage(message)
    : intl.formatMessage({
        id: 'pages.skillTasks.readiness.aiUnavailable',
        defaultMessage: 'AI 检测暂不可用',
      });
}
export function runTitle(run?: Run) {
  const intl = getIntl();
  if (!run)
    return intl.formatMessage({
      id: 'pages.skillTasks.run.notStarted',
      defaultMessage: '尚未开始检测',
    });
  const runMessages: Record<string, { id: string; defaultMessage: string }> = {
    queued: {
      id: 'pages.skillTasks.run.queued',
      defaultMessage: '已进入检测队列',
    },
    static_running: {
      id: 'pages.skillTasks.run.staticRunning',
      defaultMessage: '正在执行安全检查',
    },
    ai_running: {
      id: 'pages.skillTasks.run.aiRunning',
      defaultMessage: '正在分析 Skill 指令与代码',
    },
    sandbox_running: {
      id: 'pages.skillTasks.run.sandboxRunning',
      defaultMessage: '正在运行隔离验证',
    },
    completed: {
      id: 'pages.skillTasks.run.completed',
      defaultMessage: '检测已完成',
    },
    inconclusive: {
      id: 'pages.skillTasks.run.inconclusive',
      defaultMessage: '部分检查未完成',
    },
    partial: {
      id: 'pages.skillTasks.run.partial',
      defaultMessage: '部分检查未完成',
    },
    failed: {
      id: 'pages.skillTasks.run.failed',
      defaultMessage: '本次检测未完成',
    },
    cancelled: {
      id: 'pages.skillTasks.run.cancelled',
      defaultMessage: '检测已取消',
    },
  };
  const message = runMessages[run.state];
  return message
    ? intl.formatMessage(message)
    : intl.formatMessage({
        id: 'pages.skillTasks.run.processing',
        defaultMessage: '正在处理',
      });
}
export function stageResult(
  run: Run,
  detector: string,
): { label: string; detail: string; ok: boolean } {
  const intl = getIntl();
  if (!run.detectors.includes(detector))
    return {
      label: intl.formatMessage({
        id: 'pages.skillTasks.stage.notEnabled',
        defaultMessage: '未启用',
      }),
      detail: intl.formatMessage({
        id: 'pages.skillTasks.stage.notEnabledDetail',
        defaultMessage: '本次检测未包含此项',
      }),
      ok: false,
    };
  const staticError = run.execution_details?.static_error;
  if (detector === 'static' && typeof staticError === 'string')
    return {
      label: intl.formatMessage({
        id: 'pages.skillTasks.stage.incomplete',
        defaultMessage: '未完成',
      }),
      detail: staticError.includes('上限')
        ? intl.formatMessage({
            id: 'pages.skillTasks.stage.sizeLimit',
            defaultMessage: '内容超过检测大小限制，请调整文件包后重新采集。',
          })
        : intl.formatMessage({
            id: 'pages.skillTasks.stage.parseFailed',
            defaultMessage: '内容文件无法解析，请重新采集后再检测。',
          }),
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
      label: intl.formatMessage({
        id: 'pages.skillTasks.stage.completed',
        defaultMessage: '已完成',
      }),
      detail:
        detector === 'static'
          ? intl.formatMessage({
              id: 'pages.skillTasks.stage.staticCompletedDetail',
              defaultMessage: '危险命令、凭据、路径与指令规则检查已完成',
            })
          : intl.formatMessage({
              id: 'pages.skillTasks.stage.aiCompletedDetail',
              defaultMessage: '已使用提交时绑定的模型完成分析',
            }),
      ok: true,
    };
  if (!isTerminal(run.state))
    return {
      label: intl.formatMessage({
        id: 'pages.skillTasks.stage.processing',
        defaultMessage: '处理中',
      }),
      detail: intl.formatMessage({
        id: 'pages.skillTasks.stage.processingDetail',
        defaultMessage: '正在等待执行结果',
      }),
      ok: false,
    };
  const resultMessages: Record<string, { id: string; defaultMessage: string }> =
    {
      not_configured: {
        id: 'pages.skillTasks.stage.notConfigured',
        defaultMessage: '执行时没有可用默认模型，请完成模型配置后重新检测',
      },
      model_not_bound_at_submission: {
        id: 'pages.skillTasks.stage.modelNotBound',
        defaultMessage: '提交时未绑定模型，请重新发起检测',
      },
      configuration_changed_recreate_assessment: {
        id: 'pages.skillTasks.stage.configurationChanged',
        defaultMessage: '任务提交后模型配置已改变，请重新检测',
      },
      unsupported_content: {
        id: 'pages.skillTasks.stage.unsupportedContent',
        defaultMessage: '包含暂不支持分析的文件类型',
      },
      invalid_model_output: {
        id: 'pages.skillTasks.stage.invalidModelOutput',
        defaultMessage: '模型未返回符合要求的分析结果，请检查模型是否适合此任务',
      },
      model_output_truncated: {
        id: 'pages.skillTasks.stage.modelOutputTruncated',
        defaultMessage:
          '模型输出超过配置的 max_output_tokens，已被截断。请提高模型输出上限或缩小分块后重新检测。',
      },
      model_budget_exceeded: {
        id: 'pages.skillTasks.stage.modelBudgetExceeded',
        defaultMessage: '模型每日额度已用尽，请调整额度或稍后重试',
      },
      model_provider_unavailable: {
        id: 'pages.skillTasks.stage.modelProviderUnavailable',
        defaultMessage: '无法连接模型服务，请检查 API 地址、凭据或网络',
      },
      model_timeout: {
        id: 'pages.skillTasks.stage.modelTimeout',
        defaultMessage: '模型响应超时，可稍后重新检测',
      },
      evidence_incomplete: {
        id: 'pages.skillTasks.stage.evidenceIncomplete',
        defaultMessage: '模型给出的证据无法在原文中验证，本次不采纳其结论',
      },
      inconclusive: {
        id: 'pages.skillTasks.stage.inconclusive',
        defaultMessage: '模型或执行环境未返回完整、可验证的结果',
      },
    };
  const detail =
    typeof result === 'string'
      ? (() => {
          const message = resultMessages[result];
          return message
            ? intl.formatMessage(message)
            : intl.formatMessage({
                id: 'pages.skillTasks.stage.incompleteDetail',
                defaultMessage: '此项未完成，无法给出完整结论',
              });
        })()
      : intl.formatMessage({
          id: 'pages.skillTasks.stage.noResult',
          defaultMessage: '此项未返回完整结果',
        });
  return {
    label:
      run.state === 'cancelled'
        ? intl.formatMessage({
            id: 'pages.skillTasks.stage.cancelled',
            defaultMessage: '已取消',
          })
        : intl.formatMessage({
            id: 'pages.skillTasks.stage.incomplete',
            defaultMessage: '未完成',
          }),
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
  get open() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.findingState.open',
      defaultMessage: '待处理',
    });
  },
  get triaged() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.findingState.triaged',
      defaultMessage: '已确认',
    });
  },
  get remediation_requested() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.findingState.remediationRequested',
      defaultMessage: '待修复',
    });
  },
  get accepted_risk() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.findingState.acceptedRisk',
      defaultMessage: '已接受风险',
    });
  },
  get false_positive() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.findingState.falsePositive',
      defaultMessage: '误报',
    });
  },
  get resolved() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.findingState.resolved',
      defaultMessage: '已修复',
    });
  },
};
export const taskStateLabels: Record<string, string> = {
  get queued() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.queued',
      defaultMessage: '排队中',
    });
  },
  get static_running() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.running',
      defaultMessage: '检测中',
    });
  },
  get ai_running() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.running',
      defaultMessage: '检测中',
    });
  },
  get sandbox_running() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.running',
      defaultMessage: '检测中',
    });
  },
  get completed() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.completed',
      defaultMessage: '已完成',
    });
  },
  get partial() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.partial',
      defaultMessage: '部分完成',
    });
  },
  get inconclusive() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.partial',
      defaultMessage: '部分完成',
    });
  },
  get failed() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.failed',
      defaultMessage: '失败',
    });
  },
  get cancelled() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.taskState.cancelled',
      defaultMessage: '已取消',
    });
  },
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
  get pending() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.disposition.pending',
      defaultMessage: '处置中',
    });
  },
  get quarantined() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.disposition.quarantined',
      defaultMessage: '已隔离',
    });
  },
  get deleted() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.disposition.deleted',
      defaultMessage: '已删除',
    });
  },
  get restored() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.disposition.restored',
      defaultMessage: '已恢复',
    });
  },
  get failed() {
    return getIntl().formatMessage({
      id: 'pages.skillTasks.disposition.failed',
      defaultMessage: '处置失败',
    });
  },
};

export const dispositionColors: Record<DispositionState, string> = {
  none: 'default',
  pending: 'processing',
  quarantined: 'warning',
  deleted: 'default',
  restored: 'success',
  failed: 'error',
};
