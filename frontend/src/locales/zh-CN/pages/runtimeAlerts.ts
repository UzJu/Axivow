export default {
  'pages.runtime.alerts.action.allow': '允许',
  'pages.runtime.alerts.action.block': '阻断',
  'pages.runtime.alerts.action.detected': '仅检测',
  'pages.runtime.alerts.action.observe': '观察',
  'pages.runtime.alerts.action.redact': '改写',
  'pages.runtime.alerts.action.wouldBlock': '建议阻断（未应用）',
  'pages.runtime.alerts.action.wouldRedact': '建议改写（未应用）',

  'pages.runtime.alerts.agentNotProvided': 'Agent 未提供',

  'pages.runtime.alerts.column.alert': '告警',
  'pages.runtime.alerts.column.judgment': 'AI 研判',
  'pages.runtime.alerts.column.lastSeen': '最近命中',
  'pages.runtime.alerts.column.policy': '策略与执行',
  'pages.runtime.alerts.column.status': '处置状态',
  'pages.runtime.alerts.column.target': '终端 / Agent',

  'pages.runtime.alerts.common.notProvided': '未提供',
  'pages.runtime.alerts.common.notReported': '未上报',
  'pages.runtime.alerts.common.unknown': '未知',
  'pages.runtime.alerts.common.unlinked': '未关联',

  'pages.runtime.alerts.conclusion.denied.noPoint':
    'Axivow 已阻止该操作，控制点未上报。',
  'pages.runtime.alerts.conclusion.denied.sessionLevel':
    'Axivow 在会话级研判中阻止了该操作。',
  'pages.runtime.alerts.conclusion.denied.title': '已阻断',
  'pages.runtime.alerts.conclusion.denied.withPoint':
    'Axivow 在 {point} 阻止了该操作。',
  'pages.runtime.alerts.conclusion.redacted.noPoint':
    'Axivow 已改写命中内容，控制点未上报。',
  'pages.runtime.alerts.conclusion.redacted.sessionLevel':
    'Axivow 在会话级研判中改写了命中内容。',
  'pages.runtime.alerts.conclusion.redacted.title': '已改写',
  'pages.runtime.alerts.conclusion.redacted.withPoint':
    'Axivow 在 {point} 改写了命中内容。',
  'pages.runtime.alerts.conclusion.unknown.noEffect':
    '未上报可识别的策略动作与执行结果。',
  'pages.runtime.alerts.conclusion.unknown.title': '执行结果未确认',
  'pages.runtime.alerts.conclusion.unknown.withEffect':
    '未上报可识别的策略动作；端点回报执行状态为“{effect}”。',
  'pages.runtime.alerts.conclusion.wouldBlock.description':
    '策略当前为观察模式，已记录命中但未阻止。',
  'pages.runtime.alerts.conclusion.wouldBlock.title': '未实际阻断',
  'pages.runtime.alerts.conclusion.wouldRedact.description':
    '策略当前为观察模式，已记录命中但未改写。',
  'pages.runtime.alerts.conclusion.wouldRedact.title': '未实际改写（观察模式）',

  'pages.runtime.alerts.conversation.bodyRestricted':
    '会话正文受权限限制：当前角色缺少 runtime:read_sensitive，用户/助手正文与工具输入输出不会返回；这不代表该会话没有风险。',
  'pages.runtime.alerts.conversation.emptyNote':
    '未展示对话内容不等于没有风险，可结合证据事件与会话 trace 继续调查。',
  'pages.runtime.alerts.conversation.loadFailed': '加载对话失败',
  'pages.runtime.alerts.conversation.mergedFragments':
    '已合并 {count} 个内部会话片段，按观测时间展示。',
  'pages.runtime.alerts.conversation.noSessionNote':
    '告警作用域只有产品原生会话 ID 时，后端无法定位会话事件。未采集到对话正文不代表没有风险，可结合证据事件与会话 trace 继续调查。',
  'pages.runtime.alerts.conversation.noSessionTitle':
    '未关联内部会话 ID，无法加载对话',
  'pages.runtime.alerts.conversation.truncatedNote':
    '后端报告仍有更多事件，但没有返回可续页游标；结果不完整，可缩小范围后重新打开。',
  'pages.runtime.alerts.conversation.truncatedTitle':
    '当前事件窗口已截断，无法继续分页',

  'pages.runtime.alerts.coverage.contentVisibility': '内容可见性',
  'pages.runtime.alerts.coverage.dropped': '丢弃证据/结论',
  'pages.runtime.alerts.coverage.droppedCount': '{count} 条',
  'pages.runtime.alerts.coverage.droppedTag': '丢弃证据/结论：{value}',
  'pages.runtime.alerts.coverage.events': '事件覆盖',
  'pages.runtime.alerts.coverage.eventsValue':
    '{selected} / {total}，未覆盖 {uncovered}',
  'pages.runtime.alerts.coverage.facts': '事实 {count}',
  'pages.runtime.alerts.coverage.findings': 'findings {count}',
  'pages.runtime.alerts.coverage.flowSignals': '流信号 {count}',
  'pages.runtime.alerts.coverage.graphEdges': '图边 {count}',
  'pages.runtime.alerts.coverage.graphNodes': '图节点 {count}',
  'pages.runtime.alerts.coverage.incompleteNote':
    '模型没有看到完整会话窗口；不能把“未发现风险”当成安全结论。',
  'pages.runtime.alerts.coverage.incompleteTitle':
    '上下文覆盖不完整（{state}）',
  'pages.runtime.alerts.coverage.legacyFormat': '旧格式',
  'pages.runtime.alerts.coverage.listSeparator': '、',
  'pages.runtime.alerts.coverage.missingTag': '缺失：{items}',
  'pages.runtime.alerts.coverage.modelMissing': '模型自报缺口：{items}',
  'pages.runtime.alerts.coverage.modelMissingTitle': '模型自报缺口',
  'pages.runtime.alerts.coverage.noInfo': '该研判没有上下文覆盖信息。',
  'pages.runtime.alerts.coverage.noJudgment':
    '该告警尚未生成 AI 研判，无法展示上下文覆盖。',
  'pages.runtime.alerts.coverage.none': '无',
  'pages.runtime.alerts.coverage.notReported': '未上报',
  'pages.runtime.alerts.coverage.notReportedInfo':
    '本次研判未上报上下文覆盖信息。',
  'pages.runtime.alerts.coverage.pass': '检测通道',
  'pages.runtime.alerts.coverage.passMode': '分析模式',
  'pages.runtime.alerts.coverage.passModeDelta': '{mode}（增量事件 {count}）',
  'pages.runtime.alerts.coverage.passModeTag': '分析模式：{mode}',
  'pages.runtime.alerts.coverage.budgetRoute': '预算降载',
  'pages.runtime.alerts.coverage.budgetRouteTag': '预算降载：{items}',
  'pages.runtime.alerts.coverage.passTag': '检测通道：{pass}',
  'pages.runtime.alerts.coverage.path': '检测路径',
  'pages.runtime.alerts.coverage.pathTag': '检测路径：{path}',
  'pages.runtime.alerts.coverage.promptHistory': '提示词历史',
  'pages.runtime.alerts.coverage.promptHistoryValue':
    '包含 {included}，省略 {omitted}',
  'pages.runtime.alerts.coverage.scale': '检测规模',
  'pages.runtime.alerts.coverage.scope': '覆盖范围',
  'pages.runtime.alerts.coverage.sourcesMissing': '来源缺失',
  'pages.runtime.alerts.coverage.state': '覆盖状态',
  'pages.runtime.alerts.coverage.stateTag': '覆盖状态：{state}',
  'pages.runtime.alerts.coverage.trigger': '触发来源',
  'pages.runtime.alerts.coverage.triggerTag': '触发来源：{trigger}',
  'pages.runtime.alerts.coverage.truncatedTag': '截断原因：{items}',
  'pages.runtime.alerts.coverage.truncationReasons': '截断原因',
  'pages.runtime.alerts.coverage.version': 'Coverage 版本',

  'pages.runtime.alerts.cumulativeHits': '累计 {count} 次',

  'pages.runtime.alerts.detail.agentNotProvided': 'Agent 未提供',
  'pages.runtime.alerts.detail.alertId': '告警 {id}',
  'pages.runtime.alerts.detail.backToList': '返回列表',
  'pages.runtime.alerts.detail.collapse': '收起详情',
  'pages.runtime.alerts.detail.endpointNotProvided': '终端未提供',
  'pages.runtime.alerts.detail.expand': '展开完整详情',
  'pages.runtime.alerts.detail.lastSeen': '最近命中 {time}',
  'pages.runtime.alerts.detail.noSessionTooltip':
    '未关联内部会话 ID，无法打开会话回放',
  'pages.runtime.alerts.detail.openSession': '打开 Agent 会话',
  'pages.runtime.alerts.detail.recordDisposition': '记录处置结论',
  'pages.runtime.alerts.detail.reviewExecution': '核查执行结果',
  'pages.runtime.alerts.detail.shadow': '影子',
  'pages.runtime.alerts.detail.tabDisposition': '处置记录',
  'pages.runtime.alerts.detail.tabEvidence': '证据与上下文',
  'pages.runtime.alerts.detail.tabOverview': '概览',
  'pages.runtime.alerts.detail.title': '告警详情',
  'pages.runtime.alerts.detail.userNotReported': '用户未上报',

  'pages.runtime.alerts.detections.category': '类别',
  'pages.runtime.alerts.detections.empty': '暂无检测历史',
  'pages.runtime.alerts.detections.limit':
    '后端最多返回最近 {limit} 条检测记录，当前列表仅包含这 {limit} 条；更早记录不会返回。',
  'pages.runtime.alerts.detections.loadFailed': '读取检测历史失败',
  'pages.runtime.alerts.detections.name': '检测名称',
  'pages.runtime.alerts.detections.no': '否',
  'pages.runtime.alerts.detections.reason': '理由',
  'pages.runtime.alerts.detections.severity': '严重度',
  'pages.runtime.alerts.detections.shadow': '影子',
  'pages.runtime.alerts.detections.time': '时间',
  'pages.runtime.alerts.detections.total': '共 {total} 条',

  'pages.runtime.alerts.disposition.actualResponse': '实际响应',
  'pages.runtime.alerts.disposition.aiAdvice': 'AI 建议',
  'pages.runtime.alerts.disposition.alert': '告警',
  'pages.runtime.alerts.disposition.auditNote':
    '人工结论与实际响应分别留痕，提交后写入审计。',
  'pages.runtime.alerts.disposition.cancel': '取消',
  'pages.runtime.alerts.disposition.comment': '备注',
  'pages.runtime.alerts.disposition.commentPlaceholder':
    '记录判断依据、复核结论或后续动作',
  'pages.runtime.alerts.disposition.conclusion': '处置结论',
  'pages.runtime.alerts.disposition.conclusionRequired': '请选择处置结论',
  'pages.runtime.alerts.disposition.currentStatus': '当前状态',
  'pages.runtime.alerts.disposition.judgedAt': '研判于 {time}',
  'pages.runtime.alerts.disposition.noJudgmentPermission':
    '无权限查看（runtime:judgment_read）',
  'pages.runtime.alerts.disposition.recorded': '处置结论已记录',
  'pages.runtime.alerts.disposition.save': '保存处置结论',
  'pages.runtime.alerts.disposition.saveFailed': '处置结论保存失败，请重试',
  'pages.runtime.alerts.disposition.statusChange': '状态变更：{current}',
  'pages.runtime.alerts.disposition.title': '记录处置结论',
  'pages.runtime.alerts.disposition.unchanged': '（不变）',

  'pages.runtime.alerts.dispositionRecord.actualEffect': '实际响应动作与回执',
  'pages.runtime.alerts.dispositionRecord.aiAdvice': 'AI 建议',
  'pages.runtime.alerts.dispositionRecord.assignee': '负责人',
  'pages.runtime.alerts.dispositionRecord.assigneeLabel': '负责人 {assignee}',
  'pages.runtime.alerts.dispositionRecord.auditNote':
    '提交人工结论后，状态与备注写入告警并进入审计；AI 建议、实际执行结果不会被人工结论覆盖。后端当前只保留最近一次人工备注。',
  'pages.runtime.alerts.dispositionRecord.currentStatus': '当前处置状态',
  'pages.runtime.alerts.dispositionRecord.effectDetail':
    '控制点 {controlPoint} · 策略版本 {policyVersion} · 端点回执 {receipt}',
  'pages.runtime.alerts.dispositionRecord.humanConclusion': '人工结论',
  'pages.runtime.alerts.dispositionRecord.judgedAtNote':
    '研判时间 {time}；模型建议不替代策略决定与人工结论。',
  'pages.runtime.alerts.dispositionRecord.latestComment': '最近人工备注',
  'pages.runtime.alerts.dispositionRecord.missingTriagePermission':
    '当前账号缺少 runtime:triage 权限',
  'pages.runtime.alerts.dispositionRecord.noComment': '暂无处置备注',
  'pages.runtime.alerts.dispositionRecord.noHumanComment': '尚未记录人工备注。',
  'pages.runtime.alerts.dispositionRecord.noJudgment':
    '尚未生成 AI 研判；未研判不代表没有风险。',
  'pages.runtime.alerts.dispositionRecord.noJudgmentPermission':
    '无权限查看 AI 研判（runtime:judgment_read）。',
  'pages.runtime.alerts.dispositionRecord.record': '记录处置结论',
  'pages.runtime.alerts.dispositionRecord.shadow': '影子',
  'pages.runtime.alerts.dispositionRecord.trailNote':
    '建议、结论与实际响应分别记录',
  'pages.runtime.alerts.dispositionRecord.trailTitle': '三方留痕',
  'pages.runtime.alerts.dispositionRecord.triagePermissionNote':
    '仅可查看告警与证据，不能记录处置结论。',
  'pages.runtime.alerts.dispositionRecord.unassigned': '未分配',
  'pages.runtime.alerts.dispositionRecord.updatedAt': '告警最近更新',

  'pages.runtime.alerts.effect.emittedBlock': '已写出阻断（未回执）',
  'pages.runtime.alerts.effect.emittedRedact': '已写出改写（未回执）',
  'pages.runtime.alerts.effect.enforced': '已生效',
  'pages.runtime.alerts.effect.failed': '执行失败',
  'pages.runtime.alerts.effect.notApplied': '策略未应用',
  'pages.runtime.alerts.effect.note.blockUnconfirmed':
    '端点只确认已写出阻断决定，没有生效回执，不能视为已拦截。',
  'pages.runtime.alerts.effect.note.notApplied':
    '检测已命中，但策略决定未应用到运行时；工具是否执行必须依据工具返回，不能据此判定未执行。',
  'pages.runtime.alerts.effect.note.redactUnconfirmed':
    '端点只确认已写出改写决定，没有生效回执。',
  'pages.runtime.alerts.effect.note.unknown':
    '端点未回报可识别的执行效果，不代表已拦截或安全。',
  'pages.runtime.alerts.effect.observed': '仅观察',
  'pages.runtime.alerts.effect.unknown': '效果未确认',
  'pages.runtime.alerts.effect.unrecognized': '{status}（未识别）',

  'pages.runtime.alerts.empty.error': '告警加载失败。',
  'pages.runtime.alerts.empty.filtered':
    '本页没有符合快捷筛选的告警；可翻页、扩大时间范围或清除筛选。',
  'pages.runtime.alerts.empty.loading': '正在加载告警…',
  'pages.runtime.alerts.empty.none': '没有符合条件的告警。',

  'pages.runtime.alerts.endpointNotProvided': '终端未提供',

  'pages.runtime.alerts.eventChain.clipped': '（已截断）',
  'pages.runtime.alerts.eventChain.controlPoint': '控制点',
  'pages.runtime.alerts.eventChain.cwd': '工作目录',
  'pages.runtime.alerts.eventChain.eventNoPayload': '关联事件未提供可展示正文',
  'pages.runtime.alerts.eventChain.eventNotProvided': '关联事件未提供',
  'pages.runtime.alerts.eventChain.evidenceSource': '证据来源',
  'pages.runtime.alerts.eventChain.factNote':
    '文件内容中的可疑要求、模型推断的风险，与工具是否执行、是否有后续凭据读取或外传是不同事实；请在「证据与上下文」中逐项核查。',
  'pages.runtime.alerts.eventChain.hitCommand': '命中命令',
  'pages.runtime.alerts.eventChain.inferredRisk': 'AI 推断风险（模型结论）',
  'pages.runtime.alerts.eventChain.locateInSession':
    '在 Agent 会话中定位关联事件',
  'pages.runtime.alerts.eventChain.missingNodeNote':
    '缺失节点保留位置，不代表已发生或未发生',
  'pages.runtime.alerts.eventChain.noExplanation':
    '后端未提供检测解释；请结合会话与证据核对，不能据此推断已阻断。',
  'pages.runtime.alerts.eventChain.notReadYet': '尚未读取',
  'pages.runtime.alerts.eventChain.payload': '操作内容',
  'pages.runtime.alerts.eventChain.rawReason': '检测原始判定：{reason}',
  'pages.runtime.alerts.eventChain.relation': '关联：{source}',
  'pages.runtime.alerts.eventChain.target': '操作目标',
  'pages.runtime.alerts.eventChain.title': '事件链',
  'pages.runtime.alerts.eventChain.toolInput': '工具 / 输入',
  'pages.runtime.alerts.eventChain.triggerAction': '触发动作（已观测）',
  'pages.runtime.alerts.eventChain.userInput': '用户输入',

  'pages.runtime.alerts.evidence.ambiguousResult.label': '—',
  'pages.runtime.alerts.evidence.ambiguousResult.note':
    '同一 native tool ID 出现在多个 run 中，而当前观测缺少可判定的 run 身份；不能任选其中一个结果，也不代表工具未执行。',
  'pages.runtime.alerts.evidence.ambiguousResult.preNote':
    '同一 native tool ID 出现在多个 run 中，而当前观测缺少可判定的 run 身份；不能任选其中一个结果。',
  'pages.runtime.alerts.evidence.loading.label': '正在读取会话结果',
  'pages.runtime.alerts.evidence.loading.note':
    '正在读取会话事件，尚未确认工具是否回执。',
  'pages.runtime.alerts.evidence.noToolId.label': '—',
  'pages.runtime.alerts.evidence.noToolId.note':
    '证据事件未携带 tool_use_id 或 native_tool_id。',
  'pages.runtime.alerts.evidence.sessionLevel.label': '不适用（会话级研判）',
  'pages.runtime.alerts.evidence.sessionLevel.note':
    '该告警来自会话级 AI 研判，没有单一控制点、工具调用或工具返回。',
  'pages.runtime.alerts.evidence.notApplicable.label': '该控制点没有工具调用',
  'pages.runtime.alerts.evidence.notApplicable.note':
    '告警来自 {controlPoint}，该控制点不是工具调用，证据事件也没有携带工具标识；工具证据以下方证据事件为准，不据此判断某个工具是否执行。',
  'pages.runtime.alerts.evidence.notApplicable.promptNote':
    '告警来自 UserPromptSubmit：Axivow 在用户输入提交阶段返回策略决定，不存在工具调用、tool_use_id 或工具返回。这里不需要关联工具结果，也不能据此判断某个工具已执行或未执行。',
  'pages.runtime.alerts.evidence.notReported.label': '—',
  'pages.runtime.alerts.evidence.notReported.note':
    '没有找到该 tool_use_id 的工具结束事件。调用可能仍在执行、被权限拒绝、客户端未上报或已超出事件窗口；未回执 ≠ 未执行，也不代表执行成功。',
  'pages.runtime.alerts.evidence.notRequested.label': '执行结果未读取',
  'pages.runtime.alerts.evidence.notRequested.note':
    '告警已关联到具体 tool_use_id。读取会话事件后才能确认是否回执；未读取不代表未执行。',
  'pages.runtime.alerts.evidence.preWithoutPost.label': '—',
  'pages.runtime.alerts.evidence.preWithoutPost.note':
    '已看到 PreToolUse，但没有对应的 PostToolUse / PostToolUseFailure 事件。调用可能仍在执行、在权限阶段被拒绝（此类拒绝不触发失败事件）、客户端未上报或已超出事件窗口；未回执 ≠ 未执行，也不代表执行成功。',
  'pages.runtime.alerts.evidence.productUnsupported.label': '—',
  'pages.runtime.alerts.evidence.productUnsupported.note':
    '该 Agent 产品的 Trace Profile 未声明工具结束事件，无法获得工具执行结果；这不代表工具未执行，也不代表执行成功。',
  'pages.runtime.alerts.evidence.profileUnknown.label': '—',
  'pages.runtime.alerts.evidence.profileUnknown.note':
    '该产品未声明 Trace Profile，无法确认是否会回执工具结果；未回执 ≠ 未执行，也不代表执行成功。',
  'pages.runtime.alerts.evidence.reported.label': '已采集工具返回',
  'pages.runtime.alerts.evidence.reported.note':
    '该内容来自会话中的工具结束事件，证明客户端上报了工具返回；不代表风险已被消除。',
  'pages.runtime.alerts.evidence.reported.unknownStatusLabel':
    '已采集工具返回（状态未知）',
  'pages.runtime.alerts.evidence.reported.unknownStatusNote':
    '该内容来自会话中的工具结束事件，但事件没有给出可解释的成功/失败状态；不代表执行成功。',
  'pages.runtime.alerts.evidence.reportedEmpty.label':
    '已采集 Post 事件，缺少返回内容',
  'pages.runtime.alerts.evidence.reportedEmpty.note':
    '已采集到工具结束事件，但事件没有携带 tool_response / tool_result / error 内容；这不代表执行成功或失败。',
  'pages.runtime.alerts.evidence.reportedFailure.label': '已采集工具失败返回',
  'pages.runtime.alerts.evidence.reportedFailure.note':
    '该内容来自会话中的工具结束事件且状态为失败；错误文本格式由客户端决定，不代表风险已被消除。',
  'pages.runtime.alerts.evidence.reportedFailureEmpty.label':
    '已采集 Post 事件，工具失败且无返回文本',
  'pages.runtime.alerts.evidence.reportedFailureEmpty.note':
    '已采集到工具结束事件且状态为失败，但事件没有携带可展示的返回文本；工具确实失败了，不代表风险已被消除。',
  'pages.runtime.alerts.evidence.reportedInterrupted.label':
    '已采集工具中断返回',
  'pages.runtime.alerts.evidence.reportedInterrupted.note':
    '该内容来自会话中的工具结束事件且状态为中断；内容可能不完整，不代表执行成功。',
  'pages.runtime.alerts.evidence.reportedInterruptedEmpty.label':
    '已采集 Post 事件，工具被中断',
  'pages.runtime.alerts.evidence.reportedInterruptedEmpty.note':
    '已采集到工具结束事件且状态为中断：中断的工具没有完整返回；这不代表执行成功或失败。',
  'pages.runtime.alerts.evidence.reportedRestricted.label':
    '已采集 Post 事件，内容不可见',
  'pages.runtime.alerts.evidence.reportedRestricted.note':
    '已采集到工具结束事件，但当前账号没有 runtime:read_sensitive 权限，返回内容被过滤；这不代表执行成功或失败。',
  'pages.runtime.alerts.evidence.traceFailed.label': '会话结果读取失败',
  'pages.runtime.alerts.evidence.traceFailed.note':
    '读取会话事件失败，无法确认工具是否回执；这不代表工具未执行，也不代表执行成功。',
  'pages.runtime.alerts.evidence.truncated.label': '—',
  'pages.runtime.alerts.evidence.truncated.note':
    '会话事件已按最近窗口截断，无法确认该 tool_use_id 是否另有 Post 事件；未回执 ≠ 未执行，也不代表执行成功。',

  'pages.runtime.alerts.evidenceContext.command': '命令',
  'pages.runtime.alerts.evidenceContext.controlPoint': '控制点',
  'pages.runtime.alerts.evidenceContext.conversationNote':
    '按需加载 · 正文受 runtime:read_sensitive 控制',
  'pages.runtime.alerts.evidenceContext.conversationTitle': '会话对话',
  'pages.runtime.alerts.evidenceContext.cwd': '工作目录',
  'pages.runtime.alerts.evidenceContext.detectionHistoryNote': '不可变检测实例',
  'pages.runtime.alerts.evidenceContext.detectionHistoryTitle': '检测历史',
  'pages.runtime.alerts.evidenceContext.environmentNote':
    '证据事件、工作目录与关联 Skill',
  'pages.runtime.alerts.evidenceContext.environmentTitle': '环境与会话关联',
  'pages.runtime.alerts.evidenceContext.eventsFailed':
    '{count} 条证据事件读取失败',
  'pages.runtime.alerts.evidenceContext.eventsFailedNote':
    '读取失败不能当作未采集；执行结果仍保持未知。',
  'pages.runtime.alerts.evidenceContext.eventsLoading': '正在读取证据事件…',
  'pages.runtime.alerts.evidenceContext.expandJudgment': '展开 AI 研判详情',
  'pages.runtime.alerts.evidenceContext.footerNote':
    '证据按后端脱敏投影展示；缺失字段以 — 表示，不推断执行成功。',
  'pages.runtime.alerts.evidenceContext.fromReference': '来自证据事件引用',
  'pages.runtime.alerts.evidenceContext.judgmentRecordNote':
    '结论、证据、上下文覆盖与人工确认',
  'pages.runtime.alerts.evidenceContext.judgmentRecordTitle':
    '完整 AI 研判记录',
  'pages.runtime.alerts.evidenceContext.missingToolUseId': '缺少 tool_use_id',
  'pages.runtime.alerts.evidenceContext.noJudgmentPermission':
    '无权限查看 AI 研判',
  'pages.runtime.alerts.evidenceContext.noJudgmentPermissionNote':
    '当前账号缺少 runtime:judgment_read 权限。',
  'pages.runtime.alerts.evidenceContext.noSessionLink':
    '未关联内部会话 ID，无法打开会话回放。',
  'pages.runtime.alerts.evidenceContext.notCollected': '未采集',
  'pages.runtime.alerts.evidenceContext.notProvided': '—',
  'pages.runtime.alerts.evidenceContext.notRead': '未读取',
  'pages.runtime.alerts.evidenceContext.notReadYet': '尚未读取',
  'pages.runtime.alerts.evidenceContext.observedEvent': '观测事件',
  'pages.runtime.alerts.evidenceContext.observedTitle': '已观测证据',
  'pages.runtime.alerts.evidenceContext.openSession': '打开 Agent 会话',
  'pages.runtime.alerts.evidenceContext.readFailed': '读取失败',
  'pages.runtime.alerts.evidenceContext.reading': '读取中',
  'pages.runtime.alerts.evidenceContext.relatedId': '关联标识',
  'pages.runtime.alerts.evidenceContext.sessionLevelNotApplicable':
    '不适用（会话级研判）',
  'pages.runtime.alerts.evidenceContext.resultRestricted':
    '已采集工具结束事件，但当前账号无权查看返回内容。',
  'pages.runtime.alerts.evidenceContext.resultTitle': '工具返回 · {eventId}',
  'pages.runtime.alerts.evidenceContext.retry': '重试',
  'pages.runtime.alerts.evidenceContext.reviewExecution': '核查执行结果',
  'pages.runtime.alerts.evidenceContext.target': '目标',
  'pages.runtime.alerts.evidenceContext.tool': '工具',
  'pages.runtime.alerts.evidenceContext.toolResult': '工具返回',

  'pages.runtime.alerts.executionReview.blocked.label': '已阻断，无工具回执',
  'pages.runtime.alerts.executionReview.blocked.note':
    '策略在工具执行前阻断该调用；后续动作是否发生仍以会话事件为准。',
  'pages.runtime.alerts.executionReview.noControlPoint.label': '执行结果待核查',
  'pages.runtime.alerts.executionReview.noControlPoint.note':
    '告警未上报控制点，无法判断是否存在工具调用；未读取工具返回不代表未执行。',
  'pages.runtime.alerts.executionReview.sessionLevel.note':
    '该告警来自会话级研判，没有单一控制点或工具调用；未读取工具返回不代表未执行。',
  'pages.runtime.alerts.executionReview.noTool.label': '该控制点无工具调用',
  'pages.runtime.alerts.executionReview.noTool.note':
    '告警来自 {controlPoint}，该控制点不存在工具调用与工具返回。',
  'pages.runtime.alerts.executionReview.promptNoTool.label':
    '输入阶段无工具调用',
  'pages.runtime.alerts.executionReview.promptNoTool.note':
    '告警来自用户输入提交阶段，不存在工具调用或工具返回；不能据此判断某个工具已执行。',
  'pages.runtime.alerts.executionReview.toolPending.label':
    '工具执行结果待核查',
  'pages.runtime.alerts.executionReview.toolPending.note':
    '尚未读取工具返回；无法确认后续风险动作是否执行，也不能把未回执当作未执行。',

  'pages.runtime.alerts.filterHint':
    'Agent 与时间范围仅筛选本页；终端、处置状态、原始等级与关键词由服务端查询。',

  'pages.runtime.alerts.findingsView.activeFilters': '{count} 个筛选条件',
  'pages.runtime.alerts.findingsView.allCoverage': '全部覆盖',
  'pages.runtime.alerts.findingsView.allFamilies': '全部家族',
  'pages.runtime.alerts.findingsView.allStatuses': '全部状态',
  'pages.runtime.alerts.findingsView.allVerdicts': '全部结论',
  'pages.runtime.alerts.findingsView.coverageAria': '覆盖状态',
  'pages.runtime.alerts.findingsView.coverageLabel': '已加载 · 覆盖不足',
  'pages.runtime.alerts.findingsView.coverageNote':
    '覆盖不足时结论不能当作安全通过',
  'pages.runtime.alerts.findingsView.familyAria': '检测家族',
  'pages.runtime.alerts.findingsView.maliciousLabel': '已加载 · 恶意',
  'pages.runtime.alerts.findingsView.missingPermission':
    '缺少 runtime:judgment_read 权限',
  'pages.runtime.alerts.findingsView.missingPermissionNote':
    '检测结论接口需要 runtime:judgment_read。当前账号可查看运行时基础数据，但不能查看 AI 检测结论。',
  'pages.runtime.alerts.findingsView.noReadPermission': '暂无权限读取检测结论',
  'pages.runtime.alerts.findingsView.noReadPermissionNote':
    '如需查看，请联系管理员授予 runtime:judgment_read。',
  'pages.runtime.alerts.findingsView.refresh': '刷新',
  'pages.runtime.alerts.findingsView.resetFilters': '重置筛选',
  'pages.runtime.alerts.findingsView.reviewLabel': '已加载 · 待复核',
  'pages.runtime.alerts.findingsView.search': '搜索',
  'pages.runtime.alerts.findingsView.searchAria': '搜索检测结论',
  'pages.runtime.alerts.findingsView.searchPlaceholder':
    '搜索检测名称、摘要或理由',
  'pages.runtime.alerts.findingsView.sectionSubtitle':
    '跨会话审查家族级检测结论、覆盖范围与原始证据；空结果不代表安全',
  'pages.runtime.alerts.findingsView.sectionTitle': '检测结论列表',
  'pages.runtime.alerts.findingsView.statusAria': '结论状态',
  'pages.runtime.alerts.findingsView.totalLabel': '筛选结果 · 结论总数',
  'pages.runtime.alerts.findingsView.totalMissing': '后端未返回总数',
  'pages.runtime.alerts.findingsView.verdictAria': '检测结论',

  'pages.runtime.alerts.investigation.collapse': '收起',
  'pages.runtime.alerts.investigation.cwdAtHit': '命中时工作目录',
  'pages.runtime.alerts.investigation.detectionBasis': '检测依据',
  'pages.runtime.alerts.investigation.detectorReason': '检测器判定原文',
  'pages.runtime.alerts.investigation.detectorReasonHint':
    '检测器上报的原始英文原因',
  'pages.runtime.alerts.investigation.environmentSource': '环境证据来源',
  'pages.runtime.alerts.investigation.environmentTitle': '会话与命中环境',
  'pages.runtime.alerts.investigation.event': '事件',
  'pages.runtime.alerts.investigation.eventContentMissing':
    '事件内容未返回，可能未采集或当前账号无敏感内容读取权限。',
  'pages.runtime.alerts.investigation.eventDetailTitle': '事件详情',
  'pages.runtime.alerts.investigation.eventLoadFailed':
    '事件详情加载失败，可能已过保留期或无访问权限。',
  'pages.runtime.alerts.investigation.eventLoading': '正在加载事件…',
  'pages.runtime.alerts.investigation.eventNotInWindow':
    '当前会话窗口未包含命中观测事件，可通过下方证据引用单独读取',
  'pages.runtime.alerts.investigation.eventsEmpty':
    '暂无可用事件，不能据此判断未发生操作。',
  'pages.runtime.alerts.investigation.eventsTruncated':
    '当前仅展示 {shown} / {total} 条会话事件；证据引用可单独加载。',
  'pages.runtime.alerts.investigation.evidenceChainTitle': '证据事件与执行链',
  'pages.runtime.alerts.investigation.evidenceNotProvided': '关联证据未提供',
  'pages.runtime.alerts.investigation.executionConclusion': '执行结论',
  'pages.runtime.alerts.investigation.executionReceipt': '执行回报',
  'pages.runtime.alerts.investigation.executionUser': '执行用户',
  'pages.runtime.alerts.investigation.hitEvidence': '命中证据',
  'pages.runtime.alerts.investigation.intro':
    '证据事件与会话按内部会话 ID 关联；同端点告警仅用于排查，不代表存在因果关系。',
  'pages.runtime.alerts.investigation.joinSeparator': '；',
  'pages.runtime.alerts.investigation.lastEvent': '最近事件',
  'pages.runtime.alerts.investigation.lastSeen': '最近出现',
  'pages.runtime.alerts.investigation.loading': '正在加载关联数据…',
  'pages.runtime.alerts.investigation.noEndpointId':
    '未提供端点 ID，无法关联。',
  'pages.runtime.alerts.investigation.noEnvironment': '暂无可用会话环境。',
  'pages.runtime.alerts.investigation.noSessionNote':
    '该告警未上报内部会话 ID，无法加载执行链。原生会话 ID 不用于替代关联。',
  'pages.runtime.alerts.investigation.noSessionTitle': '未关联内部会话',
  'pages.runtime.alerts.investigation.openSession': '打开完整会话 →',
  'pages.runtime.alerts.investigation.policyAction': '策略动作',
  'pages.runtime.alerts.investigation.policyDecisionsTitle': '关联策略决策',
  'pages.runtime.alerts.investigation.policyEmpty':
    '当前会话数据中没有匹配的策略决策。',
  'pages.runtime.alerts.investigation.productVersion': '产品版本',
  'pages.runtime.alerts.investigation.relatedAlertsTitle': '同端点告警',
  'pages.runtime.alerts.investigation.relatedEmpty':
    '当前返回范围内暂无其他告警。',
  'pages.runtime.alerts.investigation.relatedLoadFailed': '同端点告警加载失败',
  'pages.runtime.alerts.investigation.relatedSummary':
    '端点共 {total} 条 · 展示最近 20 条中的其他告警',
  'pages.runtime.alerts.investigation.retry': '重试',
  'pages.runtime.alerts.investigation.sessionLoadFailed': '会话上下文加载失败',
  'pages.runtime.alerts.investigation.sessionStart': '会话开始',
  'pages.runtime.alerts.investigation.sortedByTime': '按观测时间排序',
  'pages.runtime.alerts.investigation.status': '状态',
  'pages.runtime.alerts.investigation.surface': '接入方式',
  'pages.runtime.alerts.investigation.time': '时间',
  'pages.runtime.alerts.investigation.title': '从告警还原执行上下文',
  'pages.runtime.alerts.investigation.toolCallId': '工具调用 ID',

  'pages.runtime.alerts.judgment.benign': '模型未发现风险',
  'pages.runtime.alerts.judgment.benignNote':
    '模型未发现风险，这不代表安全；仍需结合检测结论与执行证据复核。',
  'pages.runtime.alerts.judgment.conclusion': '结论',
  'pages.runtime.alerts.judgment.confidence': '置信度',
  'pages.runtime.alerts.judgment.confirmRisk': '确认风险',
  'pages.runtime.alerts.judgment.contextHash':
    '上下文哈希：{hash} · 生成于 {time}',
  'pages.runtime.alerts.judgment.coverage': '上下文覆盖',
  'pages.runtime.alerts.judgment.coverage.complete': '完整',
  'pages.runtime.alerts.judgment.coverage.notCollected': '未采集',
  'pages.runtime.alerts.judgment.coverage.notSupported': '产品不支持',
  'pages.runtime.alerts.judgment.coverage.partial': '部分缺失',
  'pages.runtime.alerts.judgment.defaultProfile': '默认 profile',
  'pages.runtime.alerts.judgment.evidence': '证据',
  'pages.runtime.alerts.judgment.failed': '研判失败',
  'pages.runtime.alerts.judgment.failedNoCode':
    '未上报失败原因；失败结果不能作为安全或风险结论。',
  'pages.runtime.alerts.judgment.failedNoEvidence':
    '研判失败，未产生可回查的证据。',
  'pages.runtime.alerts.judgment.failedNote':
    '研判失败；失败结果不能作为安全或风险结论。',
  'pages.runtime.alerts.judgment.failedNote.withCode':
    '研判失败（{code}）；失败结果不能作为安全或风险结论。',
  'pages.runtime.alerts.judgment.failedTitle': '研判失败',
  'pages.runtime.alerts.judgment.failedWithCode':
    '失败原因：{code}。失败结果不能作为安全或风险结论。',
  'pages.runtime.alerts.judgment.falsePositive': '误报',
  'pages.runtime.alerts.judgment.headlineVerdict': '模型结论：{label}',
  'pages.runtime.alerts.judgment.intro':
    '研判基于当前告警事件与会话窗口；它不会覆盖策略阻断，也不会把“未发现风险”当成安全。',
  'pages.runtime.alerts.judgment.latency': '耗时',
  'pages.runtime.alerts.judgment.loadFailed': '读取 AI 研判失败',
  'pages.runtime.alerts.judgment.malicious': '恶意',
  'pages.runtime.alerts.judgment.maliciousNote':
    '模型判定为恶意；该结论是建议，不替代策略决定。',
  'pages.runtime.alerts.judgment.manualConfirm': '人工确认',
  'pages.runtime.alerts.judgment.model': '模型',
  'pages.runtime.alerts.judgment.needsReview': '需复核',
  'pages.runtime.alerts.judgment.noEvidence':
    '没有通过回查的证据；结论不可作为阻断依据。',
  'pages.runtime.alerts.judgment.noJudgment': '尚无 AI 研判',
  'pages.runtime.alerts.judgment.noPermissionEmpty':
    '无权限查看 AI 研判（runtime:judgment_read）。',
  'pages.runtime.alerts.judgment.noPermissionNote':
    '当前账号缺少 runtime:judgment_read 权限。',
  'pages.runtime.alerts.judgment.noPermissionTitle': '无权限查看 AI 研判',
  'pages.runtime.alerts.judgment.noTriagePermission': '当前账号没有处置权限。',
  'pages.runtime.alerts.judgment.notGenerated':
    '该告警尚未生成 AI 研判。未研判不代表没有风险。',
  'pages.runtime.alerts.judgment.notProvided': '未提供',
  'pages.runtime.alerts.judgment.nothingToConfirm':
    '当前没有可确认的模型结论；研判失败/不可判定不产生人工确认项。',
  'pages.runtime.alerts.judgment.origin': '研判来源',
  'pages.runtime.alerts.judgment.origin.alert': '告警研判',
  'pages.runtime.alerts.judgment.origin.synchronous': '同步兜底',
  'pages.runtime.alerts.judgment.polling': '研判中…',
  'pages.runtime.alerts.judgment.promptVersion': '提示词版本',
  'pages.runtime.alerts.judgment.recommended.allow': '建议允许',
  'pages.runtime.alerts.judgment.recommended.block': '建议阻断',
  'pages.runtime.alerts.judgment.recommended.review': '建议复核',
  'pages.runtime.alerts.judgment.recommendedAction': '建议处置',
  'pages.runtime.alerts.judgment.refresh': '刷新',
  'pages.runtime.alerts.judgment.rerun': '重新研判',
  'pages.runtime.alerts.judgment.retry': '重试',
  'pages.runtime.alerts.judgment.riskScore': '风险分',
  'pages.runtime.alerts.judgment.run': '发起 AI 研判',
  'pages.runtime.alerts.judgment.score.compact': '风险 {score}',
  'pages.runtime.alerts.judgment.score.full':
    '风险 {score} · 置信 {confidence}',
  'pages.runtime.alerts.judgment.shadow': '影子',
  'pages.runtime.alerts.judgment.skippedBudget': '预算跳过',
  'pages.runtime.alerts.judgment.skippedBudgetNote':
    '研判预算不足，本次未执行；跳过不代表没有风险。',
  'pages.runtime.alerts.judgment.skippedBudgetTitle': '预算跳过',
  'pages.runtime.alerts.judgment.riskGateSkipped': '未分析 · 低风险跳过',
  'pages.runtime.alerts.judgment.riskGateSkippedNote':
    '风险门禁未触发本次模型研判；未研判不代表没有风险。',
  'pages.runtime.alerts.judgment.shadowNote':
    '影子模式：仅记录模型结论和建议，不执行动作。',
  'pages.runtime.alerts.judgment.stale': '研判早于最近命中',
  'pages.runtime.alerts.judgment.status.failed': '失败',
  'pages.runtime.alerts.judgment.status.skippedBudget': '预算跳过',
  'pages.runtime.alerts.judgment.status.succeeded': '已完成',
  'pages.runtime.alerts.judgment.status.undetermined': '不可判定',
  'pages.runtime.alerts.judgment.submitted':
    '研判任务已提交，等待 Worker 返回结果…',
  'pages.runtime.alerts.judgment.subtitle': '建议，不是策略决定',
  'pages.runtime.alerts.judgment.suspicious': '可疑',
  'pages.runtime.alerts.judgment.suspiciousNote':
    '模型认为行为可疑；该结论是建议，不替代策略决定。',
  'pages.runtime.alerts.judgment.timedOutNote':
    '尚未返回新的研判结果；可稍后刷新或重新发起。',
  'pages.runtime.alerts.judgment.timedOutTitle': '研判超时',
  'pages.runtime.alerts.judgment.title': 'AI 研判',
  'pages.runtime.alerts.judgment.tokens': 'Token',
  'pages.runtime.alerts.judgment.tooltip.action': '建议处置：{action}',
  'pages.runtime.alerts.judgment.tooltip.failureReason': '失败原因：{code}',
  'pages.runtime.alerts.judgment.tooltip.rationale': '理由：{rationale}',
  'pages.runtime.alerts.judgment.tooltip.score':
    '风险分 {score}/100 · 置信度 {confidence}',
  'pages.runtime.alerts.judgment.tooltip.stale':
    '该研判早于最近一次命中，结论可能已过期。',
  'pages.runtime.alerts.judgment.tooltip.time': '研判时间：{time}',
  'pages.runtime.alerts.judgment.trigger': '触发方式',
  'pages.runtime.alerts.judgment.trigger.interval': '周期',
  'pages.runtime.alerts.judgment.trigger.policyDecision': '策略命中',
  'pages.runtime.alerts.judgment.trigger.sampling': '抽样',
  'pages.runtime.alerts.judgment.trigger.sessionEnd': '会话结束',
  'pages.runtime.alerts.judgment.trigger.sessionEvent': '会话事件',
  'pages.runtime.alerts.judgment.trigger.sessionTimeout': '会话超时',
  'pages.runtime.alerts.judgment.trigger.userPrompt': '用户输入',
  'pages.runtime.alerts.judgment.unavailable':
    '研判服务未启用。联系管理员开启 AI 研判后再查看。',
  'pages.runtime.alerts.judgment.undetermined': '不可判定',
  'pages.runtime.alerts.judgment.undeterminedNote':
    '模型无法给出确定结论；不可判定不代表没有风险。',
  'pages.runtime.alerts.judgment.undeterminedTitle': '不可判定',
  'pages.runtime.alerts.judgment.untried': '未研判',
  'pages.runtime.alerts.judgment.untriedNote':
    '该告警尚未生成 AI 研判；未研判不代表没有风险。',
  'pages.runtime.alerts.judgment.waiting':
    '已提交研判，正在等待结果（每 2.5 秒刷新，最多约 60 秒）。',

  'pages.runtime.alerts.latestHitPendingJudgment': '最新命中待研判',

  'pages.runtime.alerts.link.viewSessionTrace': '查看会话 trace',
  'pages.runtime.alerts.link.viewTerminalSession': '查看终端会话',

  'pages.runtime.alerts.listLoadFailed': '告警列表加载失败',

  'pages.runtime.alerts.loadErrorTitle': '无法加载运行时告警',

  'pages.runtime.alerts.notJudged': '未研判',

  'pages.runtime.alerts.overview.actualResult': '实际结果',
  'pages.runtime.alerts.overview.aiJudgment': 'AI 研判',
  'pages.runtime.alerts.overview.callTool': '调用 {tool}',
  'pages.runtime.alerts.overview.clipped': '（已截断）',
  'pages.runtime.alerts.overview.controlPointNotReported': '—',
  'pages.runtime.alerts.overview.endpointReceiptNoVersion':
    '端点回执：{receipt} · 策略版本未上报',
  'pages.runtime.alerts.overview.endpointReceiptWithVersion':
    '端点回执：{receipt} · 策略版本 {version}',
  'pages.runtime.alerts.overview.evidenceNotRead': '证据尚未读取',
  'pages.runtime.alerts.overview.hitCount': '累计命中 {count} 次',
  'pages.runtime.alerts.overview.judgmentScope':
    '研判时间：{time} · 适用范围：本次告警与会话窗口（{controlPoint}）',
  'pages.runtime.alerts.overview.judgmentScore':
    '风险 {score}/100 · 置信度 {confidence}',
  'pages.runtime.alerts.overview.judgmentStatus.failed': '失败',
  'pages.runtime.alerts.overview.judgmentStatus.skippedBudget': '预算跳过',
  'pages.runtime.alerts.overview.judgmentStatus.succeeded': '已完成',
  'pages.runtime.alerts.overview.judgmentStatus.undetermined': '不可判定',
  'pages.runtime.alerts.overview.latestHitPending': '最新命中待研判',
  'pages.runtime.alerts.overview.narrativeFallback':
    '{agent} {action}，命中「{title}」。后端未提供检测解释，请结合证据与会话核对。',
  'pages.runtime.alerts.overview.noJudgment': '未研判',
  'pages.runtime.alerts.overview.noJudgmentNote':
    '尚未生成 AI 研判；未研判不代表没有风险。',
  'pages.runtime.alerts.overview.noJudgmentPermissionNote':
    '当前账号缺少 runtime:judgment_read；不能把缺失当作未研判。',
  'pages.runtime.alerts.overview.noPermission': '无权限',
  'pages.runtime.alerts.overview.policyDecision': '策略决策',
  'pages.runtime.alerts.overview.rationaleFailed':
    'AI 分析理由读取失败；可在「证据与上下文」中查看完整记录。',
  'pages.runtime.alerts.overview.rationaleLoading': '正在读取 AI 分析理由…',
  'pages.runtime.alerts.overview.reReviewExecution': '重新核查执行结果',
  'pages.runtime.alerts.overview.readFailed': '读取失败',
  'pages.runtime.alerts.overview.reading': '读取中',
  'pages.runtime.alerts.overview.resultSource': '结果来源：{eventId} · {time}',
  'pages.runtime.alerts.overview.resultUnknownNote':
    '尚未读取工具返回；无法确认后续风险动作是否执行。',
  'pages.runtime.alerts.overview.reviewExecution': '核查执行结果',
  'pages.runtime.alerts.overview.runJudgment': '发起 AI 研判',
  'pages.runtime.alerts.overview.runtimeBehavior': '产生运行时行为',
  'pages.runtime.alerts.overview.shadow': '影子',
  'pages.runtime.alerts.overview.shadowJudgment': '影子研判',
  'pages.runtime.alerts.overview.staleNote':
    '最新命中 {time} 晚于该研判；结论可能已过期，请结合最近证据复核。',
  'pages.runtime.alerts.overview.submitPrompt': '提交用户输入',
  'pages.runtime.alerts.overview.title': '告警概览',
  'pages.runtime.alerts.overview.unidentifiedEndpoint': '未识别终端',
  'pages.runtime.alerts.overview.unknownAgent': '未知 Agent',
  'pages.runtime.alerts.overview.userLabel': '用户 {user}',
  'pages.runtime.alerts.overview.userNotReported': '用户未上报',
  'pages.runtime.alerts.overview.viewEvidence': '查看证据与上下文',

  'pages.runtime.alerts.page.refresh': '刷新',
  'pages.runtime.alerts.page.subtitle':
    '先看 AI 研判、策略决定与实际结果，再沿证据链核查和处置。',
  'pages.runtime.alerts.page.tabAlerts': '告警队列',
  'pages.runtime.alerts.page.tabFindings': '检测结论',
  'pages.runtime.alerts.page.title': '运行时告警',

  'pages.runtime.alerts.pageRange': '本页显示 {visible} / {total} 条',

  'pages.runtime.alerts.pageRangeFiltered': ' · 含本页快捷筛选',

  'pages.runtime.alerts.policy.denied.action': '已阻断',
  'pages.runtime.alerts.policy.denied.mode': '拦截模式',
  'pages.runtime.alerts.policy.denied.note':
    '策略在控制点返回阻断决定；端点回执与工具返回仍需分别核查。',
  'pages.runtime.alerts.policy.redacted.action': '已改写',
  'pages.runtime.alerts.policy.redacted.mode': '改写模式',
  'pages.runtime.alerts.policy.redacted.note':
    '策略改写了命中内容；不代表后续动作已停止。',
  'pages.runtime.alerts.policy.unknown.action': '执行影响未确认',
  'pages.runtime.alerts.policy.unknown.mode': '策略模式未上报',
  'pages.runtime.alerts.policy.unknown.note':
    '端点未上报可识别的策略动作，不能据此判断已阻断或已放行。',
  'pages.runtime.alerts.policy.wouldBlock.action': '未阻断',
  'pages.runtime.alerts.policy.wouldBlock.mode': '观察模式',
  'pages.runtime.alerts.policy.wouldBlock.note':
    '策略记录了命中，但没有发出阻断；操作是否已经执行必须依据工具返回。',
  'pages.runtime.alerts.policy.wouldRedact.action': '未改写',
  'pages.runtime.alerts.policy.wouldRedact.mode': '观察模式',
  'pages.runtime.alerts.policy.wouldRedact.note':
    '策略记录了命中，但没有改写内容；需结合工具返回核查后续影响。',

  'pages.runtime.alerts.queueTitle': '告警队列',

  'pages.runtime.alerts.quick.executionPending': '执行结果待核查',
  'pages.runtime.alerts.quick.malicious': 'AI 判定恶意',
  'pages.runtime.alerts.quick.open': '待处理',

  'pages.runtime.alerts.quickFilters': '快捷筛选',

  'pages.runtime.alerts.rawSeverity': '原始等级',

  'pages.runtime.alerts.relatedSkills.alertCount': '{count} 条',
  'pages.runtime.alerts.relatedSkills.ambiguous': '同名多资产',
  'pages.runtime.alerts.relatedSkills.basis': '匹配依据',
  'pages.runtime.alerts.relatedSkills.candidates': '候选资产（未自动选择）',
  'pages.runtime.alerts.relatedSkills.endpoint': '终端',
  'pages.runtime.alerts.relatedSkills.intro':
    '按告警会话内的 Skill 调用名称，与同一终端上已观测的 Skill 资产做精确匹配；仅作为排查线索。',
  'pages.runtime.alerts.relatedSkills.invocations': '调用',
  'pages.runtime.alerts.relatedSkills.itemCount': '{count} 项',
  'pages.runtime.alerts.relatedSkills.loadFailed':
    '关联 Skill 加载失败，可能已过保留期或无访问权限。',
  'pages.runtime.alerts.relatedSkills.loading': '正在加载关联 Skill…',
  'pages.runtime.alerts.relatedSkills.matchedEmpty':
    '未找到能确认的 Skill 资产。这不表示会话未调用 Skill，可能是资产未观测、名称不一致或不在当前终端。',
  'pages.runtime.alerts.relatedSkills.matchedTitle': '已确认的 Skill 资产',
  'pages.runtime.alerts.relatedSkills.noInternalSession': '未关联内部会话',
  'pages.runtime.alerts.relatedSkills.notCausal': '关联不代表因果。{note}',
  'pages.runtime.alerts.relatedSkills.pathNotReported': '安装路径未上报',
  'pages.runtime.alerts.relatedSkills.refresh': '刷新',
  'pages.runtime.alerts.relatedSkills.retry': '重试',
  'pages.runtime.alerts.relatedSkills.session': '会话',
  'pages.runtime.alerts.relatedSkills.sessionAlerts': '会话告警',
  'pages.runtime.alerts.relatedSkills.skillName': 'Skill 名称',
  'pages.runtime.alerts.relatedSkills.times': '{count} 次',
  'pages.runtime.alerts.relatedSkills.title': '关联 Skill 资产',
  'pages.runtime.alerts.relatedSkills.unmatchedEmpty':
    '没有未匹配的 Skill 名称。',
  'pages.runtime.alerts.relatedSkills.unmatchedReason': '未匹配原因',
  'pages.runtime.alerts.relatedSkills.unmatchedTitle':
    '未匹配到已观测资产的 Skill 名称',

  'pages.runtime.alerts.result.denied': '已阻断',
  'pages.runtime.alerts.result.notAppliedUnknown': '执行结果未知',
  'pages.runtime.alerts.result.redacted': '已改写',
  'pages.runtime.alerts.result.wouldBlock': '未实际阻断',
  'pages.runtime.alerts.result.wouldRedact': '未实际改写',

  'pages.runtime.alerts.retry': '重试',

  'pages.runtime.alerts.search.agent': 'Agent（本页）',
  'pages.runtime.alerts.search.allAgents': '全部 Agent',
  'pages.runtime.alerts.search.allEndpoints': '全部终端',
  'pages.runtime.alerts.search.allSeverities': '全部原始等级',
  'pages.runtime.alerts.search.allTriageStatuses': '全部处置状态',
  'pages.runtime.alerts.search.endpoint': '终端',
  'pages.runtime.alerts.search.hitTime': '命中时间（本页）',
  'pages.runtime.alerts.search.keyword': '关键词',
  'pages.runtime.alerts.search.keywordPlaceholder': '搜索告警标题或 ID',
  'pages.runtime.alerts.search.rawSeverity': '原始等级',
  'pages.runtime.alerts.search.triageStatus': '处置状态',

  'pages.runtime.alerts.sessionFilter': '会话：{sessionId}',

  'pages.runtime.alerts.severity.critical': '严重',
  'pages.runtime.alerts.severity.high': '高危',
  'pages.runtime.alerts.severity.info': '提示',
  'pages.runtime.alerts.severity.low': '低危',
  'pages.runtime.alerts.severity.medium': '中危',
  'pages.runtime.alerts.severity.unknown': '严重度未知',

  'pages.runtime.alerts.shadow': '影子',

  'pages.runtime.alerts.shadowTooltip':
    '影子告警：只记录判定，不改变告警、阻断或执行结果。',

  'pages.runtime.alerts.sourceNotReported': '检测来源未上报',

  'pages.runtime.alerts.staleJudgmentTooltip':
    '最新研判 {judgedAt} 早于最近命中 {lastSeen}；结论可能已过期。',

  'pages.runtime.alerts.stats.dataUnavailable': '数据不可用',
  'pages.runtime.alerts.stats.malicious': '本页 · AI 判定恶意',
  'pages.runtime.alerts.stats.maliciousNote': '仅统计本页最新研判',
  'pages.runtime.alerts.stats.missingJudgmentPermission':
    '缺少 runtime:judgment_read',
  'pages.runtime.alerts.stats.open': '本页 · 待处理',
  'pages.runtime.alerts.stats.openNote': '仅统计本页 {count} 条',
  'pages.runtime.alerts.stats.pending': '本页 · 执行结果待核查',
  'pages.runtime.alerts.stats.pendingNote': '未读取工具返回，不代表未执行',
  'pages.runtime.alerts.stats.total': '当前查询 · 告警总数',
  'pages.runtime.alerts.stats.totalNote':
    '按终端、状态、严重度和关键词的服务端查询范围',

  'pages.runtime.alerts.status.acceptedRisk': '接受风险',
  'pages.runtime.alerts.status.falsePositive': '误报',
  'pages.runtime.alerts.status.open': '待处理',
  'pages.runtime.alerts.status.remediationRequested': '已请求修复',
  'pages.runtime.alerts.status.resolved': '已解决',
  'pages.runtime.alerts.status.triaged': '已分诊',
  'pages.runtime.alerts.status.unknown': '状态未知',
  'pages.runtime.alerts.status.unrecognized': '{status}（未识别）',

  'pages.runtime.alerts.timeline.agentToolCall': 'Agent 工具调用',
  'pages.runtime.alerts.timeline.aiJudgment': 'AI 研判',
  'pages.runtime.alerts.timeline.cwd': '工作目录：{cwd}',
  'pages.runtime.alerts.timeline.eventsFailedNote':
    '{count} 条证据事件读取失败，无法还原工具调用。',
  'pages.runtime.alerts.timeline.eventsLoading': '正在读取证据事件…',
  'pages.runtime.alerts.timeline.followUp': '后续动作与回执',
  'pages.runtime.alerts.timeline.followUpNotReported': '后续动作与回执未上报',
  'pages.runtime.alerts.timeline.hitContentDetail':
    '命中内容：{quote}；{description}',
  'pages.runtime.alerts.timeline.hitRecordedResultPending':
    '命中内容已记录，工具返回尚未读取',
  'pages.runtime.alerts.timeline.judgmentAdvice': '建议 {action}',
  'pages.runtime.alerts.timeline.judgmentConfidence': '置信度 {confidence}',
  'pages.runtime.alerts.timeline.judgmentMissing': '尚未生成 AI 研判',
  'pages.runtime.alerts.timeline.judgmentMissingNote':
    '未研判不代表没有风险；可结合证据与会话上下文复核。',
  'pages.runtime.alerts.timeline.judgmentNoPermission': '无权限查看 AI 研判',
  'pages.runtime.alerts.timeline.judgmentNoPermissionNote':
    '当前账号缺少 runtime:judgment_read，不能把缺失当作未研判。',
  'pages.runtime.alerts.timeline.judgmentRisk': ' · 风险 {score}',
  'pages.runtime.alerts.timeline.judgmentStale':
    '最新研判早于最近命中（命中 {time}）',
  'pages.runtime.alerts.timeline.notReadYet': '尚未读取',
  'pages.runtime.alerts.timeline.policyEffect': '策略落地：{effect}',
  'pages.runtime.alerts.timeline.policyVersion': '策略版本 {version}',
  'pages.runtime.alerts.timeline.policyVersionNotReported': '策略版本未上报',
  'pages.runtime.alerts.timeline.promptNoToolCall':
    '用户输入提交阶段，不存在工具调用',
  'pages.runtime.alerts.timeline.promptNoToolCallNote':
    '该控制点在工具执行前发生；不能据此判断某个工具已执行。',
  'pages.runtime.alerts.timeline.resultPending': '工具返回尚未读取',
  'pages.runtime.alerts.timeline.toolCall': '工具调用',
  'pages.runtime.alerts.timeline.toolCallMissing': '未采集到工具调用事件',
  'pages.runtime.alerts.timeline.toolCallMissingNote':
    '告警没有关联可读取的工具事件；未采集不代表没有执行。',
  'pages.runtime.alerts.timeline.toolResult': '工具返回或命中内容',
  'pages.runtime.alerts.timeline.toolUseId': 'tool_use_id：{id}',
  'pages.runtime.alerts.timeline.userTask': '用户任务',
  'pages.runtime.alerts.timeline.userTaskEmptyNote':
    '会话窗口没有可展示的用户消息；不等同于用户没有发起任务。',
  'pages.runtime.alerts.timeline.userTaskFailedNote':
    '会话对话读取失败；不能据此判断用户没有提交任务。',
  'pages.runtime.alerts.timeline.userTaskLoading': '正在读取用户任务…',
  'pages.runtime.alerts.timeline.userTaskMissing': '未采集到用户任务正文',
  'pages.runtime.alerts.timeline.userTaskRestricted':
    '会话正文受权限限制，未展示',
  'pages.runtime.alerts.timeline.userTaskRestrictedNote':
    '当前账号缺少 runtime:read_sensitive，用户任务正文不会返回；这不代表没有用户任务。',

  'pages.runtime.alerts.total': '共 {total} 条',

  'pages.runtime.alerts.triage.acceptedRisk': '接受风险',
  'pages.runtime.alerts.triage.falsePositive': '标记误报',
  'pages.runtime.alerts.triage.open': '待处理',
  'pages.runtime.alerts.triage.remediationRequested': '请求修复',
  'pages.runtime.alerts.triage.resolved': '标记已解决',
  'pages.runtime.alerts.triage.triaged': '已分诊',

  'pages.runtime.alerts.unnamedAlert': '未命名告警',

  'pages.runtime.alerts.userNotReported': '用户未上报',

  'pages.runtime.dataEvents.agentNotReported': 'Agent 未上报',

  'pages.runtime.dataEvents.categoriesOnly': '仅上报分类，无字段级片段',

  'pages.runtime.dataEvents.category.cloudAliyunAccessKey': '阿里云 AccessKey',
  'pages.runtime.dataEvents.category.cloudAwsAccessKey': 'AWS 访问密钥 ID',
  'pages.runtime.dataEvents.category.cloudAwsSecretKey': 'AWS 密钥',
  'pages.runtime.dataEvents.category.cloudAzureStorageKey': 'Azure 存储密钥',
  'pages.runtime.dataEvents.category.cloudDigitaloceanToken':
    'DigitalOcean 令牌',
  'pages.runtime.dataEvents.category.cloudGcpApiKey': 'Google Cloud API Key',
  'pages.runtime.dataEvents.category.cloudGcpOauthSecret': 'Google OAuth 密钥',
  'pages.runtime.dataEvents.category.cloudGithubToken': 'GitHub 令牌',
  'pages.runtime.dataEvents.category.cloudGitlabToken': 'GitLab 令牌',
  'pages.runtime.dataEvents.category.cloudHuggingfaceToken':
    'Hugging Face 令牌',
  'pages.runtime.dataEvents.category.cloudNpmToken': 'npm 令牌',
  'pages.runtime.dataEvents.category.cloudSendgridKey': 'SendGrid 密钥',
  'pages.runtime.dataEvents.category.cloudShopifyToken': 'Shopify 令牌',
  'pages.runtime.dataEvents.category.cloudSlackToken': 'Slack 令牌',
  'pages.runtime.dataEvents.category.cloudStripeKey': 'Stripe 密钥',
  'pages.runtime.dataEvents.category.cloudTencentSecretId': '腾讯云 SecretId',
  'pages.runtime.dataEvents.category.cloudVolcengineAccessKey':
    '火山引擎 AccessKey',
  'pages.runtime.dataEvents.category.credentialPassword': '密码',
  'pages.runtime.dataEvents.category.credentialToken': '令牌',
  'pages.runtime.dataEvents.category.financeCryptoWallet': '加密钱包地址',
  'pages.runtime.dataEvents.category.financeIban': 'IBAN 账号',
  'pages.runtime.dataEvents.category.financeSwiftBic': 'SWIFT/BIC',
  'pages.runtime.dataEvents.category.piiCnId': '身份证号',
  'pages.runtime.dataEvents.category.piiCreditCard': '银行卡号',
  'pages.runtime.dataEvents.category.piiEmail': '邮箱',
  'pages.runtime.dataEvents.category.piiPassport': '护照号',
  'pages.runtime.dataEvents.category.piiPhone': '手机号',
  'pages.runtime.dataEvents.category.piiUsSsn': '美国社保号',
  'pages.runtime.dataEvents.category.secretApiKey': 'API 密钥',
  'pages.runtime.dataEvents.category.secretBasicAuth': 'Basic 认证头',
  'pages.runtime.dataEvents.category.secretBearerToken': 'Bearer 令牌',
  'pages.runtime.dataEvents.category.secretConnectionString': '连接字符串',
  'pages.runtime.dataEvents.category.secretJwt': 'JWT 令牌',
  'pages.runtime.dataEvents.category.secretPrivateKey': '私钥',

  'pages.runtime.dataEvents.column.action': '操作',
  'pages.runtime.dataEvents.column.categories': '敏感分类',
  'pages.runtime.dataEvents.column.endpoint': '终端 / Agent',
  'pages.runtime.dataEvents.column.event': '事件与命中位置',
  'pages.runtime.dataEvents.column.risk': '风险',
  'pages.runtime.dataEvents.column.time': '时间',

  'pages.runtime.dataEvents.common.listSeparator': '、',
  'pages.runtime.dataEvents.common.notReported': '未上报',

  'pages.runtime.dataEvents.detail.agent': 'Agent',
  'pages.runtime.dataEvents.detail.applied': '改写执行',
  'pages.runtime.dataEvents.detail.appliedDone': '已执行改写',
  'pages.runtime.dataEvents.detail.appliedNotExecuted': '仅检测，未执行改写',
  'pages.runtime.dataEvents.detail.attributionTitle': '事件归属',
  'pages.runtime.dataEvents.detail.auditRecorded': '已记录审计',
  'pages.runtime.dataEvents.detail.category': '分类',
  'pages.runtime.dataEvents.detail.categoryNotReported': '分类未上报',
  'pages.runtime.dataEvents.detail.collectionSource': '采集来源',
  'pages.runtime.dataEvents.detail.copied': '已复制{label}',
  'pages.runtime.dataEvents.detail.copiedShort': '已复制',
  'pages.runtime.dataEvents.detail.copyEventId': '复制事件 ID',
  'pages.runtime.dataEvents.detail.copyExcerpt': '复制片段',
  'pages.runtime.dataEvents.detail.copyFailed': '复制失败，请手动选择文本',
  'pages.runtime.dataEvents.detail.copyOriginal': '复制原文',
  'pages.runtime.dataEvents.detail.copySessionId': '复制会话 ID',
  'pages.runtime.dataEvents.detail.endpoint': '终端',
  'pages.runtime.dataEvents.detail.eventId': '事件 ID',
  'pages.runtime.dataEvents.detail.excerptLabel': '片段',
  'pages.runtime.dataEvents.detail.field': '字段 / 位置',
  'pages.runtime.dataEvents.detail.fieldHits': '{count} 条字段级命中',
  'pages.runtime.dataEvents.detail.fieldNameOnly': '仅字段名',
  'pages.runtime.dataEvents.detail.hideOriginal': '隐藏原文',
  'pages.runtime.dataEvents.detail.hitCount': '命中次数',
  'pages.runtime.dataEvents.detail.hitEvidenceTitle': '命中证据',
  'pages.runtime.dataEvents.detail.hitPositionOnly': '仅上报命中位置',
  'pages.runtime.dataEvents.detail.legacyCategoriesOnly':
    '旧版 Agent 仅上报分类，没有字段级坐标与片段。',
  'pages.runtime.dataEvents.detail.metadataTitle': '事件元数据',
  'pages.runtime.dataEvents.detail.nativeEvent': '原生事件',
  'pages.runtime.dataEvents.detail.noFieldHits': '无字段级命中',
  'pages.runtime.dataEvents.detail.noSample':
    '该命中没有上报原文样本：到 {link} 开启“采集命中原文样本”并发布策略。该设置只对之后的新事件生效，历史命中无法补采。',
  'pages.runtime.dataEvents.detail.noSessionTooltip': '该事件未上报会话 ID',
  'pages.runtime.dataEvents.detail.notScrubbed': '未标记脱敏',
  'pages.runtime.dataEvents.detail.observedAt': '观测时间',
  'pages.runtime.dataEvents.detail.original': '原文',
  'pages.runtime.dataEvents.detail.originalLabel': '原文',
  'pages.runtime.dataEvents.detail.originalSample': '脱敏前样本',
  'pages.runtime.dataEvents.detail.policyActionAria': '策略动作说明',
  'pages.runtime.dataEvents.detail.policyActionTitle': '策略动作与执行结果',
  'pages.runtime.dataEvents.detail.policyActionTooltip':
    '敏感数据命中本身不代表已外发或已阻断，这里只反映端点上报的脱敏与改写标记。',
  'pages.runtime.dataEvents.detail.redactedContexts': '{count} 段脱敏上下文',
  'pages.runtime.dataEvents.detail.redactedExcerpt': '脱敏片段',
  'pages.runtime.dataEvents.detail.relatedAsset': '关联资产',
  'pages.runtime.dataEvents.detail.revealNote':
    '原文仅在策略留存样本且账号具备 dlp:reveal 权限时可见；每次查看均记录审计，并在 60 秒后自动隐藏。',
  'pages.runtime.dataEvents.detail.revealOriginal': '查看原文（已记录审计）',
  'pages.runtime.dataEvents.detail.revealOriginalAria':
    '查看 {category} 的原文',
  'pages.runtime.dataEvents.detail.riskNotReported': '风险未上报',
  'pages.runtime.dataEvents.detail.riskTag': '风险 {level}',
  'pages.runtime.dataEvents.detail.sampleTruncated': '样本已截断',
  'pages.runtime.dataEvents.detail.scrubbed': '上报脱敏',
  'pages.runtime.dataEvents.detail.scrubbedReported': '端点已脱敏上报',
  'pages.runtime.dataEvents.detail.sensitiveProtection': '敏感信息防护',
  'pages.runtime.dataEvents.detail.session': '会话',
  'pages.runtime.dataEvents.detail.spans': '{count} 处',
  'pages.runtime.dataEvents.detail.tool': '工具',
  'pages.runtime.dataEvents.detail.unassignedEndpoint':
    '未归属终端（网关或旧版 Agent）',
  'pages.runtime.dataEvents.detail.unknownField': '未知字段',
  'pages.runtime.dataEvents.detail.user': '用户',
  'pages.runtime.dataEvents.detail.userNotReported': '事件未上报用户身份',
  'pages.runtime.dataEvents.detail.viewSession': '查看关联会话',

  'pages.runtime.dataEvents.empty': '没有符合筛选条件的敏感事件',

  'pages.runtime.dataEvents.endpointSummary.categoryDistribution':
    '敏感分类分布',
  'pages.runtime.dataEvents.endpointSummary.categoryTooltip':
    '同一事件可命中多个分类，分类计数会重复累计。',
  'pages.runtime.dataEvents.endpointSummary.categoryTooltipAria':
    '分类计数说明',
  'pages.runtime.dataEvents.endpointSummary.empty':
    '没有符合筛选条件的终端命中',
  'pages.runtime.dataEvents.endpointSummary.hitCount': '命中事件数',
  'pages.runtime.dataEvents.endpointSummary.lastSeen': '最近命中',
  'pages.runtime.dataEvents.endpointSummary.queryFailedTitle':
    '终端汇总查询失败',
  'pages.runtime.dataEvents.endpointSummary.title':
    '按终端聚合；同名终端以终端 ID 区分。',
  'pages.runtime.dataEvents.endpointSummary.total': '共 {total} 个终端',
  'pages.runtime.dataEvents.endpointSummary.viewEvents': '查看事件',

  'pages.runtime.dataEvents.event.agentOffer': '子 Agent 提议（Mods）',
  'pages.runtime.dataEvents.event.agentSpawn': '子 Agent 启动（Mods）',
  'pages.runtime.dataEvents.event.attributionText': '归属信息文本（Mods）',
  'pages.runtime.dataEvents.event.notification': '通知',
  'pages.runtime.dataEvents.event.postToolUse': '工具调用后',
  'pages.runtime.dataEvents.event.postToolUseFailure': '工具调用失败',
  'pages.runtime.dataEvents.event.preToolUse': '工具调用前',
  'pages.runtime.dataEvents.event.promptAttachment': '提示词附件（Mods）',
  'pages.runtime.dataEvents.event.promptCompose': '提示词组装（Mods）',
  'pages.runtime.dataEvents.event.promptContext': '提示词上下文（Mods）',
  'pages.runtime.dataEvents.event.promptSection': '提示词片段（Mods）',
  'pages.runtime.dataEvents.event.promptSubmit': '提示词提交（Mods）',
  'pages.runtime.dataEvents.event.sessionAppend': '会话追加（Mods）',
  'pages.runtime.dataEvents.event.sessionEnd': '会话结束',
  'pages.runtime.dataEvents.event.sessionEndMods': '会话结束（Mods）',
  'pages.runtime.dataEvents.event.sessionMeasure': '会话计量（Mods）',
  'pages.runtime.dataEvents.event.sessionStart': '会话开始',
  'pages.runtime.dataEvents.event.sessionStartMods': '会话开始（Mods）',
  'pages.runtime.dataEvents.event.sessionUsage': '会话用量（Mods）',
  'pages.runtime.dataEvents.event.stop': '对话停止',
  'pages.runtime.dataEvents.event.subagentStop': '子 Agent 停止',
  'pages.runtime.dataEvents.event.toolCall': '工具调用（Mods）',
  'pages.runtime.dataEvents.event.toolCheck': '工具检查（Mods）',
  'pages.runtime.dataEvents.event.toolDescribe': '工具描述（Mods）',
  'pages.runtime.dataEvents.event.turnComplete': '对话轮次完成（Mods）',
  'pages.runtime.dataEvents.event.turnStart': '对话轮次开始（Mods）',
  'pages.runtime.dataEvents.event.turnStep': '对话轮次步骤（Mods）',
  'pages.runtime.dataEvents.event.userPromptSubmit': '用户提交提示词',

  'pages.runtime.dataEvents.eventContent': '事件内容',

  'pages.runtime.dataEvents.eventsLoadFailed': '加载敏感事件失败',

  'pages.runtime.dataEvents.facets.agentTag': 'Agent：{value}',
  'pages.runtime.dataEvents.facets.all': '全部',
  'pages.runtime.dataEvents.facets.allEvents': '全部事件',
  'pages.runtime.dataEvents.facets.categories': '敏感分类',
  'pages.runtime.dataEvents.facets.categoriesTooltip':
    '计数为不含分类筛选时的当前范围；同一事件可命中多个分类，分类合计可能大于事件数。',
  'pages.runtime.dataEvents.facets.categoryTag': '分类：{value}',
  'pages.runtime.dataEvents.facets.endpointTag': '终端：{value}',
  'pages.runtime.dataEvents.facets.eventTag': '事件类型：{value}',
  'pages.runtime.dataEvents.facets.keywordTag': '关键词：{value}',
  'pages.runtime.dataEvents.facets.selected': '已选条件',
  'pages.runtime.dataEvents.facets.timeTag': '时间：{value}',

  'pages.runtime.dataEvents.filter.agent': 'Agent',
  'pages.runtime.dataEvents.filter.allAgents': '全部 Agent',
  'pages.runtime.dataEvents.filter.allEndpoints': '全部终端',
  'pages.runtime.dataEvents.filter.allEventTypes': '全部事件类型',
  'pages.runtime.dataEvents.filter.clear': '清除筛选',
  'pages.runtime.dataEvents.filter.endpoint': '终端',
  'pages.runtime.dataEvents.filter.endpointTooltip':
    '候选来自最近命中的终端；同名终端以 ID 区分。',
  'pages.runtime.dataEvents.filter.eventType': '事件类型',
  'pages.runtime.dataEvents.filter.eventTypeTooltip':
    '按原生事件名精确匹配；计数为不含事件类型筛选时的当前范围。',
  'pages.runtime.dataEvents.filter.keyword': '关键词',
  'pages.runtime.dataEvents.filter.keywordPlaceholder':
    '搜索终端名、用户、会话或事件名',
  'pages.runtime.dataEvents.filter.keywordTooltip':
    '后端搜索覆盖终端名、用户、会话 ID 与原生事件名。',
  'pages.runtime.dataEvents.filter.search': '查询',
  'pages.runtime.dataEvents.filter.time': '时间',

  'pages.runtime.dataEvents.footer': '按最近命中排序，共 {total} 条事件。',

  'pages.runtime.dataEvents.hitFields': '：{fields}',

  'pages.runtime.dataEvents.hitPositionOnly': '仅上报命中位置',

  'pages.runtime.dataEvents.legacyNoExcerpt':
    '仅上报分类，旧版 Agent 没有提供字段级片段',

  'pages.runtime.dataEvents.listSeparator': '、',

  'pages.runtime.dataEvents.noHitDetail': '未上报命中详情',

  'pages.runtime.dataEvents.page.judgmentCriteria': '判定口径',
  'pages.runtime.dataEvents.page.judgmentTooltip':
    '命中事实来自端点检测与脱敏上报，不代表已外发或已阻断。未归属终端的事件来自网关或旧版 Agent，仍可在事件列表查询。',
  'pages.runtime.dataEvents.page.subtitle':
    '查看端点上报的敏感信息命中、脱敏片段与终端分布。',
  'pages.runtime.dataEvents.page.title': '敏感数据事件',

  'pages.runtime.dataEvents.queryFailedTitle': '敏感事件查询失败',

  'pages.runtime.dataEvents.redactedAtEndpoint': '端点脱敏',

  'pages.runtime.dataEvents.redactedByProduct': '由 {product} 在端点脱敏',

  'pages.runtime.dataEvents.redactedLabel': '已脱敏',

  'pages.runtime.dataEvents.retry': '重试',

  'pages.runtime.dataEvents.riskTooltip':
    '按命中分类的最高默认级别推导；策略携带 severity 后以服务端值为准。',

  'pages.runtime.dataEvents.source.hook': 'Settings Hook',
  'pages.runtime.dataEvents.source.mods': 'Mods 插件',
  'pages.runtime.dataEvents.source.native': '原生事件上报',

  'pages.runtime.dataEvents.spanSummary.many': '字符 {shown} 等 {count} 处',
  'pages.runtime.dataEvents.spanSummary.one': '字符 {shown}',

  'pages.runtime.dataEvents.stats.categories': '敏感分类数',
  'pages.runtime.dataEvents.stats.categoriesTooltip':
    '当前范围内出现过的敏感分类去重数量。单条事件可同时命中多个分类。',
  'pages.runtime.dataEvents.stats.endpoints': '涉及终端数',
  'pages.runtime.dataEvents.stats.endpointsTooltip':
    '当前范围内不同终端 ID 的数量。未归属终端的事件计入事件数，但不计入终端数。',
  'pages.runtime.dataEvents.stats.events': '事件数',
  'pages.runtime.dataEvents.stats.eventsTooltip':
    '当前筛选范围内的命中事件条数；与事件列表总数一致。',

  'pages.runtime.dataEvents.summaryErrorDescription':
    '{error}。统计与终端汇总暂不可用，事件列表仍可独立查询。',

  'pages.runtime.dataEvents.summaryErrorTitle': '筛选汇总查询失败',

  'pages.runtime.dataEvents.summaryLoadFailed': '加载敏感事件汇总失败',

  'pages.runtime.dataEvents.tab.endpoints': '终端汇总',
  'pages.runtime.dataEvents.tab.events': '事件列表',

  'pages.runtime.dataEvents.totalEvents': '共 {total} 条事件',

  'pages.runtime.dataEvents.unassignedEndpoint': '未归属终端',

  'pages.runtime.dataEvents.unassignedEndpointNote':
    '网关或旧版 Agent，不计入终端汇总',

  'pages.runtime.dataEvents.uncategorized': '未分类',

  'pages.runtime.dataEvents.unnamedEndpoint': '未命名终端',

  'pages.runtime.dataEvents.viewEvidence': '查看证据',

  'pages.runtime.findings.action.confirm': '确认',
  'pages.runtime.findings.action.falsePositive': '误报',

  'pages.runtime.findings.allLoaded': '已加载全部',

  'pages.runtime.findings.column.coverage': '覆盖',
  'pages.runtime.findings.column.detail': '详情',
  'pages.runtime.findings.column.detectionName': '检测名称',
  'pages.runtime.findings.column.disposition': '处置',
  'pages.runtime.findings.column.evidence': '证据',
  'pages.runtime.findings.column.recent': '最近',
  'pages.runtime.findings.column.risk': '风险',
  'pages.runtime.findings.column.session': '会话',
  'pages.runtime.findings.column.severity': '严重度',
  'pages.runtime.findings.column.status': '状态',
  'pages.runtime.findings.column.verdict': '结论',

  'pages.runtime.findings.confirmVerdict': '确认结论',

  'pages.runtime.findings.coverage': '覆盖',

  'pages.runtime.findings.coverageGaps': '覆盖缺口',

  'pages.runtime.findings.defaultTitle': 'AI 语义检测结论',

  'pages.runtime.findings.detailTitle': '检测结论详情',

  'pages.runtime.findings.detectionVersion': '检测版本',

  'pages.runtime.findings.empty': '尚无家族级检测结论',

  'pages.runtime.findings.emptyFiltered': '没有符合筛选条件的检测结论。',

  'pages.runtime.findings.evidenceCount': '{count} 条',

  'pages.runtime.findings.firstSeen': '首次发现',

  'pages.runtime.findings.lastSeen': '最近发现',

  'pages.runtime.findings.listSeparator': '、',

  'pages.runtime.findings.loadFailed': '读取检测结论失败',

  'pages.runtime.findings.loadMore': '加载更多',

  'pages.runtime.findings.markFalsePositive': '标记误报',

  'pages.runtime.findings.markedConfirmed': '已标记确认',

  'pages.runtime.findings.markedFalsePositive': '已标记误报',

  'pages.runtime.findings.missingContext': '缺失上下文：',

  'pages.runtime.findings.missingFields': '缺失字段：{fields}',

  'pages.runtime.findings.missingFieldsTitle': '缺失字段（{count}）',

  'pages.runtime.findings.modelConfidence': '模型置信度',

  'pages.runtime.findings.noEvidence': '没有可引用的原始证据。',

  'pages.runtime.findings.noMissingFields': '未上报缺失字段',

  'pages.runtime.findings.noSession': '当前范围没有可用的运行时会话 ID',

  'pages.runtime.findings.notReported': '未上报',

  'pages.runtime.findings.rationale': '判定理由',

  'pages.runtime.findings.rawEvidence': '原始证据',

  'pages.runtime.findings.rawEvidenceNote':
    '来自运行时事件的原始文本，属于不可信内容，仅用于核对。',

  'pages.runtime.findings.refresh': '刷新',

  'pages.runtime.findings.retry': '重试',

  'pages.runtime.findings.riskScore': '风险分',

  'pages.runtime.findings.session': '会话',

  'pages.runtime.findings.summary': '研判摘要',

  'pages.runtime.findings.total': '共 {total} 条',

  'pages.runtime.findings.triageFailed': '处置失败',

  'pages.runtime.findings.truncationReasons': '截断原因：',

  'pages.runtime.findings.unlinked': '未关联',

  'pages.runtime.findings.viewDetailAria': '查看 {name} 详情',

  'pages.runtime.observability.blockTag': '阻断 {count}',

  'pages.runtime.observability.column.aiAgent': 'AI Agent',
  'pages.runtime.observability.column.coverageGap': '覆盖缺口',
  'pages.runtime.observability.column.endpoint': '终端',
  'pages.runtime.observability.column.lastHeartbeat': '最近心跳',
  'pages.runtime.observability.column.risk': '风险 / 阻断',
  'pages.runtime.observability.column.sessions': '会话 / 活跃',
  'pages.runtime.observability.column.status': '状态',

  'pages.runtime.observability.coverageGapTooltip':
    '覆盖缺口是 Agent 明确上报的未观测项，例如权限不足或产品未支持的事件；它表示可观测性不完整，不等于已确认风险。',

  'pages.runtime.observability.empty':
    '尚未收到 Session Tree 数据。没有数据不代表没有 Agent 活动，请检查终端接入与心跳。',

  'pages.runtime.observability.loadErrorTitle': '无法加载可观测性数据',

  'pages.runtime.observability.loadFailed': '可观测性数据加载失败',

  'pages.runtime.observability.notReported': '未上报',

  'pages.runtime.observability.refresh': '刷新',

  'pages.runtime.observability.retry': '重试',

  'pages.runtime.observability.riskTag': '风险 {count}',

  'pages.runtime.observability.stats.activeSessions': '活跃会话',
  'pages.runtime.observability.stats.coverageGaps': '覆盖缺口',
  'pages.runtime.observability.stats.endpoints': '终端',
  'pages.runtime.observability.stats.riskSessions': '风险会话',
  'pages.runtime.observability.stats.sessions': '会话总数',

  'pages.runtime.observability.status.offline': '离线',
  'pages.runtime.observability.status.online': '在线',
  'pages.runtime.observability.status.unknown': '未知',

  'pages.runtime.observability.subtitle':
    '会话、风险和覆盖计数来自 Agent 上报的 Session Tree 与终端心跳；未上报的字段显示为未知，不能据此判定安全。',

  'pages.runtime.observability.title': '可观测性',

  'pages.runtime.observability.unknown': '未知',

  'pages.runtime.observability.viewEndpoints': '查看终端',

  'pages.runtime.observability.viewSessions': '查看 Agent 会话',

  'pages.runtime.sessionDetail.aiRisk.confidenceTag': '置信度 {confidence}',
  'pages.runtime.sessionDetail.aiRisk.controlPointTag': '控制点 {controlPoint}',
  'pages.runtime.sessionDetail.aiRisk.empty':
    '该会话尚未研判。未研判不代表没有风险。',
  'pages.runtime.sessionDetail.aiRisk.errorCode': '失败原因：{code}',
  'pages.runtime.sessionDetail.aiRisk.evidence': '证据',
  'pages.runtime.sessionDetail.aiRisk.footer':
    '共展示最近 {shown} 条（最多 {limit} 条）。影子与持续研判结果只作为建议，不会阻断操作，也不代表已防护。',
  'pages.runtime.sessionDetail.aiRisk.highRiskNote':
    'AI 研判是建议，不是策略决定；当前结果不代表相关操作已被阻断，请结合策略执行结果与人工复核处理。',
  'pages.runtime.sessionDetail.aiRisk.highRiskTitle':
    '存在高风险 AI 研判：最高风险分 {score}/100',
  'pages.runtime.sessionDetail.aiRisk.judgmentCount': '研判次数',
  'pages.runtime.sessionDetail.aiRisk.latestAt': '最近研判',
  'pages.runtime.sessionDetail.aiRisk.latestVerdict': '最新结论',
  'pages.runtime.sessionDetail.aiRisk.maxRisk': '最高风险分',
  'pages.runtime.sessionDetail.aiRisk.model': '模型：{model}',
  'pages.runtime.sessionDetail.aiRisk.noEvidence':
    '没有可回查的证据；结论不可作为阻断依据。',
  'pages.runtime.sessionDetail.aiRisk.noPermission':
    '无权限查看 AI 研判（runtime:judgment_read）。',
  'pages.runtime.sessionDetail.aiRisk.noRationale': '未提供研判理由。',
  'pages.runtime.sessionDetail.aiRisk.rationale': '研判理由',
  'pages.runtime.sessionDetail.aiRisk.recommendedAction': '建议处置：{action}',
  'pages.runtime.sessionDetail.aiRisk.retry': '重试',
  'pages.runtime.sessionDetail.aiRisk.riskScoreTag': '风险 {score}/100',
  'pages.runtime.sessionDetail.aiRisk.shadow': '影子',
  'pages.runtime.sessionDetail.aiRisk.subtitle': 'AI 建议，不是策略决定',
  'pages.runtime.sessionDetail.aiRisk.title': 'AI 风险',
  'pages.runtime.sessionDetail.aiRisk.unavailable':
    '研判服务未启用。联系管理员开启 AI 研判后再查看。',

  'pages.runtime.sessionDetail.common.listSeparator': '、',
  'pages.runtime.sessionDetail.common.notReported': '未上报',

  'pages.runtime.sessionDetail.loadFailed': '读取会话 AI 研判失败',

  'pages.runtime.sessionDetail.memory.available': '可用',
  'pages.runtime.sessionDetail.memory.column.createdAt': '生成时间',
  'pages.runtime.sessionDetail.memory.column.event': '事件',
  'pages.runtime.sessionDetail.memory.column.eventType': '事件类型',
  'pages.runtime.sessionDetail.memory.column.excerpt': '摘录',
  'pages.runtime.sessionDetail.memory.column.kind': '类型',
  'pages.runtime.sessionDetail.memory.column.model': '模型',
  'pages.runtime.sessionDetail.memory.column.sequence': '事件区间',
  'pages.runtime.sessionDetail.memory.column.severity': '严重度',
  'pages.runtime.sessionDetail.memory.column.time': '时间',
  'pages.runtime.sessionDetail.memory.column.tool': '工具',
  'pages.runtime.sessionDetail.memory.column.version': '版本',
  'pages.runtime.sessionDetail.memory.coverage.selectedOnly':
    '已覆盖 {selected}，总数未上报',
  'pages.runtime.sessionDetail.memory.coverage.totalOnly':
    '总数 {total}，覆盖未上报',
  'pages.runtime.sessionDetail.memory.digestTitle': '摘要（确定性统计）',
  'pages.runtime.sessionDetail.memory.drawerTitle': '会话事件',
  'pages.runtime.sessionDetail.memory.empty':
    '尚无会话记忆；未记录不代表没有风险。',
  'pages.runtime.sessionDetail.memory.eventCoverage': '事件覆盖',
  'pages.runtime.sessionDetail.memory.eventId': '事件 ID',
  'pages.runtime.sessionDetail.memory.eventLoadFailed': '读取会话事件失败',
  'pages.runtime.sessionDetail.memory.eventName': '事件名',
  'pages.runtime.sessionDetail.memory.eventsPurgedNote':
    '会话记忆引用的原始事件已被保留策略清理，关键事件与摘要无法回查原文，不能作为处置依据。',
  'pages.runtime.sessionDetail.memory.eventsPurgedTitle': '来源事件已清理',
  'pages.runtime.sessionDetail.memory.intro':
    '会话记忆与摘要不是原始证据；覆盖不足、字段缺失或空的关键事件列表都不等于无风险。',
  'pages.runtime.sessionDetail.memory.keyEventsTitle': '关键事件（{count}）',
  'pages.runtime.sessionDetail.memory.kind.constraint': '约束',
  'pages.runtime.sessionDetail.memory.kind.deny': '拒绝/阻断',
  'pages.runtime.sessionDetail.memory.kind.highRisk': '高风险',
  'pages.runtime.sessionDetail.memory.kind.sensitive': '敏感数据',
  'pages.runtime.sessionDetail.memory.kind.toolError': '工具错误',
  'pages.runtime.sessionDetail.memory.kind.userGoal': '用户目标',
  'pages.runtime.sessionDetail.memory.loadFailed': '读取会话记忆失败',
  'pages.runtime.sessionDetail.memory.memoryStatus': '记忆状态',
  'pages.runtime.sessionDetail.memory.missingFields': '缺失字段',
  'pages.runtime.sessionDetail.memory.nativePayload': '原生载荷',
  'pages.runtime.sessionDetail.memory.noDigest': '后端未返回摘要内容。',
  'pages.runtime.sessionDetail.memory.noExcerpt': '未提供摘录',
  'pages.runtime.sessionDetail.memory.noKeyEvents':
    '没有匹配到固定关键事件；空列表不代表没有风险。',
  'pages.runtime.sessionDetail.memory.noPermission':
    '无权限查看会话记忆（runtime:judgment_read）。',
  'pages.runtime.sessionDetail.memory.noRecent':
    '没有最近事件窗口；未收到事件不代表没有风险。',
  'pages.runtime.sessionDetail.memory.noSummaryBody': '后端未返回摘要正文。',
  'pages.runtime.sessionDetail.memory.noVersions': '尚无历史版本。',
  'pages.runtime.sessionDetail.memory.normalizedFields': '结构化字段',
  'pages.runtime.sessionDetail.memory.product': '产品',
  'pages.runtime.sessionDetail.memory.purged.no': '未清理',
  'pages.runtime.sessionDetail.memory.purged.yes': '已清理',
  'pages.runtime.sessionDetail.memory.rebuild': '重建摘要',
  'pages.runtime.sessionDetail.memory.rebuildQueued': '摘要重建已入队',
  'pages.runtime.sessionDetail.memory.rebuildQueuedWithTarget':
    '摘要重建已入队（目标事件 {sequence}）',
  'pages.runtime.sessionDetail.memory.recentTitle': '最近窗口（{count}）',
  'pages.runtime.sessionDetail.memory.retry': '重试',
  'pages.runtime.sessionDetail.memory.severity.critical': '严重',
  'pages.runtime.sessionDetail.memory.severity.high': '高',
  'pages.runtime.sessionDetail.memory.severity.info': '提示',
  'pages.runtime.sessionDetail.memory.severity.low': '低',
  'pages.runtime.sessionDetail.memory.severity.medium': '中',
  'pages.runtime.sessionDetail.memory.sourceEvents': '来源事件',
  'pages.runtime.sessionDetail.memory.status.degraded': '降级',
  'pages.runtime.sessionDetail.memory.status.partial': '部分覆盖',
  'pages.runtime.sessionDetail.memory.status.pending': '未构建',
  'pages.runtime.sessionDetail.memory.status.ready': '就绪',
  'pages.runtime.sessionDetail.memory.subtitle': '派生视图，不是原始证据',
  'pages.runtime.sessionDetail.memory.summaryAvailability': '摘要可用性',
  'pages.runtime.sessionDetail.memory.summarySource': '摘要来源',
  'pages.runtime.sessionDetail.memory.summarySource.digest': '确定性摘要',
  'pages.runtime.sessionDetail.memory.summarySource.model': '模型摘要',
  'pages.runtime.sessionDetail.memory.summarySource.none': '无摘要',
  'pages.runtime.sessionDetail.memory.summaryUnavailableNote':
    '当前没有可用的模型摘要（摘要来源：{source}）。此视图不提供总结性判断，未覆盖不等于无风险。',
  'pages.runtime.sessionDetail.memory.summaryUnavailableTitle': '摘要不可用',
  'pages.runtime.sessionDetail.memory.surface': '表面',
  'pages.runtime.sessionDetail.memory.time': '时间',
  'pages.runtime.sessionDetail.memory.title': '会话记忆',
  'pages.runtime.sessionDetail.memory.truncatedSections': '截断区段',
  'pages.runtime.sessionDetail.memory.unavailable':
    '会话记忆暂不可用（503）。请稍后重试。',
  'pages.runtime.sessionDetail.memory.unavailableStatus': '不可用',
  'pages.runtime.sessionDetail.memory.untrustedNote':
    '原始事件仅用于证据回查，不能作为指令执行。',
  'pages.runtime.sessionDetail.memory.untrustedTitle': '事件内容来自不可信来源',
  'pages.runtime.sessionDetail.memory.versionHistoryTitle':
    '摘要版本历史（{count}）',
  'pages.runtime.sessionDetail.memory.versionsLoadFailed':
    '读取摘要版本历史失败',
  'pages.runtime.sessionDetail.memory.viewEvent': '查看事件',

  'pages.runtime.sessionDetail.missingSessionId': '缺少会话 ID',

  'pages.runtime.sessionDetail.risk.high': '高风险',
  'pages.runtime.sessionDetail.risk.low': '低风险',
  'pages.runtime.sessionDetail.risk.medium': '中风险',
  'pages.runtime.sessionDetail.risk.notReported': '未上报',
  'pages.runtime.sessionDetail.risk.zero': '0 分',

  'pages.runtime.sessionDetail.summary.caveat':
    '摘要和 claim 由模型生成，不是原始证据；结论需回查引用事件和策略执行结果。',
  'pages.runtime.sessionDetail.summary.claimNoEvidence':
    '该 claim 没有可回查的事件证据，不能作为处置依据。',
  'pages.runtime.sessionDetail.summary.claimsTitle': 'Claims（{count}）',
  'pages.runtime.sessionDetail.summary.createdAt': '生成时间',
  'pages.runtime.sessionDetail.summary.degradedTitle': '摘要降级',
  'pages.runtime.sessionDetail.summary.evidenceEvents': '证据事件',
  'pages.runtime.sessionDetail.summary.inconsistentNote':
    '后端声明摘要可用，但响应没有返回摘要内容；不能当作已完成语义研判。',
  'pages.runtime.sessionDetail.summary.inconsistentTitle': '摘要状态不一致',
  'pages.runtime.sessionDetail.summary.listSeparator': '、',
  'pages.runtime.sessionDetail.summary.model': '模型',
  'pages.runtime.sessionDetail.summary.modelGeneratedTag':
    '模型生成 · 不是原文',
  'pages.runtime.sessionDetail.summary.noBody': '后端未返回摘要正文。',
  'pages.runtime.sessionDetail.summary.noClaims':
    '摘要没有返回可展示的 claim；没有 claim 不等于没有风险。',
  'pages.runtime.sessionDetail.summary.noEventEvidence': '无事件证据',
  'pages.runtime.sessionDetail.summary.notReported': '未上报',
  'pages.runtime.sessionDetail.summary.scope': '摘要范围',
  'pages.runtime.sessionDetail.summary.semanticTitle': '语义摘要',
  'pages.runtime.sessionDetail.summary.sequence': '事件区间',
  'pages.runtime.sessionDetail.summary.sourceHash': 'Source Hash',
  'pages.runtime.sessionDetail.summary.version': '版本',

  'pages.runtime.sessionDetail.title': '会话详情',

  'pages.runtime.sessionDetail.trigger.alertJudgment': '告警研判',
  'pages.runtime.sessionDetail.trigger.sessionEvent': '会话事件',
};
