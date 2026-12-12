import { request } from '@umijs/max';
import type { ControlAction, Finding } from '@/services/ant-design-pro/api';
import { mutationHeaders } from '@/services/axivow/mutations';
import { randomUUID } from '@/utils/uuid';
export type RunOrigin = 'manual' | 'auto' | 'backfill';
export type Run = {
  id: string;
  state: string;
  asset_version_id: string;
  detectors: string[];
  attempt: number;
  /** manual：人工提交；auto：自动检测；backfill：存量回填。 */
  origin?: RunOrigin;
  policy_revision?: string;
  created_at: string;
  completed_at?: string;
  execution_details?: Record<string, unknown>;
};
export type Readiness = {
  static: boolean;
  ai: boolean;
  ai_reason?: string;
  model_name?: string;
  provider_name?: string;
  sandbox: boolean;
  models: { id: string; name: string; provider: string }[];
  default_profile?: string;
};
export const getReadiness = () =>
  request<Readiness>('/api/v1/assessment-readiness');
export const getAssetRuns = (id: string) =>
  request<{ items: Run[] }>(
    `/api/v1/assets/${encodeURIComponent(id)}/assessments`,
  );
export const getAssessment = (id: string) =>
  request<Run>(`/api/v1/assessments/${encodeURIComponent(id)}`);
export async function getRunFindings(asset: string, run: string) {
  const findings: Finding[] = [];
  let cursor = '';
  do {
    const params = new URLSearchParams({
      asset_id: asset,
      assessment_run_id: run,
      limit: '200',
    });
    if (cursor) params.set('cursor', cursor);
    const page = await request<{ items: Finding[]; next_cursor?: string }>(
      `/api/v1/findings?${params}`,
    );
    findings.push(...page.items);
    cursor = page.next_cursor ?? '';
  } while (cursor);
  return findings;
}
/**
 * 单页读取一次检测任务的 findings（游标分页）。后端不返回 total，调用方按
 * next_cursor 前后翻页，不要把已加载页当成完整集合。severity/state 由服务端
 * 过滤，其余文本搜索仍只能作用于已加载页。
 */
export async function getRunFindingsPage(
  asset: string,
  run: string,
  options: {
    cursor?: string | null;
    limit?: number;
    severity?: string;
    state?: string;
  } = {},
) {
  const params = new URLSearchParams({
    asset_id: asset,
    assessment_run_id: run,
    limit: String(options.limit ?? 10),
  });
  if (options.cursor) params.set('cursor', options.cursor);
  if (options.severity) params.set('severity', options.severity);
  if (options.state) params.set('state', options.state);
  const page = await request<{
    items?: Finding[];
    next_cursor?: string | null;
  }>(`/api/v1/findings?${params}`);
  return { items: page.items ?? [], next_cursor: page.next_cursor ?? null };
}
export async function createAssessment(body: {
  asset_version_id: string;
  static: boolean;
  ai: boolean;
  sandbox: boolean;
  model_profile?: string;
}) {
  return request<Run>('/api/v1/assessments', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: { ...body, idempotency_key: randomUUID() },
  });
}
export async function cancelAssessment(id: string) {
  return request<Run>(`/api/v1/assessments/${encodeURIComponent(id)}/cancel`, {
    method: 'POST',
    headers: await mutationHeaders(),
  });
}

export type SkillTask = Run & {
  asset_id: string;
  asset_name: string;
  version: string;
  content_hash: string;
  risks: Record<'critical' | 'high' | 'medium' | 'low' | 'info', number>;
  endpoint_id: string;
  endpoint_hostname: string;
  endpoint_os: string;
  endpoint_status: string;
  endpoint_last_seen_at: string | null;
  agent_product: string;
  source_path: string;
  observation_count: number;
  top_risks: { category: string; severity: string; count: number }[];
  disposition?: {
    action_id: string;
    type: string;
    status: string;
    created_at: string | null;
  } | null;
};

/** 已上传 Skill 归档的有界文本预览（不含二进制内容）。 */
export type SkillPreviewFile = {
  path: string;
  size: number;
  content?: string;
  truncated?: boolean;
  binary?: boolean;
};
export type SkillPreview = {
  asset_id: string;
  sha256: string;
  files: SkillPreviewFile[];
  truncated: boolean;
};
export const getSkillContentPreview = (assetId: string, contentHash?: string) => {
  const params = new URLSearchParams({ format: 'preview' });
  if (contentHash) params.set('content_hash', contentHash);
  return request<SkillPreview>(
    `/api/v1/assets/${encodeURIComponent(assetId)}/content?${params}`,
    { skipErrorHandler: true },
  );
};
/** AST 数据流图中的节点；kind 保留原文，前端按未知值降级展示。 */
export type FindingTraceNode = {
  id: string;
  kind: string;
  file: string;
  line: number;
  column?: number;
  label: string;
  language?: string;
  severity?: string;
};

export type FindingTraceEdge = {
  source: string;
  target: string;
  kind: string;
};

/** GET /api/v1/findings/{id}/trace 的响应结构。 */
export type FindingTrace = {
  finding_id: string;
  content_hash: string;
  /** ast：AST 数据流；evidence：由 finding 证据字段合成的判定链路。 */
  origin?: 'ast' | 'evidence' | string;
  truncated: boolean;
  nodes: FindingTraceNode[];
  edges: FindingTraceEdge[];
};

/**
 * 读取一条 finding 的链路图。
 * AST finding 返回数据流；其余 finding 返回后端合成的证据链路。
 */
export const getFindingTrace = (findingId: string) =>
  request<FindingTrace>(
    `/api/v1/findings/${encodeURIComponent(findingId)}/trace`,
    { skipErrorHandler: true },
  );

/** umi request 抛出的 HTTP 404 判定（后端未实现端点或没有路径时）。 */
export function isHttpNotFound(error: unknown) {
  return (
    (error as { response?: { status?: number } } | undefined)?.response
      ?.status === 404
  );
}

/** Skill 结构图中的节点；kind 保留原文，前端对未知值降级展示。 */
export type SkillStructureNode = {
  id: string;
  /** skill | script | file | finding（后端可能扩展，前端按未知值降级） */
  kind: string;
  label?: string;
  file?: string;
  line?: number;
  language?: string;
  severity?: string;
  finding_id?: string;
};

export type SkillStructureEdge = {
  source: string;
  target: string;
  /** reference | finding */
  kind: string;
};

/** GET /api/v1/skill-assessments/{id}/structure 的响应结构。 */
export type SkillStructure = {
  content_hash: string;
  truncated: boolean;
  nodes: SkillStructureNode[];
  edges: SkillStructureEdge[];
};

/**
 * 读取一次 Skill 检测任务的结构图（Skill → 脚本/文件 → 风险的引用图）。
 * 后端未生成结构数据时可能返回 404 或空 nodes，调用方都按“暂无结构数据”降级。
 */
export const getSkillStructure = (id: string) =>
  request<SkillStructure>(
    `/api/v1/skill-assessments/${encodeURIComponent(id)}/structure`,
    { skipErrorHandler: true },
  );

/** 沙箱 Runner 上报的覆盖范围（后端 sandboxscan.Coverage 无 json tag，键为驼峰）。 */
export type SandboxCoverage = {
  ActivationObserved?: boolean;
  ToolCalls?: number;
  FilesChanged?: number;
  Truncated?: boolean;
};

export type SandboxToolCall = {
  Seq?: number;
  Name?: string;
  ToolUseID?: string;
  Command?: string;
  CommandHash?: string;
  Paths?: string[];
  URLs?: string[];
  ResultStatus?: string;
};

export type SandboxFileChange = {
  Path?: string;
  BeforeHash?: string;
  AfterHash?: string;
  Size?: number;
  Canary?: boolean;
};

export type SandboxNetworkAttempt = {
  Host?: string;
  Port?: number;
  FromTool?: string;
};

export type SandboxCanaryReport = {
  ValueHash?: string;
  Read?: boolean;
  Written?: boolean;
  TranscriptHit?: boolean;
  ModelRequestHit?: boolean;
  ModelResponseHit?: boolean;
};

/** 沙箱内观察到的有界证据；truncated 表示证据被裁剪，结论按不完整处理。 */
export type SandboxEvidencePayload = {
  tool_calls?: SandboxToolCall[];
  files_changed?: SandboxFileChange[];
  network?: SandboxNetworkAttempt[];
  canary?: SandboxCanaryReport;
  /** runc | kata；旧证据可能为空，不能推断为微虚拟机。 */
  runtime?: string;
  /** microvm | shared_kernel。 */
  isolation?: string;
  resources?: { cpu_milli?: number; memory_mb?: number; pids?: number; disk_mb?: number };
  transcript_hash?: string;
  truncated?: boolean;
  destroyed?: boolean;
};

/** GET /api/v1/skill-assessments/{id}/sandbox 的响应结构。 */
export type SandboxEvidence = {
  run_id: string;
  attempt: number;
  content_hash: string;
  policy_revision: string;
  state: string;
  activation: string;
  scenario_id: string;
  scenario_revision: string;
  harness_product: string;
  harness_version: string;
  image_digest: string;
  model_profile: string;
  model: string;
  termination_reason: string;
  exit_code?: number;
  log_summary?: string;
  available_attempts?: number[];
  duration_ms: number;
  coverage?: SandboxCoverage;
  evidence?: SandboxEvidencePayload;
  evidence_hash: string;
  model_requests: number;
  input_tokens: number;
  output_tokens: number;
  created_at: string;
};

/**
 * 读取一次 Skill 检测任务的沙箱执行证据；未执行沙箱时后端返回 404。
 * 调用方用 isHttpNotFound 区分“未执行”与真实错误。
 */
export const getSandboxEvidence = (runID: string, attempt?: number) =>
  request<SandboxEvidence>(
    `/api/v1/skill-assessments/${encodeURIComponent(runID)}/sandbox`,
    {
      params: attempt && attempt > 0 ? { attempt } : undefined,
      skipErrorHandler: true,
    },
  );

/** AST 浏览器中的节点；kind 保留原文，前端对未知值降级展示。 */
export type SkillAstNode = {
  id: string;
  /** function | call | assignment | import | argument | expression */
  kind: string;
  label?: string;
  line?: number;
  column?: number;
};

export type SkillAstEdge = {
  source: string;
  target: string;
  /** child | call | import */
  kind: string;
};

/** GET /api/v1/skill-assessments/{id}/ast 的响应结构（单个文件的有界子图）。 */
export type SkillAst = {
  content_hash: string;
  file: string;
  language: string;
  truncated: boolean;
  focus_node_id?: string;
  nodes: SkillAstNode[];
  edges: SkillAstEdge[];
};

/**
 * 读取单个文件的 AST 有界子图，只返回围绕 focus_line 的类型/位置/标签，
 * 不包含完整源码。语言不受支持时后端可能返回 4xx 或空 language。
 */
export const getSkillAst = (
  id: string,
  file: string,
  options: { focus_line?: number; depth?: number } = {},
) => {
  const params: Record<string, string | number> = { file };
  if (options.focus_line && options.focus_line > 0) {
    params.focus_line = options.focus_line;
  }
  if (options.depth && options.depth > 0) {
    params.depth = options.depth;
  }
  return request<SkillAst>(
    `/api/v1/skill-assessments/${encodeURIComponent(id)}/ast`,
    { params, skipErrorHandler: true },
  );
};

export type Disposition = {id:string;finding_id:string;category:string;previous_state:string;state:string;actor_name:string;assignee_name:string;comment:string;created_at:string};
export type Assignee = {id:string;name:string};
export type AssessmentVersion = import('@/services/ant-design-pro/api').AssetVersion & {content_available:boolean};
export type AssessmentAsset = Omit<import('@/services/ant-design-pro/api').AssetDetail,'versions'> & {versions:AssessmentVersion[]};
export const getSkillTask=(id:string)=>request<SkillTask>(`/api/v1/skill-assessments/${encodeURIComponent(id)}`);
export const listSkillTasks=(params:Record<string,string|number>)=>request<{items:SkillTask[];total:number}>('/api/v1/skill-assessments',{params});
export const getTaskDispositions=(id:string,params:{limit?:number;offset?:number}={})=>request<{items:Disposition[];total:number}>(`/api/v1/skill-assessments/${encodeURIComponent(id)}/dispositions`,{params:{limit:params.limit??20,offset:params.offset}});
export const getAssignees=()=>request<{items:Assignee[]}>('/api/v1/assessment-assignees');
export async function triageFinding(id:string,body:{state:string;comment:string;assignee_id?:string}){
 return request<Finding>(`/api/v1/findings/${encodeURIComponent(id)}`,{method:'PATCH',headers:await mutationHeaders(),data:body});
}
export const getAssessmentAsset=(id:string)=>request<AssessmentAsset>(`/api/v1/assets/${encodeURIComponent(id)}`);
export const searchSkills=(q:string)=>request<{items:import('@/services/ant-design-pro/api').Asset[]}>('/api/v1/assets',{params:{asset_type:'skill',q,limit:30}});

export type SkillDispositionBody = {
  asset_id?: string;
  asset_version_id?: string;
  endpoint_id: string;
  action: 'quarantine' | 'delete' | 'restore';
  source_path?: string;
  content_hash?: string;
  quarantine_command_id?: string;
  reason: string;
};

/** 排队一次 Skill 隔离/删除/恢复动作；实际执行由端点 Agent 校验后完成。 */
export async function disposeSkill(body: SkillDispositionBody) {
  return request<ControlAction>('/api/v1/actions/skill-disposition', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: { ...body, idempotency_key: randomUUID() },
  });
}
