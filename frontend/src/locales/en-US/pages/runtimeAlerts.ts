export default {
  'pages.runtime.alerts.action.allow': 'Allow',
  'pages.runtime.alerts.action.block': 'Block',
  'pages.runtime.alerts.action.detected': 'Detect only',
  'pages.runtime.alerts.action.observe': 'Observe',
  'pages.runtime.alerts.action.redact': 'Rewrite',
  'pages.runtime.alerts.action.wouldBlock': 'Suggest block (not applied)',
  'pages.runtime.alerts.action.wouldRedact': 'Suggest rewrite (not applied)',

  'pages.runtime.alerts.agentNotProvided': 'Agent not provided',

  'pages.runtime.alerts.column.alert': 'Alert',
  'pages.runtime.alerts.column.judgment': 'AI judgment',
  'pages.runtime.alerts.column.lastSeen': 'Latest hit',
  'pages.runtime.alerts.column.policy': 'Policy and execution',
  'pages.runtime.alerts.column.status': 'Disposition status',
  'pages.runtime.alerts.column.target': 'Endpoint / Agent',

  'pages.runtime.alerts.common.notProvided': 'Not provided',
  'pages.runtime.alerts.common.notReported': 'Not reported',
  'pages.runtime.alerts.common.unknown': 'Unknown',
  'pages.runtime.alerts.common.unlinked': 'Not linked',

  'pages.runtime.alerts.conclusion.denied.noPoint':
    'Axivow blocked the operation; control point not reported.',
  'pages.runtime.alerts.conclusion.denied.sessionLevel':
    'Axivow blocked the operation in a session-level judgment.',
  'pages.runtime.alerts.conclusion.denied.title': 'Blocked',
  'pages.runtime.alerts.conclusion.denied.withPoint':
    'Axivow blocked the operation at {point}.',
  'pages.runtime.alerts.conclusion.redacted.noPoint':
    'Axivow rewrote the matched content; control point not reported.',
  'pages.runtime.alerts.conclusion.redacted.sessionLevel':
    'Axivow rewrote the matched content in a session-level judgment.',
  'pages.runtime.alerts.conclusion.redacted.title': 'Rewritten',
  'pages.runtime.alerts.conclusion.redacted.withPoint':
    'Axivow rewrote the matched content at {point}.',
  'pages.runtime.alerts.conclusion.unknown.noEffect':
    'No recognizable policy action or execution result reported.',
  'pages.runtime.alerts.conclusion.unknown.title':
    'Execution result unconfirmed',
  'pages.runtime.alerts.conclusion.unknown.withEffect':
    'No recognizable policy action reported; the endpoint reported execution status "{effect}".',
  'pages.runtime.alerts.conclusion.wouldBlock.description':
    'The policy is currently in observe mode; the hit was recorded but not blocked.',
  'pages.runtime.alerts.conclusion.wouldBlock.title': 'Not actually blocked',
  'pages.runtime.alerts.conclusion.wouldRedact.description':
    'The policy is currently in observe mode; the hit was recorded but not rewritten.',
  'pages.runtime.alerts.conclusion.wouldRedact.title':
    'Not actually rewritten (observe mode)',

  'pages.runtime.alerts.conversation.bodyRestricted':
    'Session content is restricted by permissions: the current role lacks runtime:read_sensitive, so user/assistant content and tool input/output are not returned. This does not mean the session is risk-free.',
  'pages.runtime.alerts.conversation.emptyNote':
    'Not showing conversation content does not mean there is no risk; continue investigating with evidence events and the session trace.',
  'pages.runtime.alerts.conversation.loadFailed': 'Failed to load conversation',
  'pages.runtime.alerts.conversation.mergedFragments':
    'Merged {count} internal session segments, shown by observation time.',
  'pages.runtime.alerts.conversation.noSessionNote':
    'When the alert scope has only a product-native session ID, the backend cannot locate session events. Missing conversation content does not mean there is no risk; continue investigating with evidence events and the session trace.',
  'pages.runtime.alerts.conversation.noSessionTitle':
    'Not linked to an internal session ID; cannot load the conversation',
  'pages.runtime.alerts.conversation.truncatedNote':
    'The backend reports more events but returned no continuation cursor; results are incomplete. Narrow the range and reopen.',
  'pages.runtime.alerts.conversation.truncatedTitle':
    'The current event window is truncated; cannot paginate further',

  'pages.runtime.alerts.coverage.contentVisibility': 'Content visibility',
  'pages.runtime.alerts.coverage.dropped': 'Discard evidence/conclusion',
  'pages.runtime.alerts.coverage.droppedCount': '{count} items',
  'pages.runtime.alerts.coverage.droppedTag':
    'Discard evidence/conclusion: {value}',
  'pages.runtime.alerts.coverage.events': 'Event coverage',
  'pages.runtime.alerts.coverage.eventsValue':
    '{selected} / {total}, {uncovered} uncovered',
  'pages.runtime.alerts.coverage.facts': 'Facts {count}',
  'pages.runtime.alerts.coverage.findings': 'findings {count}',
  'pages.runtime.alerts.coverage.flowSignals': 'Stream signals {count}',
  'pages.runtime.alerts.coverage.graphEdges': 'Graph edges {count}',
  'pages.runtime.alerts.coverage.graphNodes': 'Graph nodes {count}',
  'pages.runtime.alerts.coverage.incompleteNote':
    'The model did not see the full session window; "no risk found" cannot be treated as a safety conclusion.',
  'pages.runtime.alerts.coverage.incompleteTitle':
    'Incomplete context coverage ({state})',
  'pages.runtime.alerts.coverage.legacyFormat': 'Legacy format',
  'pages.runtime.alerts.coverage.listSeparator': ', ',
  'pages.runtime.alerts.coverage.missingTag': 'Missing: {items}',
  'pages.runtime.alerts.coverage.modelMissing': 'Model-reported gaps: {items}',
  'pages.runtime.alerts.coverage.modelMissingTitle': 'Model-reported gaps',
  'pages.runtime.alerts.coverage.noInfo':
    'This judgment has no context coverage information.',
  'pages.runtime.alerts.coverage.noJudgment':
    'This alert has no AI judgment yet; context coverage cannot be shown.',
  'pages.runtime.alerts.coverage.none': 'None',
  'pages.runtime.alerts.coverage.notReported': 'Not reported',
  'pages.runtime.alerts.coverage.notReportedInfo':
    'This judgment did not report context coverage information.',
  'pages.runtime.alerts.coverage.pass': 'Detection channel',
  'pages.runtime.alerts.coverage.passMode': 'Analysis mode',
  'pages.runtime.alerts.coverage.passModeDelta':
    '{mode} ({count} delta events)',
  'pages.runtime.alerts.coverage.passModeTag': 'Analysis mode: {mode}',
  'pages.runtime.alerts.coverage.budgetRoute': 'Budget degradation',
  'pages.runtime.alerts.coverage.budgetRouteTag': 'Budget degradation: {items}',
  'pages.runtime.alerts.coverage.passTag': 'Detection channel: {pass}',
  'pages.runtime.alerts.coverage.path': 'Detection path',
  'pages.runtime.alerts.coverage.pathTag': 'Detection path: {path}',
  'pages.runtime.alerts.coverage.promptHistory': 'Prompt history',
  'pages.runtime.alerts.coverage.promptHistoryValue':
    'Includes {included}, omits {omitted}',
  'pages.runtime.alerts.coverage.scale': 'Detection scale',
  'pages.runtime.alerts.coverage.scope': 'Coverage scope',
  'pages.runtime.alerts.coverage.sourcesMissing': 'Source missing',
  'pages.runtime.alerts.coverage.state': 'Coverage status',
  'pages.runtime.alerts.coverage.stateTag': 'Coverage status: {state}',
  'pages.runtime.alerts.coverage.trigger': 'Trigger source',
  'pages.runtime.alerts.coverage.triggerTag': 'Trigger source: {trigger}',
  'pages.runtime.alerts.coverage.truncatedTag': 'Truncation reasons: {items}',
  'pages.runtime.alerts.coverage.truncationReasons': 'Truncation reason',
  'pages.runtime.alerts.coverage.version': 'Coverage version',

  'pages.runtime.alerts.cumulativeHits': '{count} times in total',

  'pages.runtime.alerts.detail.agentNotProvided': 'Agent not provided',
  'pages.runtime.alerts.detail.alertId': 'Alert {id}',
  'pages.runtime.alerts.detail.backToList': 'Back to list',
  'pages.runtime.alerts.detail.collapse': 'Collapse details',
  'pages.runtime.alerts.detail.endpointNotProvided': 'Endpoint not provided',
  'pages.runtime.alerts.detail.expand': 'Expand full details',
  'pages.runtime.alerts.detail.lastSeen': 'Latest hit {time}',
  'pages.runtime.alerts.detail.noSessionTooltip':
    'Not linked to an internal session ID; cannot open the session replay',
  'pages.runtime.alerts.detail.openSession': 'Open Agent session',
  'pages.runtime.alerts.detail.recordDisposition':
    'Record disposition conclusion',
  'pages.runtime.alerts.detail.reviewExecution': 'Verify execution result',
  'pages.runtime.alerts.detail.shadow': 'Shadow',
  'pages.runtime.alerts.detail.tabDisposition': 'Disposition record',
  'pages.runtime.alerts.detail.tabEvidence': 'Evidence and context',
  'pages.runtime.alerts.detail.tabOverview': 'Overview',
  'pages.runtime.alerts.detail.title': 'Alert details',
  'pages.runtime.alerts.detail.userNotReported': 'User not reported',

  'pages.runtime.alerts.detections.category': 'Type',
  'pages.runtime.alerts.detections.empty': 'No detection history',
  'pages.runtime.alerts.detections.limit':
    'The backend returns at most the most recent {limit} detection records; the current list contains only these {limit} records. Earlier records are not returned.',
  'pages.runtime.alerts.detections.loadFailed':
    'Failed to read detection history',
  'pages.runtime.alerts.detections.name': 'Detection name',
  'pages.runtime.alerts.detections.no': 'No',
  'pages.runtime.alerts.detections.reason': 'Rationale',
  'pages.runtime.alerts.detections.severity': 'Severity',
  'pages.runtime.alerts.detections.shadow': 'Shadow',
  'pages.runtime.alerts.detections.time': 'Time',
  'pages.runtime.alerts.detections.total': '{total} items in total',

  'pages.runtime.alerts.disposition.actualResponse': 'Actual response',
  'pages.runtime.alerts.disposition.aiAdvice': 'AI suggestion',
  'pages.runtime.alerts.disposition.alert': 'Alert',
  'pages.runtime.alerts.disposition.auditNote':
    'Manual conclusions and actual responses are recorded separately; submissions are written to the audit log.',
  'pages.runtime.alerts.disposition.cancel': 'Cancel',
  'pages.runtime.alerts.disposition.comment': 'Comment',
  'pages.runtime.alerts.disposition.commentPlaceholder':
    'Record the judgment basis, review conclusion or follow-up actions',
  'pages.runtime.alerts.disposition.conclusion': 'Disposition conclusion',
  'pages.runtime.alerts.disposition.conclusionRequired':
    'Please select a disposition conclusion',
  'pages.runtime.alerts.disposition.currentStatus': 'Current status',
  'pages.runtime.alerts.disposition.judgedAt': 'Judged at {time}',
  'pages.runtime.alerts.disposition.noJudgmentPermission':
    'No permission to view (runtime:judgment_read)',
  'pages.runtime.alerts.disposition.recorded':
    'Disposition conclusion recorded',
  'pages.runtime.alerts.disposition.save': 'Save disposition conclusion',
  'pages.runtime.alerts.disposition.saveFailed':
    'Failed to save the disposition conclusion; please retry',
  'pages.runtime.alerts.disposition.statusChange': 'Status change: {current}',
  'pages.runtime.alerts.disposition.title': 'Record disposition conclusion',
  'pages.runtime.alerts.disposition.unchanged': '(unchanged)',

  'pages.runtime.alerts.dispositionRecord.actualEffect':
    'Actual response action and receipt',
  'pages.runtime.alerts.dispositionRecord.aiAdvice': 'AI suggestion',
  'pages.runtime.alerts.dispositionRecord.assignee': 'Owner',
  'pages.runtime.alerts.dispositionRecord.assigneeLabel': 'Owner {assignee}',
  'pages.runtime.alerts.dispositionRecord.auditNote':
    'After submitting a manual conclusion, the status and comment are written to the alert and audited; AI suggestions and actual execution results are not overwritten by manual conclusions. The backend currently keeps only the latest manual comment.',
  'pages.runtime.alerts.dispositionRecord.currentStatus':
    'Current disposition status',
  'pages.runtime.alerts.dispositionRecord.effectDetail':
    'Control point {controlPoint} · policy version {policyVersion} · endpoint receipt {receipt}',
  'pages.runtime.alerts.dispositionRecord.humanConclusion': 'Manual conclusion',
  'pages.runtime.alerts.dispositionRecord.judgedAtNote':
    'Judged at {time}; model suggestions do not replace policy decisions or manual conclusions.',
  'pages.runtime.alerts.dispositionRecord.latestComment':
    'Latest manual comment',
  'pages.runtime.alerts.dispositionRecord.missingTriagePermission':
    'The current account lacks the runtime:triage permission',
  'pages.runtime.alerts.dispositionRecord.noComment': 'No disposition comment',
  'pages.runtime.alerts.dispositionRecord.noHumanComment':
    'No manual comment recorded yet.',
  'pages.runtime.alerts.dispositionRecord.noJudgment':
    'AI judgment not yet generated; not judged does not mean there is no risk.',
  'pages.runtime.alerts.dispositionRecord.noJudgmentPermission':
    'No permission to view AI judgments (runtime:judgment_read).',
  'pages.runtime.alerts.dispositionRecord.record':
    'Record disposition conclusion',
  'pages.runtime.alerts.dispositionRecord.shadow': 'Shadow',
  'pages.runtime.alerts.dispositionRecord.trailNote':
    'Suggestions, conclusions and actual responses are recorded separately',
  'pages.runtime.alerts.dispositionRecord.trailTitle':
    'Three-party audit trail',
  'pages.runtime.alerts.dispositionRecord.triagePermissionNote':
    'Can only view alerts and evidence; cannot record disposition conclusions.',
  'pages.runtime.alerts.dispositionRecord.unassigned': 'Unassigned',
  'pages.runtime.alerts.dispositionRecord.updatedAt': 'Alert last updated',

  'pages.runtime.alerts.effect.emittedBlock': 'Block written (no receipt)',
  'pages.runtime.alerts.effect.emittedRedact': 'Rewrite written (no receipt)',
  'pages.runtime.alerts.effect.enforced': 'Effective',
  'pages.runtime.alerts.effect.failed': 'Execution failed',
  'pages.runtime.alerts.effect.notApplied': 'Policy not applied',
  'pages.runtime.alerts.effect.note.blockUnconfirmed':
    'The endpoint only confirmed the block decision was written; there is no effect receipt and it cannot be considered blocked.',
  'pages.runtime.alerts.effect.note.notApplied':
    'The detection matched, but the policy decision was not applied at runtime; whether a tool executed must be determined from tool results and cannot be judged as not executed.',
  'pages.runtime.alerts.effect.note.redactUnconfirmed':
    'The endpoint only confirmed the rewrite decision was written; there is no effect receipt.',
  'pages.runtime.alerts.effect.note.unknown':
    'The endpoint did not report a recognizable execution effect; this does not mean the operation was blocked or safe.',
  'pages.runtime.alerts.effect.observed': 'Observed only',
  'pages.runtime.alerts.effect.unknown': 'Effect unconfirmed',
  'pages.runtime.alerts.effect.unrecognized': '{status} (unrecognized)',

  'pages.runtime.alerts.empty.error': 'Failed to load alerts.',
  'pages.runtime.alerts.empty.filtered':
    'No alerts on this page match the quick filters; change pages, widen the time range or clear filters.',
  'pages.runtime.alerts.empty.loading': 'Loading alerts…',
  'pages.runtime.alerts.empty.none': 'No alerts match the filters.',

  'pages.runtime.alerts.endpointNotProvided': 'Endpoint not provided',

  'pages.runtime.alerts.eventChain.clipped': '(truncated)',
  'pages.runtime.alerts.eventChain.controlPoint': 'Control point',
  'pages.runtime.alerts.eventChain.cwd': 'Working directory',
  'pages.runtime.alerts.eventChain.eventNoPayload':
    'Related event provided no displayable content',
  'pages.runtime.alerts.eventChain.eventNotProvided':
    'Related event not provided',
  'pages.runtime.alerts.eventChain.evidenceSource': 'Evidence source',
  'pages.runtime.alerts.eventChain.factNote':
    'Suspicious requests in file content and model-inferred risk are different facts from whether a tool executed or whether subsequent credential reads or exfiltration occurred; check each item in Evidence & Context.',
  'pages.runtime.alerts.eventChain.hitCommand': 'Matched command',
  'pages.runtime.alerts.eventChain.inferredRisk':
    'AI-inferred risk (model conclusion)',
  'pages.runtime.alerts.eventChain.locateInSession':
    'Locate related events in the Agent session',
  'pages.runtime.alerts.eventChain.missingNodeNote':
    'Missing nodes keep their place; does not mean they occurred or did not occur',
  'pages.runtime.alerts.eventChain.noExplanation':
    'The backend did not provide a detection explanation; verify against the session and evidence. This does not imply the operation was blocked.',
  'pages.runtime.alerts.eventChain.notReadYet': 'Not yet read',
  'pages.runtime.alerts.eventChain.payload': 'Action content',
  'pages.runtime.alerts.eventChain.rawReason':
    'Raw detection verdict: {reason}',
  'pages.runtime.alerts.eventChain.relation': 'Related: {source}',
  'pages.runtime.alerts.eventChain.target': 'Action target',
  'pages.runtime.alerts.eventChain.title': 'Event chain',
  'pages.runtime.alerts.eventChain.toolInput': 'Tool / Input',
  'pages.runtime.alerts.eventChain.triggerAction': 'Trigger action (observed)',
  'pages.runtime.alerts.eventChain.userInput': 'User input',

  'pages.runtime.alerts.evidence.ambiguousResult.label': '—',
  'pages.runtime.alerts.evidence.ambiguousResult.note':
    'The same native tool ID appears in multiple runs, but the current observation lacks a determinable run identity; cannot arbitrarily choose one result, nor does it mean the tool was not executed.',
  'pages.runtime.alerts.evidence.ambiguousResult.preNote':
    'The same native tool ID appears in multiple runs, but the current observation lacks a determinable run identity; cannot arbitrarily choose one result.',
  'pages.runtime.alerts.evidence.loading.label': 'Loading session result',
  'pages.runtime.alerts.evidence.loading.note':
    'Loading session events; tool receipt not yet confirmed.',
  'pages.runtime.alerts.evidence.noToolId.label': '—',
  'pages.runtime.alerts.evidence.noToolId.note':
    'The evidence events carry neither tool_use_id nor native_tool_id.',
  'pages.runtime.alerts.evidence.sessionLevel.label':
    'Not applicable (session-level judgment)',
  'pages.runtime.alerts.evidence.sessionLevel.note':
    'This alert comes from a session-level AI judgment; there is no single control point, tool call or tool result.',
  'pages.runtime.alerts.evidence.notApplicable.label':
    'This control point has no tool calls',
  'pages.runtime.alerts.evidence.notApplicable.note':
    'The alert comes from {controlPoint}, which is not a tool call, and the evidence event carries no tool identifier; tool evidence is determined by the evidence events below, not by this control point.',
  'pages.runtime.alerts.evidence.notApplicable.promptNote':
    'The alert comes from UserPromptSubmit: Axivow returns a policy decision during the user-input submission stage, where tool calls, tool_use_id and tool results do not exist. No tool result needs to be associated here, and this cannot be used to judge whether a tool executed.',
  'pages.runtime.alerts.evidence.notReported.label': '—',
  'pages.runtime.alerts.evidence.notReported.note':
    'No tool-end event was found for this tool_use_id. The call may still be executing, denied by permissions, not reported by the client, or outside the event window; no receipt ≠ not executed, nor does it mean execution succeeded.',
  'pages.runtime.alerts.evidence.notRequested.label':
    'Execution result not read',
  'pages.runtime.alerts.evidence.notRequested.note':
    'The alert is linked to a specific tool_use_id. Whether it was acknowledged can only be confirmed after reading session events; not reading does not mean it was not executed.',
  'pages.runtime.alerts.evidence.preWithoutPost.label': '—',
  'pages.runtime.alerts.evidence.preWithoutPost.note':
    'PreToolUse was seen, but there is no corresponding PostToolUse / PostToolUseFailure event. The call may still be executing, rejected at the permission stage (such rejections do not trigger failure events), not reported by the client, or outside the event window; no receipt ≠ not executed, nor does it mean execution succeeded.',
  'pages.runtime.alerts.evidence.productUnsupported.label': '—',
  'pages.runtime.alerts.evidence.productUnsupported.note':
    "This Agent product's Trace Profile does not declare tool-end events, so tool execution results are unavailable; this does not mean the tool did not execute, nor that it succeeded.",
  'pages.runtime.alerts.evidence.profileUnknown.label': '—',
  'pages.runtime.alerts.evidence.profileUnknown.note':
    'This product does not declare a Trace Profile; whether it returns tool results cannot be confirmed. No receipt ≠ not executed, nor does it mean execution succeeded.',
  'pages.runtime.alerts.evidence.reported.label': 'Tool result collected',
  'pages.runtime.alerts.evidence.reported.note':
    'This content comes from a tool-end event in the session, proving the client reported a tool result; it does not mean the risk was eliminated.',
  'pages.runtime.alerts.evidence.reported.unknownStatusLabel':
    'Tool result collected (status unknown)',
  'pages.runtime.alerts.evidence.reported.unknownStatusNote':
    'This content comes from a tool-end event in the session, but the event gave no interpretable success/failure status; it does not mean execution succeeded.',
  'pages.runtime.alerts.evidence.reportedEmpty.label':
    'Post event collected; result content missing',
  'pages.runtime.alerts.evidence.reportedEmpty.note':
    'A tool-end event was collected, but the event carried no tool_response / tool_result / error content; this does not mean execution succeeded or failed.',
  'pages.runtime.alerts.evidence.reportedFailure.label':
    'Collected failed tool result',
  'pages.runtime.alerts.evidence.reportedFailure.note':
    'This content comes from a tool-end event in the session with a failed status; the error text format is determined by the client and does not mean the risk was eliminated.',
  'pages.runtime.alerts.evidence.reportedFailureEmpty.label':
    'Post event collected; tool failed with no result text',
  'pages.runtime.alerts.evidence.reportedFailureEmpty.note':
    'A tool-end event was collected with a failed status, but the event carried no displayable result text. The tool did fail, but this does not mean the risk was eliminated.',
  'pages.runtime.alerts.evidence.reportedInterrupted.label':
    'Collected interrupted tool result',
  'pages.runtime.alerts.evidence.reportedInterrupted.note':
    'This content comes from a tool-end event in the session with an interrupted status; it may be incomplete and does not mean execution succeeded.',
  'pages.runtime.alerts.evidence.reportedInterruptedEmpty.label':
    'Post event collected; tool interrupted',
  'pages.runtime.alerts.evidence.reportedInterruptedEmpty.note':
    'A tool-end event was collected with an interrupted status; an interrupted tool has no complete result, and this does not mean execution succeeded or failed.',
  'pages.runtime.alerts.evidence.reportedRestricted.label':
    'Post event collected; content not visible',
  'pages.runtime.alerts.evidence.reportedRestricted.note':
    'A tool-end event was collected, but the current account lacks runtime:read_sensitive and the result content was filtered; this does not mean execution succeeded or failed.',
  'pages.runtime.alerts.evidence.traceFailed.label':
    'Failed to read session result',
  'pages.runtime.alerts.evidence.traceFailed.note':
    'Failed to read session events; cannot confirm whether the tool returned a receipt. This does not mean the tool did not execute, nor that it succeeded.',
  'pages.runtime.alerts.evidence.truncated.label': '—',
  'pages.runtime.alerts.evidence.truncated.note':
    'Session events were truncated to the recent window; cannot confirm whether another Post event exists for this tool_use_id. No receipt ≠ not executed, nor does it mean execution succeeded.',

  'pages.runtime.alerts.evidenceContext.command': 'Command',
  'pages.runtime.alerts.evidenceContext.controlPoint': 'Control point',
  'pages.runtime.alerts.evidenceContext.conversationNote':
    'Loaded on demand · content controlled by runtime:read_sensitive',
  'pages.runtime.alerts.evidenceContext.conversationTitle':
    'Session conversation',
  'pages.runtime.alerts.evidenceContext.cwd': 'Working directory',
  'pages.runtime.alerts.evidenceContext.detectionHistoryNote':
    'Immutable detection instance',
  'pages.runtime.alerts.evidenceContext.detectionHistoryTitle':
    'Detection history',
  'pages.runtime.alerts.evidenceContext.environmentNote':
    'Evidence events, working directory and related Skills',
  'pages.runtime.alerts.evidenceContext.environmentTitle':
    'Environment and session linkage',
  'pages.runtime.alerts.evidenceContext.eventsFailed':
    'Failed to read {count} evidence events',
  'pages.runtime.alerts.evidenceContext.eventsFailedNote':
    'A failed read cannot be treated as not collected; the execution result remains unknown.',
  'pages.runtime.alerts.evidenceContext.eventsLoading':
    'Loading evidence events…',
  'pages.runtime.alerts.evidenceContext.expandJudgment':
    'Expand AI judgment details',
  'pages.runtime.alerts.evidenceContext.footerNote':
    "Evidence is shown via the backend's redacted projection; missing fields show as — without inferring successful execution.",
  'pages.runtime.alerts.evidenceContext.fromReference':
    'From evidence event reference',
  'pages.runtime.alerts.evidenceContext.judgmentRecordNote':
    'Conclusion, evidence, context coverage and manual confirmation',
  'pages.runtime.alerts.evidenceContext.judgmentRecordTitle':
    'Full AI judgment record',
  'pages.runtime.alerts.evidenceContext.missingToolUseId':
    'Missing tool_use_id',
  'pages.runtime.alerts.evidenceContext.noJudgmentPermission':
    'No permission to view AI judgments',
  'pages.runtime.alerts.evidenceContext.noJudgmentPermissionNote':
    'The current account lacks the runtime:judgment_read permission.',
  'pages.runtime.alerts.evidenceContext.noSessionLink':
    'Not linked to an internal session ID; cannot open the session replay.',
  'pages.runtime.alerts.evidenceContext.notCollected': 'Not collected',
  'pages.runtime.alerts.evidenceContext.notProvided': '—',
  'pages.runtime.alerts.evidenceContext.notRead': 'Not read',
  'pages.runtime.alerts.evidenceContext.notReadYet': 'Not yet read',
  'pages.runtime.alerts.evidenceContext.observedEvent': 'Observed events',
  'pages.runtime.alerts.evidenceContext.observedTitle': 'Observed evidence',
  'pages.runtime.alerts.evidenceContext.openSession': 'Open Agent session',
  'pages.runtime.alerts.evidenceContext.readFailed': 'Failed to read',
  'pages.runtime.alerts.evidenceContext.reading': 'Loading',
  'pages.runtime.alerts.evidenceContext.relatedId': 'Related identifier',
  'pages.runtime.alerts.evidenceContext.sessionLevelNotApplicable':
    'Not applicable (session-level judgment)',
  'pages.runtime.alerts.evidenceContext.resultRestricted':
    'A tool-end event was collected, but the current account is not allowed to view the result content.',
  'pages.runtime.alerts.evidenceContext.resultTitle': 'Tool result · {eventId}',
  'pages.runtime.alerts.evidenceContext.retry': 'Retry',
  'pages.runtime.alerts.evidenceContext.reviewExecution':
    'Verify execution result',
  'pages.runtime.alerts.evidenceContext.target': 'Target',
  'pages.runtime.alerts.evidenceContext.tool': 'Tool',
  'pages.runtime.alerts.evidenceContext.toolResult': 'Tool result',

  'pages.runtime.alerts.executionReview.blocked.label':
    'Blocked; no tool receipt',
  'pages.runtime.alerts.executionReview.blocked.note':
    'The policy blocked the call before tool execution; whether subsequent actions occurred still depends on session events.',
  'pages.runtime.alerts.executionReview.noControlPoint.label':
    'Execution result pending review',
  'pages.runtime.alerts.executionReview.noControlPoint.note':
    'The alert did not report a control point, so tool calls cannot be determined; not reading tool results does not mean the tool was not executed.',
  'pages.runtime.alerts.executionReview.sessionLevel.note':
    'This alert comes from a session-level judgment and has no single control point or tool call; not reading tool results does not mean the tool was not executed.',
  'pages.runtime.alerts.executionReview.noTool.label':
    'No tool calls at this control point',
  'pages.runtime.alerts.executionReview.noTool.note':
    'The alert comes from {controlPoint}, where tool calls and tool results do not exist.',
  'pages.runtime.alerts.executionReview.promptNoTool.label':
    'No tool calls at the input stage',
  'pages.runtime.alerts.executionReview.promptNoTool.note':
    'The alert comes from the user-input submission stage, where tool calls and tool results do not exist; this cannot be used to judge whether a tool executed.',
  'pages.runtime.alerts.executionReview.toolPending.label':
    'Tool execution result pending review',
  'pages.runtime.alerts.executionReview.toolPending.note':
    'Tool result not yet read; cannot confirm whether subsequent risky actions executed, and missing receipt cannot be treated as not executed.',

  'pages.runtime.alerts.filterHint':
    'Agent and time range filter only this page; endpoint, disposition status, raw severity and keyword are queried server-side.',

  'pages.runtime.alerts.findingsView.activeFilters': '{count} filters',
  'pages.runtime.alerts.findingsView.allCoverage': 'All coverage',
  'pages.runtime.alerts.findingsView.allFamilies': 'All families',
  'pages.runtime.alerts.findingsView.allStatuses': 'All statuses',
  'pages.runtime.alerts.findingsView.allVerdicts': 'All conclusions',
  'pages.runtime.alerts.findingsView.coverageAria': 'Coverage status',
  'pages.runtime.alerts.findingsView.coverageLabel':
    'Loaded · Insufficient coverage',
  'pages.runtime.alerts.findingsView.coverageNote':
    'Insufficient coverage means the conclusion cannot be treated as a safety pass',
  'pages.runtime.alerts.findingsView.familyAria': 'Detection family',
  'pages.runtime.alerts.findingsView.maliciousLabel': 'Loaded · Malicious',
  'pages.runtime.alerts.findingsView.missingPermission':
    'Missing runtime:judgment_read permission',
  'pages.runtime.alerts.findingsView.missingPermissionNote':
    'The detection findings API requires runtime:judgment_read. The current account can view basic runtime data but not AI detection findings.',
  'pages.runtime.alerts.findingsView.noReadPermission':
    'No permission to read detection findings',
  'pages.runtime.alerts.findingsView.noReadPermissionNote':
    'To view it, ask an administrator to grant runtime:judgment_read.',
  'pages.runtime.alerts.findingsView.refresh': 'Refresh',
  'pages.runtime.alerts.findingsView.resetFilters': 'Reset filters',
  'pages.runtime.alerts.findingsView.reviewLabel': 'Loaded · Pending review',
  'pages.runtime.alerts.findingsView.search': 'Search',
  'pages.runtime.alerts.findingsView.searchAria': 'Search detection findings',
  'pages.runtime.alerts.findingsView.searchPlaceholder':
    'Search detection name, summary or rationale',
  'pages.runtime.alerts.findingsView.sectionSubtitle':
    'Review family-level detection findings, coverage and raw evidence across sessions; an empty result does not mean it is safe',
  'pages.runtime.alerts.findingsView.sectionTitle': 'Detection findings list',
  'pages.runtime.alerts.findingsView.statusAria': 'Conclusion status',
  'pages.runtime.alerts.findingsView.totalLabel':
    'Filtered results · total conclusions',
  'pages.runtime.alerts.findingsView.totalMissing':
    'Backend did not return a total',
  'pages.runtime.alerts.findingsView.verdictAria': 'Detection findings',

  'pages.runtime.alerts.investigation.collapse': 'Collapse',
  'pages.runtime.alerts.investigation.cwdAtHit': 'Working directory at hit',
  'pages.runtime.alerts.investigation.detectionBasis': 'Detection basis',
  'pages.runtime.alerts.investigation.detectorReason': 'Raw detector verdict',
  'pages.runtime.alerts.investigation.detectorReasonHint':
    'Raw English reason reported by the detector',
  'pages.runtime.alerts.investigation.environmentSource':
    'Environment evidence source',
  'pages.runtime.alerts.investigation.environmentTitle':
    'Session and hit environment',
  'pages.runtime.alerts.investigation.event': 'Event',
  'pages.runtime.alerts.investigation.eventContentMissing':
    'Event content was not returned; it may not have been collected or the current account lacks permission to read sensitive content.',
  'pages.runtime.alerts.investigation.eventDetailTitle': 'Event details',
  'pages.runtime.alerts.investigation.eventLoadFailed':
    'Failed to load event details; the retention period may have passed or access is denied.',
  'pages.runtime.alerts.investigation.eventLoading': 'Loading events…',
  'pages.runtime.alerts.investigation.eventNotInWindow':
    'The current session window does not contain the matched observation event; it can be read separately via the evidence references below',
  'pages.runtime.alerts.investigation.eventsEmpty':
    'No events available; this cannot be used to conclude that no operation occurred.',
  'pages.runtime.alerts.investigation.eventsTruncated':
    'Currently showing only {shown} / {total} session events; evidence references can be loaded separately.',
  'pages.runtime.alerts.investigation.evidenceChainTitle':
    'Evidence events and execution chain',
  'pages.runtime.alerts.investigation.evidenceNotProvided':
    'Related evidence not provided',
  'pages.runtime.alerts.investigation.executionConclusion':
    'Execution conclusion',
  'pages.runtime.alerts.investigation.executionReceipt': 'Execution receipt',
  'pages.runtime.alerts.investigation.executionUser': 'Execution user',
  'pages.runtime.alerts.investigation.hitEvidence': 'Hit evidence',
  'pages.runtime.alerts.investigation.intro':
    'Evidence events are linked to sessions by internal session ID; alerts on the same endpoint are for investigation only and do not imply causation.',
  'pages.runtime.alerts.investigation.joinSeparator': '; ',
  'pages.runtime.alerts.investigation.lastEvent': 'Recent events',
  'pages.runtime.alerts.investigation.lastSeen': 'Last seen',
  'pages.runtime.alerts.investigation.loading': 'Loading related data…',
  'pages.runtime.alerts.investigation.noEndpointId':
    'Endpoint ID not provided; cannot link.',
  'pages.runtime.alerts.investigation.noEnvironment':
    'No session environment available.',
  'pages.runtime.alerts.investigation.noSessionNote':
    'This alert did not report an internal session ID; the execution chain cannot be loaded. The native session ID is not used as a substitute.',
  'pages.runtime.alerts.investigation.noSessionTitle':
    'Not linked to an internal session',
  'pages.runtime.alerts.investigation.openSession': 'Open full session →',
  'pages.runtime.alerts.investigation.policyAction': 'Policy action',
  'pages.runtime.alerts.investigation.policyDecisionsTitle':
    'Related policy decisions',
  'pages.runtime.alerts.investigation.policyEmpty':
    'No matching policy decisions in the current session data.',
  'pages.runtime.alerts.investigation.productVersion': 'Product version',
  'pages.runtime.alerts.investigation.relatedAlertsTitle':
    'Alerts on the same endpoint',
  'pages.runtime.alerts.investigation.relatedEmpty':
    'No other alerts in the current returned range.',
  'pages.runtime.alerts.investigation.relatedLoadFailed':
    'Failed to load alerts on the same endpoint',
  'pages.runtime.alerts.investigation.relatedSummary':
    '{total} alerts on the endpoint · showing other alerts among the latest 20',
  'pages.runtime.alerts.investigation.retry': 'Retry',
  'pages.runtime.alerts.investigation.sessionLoadFailed':
    'Failed to load session context',
  'pages.runtime.alerts.investigation.sessionStart': 'Session started',
  'pages.runtime.alerts.investigation.sortedByTime':
    'Sorted by observation time',
  'pages.runtime.alerts.investigation.status': 'Status',
  'pages.runtime.alerts.investigation.surface': 'Integration method',
  'pages.runtime.alerts.investigation.time': 'Time',
  'pages.runtime.alerts.investigation.title':
    'Reconstruct execution context from the alert',
  'pages.runtime.alerts.investigation.toolCallId': 'Tool call ID',

  'pages.runtime.alerts.judgment.benign': 'The model found no risk',
  'pages.runtime.alerts.judgment.benignNote':
    'The model found no risk; this does not mean it is safe. Recheck against detection findings and execution evidence.',
  'pages.runtime.alerts.judgment.conclusion': 'Conclusion',
  'pages.runtime.alerts.judgment.confidence': 'Confidence',
  'pages.runtime.alerts.judgment.confirmRisk': 'Confirm risk',
  'pages.runtime.alerts.judgment.contextHash':
    'Context hash: {hash} · generated at {time}',
  'pages.runtime.alerts.judgment.coverage': 'Context coverage',
  'pages.runtime.alerts.judgment.coverage.complete': 'Full',
  'pages.runtime.alerts.judgment.coverage.notCollected': 'Not collected',
  'pages.runtime.alerts.judgment.coverage.notSupported':
    'Not supported by product',
  'pages.runtime.alerts.judgment.coverage.partial': 'Partially missing',
  'pages.runtime.alerts.judgment.defaultProfile': 'Default profile',
  'pages.runtime.alerts.judgment.evidence': 'Evidence',
  'pages.runtime.alerts.judgment.failed': 'Judgment failed',
  'pages.runtime.alerts.judgment.failedNoCode':
    'Failure reason not reported; a failed result cannot be treated as a safety or risk conclusion.',
  'pages.runtime.alerts.judgment.failedNoEvidence':
    'Judgment failed; no traceable evidence was produced.',
  'pages.runtime.alerts.judgment.failedNote':
    'Judgment failed; a failed result cannot be treated as a safety or risk conclusion.',
  'pages.runtime.alerts.judgment.failedNote.withCode':
    'Judgment failed ({code}); a failed result cannot be treated as a safety or risk conclusion.',
  'pages.runtime.alerts.judgment.failedTitle': 'Judgment failed',
  'pages.runtime.alerts.judgment.failedWithCode':
    'Failure reason: {code}. A failed result cannot be treated as a safety or risk conclusion.',
  'pages.runtime.alerts.judgment.falsePositive': 'False positive',
  'pages.runtime.alerts.judgment.headlineVerdict': 'Model conclusion: {label}',
  'pages.runtime.alerts.judgment.intro':
    'The judgment is based on the current alert events and session window; it does not override policy blocking or treat "no risk found" as safe.',
  'pages.runtime.alerts.judgment.latency': 'Latency',
  'pages.runtime.alerts.judgment.loadFailed': 'Failed to read AI judgments',
  'pages.runtime.alerts.judgment.malicious': 'Malicious',
  'pages.runtime.alerts.judgment.maliciousNote':
    'The model judged this as malicious; this conclusion is a suggestion and does not replace a policy decision.',
  'pages.runtime.alerts.judgment.manualConfirm': 'Manual confirmation',
  'pages.runtime.alerts.judgment.model': 'Model',
  'pages.runtime.alerts.judgment.needsReview': 'Needs review',
  'pages.runtime.alerts.judgment.noEvidence':
    'No evidence passed verification; the conclusion cannot be used as a basis for blocking.',
  'pages.runtime.alerts.judgment.noJudgment': 'No AI judgment yet',
  'pages.runtime.alerts.judgment.noPermissionEmpty':
    'No permission to view AI judgments (runtime:judgment_read).',
  'pages.runtime.alerts.judgment.noPermissionNote':
    'The current account lacks the runtime:judgment_read permission.',
  'pages.runtime.alerts.judgment.noPermissionTitle':
    'No permission to view AI judgments',
  'pages.runtime.alerts.judgment.noTriagePermission':
    'The current account lacks disposition permission.',
  'pages.runtime.alerts.judgment.notGenerated':
    'This alert has no AI judgment yet. Not judged does not mean there is no risk.',
  'pages.runtime.alerts.judgment.notProvided': 'Not provided',
  'pages.runtime.alerts.judgment.nothingToConfirm':
    'No confirmable model conclusion; failed or indeterminate judgments do not produce manual confirmation items.',
  'pages.runtime.alerts.judgment.origin': 'Judgment source',
  'pages.runtime.alerts.judgment.origin.alert': 'Alert judgment',
  'pages.runtime.alerts.judgment.origin.synchronous': 'Synchronous fallback',
  'pages.runtime.alerts.judgment.polling': 'Judging…',
  'pages.runtime.alerts.judgment.promptVersion': 'Prompt version',
  'pages.runtime.alerts.judgment.recommended.allow': 'Suggest allow',
  'pages.runtime.alerts.judgment.recommended.block': 'Suggest block',
  'pages.runtime.alerts.judgment.recommended.review': 'Suggest review',
  'pages.runtime.alerts.judgment.recommendedAction': 'Suggested disposition',
  'pages.runtime.alerts.judgment.refresh': 'Refresh',
  'pages.runtime.alerts.judgment.rerun': 'Re-run judgment',
  'pages.runtime.alerts.judgment.retry': 'Retry',
  'pages.runtime.alerts.judgment.riskScore': 'Risk score',
  'pages.runtime.alerts.judgment.run': 'Run AI judgment',
  'pages.runtime.alerts.judgment.score.compact': 'Risk {score}',
  'pages.runtime.alerts.judgment.score.full':
    'Risk {score} · confidence {confidence}',
  'pages.runtime.alerts.judgment.shadow': 'Shadow',
  'pages.runtime.alerts.judgment.skippedBudget': 'Skipped (budget)',
  'pages.runtime.alerts.judgment.skippedBudgetNote':
    'Insufficient judgment budget; not executed this time. Skipping does not mean there is no risk.',
  'pages.runtime.alerts.judgment.skippedBudgetTitle': 'Skipped (budget)',
  'pages.runtime.alerts.judgment.riskGateSkipped':
    'Not analyzed · low-risk skip',
  'pages.runtime.alerts.judgment.riskGateSkippedNote':
    'The risk gate skipped this model pass; not analyzed does not mean no risk.',
  'pages.runtime.alerts.judgment.shadowNote':
    'Shadow mode records the model conclusion and recommendation only; no action is executed.',
  'pages.runtime.alerts.judgment.stale': 'Judgment predates latest hit',
  'pages.runtime.alerts.judgment.status.failed': 'Failed',
  'pages.runtime.alerts.judgment.status.skippedBudget': 'Skipped (budget)',
  'pages.runtime.alerts.judgment.status.succeeded': 'Completed',
  'pages.runtime.alerts.judgment.status.undetermined': 'Indeterminate',
  'pages.runtime.alerts.judgment.submitted':
    'Judgment task submitted; waiting for the Worker to return results…',
  'pages.runtime.alerts.judgment.subtitle': 'Suggestion, not a policy decision',
  'pages.runtime.alerts.judgment.suspicious': 'Suspicious',
  'pages.runtime.alerts.judgment.suspiciousNote':
    'The model considers the behavior suspicious; this conclusion is a suggestion and does not replace a policy decision.',
  'pages.runtime.alerts.judgment.timedOutNote':
    'No new judgment result returned yet; refresh later or run it again.',
  'pages.runtime.alerts.judgment.timedOutTitle': 'Judgment timed out',
  'pages.runtime.alerts.judgment.title': 'AI judgment',
  'pages.runtime.alerts.judgment.tokens': 'Token',
  'pages.runtime.alerts.judgment.tooltip.action':
    'Suggested disposition: {action}',
  'pages.runtime.alerts.judgment.tooltip.failureReason':
    'Failure reason: {code}',
  'pages.runtime.alerts.judgment.tooltip.rationale': 'Rationale: {rationale}',
  'pages.runtime.alerts.judgment.tooltip.score':
    'Risk score {score}/100 · confidence {confidence}',
  'pages.runtime.alerts.judgment.tooltip.stale':
    'This judgment predates the latest hit; the conclusion may be stale.',
  'pages.runtime.alerts.judgment.tooltip.time': 'Judged at: {time}',
  'pages.runtime.alerts.judgment.trigger': 'Trigger type',
  'pages.runtime.alerts.judgment.trigger.interval': 'Period',
  'pages.runtime.alerts.judgment.trigger.policyDecision': 'Policy hits',
  'pages.runtime.alerts.judgment.trigger.sampling': 'Sampling',
  'pages.runtime.alerts.judgment.trigger.sessionEnd': 'Session ended',
  'pages.runtime.alerts.judgment.trigger.sessionEvent': 'Session event',
  'pages.runtime.alerts.judgment.trigger.sessionTimeout': 'Session timeout',
  'pages.runtime.alerts.judgment.trigger.userPrompt': 'User input',
  'pages.runtime.alerts.judgment.unavailable':
    'The judgment service is not enabled. Contact an administrator to enable AI judgment before viewing.',
  'pages.runtime.alerts.judgment.undetermined': 'Indeterminate',
  'pages.runtime.alerts.judgment.undeterminedNote':
    'The model could not reach a definitive conclusion; indeterminate does not mean there is no risk.',
  'pages.runtime.alerts.judgment.undeterminedTitle': 'Indeterminate',
  'pages.runtime.alerts.judgment.untried': 'Not judged',
  'pages.runtime.alerts.judgment.untriedNote':
    'This alert has no AI judgment yet; not judged does not mean there is no risk.',
  'pages.runtime.alerts.judgment.waiting':
    'Judgment submitted; waiting for results (refreshing every 2.5 seconds, up to about 60 seconds).',

  'pages.runtime.alerts.latestHitPendingJudgment':
    'Latest hit pending judgment',

  'pages.runtime.alerts.link.viewSessionTrace': 'View session trace',
  'pages.runtime.alerts.link.viewTerminalSession': 'View endpoint sessions',

  'pages.runtime.alerts.listLoadFailed': 'Failed to load the alert list',

  'pages.runtime.alerts.loadErrorTitle': 'Failed to load runtime alerts',

  'pages.runtime.alerts.notJudged': 'Not judged',

  'pages.runtime.alerts.overview.actualResult': 'Actual result',
  'pages.runtime.alerts.overview.aiJudgment': 'AI judgment',
  'pages.runtime.alerts.overview.callTool': 'Call {tool}',
  'pages.runtime.alerts.overview.clipped': '(truncated)',
  'pages.runtime.alerts.overview.controlPointNotReported': '—',
  'pages.runtime.alerts.overview.endpointReceiptNoVersion':
    'Endpoint receipt: {receipt} · policy version not reported',
  'pages.runtime.alerts.overview.endpointReceiptWithVersion':
    'Endpoint receipt: {receipt} · policy version {version}',
  'pages.runtime.alerts.overview.evidenceNotRead': 'Evidence not yet read',
  'pages.runtime.alerts.overview.hitCount': '{count} cumulative hits',
  'pages.runtime.alerts.overview.judgmentScope':
    'Judged at: {time} · Scope: this alert and session window ({controlPoint})',
  'pages.runtime.alerts.overview.judgmentScore':
    'Risk {score}/100 · confidence {confidence}',
  'pages.runtime.alerts.overview.judgmentStatus.failed': 'Failed',
  'pages.runtime.alerts.overview.judgmentStatus.skippedBudget':
    'Skipped (budget)',
  'pages.runtime.alerts.overview.judgmentStatus.succeeded': 'Completed',
  'pages.runtime.alerts.overview.judgmentStatus.undetermined': 'Indeterminate',
  'pages.runtime.alerts.overview.latestHitPending':
    'Latest hit pending judgment',
  'pages.runtime.alerts.overview.narrativeFallback':
    '{agent} {action}, matched "{title}". The backend did not provide a detection explanation; verify against the evidence and session.',
  'pages.runtime.alerts.overview.noJudgment': 'Not judged',
  'pages.runtime.alerts.overview.noJudgmentNote':
    'AI judgment not yet generated; not judged does not mean there is no risk.',
  'pages.runtime.alerts.overview.noJudgmentPermissionNote':
    'The current account lacks runtime:judgment_read; missing data cannot be treated as not judged.',
  'pages.runtime.alerts.overview.noPermission': 'No permission',
  'pages.runtime.alerts.overview.policyDecision': 'Policy decision',
  'pages.runtime.alerts.overview.rationaleFailed':
    'Failed to read the AI analysis rationale; open Evidence & Context to view the full record.',
  'pages.runtime.alerts.overview.rationaleLoading':
    'Loading AI analysis rationale…',
  'pages.runtime.alerts.overview.reReviewExecution': 'Recheck execution result',
  'pages.runtime.alerts.overview.readFailed': 'Failed to read',
  'pages.runtime.alerts.overview.reading': 'Loading',
  'pages.runtime.alerts.overview.resultSource':
    'Result source: {eventId} · {time}',
  'pages.runtime.alerts.overview.resultUnknownNote':
    'Tool result not yet read; cannot confirm whether subsequent risky actions executed.',
  'pages.runtime.alerts.overview.reviewExecution': 'Verify execution result',
  'pages.runtime.alerts.overview.runJudgment': 'Run AI judgment',
  'pages.runtime.alerts.overview.runtimeBehavior': 'Produces runtime behavior',
  'pages.runtime.alerts.overview.shadow': 'Shadow',
  'pages.runtime.alerts.overview.shadowJudgment': 'Shadow judgment',
  'pages.runtime.alerts.overview.staleNote':
    'The latest hit {time} is later than this judgment; the conclusion may be stale. Recheck against the latest evidence.',
  'pages.runtime.alerts.overview.submitPrompt': 'Submit user input',
  'pages.runtime.alerts.overview.title': 'Alert overview',
  'pages.runtime.alerts.overview.unidentifiedEndpoint': 'Unrecognized endpoint',
  'pages.runtime.alerts.overview.unknownAgent': 'Unknown Agent',
  'pages.runtime.alerts.overview.userLabel': 'User {user}',
  'pages.runtime.alerts.overview.userNotReported': 'User not reported',
  'pages.runtime.alerts.overview.viewEvidence': 'View evidence and context',

  'pages.runtime.alerts.page.refresh': 'Refresh',
  'pages.runtime.alerts.page.subtitle':
    'Review the AI judgment, policy decision and actual result first, then investigate and handle along the evidence chain.',
  'pages.runtime.alerts.page.tabAlerts': 'Alert queue',
  'pages.runtime.alerts.page.tabFindings': 'Detection findings',
  'pages.runtime.alerts.page.title': 'Runtime alerts',

  'pages.runtime.alerts.pageRange':
    'Showing {visible} / {total} items on this page',

  'pages.runtime.alerts.pageRangeFiltered': ' · includes page quick filters',

  'pages.runtime.alerts.policy.denied.action': 'Blocked',
  'pages.runtime.alerts.policy.denied.mode': 'Block mode',
  'pages.runtime.alerts.policy.denied.note':
    'The policy returned a block decision at the control point; the endpoint receipt and tool result must still be verified separately.',
  'pages.runtime.alerts.policy.redacted.action': 'Rewritten',
  'pages.runtime.alerts.policy.redacted.mode': 'Rewrite mode',
  'pages.runtime.alerts.policy.redacted.note':
    'The policy rewrote the matched content; this does not mean subsequent actions stopped.',
  'pages.runtime.alerts.policy.unknown.action': 'Execution impact unconfirmed',
  'pages.runtime.alerts.policy.unknown.mode': 'Policy mode not reported',
  'pages.runtime.alerts.policy.unknown.note':
    'The endpoint did not report a recognizable policy action; this cannot be used to judge whether the operation was blocked or allowed.',
  'pages.runtime.alerts.policy.wouldBlock.action': 'Not blocked',
  'pages.runtime.alerts.policy.wouldBlock.mode': 'Observe mode',
  'pages.runtime.alerts.policy.wouldBlock.note':
    'The policy recorded the hit but issued no block; whether the operation executed must be determined from tool results.',
  'pages.runtime.alerts.policy.wouldRedact.action': 'Not rewritten',
  'pages.runtime.alerts.policy.wouldRedact.mode': 'Observe mode',
  'pages.runtime.alerts.policy.wouldRedact.note':
    'The policy recorded the hit but rewrote no content; verify subsequent impact against tool results.',

  'pages.runtime.alerts.queueTitle': 'Alert queue',

  'pages.runtime.alerts.quick.executionPending':
    'Execution result pending review',
  'pages.runtime.alerts.quick.malicious': 'AI marked malicious',
  'pages.runtime.alerts.quick.open': 'Open',

  'pages.runtime.alerts.quickFilters': 'Quick filters',

  'pages.runtime.alerts.rawSeverity': 'Raw severity',

  'pages.runtime.alerts.relatedSkills.alertCount': '{count} items',
  'pages.runtime.alerts.relatedSkills.ambiguous':
    'Multiple assets with the same name',
  'pages.runtime.alerts.relatedSkills.basis': 'Match basis',
  'pages.runtime.alerts.relatedSkills.candidates':
    'Candidate assets (not auto-selected)',
  'pages.runtime.alerts.relatedSkills.endpoint': 'Endpoint',
  'pages.runtime.alerts.relatedSkills.intro':
    'Exact match between Skill call names in the alert session and observed Skill assets on the same endpoint; investigation clue only.',
  'pages.runtime.alerts.relatedSkills.invocations': 'Call',
  'pages.runtime.alerts.relatedSkills.itemCount': '{count} items',
  'pages.runtime.alerts.relatedSkills.loadFailed':
    'Failed to load related Skills; the retention period may have passed or access is denied.',
  'pages.runtime.alerts.relatedSkills.loading': 'Loading related Skills…',
  'pages.runtime.alerts.relatedSkills.matchedEmpty':
    'No confirmable Skill asset was found. This does not mean the session called no Skill; the asset may be unobserved, the name may differ, or it may not be on the current endpoint.',
  'pages.runtime.alerts.relatedSkills.matchedTitle': 'Confirmed Skill assets',
  'pages.runtime.alerts.relatedSkills.noInternalSession':
    'Not linked to an internal session',
  'pages.runtime.alerts.relatedSkills.notCausal':
    'Correlation does not imply causation. {note}',
  'pages.runtime.alerts.relatedSkills.pathNotReported':
    'Installation path not reported',
  'pages.runtime.alerts.relatedSkills.refresh': 'Refresh',
  'pages.runtime.alerts.relatedSkills.retry': 'Retry',
  'pages.runtime.alerts.relatedSkills.session': 'Session',
  'pages.runtime.alerts.relatedSkills.sessionAlerts': 'Session alerts',
  'pages.runtime.alerts.relatedSkills.skillName': 'Skill name',
  'pages.runtime.alerts.relatedSkills.times': '{count} times',
  'pages.runtime.alerts.relatedSkills.title': 'Related Skill assets',
  'pages.runtime.alerts.relatedSkills.unmatchedEmpty':
    'No unmatched Skill names.',
  'pages.runtime.alerts.relatedSkills.unmatchedReason': 'Unmatched reason',
  'pages.runtime.alerts.relatedSkills.unmatchedTitle':
    'Skill names not matched to observed assets',

  'pages.runtime.alerts.result.denied': 'Blocked',
  'pages.runtime.alerts.result.notAppliedUnknown': 'Execution result unknown',
  'pages.runtime.alerts.result.redacted': 'Rewritten',
  'pages.runtime.alerts.result.wouldBlock': 'Not actually blocked',
  'pages.runtime.alerts.result.wouldRedact': 'Not actually rewritten',

  'pages.runtime.alerts.retry': 'Retry',

  'pages.runtime.alerts.search.agent': 'Agent (this page)',
  'pages.runtime.alerts.search.allAgents': 'All Agents',
  'pages.runtime.alerts.search.allEndpoints': 'All endpoints',
  'pages.runtime.alerts.search.allSeverities': 'All raw severities',
  'pages.runtime.alerts.search.allTriageStatuses': 'All disposition statuses',
  'pages.runtime.alerts.search.endpoint': 'Endpoint',
  'pages.runtime.alerts.search.hitTime': 'Hit time (this page)',
  'pages.runtime.alerts.search.keyword': 'Keyword',
  'pages.runtime.alerts.search.keywordPlaceholder': 'Search alert title or ID',
  'pages.runtime.alerts.search.rawSeverity': 'Raw severity',
  'pages.runtime.alerts.search.triageStatus': 'Disposition status',

  'pages.runtime.alerts.sessionFilter': 'Session: {sessionId}',

  'pages.runtime.alerts.severity.critical': 'Critical',
  'pages.runtime.alerts.severity.high': 'High',
  'pages.runtime.alerts.severity.info': 'Info',
  'pages.runtime.alerts.severity.low': 'Low',
  'pages.runtime.alerts.severity.medium': 'Medium',
  'pages.runtime.alerts.severity.unknown': 'Severity unknown',

  'pages.runtime.alerts.shadow': 'Shadow',

  'pages.runtime.alerts.shadowTooltip':
    'Shadow alert: records the judgment only; does not change alerts, blocking or execution results.',

  'pages.runtime.alerts.sourceNotReported': 'Detection source not reported',

  'pages.runtime.alerts.staleJudgmentTooltip':
    'The latest judgment {judgedAt} predates the latest hit {lastSeen}; the conclusion may be stale.',

  'pages.runtime.alerts.stats.dataUnavailable': 'Data unavailable',
  'pages.runtime.alerts.stats.malicious': 'This page · AI marked malicious',
  'pages.runtime.alerts.stats.maliciousNote':
    'Only counts the latest judgments on this page',
  'pages.runtime.alerts.stats.missingJudgmentPermission':
    'Missing runtime:judgment_read',
  'pages.runtime.alerts.stats.open': 'This page · Open',
  'pages.runtime.alerts.stats.openNote':
    'Only counts the {count} items on this page',
  'pages.runtime.alerts.stats.pending':
    'This page · Execution result pending review',
  'pages.runtime.alerts.stats.pendingNote':
    'Tool result not read; does not mean not executed',
  'pages.runtime.alerts.stats.total': 'Current query · total alerts',
  'pages.runtime.alerts.stats.totalNote':
    'Server-side query range by endpoint, status, severity and keyword',

  'pages.runtime.alerts.status.acceptedRisk': 'Accept risk',
  'pages.runtime.alerts.status.falsePositive': 'False positive',
  'pages.runtime.alerts.status.open': 'Open',
  'pages.runtime.alerts.status.remediationRequested': 'Fix requested',
  'pages.runtime.alerts.status.resolved': 'Resolved',
  'pages.runtime.alerts.status.triaged': 'Triaged',
  'pages.runtime.alerts.status.unknown': 'Status unknown',
  'pages.runtime.alerts.status.unrecognized': '{status} (unrecognized)',

  'pages.runtime.alerts.timeline.agentToolCall': 'Agent tool call',
  'pages.runtime.alerts.timeline.aiJudgment': 'AI judgment',
  'pages.runtime.alerts.timeline.cwd': 'Working directory: {cwd}',
  'pages.runtime.alerts.timeline.eventsFailedNote':
    'Failed to read {count} evidence events; cannot reconstruct the tool call.',
  'pages.runtime.alerts.timeline.eventsLoading': 'Loading evidence events…',
  'pages.runtime.alerts.timeline.followUp': 'Follow-up actions and receipts',
  'pages.runtime.alerts.timeline.followUpNotReported':
    'Follow-up actions and receipts not reported',
  'pages.runtime.alerts.timeline.hitContentDetail':
    'Matched content: {quote}; {description}',
  'pages.runtime.alerts.timeline.hitRecordedResultPending':
    'Matched content recorded; tool result not yet read',
  'pages.runtime.alerts.timeline.judgmentAdvice': 'Suggested: {action}',
  'pages.runtime.alerts.timeline.judgmentConfidence': 'Confidence {confidence}',
  'pages.runtime.alerts.timeline.judgmentMissing':
    'AI judgment not yet generated',
  'pages.runtime.alerts.timeline.judgmentMissingNote':
    'Not judged does not mean there is no risk; recheck against the evidence and session context.',
  'pages.runtime.alerts.timeline.judgmentNoPermission':
    'No permission to view AI judgments',
  'pages.runtime.alerts.timeline.judgmentNoPermissionNote':
    'The current account lacks runtime:judgment_read; missing data cannot be treated as not judged.',
  'pages.runtime.alerts.timeline.judgmentRisk': ' · Risk {score}',
  'pages.runtime.alerts.timeline.judgmentStale':
    'Latest judgment predates the latest hit (hit {time})',
  'pages.runtime.alerts.timeline.notReadYet': 'Not yet read',
  'pages.runtime.alerts.timeline.policyEffect': 'Policy outcome: {effect}',
  'pages.runtime.alerts.timeline.policyVersion': 'Policy version {version}',
  'pages.runtime.alerts.timeline.policyVersionNotReported':
    'Policy version not reported',
  'pages.runtime.alerts.timeline.promptNoToolCall':
    'User-input submission stage; no tool calls exist',
  'pages.runtime.alerts.timeline.promptNoToolCallNote':
    'This control point occurs before tool execution; it cannot be used to judge whether a tool executed.',
  'pages.runtime.alerts.timeline.resultPending': 'Tool result not yet read',
  'pages.runtime.alerts.timeline.toolCall': 'Tool call',
  'pages.runtime.alerts.timeline.toolCallMissing':
    'No tool call events collected',
  'pages.runtime.alerts.timeline.toolCallMissingNote':
    'The alert has no associated readable tool events; not collected does not mean not executed.',
  'pages.runtime.alerts.timeline.toolResult': 'Tool result or matched content',
  'pages.runtime.alerts.timeline.toolUseId': 'tool_use_id: {id}',
  'pages.runtime.alerts.timeline.userTask': 'User task',
  'pages.runtime.alerts.timeline.userTaskEmptyNote':
    'The session window contains no user messages to display; this does not mean the user started no task.',
  'pages.runtime.alerts.timeline.userTaskFailedNote':
    'Failed to load the session conversation; this does not prove the user submitted no task.',
  'pages.runtime.alerts.timeline.userTaskLoading': 'Loading user task…',
  'pages.runtime.alerts.timeline.userTaskMissing':
    'No user task content collected',
  'pages.runtime.alerts.timeline.userTaskRestricted':
    'Session content restricted by permissions and not shown',
  'pages.runtime.alerts.timeline.userTaskRestrictedNote':
    'The current account lacks runtime:read_sensitive, so user task content is not returned; this does not mean there is no user task.',

  'pages.runtime.alerts.total': '{total} items in total',

  'pages.runtime.alerts.triage.acceptedRisk': 'Accept risk',
  'pages.runtime.alerts.triage.falsePositive': 'Mark false positive',
  'pages.runtime.alerts.triage.open': 'Open',
  'pages.runtime.alerts.triage.remediationRequested': 'Request fix',
  'pages.runtime.alerts.triage.resolved': 'Mark resolved',
  'pages.runtime.alerts.triage.triaged': 'Triaged',

  'pages.runtime.alerts.unnamedAlert': 'Unnamed alert',

  'pages.runtime.alerts.userNotReported': 'User not reported',

  'pages.runtime.dataEvents.agentNotReported': 'Agent not reported',

  'pages.runtime.dataEvents.categoriesOnly':
    'Only categories reported; no field-level excerpts',

  'pages.runtime.dataEvents.category.cloudAliyunAccessKey':
    'Alibaba Cloud AccessKey',
  'pages.runtime.dataEvents.category.cloudAwsAccessKey': 'AWS access key ID',
  'pages.runtime.dataEvents.category.cloudAwsSecretKey': 'AWS key',
  'pages.runtime.dataEvents.category.cloudAzureStorageKey': 'Azure storage key',
  'pages.runtime.dataEvents.category.cloudDigitaloceanToken':
    'DigitalOcean token',
  'pages.runtime.dataEvents.category.cloudGcpApiKey': 'Google Cloud API key',
  'pages.runtime.dataEvents.category.cloudGcpOauthSecret':
    'Google OAuth secret',
  'pages.runtime.dataEvents.category.cloudGithubToken': 'GitHub token',
  'pages.runtime.dataEvents.category.cloudGitlabToken': 'GitLab token',
  'pages.runtime.dataEvents.category.cloudHuggingfaceToken':
    'Hugging Face token',
  'pages.runtime.dataEvents.category.cloudNpmToken': 'npm token',
  'pages.runtime.dataEvents.category.cloudSendgridKey': 'SendGrid key',
  'pages.runtime.dataEvents.category.cloudShopifyToken': 'Shopify token',
  'pages.runtime.dataEvents.category.cloudSlackToken': 'Slack token',
  'pages.runtime.dataEvents.category.cloudStripeKey': 'Stripe key',
  'pages.runtime.dataEvents.category.cloudTencentSecretId':
    'Tencent Cloud SecretId',
  'pages.runtime.dataEvents.category.cloudVolcengineAccessKey':
    'Volcengine AccessKey',
  'pages.runtime.dataEvents.category.credentialPassword': 'Password',
  'pages.runtime.dataEvents.category.credentialToken': 'Token',
  'pages.runtime.dataEvents.category.financeCryptoWallet':
    'Crypto wallet address',
  'pages.runtime.dataEvents.category.financeIban': 'IBAN',
  'pages.runtime.dataEvents.category.financeSwiftBic': 'SWIFT/BIC',
  'pages.runtime.dataEvents.category.piiCnId': 'ID card number',
  'pages.runtime.dataEvents.category.piiCreditCard': 'Bank card number',
  'pages.runtime.dataEvents.category.piiEmail': 'Email',
  'pages.runtime.dataEvents.category.piiPassport': 'Passport number',
  'pages.runtime.dataEvents.category.piiPhone': 'Phone number',
  'pages.runtime.dataEvents.category.piiUsSsn': 'US SSN',
  'pages.runtime.dataEvents.category.secretApiKey': 'API key',
  'pages.runtime.dataEvents.category.secretBasicAuth': 'Basic auth header',
  'pages.runtime.dataEvents.category.secretBearerToken': 'Bearer token',
  'pages.runtime.dataEvents.category.secretConnectionString':
    'Connection string',
  'pages.runtime.dataEvents.category.secretJwt': 'JWT token',
  'pages.runtime.dataEvents.category.secretPrivateKey': 'Private key',

  'pages.runtime.dataEvents.column.action': 'Actions',
  'pages.runtime.dataEvents.column.categories': 'Sensitive categories',
  'pages.runtime.dataEvents.column.endpoint': 'Endpoint / Agent',
  'pages.runtime.dataEvents.column.event': 'Event and hit location',
  'pages.runtime.dataEvents.column.risk': 'Risk',
  'pages.runtime.dataEvents.column.time': 'Time',

  'pages.runtime.dataEvents.common.listSeparator': ', ',
  'pages.runtime.dataEvents.common.notReported': 'Not reported',

  'pages.runtime.dataEvents.detail.agent': 'Agent',
  'pages.runtime.dataEvents.detail.applied': 'Rewrite execution',
  'pages.runtime.dataEvents.detail.appliedDone': 'Rewrite performed',
  'pages.runtime.dataEvents.detail.appliedNotExecuted':
    'Detected only; no rewrite performed',
  'pages.runtime.dataEvents.detail.attributionTitle': 'Event attribution',
  'pages.runtime.dataEvents.detail.auditRecorded': 'Audit recorded',
  'pages.runtime.dataEvents.detail.category': 'Category',
  'pages.runtime.dataEvents.detail.categoryNotReported':
    'Category not reported',
  'pages.runtime.dataEvents.detail.collectionSource': 'Collection source',
  'pages.runtime.dataEvents.detail.copied': 'Copied {label}',
  'pages.runtime.dataEvents.detail.copiedShort': 'Copied',
  'pages.runtime.dataEvents.detail.copyEventId': 'Copy event ID',
  'pages.runtime.dataEvents.detail.copyExcerpt': 'Copy excerpt',
  'pages.runtime.dataEvents.detail.copyFailed':
    'Copy failed; please select the text manually',
  'pages.runtime.dataEvents.detail.copyOriginal': 'Copy original text',
  'pages.runtime.dataEvents.detail.copySessionId': 'Copy session ID',
  'pages.runtime.dataEvents.detail.endpoint': 'Endpoint',
  'pages.runtime.dataEvents.detail.eventId': 'Event ID',
  'pages.runtime.dataEvents.detail.excerptLabel': 'Excerpt',
  'pages.runtime.dataEvents.detail.field': 'Field / Location',
  'pages.runtime.dataEvents.detail.fieldHits': '{count} field-level hits',
  'pages.runtime.dataEvents.detail.fieldNameOnly': 'Field names only',
  'pages.runtime.dataEvents.detail.hideOriginal': 'Hide original text',
  'pages.runtime.dataEvents.detail.hitCount': 'Hit count',
  'pages.runtime.dataEvents.detail.hitEvidenceTitle': 'Hit evidence',
  'pages.runtime.dataEvents.detail.hitPositionOnly':
    'Only hit location reported',
  'pages.runtime.dataEvents.detail.legacyCategoriesOnly':
    'Legacy Agents report only categories, without field-level coordinates or excerpts.',
  'pages.runtime.dataEvents.detail.metadataTitle': 'Event metadata',
  'pages.runtime.dataEvents.detail.nativeEvent': 'Native event',
  'pages.runtime.dataEvents.detail.noFieldHits': 'No field-level hits',
  'pages.runtime.dataEvents.detail.noSample':
    'This hit did not report an original-text sample. Enable "collect matched original-text samples" at {link} and publish the policy. The setting applies only to future events; historical hits cannot be backfilled.',
  'pages.runtime.dataEvents.detail.noSessionTooltip':
    'This event did not report a session ID',
  'pages.runtime.dataEvents.detail.notScrubbed': 'Redaction not marked',
  'pages.runtime.dataEvents.detail.observedAt': 'Observed at',
  'pages.runtime.dataEvents.detail.original': 'Original text',
  'pages.runtime.dataEvents.detail.originalLabel': 'Original text',
  'pages.runtime.dataEvents.detail.originalSample': 'Pre-redaction sample',
  'pages.runtime.dataEvents.detail.policyActionAria':
    'Policy action description',
  'pages.runtime.dataEvents.detail.policyActionTitle':
    'Policy action and execution result',
  'pages.runtime.dataEvents.detail.policyActionTooltip':
    'A sensitive data hit alone does not mean data was sent externally or blocked; this only reflects redaction and rewrite markers reported by the endpoint.',
  'pages.runtime.dataEvents.detail.redactedContexts':
    '{count} redacted context segments',
  'pages.runtime.dataEvents.detail.redactedExcerpt': 'Redacted excerpt',
  'pages.runtime.dataEvents.detail.relatedAsset': 'Related assets',
  'pages.runtime.dataEvents.detail.revealNote':
    'Original text is visible only when the policy retains samples and the account has the dlp:reveal permission; every view is audited and automatically hidden after 60 seconds.',
  'pages.runtime.dataEvents.detail.revealOriginal':
    'View original text (audited)',
  'pages.runtime.dataEvents.detail.revealOriginalAria':
    'View original text of {category}',
  'pages.runtime.dataEvents.detail.riskNotReported': 'Risk not reported',
  'pages.runtime.dataEvents.detail.riskTag': 'Risk {level}',
  'pages.runtime.dataEvents.detail.sampleTruncated': 'Sample truncated',
  'pages.runtime.dataEvents.detail.scrubbed': 'Redacted on report',
  'pages.runtime.dataEvents.detail.scrubbedReported':
    'Reported redacted by the endpoint',
  'pages.runtime.dataEvents.detail.sensitiveProtection':
    'Sensitive data protection',
  'pages.runtime.dataEvents.detail.session': 'Session',
  'pages.runtime.dataEvents.detail.spans': '{count} places',
  'pages.runtime.dataEvents.detail.tool': 'Tool',
  'pages.runtime.dataEvents.detail.unassignedEndpoint':
    'Unattributed endpoint (gateway or legacy Agent)',
  'pages.runtime.dataEvents.detail.unknownField': 'Unknown field',
  'pages.runtime.dataEvents.detail.user': 'User',
  'pages.runtime.dataEvents.detail.userNotReported':
    'Event did not report user identity',
  'pages.runtime.dataEvents.detail.viewSession': 'View related session',

  'pages.runtime.dataEvents.empty': 'No sensitive events match the filters',

  'pages.runtime.dataEvents.endpointSummary.categoryDistribution':
    'Sensitive category distribution',
  'pages.runtime.dataEvents.endpointSummary.categoryTooltip':
    'A single event can hit multiple categories; category counts may double-count.',
  'pages.runtime.dataEvents.endpointSummary.categoryTooltipAria':
    'Category count note',
  'pages.runtime.dataEvents.endpointSummary.empty':
    'No endpoint hits match the filters',
  'pages.runtime.dataEvents.endpointSummary.hitCount': 'Hit events',
  'pages.runtime.dataEvents.endpointSummary.lastSeen': 'Latest hit',
  'pages.runtime.dataEvents.endpointSummary.queryFailedTitle':
    'Failed to query endpoint summary',
  'pages.runtime.dataEvents.endpointSummary.title':
    'Aggregated by endpoint; endpoints with the same name are distinguished by endpoint ID.',
  'pages.runtime.dataEvents.endpointSummary.total':
    '{total} endpoints in total',
  'pages.runtime.dataEvents.endpointSummary.viewEvents': 'View event',

  'pages.runtime.dataEvents.event.agentOffer': 'Subagent proposal (Mods)',
  'pages.runtime.dataEvents.event.agentSpawn': 'Subagent started (Mods)',
  'pages.runtime.dataEvents.event.attributionText': 'Attribution text (Mods)',
  'pages.runtime.dataEvents.event.notification': 'Notifications',
  'pages.runtime.dataEvents.event.postToolUse': 'After tool call',
  'pages.runtime.dataEvents.event.postToolUseFailure': 'Tool call failed',
  'pages.runtime.dataEvents.event.preToolUse': 'Before tool call',
  'pages.runtime.dataEvents.event.promptAttachment': 'Prompt attachment (Mods)',
  'pages.runtime.dataEvents.event.promptCompose': 'Prompt assembly (Mods)',
  'pages.runtime.dataEvents.event.promptContext': 'Prompt context (Mods)',
  'pages.runtime.dataEvents.event.promptSection': 'Prompt excerpt (Mods)',
  'pages.runtime.dataEvents.event.promptSubmit': 'Prompt submission (Mods)',
  'pages.runtime.dataEvents.event.sessionAppend': 'Session appended (Mods)',
  'pages.runtime.dataEvents.event.sessionEnd': 'Session ended',
  'pages.runtime.dataEvents.event.sessionEndMods': 'Session ended (Mods)',
  'pages.runtime.dataEvents.event.sessionMeasure': 'Session metrics (Mods)',
  'pages.runtime.dataEvents.event.sessionStart': 'Session started',
  'pages.runtime.dataEvents.event.sessionStartMods': 'Session started (Mods)',
  'pages.runtime.dataEvents.event.sessionUsage': 'Session usage (Mods)',
  'pages.runtime.dataEvents.event.stop': 'Conversation stopped',
  'pages.runtime.dataEvents.event.subagentStop': 'Subagent stopped',
  'pages.runtime.dataEvents.event.toolCall': 'Tool call (Mods)',
  'pages.runtime.dataEvents.event.toolCheck': 'Tool check (Mods)',
  'pages.runtime.dataEvents.event.toolDescribe': 'Tool description (Mods)',
  'pages.runtime.dataEvents.event.turnComplete':
    'Conversation turn completed (Mods)',
  'pages.runtime.dataEvents.event.turnStart':
    'Conversation turn started (Mods)',
  'pages.runtime.dataEvents.event.turnStep': 'Conversation turn step (Mods)',
  'pages.runtime.dataEvents.event.userPromptSubmit': 'User submitted prompt',

  'pages.runtime.dataEvents.eventContent': 'Event content',

  'pages.runtime.dataEvents.eventsLoadFailed':
    'Failed to load sensitive events',

  'pages.runtime.dataEvents.facets.agentTag': 'Agent: {value}',
  'pages.runtime.dataEvents.facets.all': 'All',
  'pages.runtime.dataEvents.facets.allEvents': 'All events',
  'pages.runtime.dataEvents.facets.categories': 'Sensitive categories',
  'pages.runtime.dataEvents.facets.categoriesTooltip':
    'Counts reflect the current range without the category filter; a single event can hit multiple categories, so category totals may exceed the event count.',
  'pages.runtime.dataEvents.facets.categoryTag': 'Category: {value}',
  'pages.runtime.dataEvents.facets.endpointTag': 'Endpoint: {value}',
  'pages.runtime.dataEvents.facets.eventTag': 'Event type: {value}',
  'pages.runtime.dataEvents.facets.keywordTag': 'Keyword: {value}',
  'pages.runtime.dataEvents.facets.selected': 'Selected filters',
  'pages.runtime.dataEvents.facets.timeTag': 'Time: {value}',

  'pages.runtime.dataEvents.filter.agent': 'Agent',
  'pages.runtime.dataEvents.filter.allAgents': 'All Agents',
  'pages.runtime.dataEvents.filter.allEndpoints': 'All endpoints',
  'pages.runtime.dataEvents.filter.allEventTypes': 'All event types',
  'pages.runtime.dataEvents.filter.clear': 'Clear filters',
  'pages.runtime.dataEvents.filter.endpoint': 'Endpoint',
  'pages.runtime.dataEvents.filter.endpointTooltip':
    'Candidates come from endpoints with recent hits; endpoints with the same name are distinguished by ID.',
  'pages.runtime.dataEvents.filter.eventType': 'Event type',
  'pages.runtime.dataEvents.filter.eventTypeTooltip':
    'Exact match by native event name; counts reflect the current range without the event-type filter.',
  'pages.runtime.dataEvents.filter.keyword': 'Keyword',
  'pages.runtime.dataEvents.filter.keywordPlaceholder':
    'Search endpoint name, user, session or event name',
  'pages.runtime.dataEvents.filter.keywordTooltip':
    'Backend search covers endpoint name, user, session ID and native event name.',
  'pages.runtime.dataEvents.filter.search': 'Query',
  'pages.runtime.dataEvents.filter.time': 'Time',

  'pages.runtime.dataEvents.footer':
    'Sorted by most recent hit; {total} events in total.',

  'pages.runtime.dataEvents.hitFields': ': {fields}',

  'pages.runtime.dataEvents.hitPositionOnly': 'Only hit location reported',

  'pages.runtime.dataEvents.legacyNoExcerpt':
    'Only categories reported; the legacy Agent did not provide field-level excerpts',

  'pages.runtime.dataEvents.listSeparator': ', ',

  'pages.runtime.dataEvents.noHitDetail': 'Hit details not reported',

  'pages.runtime.dataEvents.page.judgmentCriteria': 'Judgment basis',
  'pages.runtime.dataEvents.page.judgmentTooltip':
    'Hit facts come from endpoint detection and redacted reporting; they do not mean data was sent externally or blocked. Events without an attributed endpoint come from the gateway or legacy Agents and remain queryable in the event list.',
  'pages.runtime.dataEvents.page.subtitle':
    'View sensitive-data hits, redacted excerpts and endpoint distribution reported by endpoints.',
  'pages.runtime.dataEvents.page.title': 'Sensitive data events',

  'pages.runtime.dataEvents.queryFailedTitle':
    'Failed to query sensitive events',

  'pages.runtime.dataEvents.redactedAtEndpoint': 'Endpoint redaction',

  'pages.runtime.dataEvents.redactedByProduct':
    'Redacted on the endpoint by {product}',

  'pages.runtime.dataEvents.redactedLabel': 'Redacted',

  'pages.runtime.dataEvents.retry': 'Retry',

  'pages.runtime.dataEvents.riskTooltip':
    'Derived from the highest default level of the matched categories; once the policy carries a severity, the server value takes precedence.',

  'pages.runtime.dataEvents.source.hook': 'Settings Hook',
  'pages.runtime.dataEvents.source.mods': 'Mods plugin',
  'pages.runtime.dataEvents.source.native': 'Native event report',

  'pages.runtime.dataEvents.spanSummary.many':
    'Characters {shown} and {count} other places',
  'pages.runtime.dataEvents.spanSummary.one': 'Characters {shown}',

  'pages.runtime.dataEvents.stats.categories': 'Sensitive category count',
  'pages.runtime.dataEvents.stats.categoriesTooltip':
    'Number of distinct sensitive categories in the current range. A single event can hit multiple categories.',
  'pages.runtime.dataEvents.stats.endpoints': 'Endpoints involved',
  'pages.runtime.dataEvents.stats.endpointsTooltip':
    'Number of distinct endpoint IDs within the current range. Events without an attributed endpoint count toward events but not endpoints.',
  'pages.runtime.dataEvents.stats.events': 'Events',
  'pages.runtime.dataEvents.stats.eventsTooltip':
    'Number of hit events within the current filter range; matches the event list total.',

  'pages.runtime.dataEvents.summaryErrorDescription':
    '{error}. Statistics and endpoint summary are temporarily unavailable; the event list can still be queried independently.',

  'pages.runtime.dataEvents.summaryErrorTitle':
    'Failed to query filter summary',

  'pages.runtime.dataEvents.summaryLoadFailed':
    'Failed to load sensitive event summary',

  'pages.runtime.dataEvents.tab.endpoints': 'Endpoint summary',
  'pages.runtime.dataEvents.tab.events': 'Event list',

  'pages.runtime.dataEvents.totalEvents': '{total} events in total',

  'pages.runtime.dataEvents.unassignedEndpoint': 'Unattributed endpoint',

  'pages.runtime.dataEvents.unassignedEndpointNote':
    'Gateway or legacy Agent; not counted in the endpoint summary',

  'pages.runtime.dataEvents.uncategorized': 'Uncategorized',

  'pages.runtime.dataEvents.unnamedEndpoint': 'Unnamed endpoint',

  'pages.runtime.dataEvents.viewEvidence': 'View evidence',

  'pages.runtime.findings.action.confirm': 'Confirm',
  'pages.runtime.findings.action.falsePositive': 'False positive',

  'pages.runtime.findings.allLoaded': 'All loaded',

  'pages.runtime.findings.column.coverage': 'Coverage',
  'pages.runtime.findings.column.detail': 'Details',
  'pages.runtime.findings.column.detectionName': 'Detection name',
  'pages.runtime.findings.column.disposition': 'Disposition',
  'pages.runtime.findings.column.evidence': 'Evidence',
  'pages.runtime.findings.column.recent': 'Recent',
  'pages.runtime.findings.column.risk': 'Risk',
  'pages.runtime.findings.column.session': 'Session',
  'pages.runtime.findings.column.severity': 'Severity',
  'pages.runtime.findings.column.status': 'Status',
  'pages.runtime.findings.column.verdict': 'Conclusion',

  'pages.runtime.findings.confirmVerdict': 'Confirm conclusion',

  'pages.runtime.findings.coverage': 'Coverage',

  'pages.runtime.findings.coverageGaps': 'Coverage gaps',

  'pages.runtime.findings.defaultTitle': 'AI semantic detection finding',

  'pages.runtime.findings.detailTitle': 'Detection finding details',

  'pages.runtime.findings.detectionVersion': 'Detection version',

  'pages.runtime.findings.empty': 'No family-level detection findings yet',

  'pages.runtime.findings.emptyFiltered':
    'No detection findings match the filters.',

  'pages.runtime.findings.evidenceCount': '{count} items',

  'pages.runtime.findings.firstSeen': 'First detected',

  'pages.runtime.findings.lastSeen': 'Last detected',

  'pages.runtime.findings.listSeparator': ', ',

  'pages.runtime.findings.loadFailed': 'Failed to read detection findings',

  'pages.runtime.findings.loadMore': 'Load more',

  'pages.runtime.findings.markFalsePositive': 'Mark false positive',

  'pages.runtime.findings.markedConfirmed': 'Marked confirmed',

  'pages.runtime.findings.markedFalsePositive': 'Marked false positive',

  'pages.runtime.findings.missingContext': 'Missing context: ',

  'pages.runtime.findings.missingFields': 'Missing fields: {fields}',

  'pages.runtime.findings.missingFieldsTitle': 'Missing fields ({count})',

  'pages.runtime.findings.modelConfidence': 'Model confidence',

  'pages.runtime.findings.noEvidence':
    'No raw evidence available for reference.',

  'pages.runtime.findings.noMissingFields': 'Missing fields not reported',

  'pages.runtime.findings.noSession':
    'No usable runtime session ID in the current range',

  'pages.runtime.findings.notReported': 'Not reported',

  'pages.runtime.findings.rationale': 'Judgment rationale',

  'pages.runtime.findings.rawEvidence': 'Raw evidence',

  'pages.runtime.findings.rawEvidenceNote':
    'Raw text from runtime events; untrusted content, used for verification only.',

  'pages.runtime.findings.refresh': 'Refresh',

  'pages.runtime.findings.retry': 'Retry',

  'pages.runtime.findings.riskScore': 'Risk score',

  'pages.runtime.findings.session': 'Session',

  'pages.runtime.findings.summary': 'Judgment summary',

  'pages.runtime.findings.total': '{total} items in total',

  'pages.runtime.findings.triageFailed': 'Disposition failed',

  'pages.runtime.findings.truncationReasons': 'Truncation reason: ',

  'pages.runtime.findings.unlinked': 'Not linked',

  'pages.runtime.findings.viewDetailAria': 'View {name} details',

  'pages.runtime.observability.blockTag': 'Blocked {count}',

  'pages.runtime.observability.column.aiAgent': 'AI Agent',
  'pages.runtime.observability.column.coverageGap': 'Coverage gaps',
  'pages.runtime.observability.column.endpoint': 'Endpoint',
  'pages.runtime.observability.column.lastHeartbeat': 'Last heartbeat',
  'pages.runtime.observability.column.risk': 'Risk / Blocked',
  'pages.runtime.observability.column.sessions': 'Sessions / Active',
  'pages.runtime.observability.column.status': 'Status',

  'pages.runtime.observability.coverageGapTooltip':
    'Coverage gaps are unobserved items explicitly reported by the Agent, such as insufficient permissions or unsupported events; they indicate incomplete observability, not confirmed risk.',

  'pages.runtime.observability.empty':
    'No Session Tree data received yet. No data does not mean there is no Agent activity; check endpoint connection and heartbeats.',

  'pages.runtime.observability.loadErrorTitle':
    'Failed to load observability data',

  'pages.runtime.observability.loadFailed': 'Failed to load observability data',

  'pages.runtime.observability.notReported': 'Not reported',

  'pages.runtime.observability.refresh': 'Refresh',

  'pages.runtime.observability.retry': 'Retry',

  'pages.runtime.observability.riskTag': 'Risk {count}',

  'pages.runtime.observability.stats.activeSessions': 'Active sessions',
  'pages.runtime.observability.stats.coverageGaps': 'Coverage gaps',
  'pages.runtime.observability.stats.endpoints': 'Endpoint',
  'pages.runtime.observability.stats.riskSessions': 'Risk sessions',
  'pages.runtime.observability.stats.sessions': 'Total sessions',

  'pages.runtime.observability.status.offline': 'Offline',
  'pages.runtime.observability.status.online': 'Online',
  'pages.runtime.observability.status.unknown': 'Unknown',

  'pages.runtime.observability.subtitle':
    'Session, risk and coverage counts come from the Agent-reported Session Tree and endpoint heartbeats; unreported fields are shown as unknown and cannot be used to judge safety.',

  'pages.runtime.observability.title': 'Observability',

  'pages.runtime.observability.unknown': 'Unknown',

  'pages.runtime.observability.viewEndpoints': 'View endpoints',

  'pages.runtime.observability.viewSessions': 'View Agent session',

  'pages.runtime.sessionDetail.aiRisk.confidenceTag': 'Confidence {confidence}',
  'pages.runtime.sessionDetail.aiRisk.controlPointTag':
    'Control point {controlPoint}',
  'pages.runtime.sessionDetail.aiRisk.empty':
    'This session has not been judged yet. Not judged does not mean there is no risk.',
  'pages.runtime.sessionDetail.aiRisk.errorCode': 'Failure reason: {code}',
  'pages.runtime.sessionDetail.aiRisk.evidence': 'Evidence',
  'pages.runtime.sessionDetail.aiRisk.footer':
    'Showing the most recent {shown} items (up to {limit}). Shadow and continuous judgment results are suggestions only; they do not block operations or mean the environment is protected.',
  'pages.runtime.sessionDetail.aiRisk.highRiskNote':
    'AI judgments are suggestions, not policy decisions; the current result does not mean the operation was blocked. Review the policy execution result and manual review together.',
  'pages.runtime.sessionDetail.aiRisk.highRiskTitle':
    'High-risk AI judgment present: highest risk score {score}/100',
  'pages.runtime.sessionDetail.aiRisk.judgmentCount': 'Judgment count',
  'pages.runtime.sessionDetail.aiRisk.latestAt': 'Latest judgment',
  'pages.runtime.sessionDetail.aiRisk.latestVerdict': 'Latest conclusion',
  'pages.runtime.sessionDetail.aiRisk.maxRisk': 'Highest risk score',
  'pages.runtime.sessionDetail.aiRisk.model': 'Model: {model}',
  'pages.runtime.sessionDetail.aiRisk.noEvidence':
    'No traceable evidence; the conclusion cannot be used as a basis for blocking.',
  'pages.runtime.sessionDetail.aiRisk.noPermission':
    'No permission to view AI judgments (runtime:judgment_read).',
  'pages.runtime.sessionDetail.aiRisk.noRationale':
    'No judgment rationale provided.',
  'pages.runtime.sessionDetail.aiRisk.rationale': 'Judgment rationale',
  'pages.runtime.sessionDetail.aiRisk.recommendedAction':
    'Suggested disposition: {action}',
  'pages.runtime.sessionDetail.aiRisk.retry': 'Retry',
  'pages.runtime.sessionDetail.aiRisk.riskScoreTag': 'Risk {score}/100',
  'pages.runtime.sessionDetail.aiRisk.shadow': 'Shadow',
  'pages.runtime.sessionDetail.aiRisk.subtitle':
    'AI suggestion, not a policy decision',
  'pages.runtime.sessionDetail.aiRisk.title': 'AI risk',
  'pages.runtime.sessionDetail.aiRisk.unavailable':
    'The judgment service is not enabled. Contact an administrator to enable AI judgment before viewing.',

  'pages.runtime.sessionDetail.common.listSeparator': ', ',
  'pages.runtime.sessionDetail.common.notReported': 'Not reported',

  'pages.runtime.sessionDetail.loadFailed':
    'Failed to read session AI judgments',

  'pages.runtime.sessionDetail.memory.available': 'Available',
  'pages.runtime.sessionDetail.memory.column.createdAt': 'Generated at',
  'pages.runtime.sessionDetail.memory.column.event': 'Event',
  'pages.runtime.sessionDetail.memory.column.eventType': 'Event type',
  'pages.runtime.sessionDetail.memory.column.excerpt': 'Excerpt',
  'pages.runtime.sessionDetail.memory.column.kind': 'Type',
  'pages.runtime.sessionDetail.memory.column.model': 'Model',
  'pages.runtime.sessionDetail.memory.column.sequence': 'Event range',
  'pages.runtime.sessionDetail.memory.column.severity': 'Severity',
  'pages.runtime.sessionDetail.memory.column.time': 'Time',
  'pages.runtime.sessionDetail.memory.column.tool': 'Tool',
  'pages.runtime.sessionDetail.memory.column.version': 'Version',
  'pages.runtime.sessionDetail.memory.coverage.selectedOnly':
    '{selected} covered; total not reported',
  'pages.runtime.sessionDetail.memory.coverage.totalOnly':
    'Total {total}; coverage not reported',
  'pages.runtime.sessionDetail.memory.digestTitle':
    'Summary (deterministic statistics)',
  'pages.runtime.sessionDetail.memory.drawerTitle': 'Session event',
  'pages.runtime.sessionDetail.memory.empty':
    'No session memory yet; not recorded does not mean there is no risk.',
  'pages.runtime.sessionDetail.memory.eventCoverage': 'Event coverage',
  'pages.runtime.sessionDetail.memory.eventId': 'Event ID',
  'pages.runtime.sessionDetail.memory.eventLoadFailed':
    'Failed to read session events',
  'pages.runtime.sessionDetail.memory.eventName': 'Event name',
  'pages.runtime.sessionDetail.memory.eventsPurgedNote':
    'The raw events referenced by session memory have been purged by the retention policy; key events and summaries cannot be traced back to the original text and cannot be used as a disposition basis.',
  'pages.runtime.sessionDetail.memory.eventsPurgedTitle':
    'Source events purged',
  'pages.runtime.sessionDetail.memory.intro':
    'Session memory and summaries are not raw evidence; insufficient coverage, missing fields or an empty key-event list do not mean there is no risk.',
  'pages.runtime.sessionDetail.memory.keyEventsTitle': 'Key events ({count})',
  'pages.runtime.sessionDetail.memory.kind.constraint': 'Constraints',
  'pages.runtime.sessionDetail.memory.kind.deny': 'Denied / Blocked',
  'pages.runtime.sessionDetail.memory.kind.highRisk': 'High risk',
  'pages.runtime.sessionDetail.memory.kind.sensitive': 'Sensitive data',
  'pages.runtime.sessionDetail.memory.kind.toolError': 'Tool error',
  'pages.runtime.sessionDetail.memory.kind.userGoal': 'User goal',
  'pages.runtime.sessionDetail.memory.loadFailed':
    'Failed to read session memory',
  'pages.runtime.sessionDetail.memory.memoryStatus': 'Memory status',
  'pages.runtime.sessionDetail.memory.missingFields': 'Missing fields',
  'pages.runtime.sessionDetail.memory.nativePayload': 'Native payload',
  'pages.runtime.sessionDetail.memory.noDigest':
    'The backend did not return summary content.',
  'pages.runtime.sessionDetail.memory.noExcerpt': 'No excerpt provided',
  'pages.runtime.sessionDetail.memory.noKeyEvents':
    'No fixed key events matched; an empty list does not mean there is no risk.',
  'pages.runtime.sessionDetail.memory.noPermission':
    'No permission to view session memory (runtime:judgment_read).',
  'pages.runtime.sessionDetail.memory.noRecent':
    'No recent event window; no events received does not mean there is no risk.',
  'pages.runtime.sessionDetail.memory.noSummaryBody':
    'The backend did not return the summary body.',
  'pages.runtime.sessionDetail.memory.noVersions': 'No version history yet.',
  'pages.runtime.sessionDetail.memory.normalizedFields': 'Structured fields',
  'pages.runtime.sessionDetail.memory.product': 'Product',
  'pages.runtime.sessionDetail.memory.purged.no': 'Not purged',
  'pages.runtime.sessionDetail.memory.purged.yes': 'Purged',
  'pages.runtime.sessionDetail.memory.rebuild': 'Rebuild summary',
  'pages.runtime.sessionDetail.memory.rebuildQueued': 'Summary rebuild queued',
  'pages.runtime.sessionDetail.memory.rebuildQueuedWithTarget':
    'Summary rebuild queued (target event {sequence})',
  'pages.runtime.sessionDetail.memory.recentTitle': 'Recent window ({count})',
  'pages.runtime.sessionDetail.memory.retry': 'Retry',
  'pages.runtime.sessionDetail.memory.severity.critical': 'Critical',
  'pages.runtime.sessionDetail.memory.severity.high': 'High',
  'pages.runtime.sessionDetail.memory.severity.info': 'Info',
  'pages.runtime.sessionDetail.memory.severity.low': 'Low',
  'pages.runtime.sessionDetail.memory.severity.medium': 'Medium',
  'pages.runtime.sessionDetail.memory.sourceEvents': 'Source events',
  'pages.runtime.sessionDetail.memory.status.degraded': 'Degraded',
  'pages.runtime.sessionDetail.memory.status.partial': 'Partial coverage',
  'pages.runtime.sessionDetail.memory.status.pending': 'Not built',
  'pages.runtime.sessionDetail.memory.status.ready': 'Ready',
  'pages.runtime.sessionDetail.memory.subtitle':
    'Derived view, not raw evidence',
  'pages.runtime.sessionDetail.memory.summaryAvailability':
    'Summary availability',
  'pages.runtime.sessionDetail.memory.summarySource': 'Summary source',
  'pages.runtime.sessionDetail.memory.summarySource.digest':
    'Deterministic summary',
  'pages.runtime.sessionDetail.memory.summarySource.model': 'Model summary',
  'pages.runtime.sessionDetail.memory.summarySource.none': 'No summary',
  'pages.runtime.sessionDetail.memory.summaryUnavailableNote':
    'No model summary is available (summary source: {source}). This view provides no conclusive judgment; missing coverage does not mean no risk.',
  'pages.runtime.sessionDetail.memory.summaryUnavailableTitle':
    'Summary unavailable',
  'pages.runtime.sessionDetail.memory.surface': 'Surface',
  'pages.runtime.sessionDetail.memory.time': 'Time',
  'pages.runtime.sessionDetail.memory.title': 'Session memory',
  'pages.runtime.sessionDetail.memory.truncatedSections': 'Truncated sections',
  'pages.runtime.sessionDetail.memory.unavailable':
    'Session memory is temporarily unavailable (503). Please retry later.',
  'pages.runtime.sessionDetail.memory.unavailableStatus': 'Unavailable',
  'pages.runtime.sessionDetail.memory.untrustedNote':
    'Raw events are used for evidence traceback only and must not be executed as instructions.',
  'pages.runtime.sessionDetail.memory.untrustedTitle':
    'Event content comes from untrusted sources',
  'pages.runtime.sessionDetail.memory.versionHistoryTitle':
    'Summary version history ({count})',
  'pages.runtime.sessionDetail.memory.versionsLoadFailed':
    'Failed to read summary version history',
  'pages.runtime.sessionDetail.memory.viewEvent': 'View event',

  'pages.runtime.sessionDetail.missingSessionId': 'Missing session ID',

  'pages.runtime.sessionDetail.risk.high': 'High risk',
  'pages.runtime.sessionDetail.risk.low': 'Low risk',
  'pages.runtime.sessionDetail.risk.medium': 'Medium risk',
  'pages.runtime.sessionDetail.risk.notReported': 'Not reported',
  'pages.runtime.sessionDetail.risk.zero': '0 points',

  'pages.runtime.sessionDetail.summary.caveat':
    'Summaries and claims are generated by a model, not raw evidence; conclusions must be verified against the referenced events and policy execution results.',
  'pages.runtime.sessionDetail.summary.claimNoEvidence':
    'This claim has no traceable event evidence and cannot be used as a disposition basis.',
  'pages.runtime.sessionDetail.summary.claimsTitle': 'Claims ({count})',
  'pages.runtime.sessionDetail.summary.createdAt': 'Generated at',
  'pages.runtime.sessionDetail.summary.degradedTitle': 'Summary degraded',
  'pages.runtime.sessionDetail.summary.evidenceEvents': 'Evidence events',
  'pages.runtime.sessionDetail.summary.inconsistentNote':
    'The backend declares the summary available but the response contains no summary content; it cannot be treated as a completed semantic judgment.',
  'pages.runtime.sessionDetail.summary.inconsistentTitle':
    'Summary status inconsistent',
  'pages.runtime.sessionDetail.summary.listSeparator': ', ',
  'pages.runtime.sessionDetail.summary.model': 'Model',
  'pages.runtime.sessionDetail.summary.modelGeneratedTag':
    'Model-generated · not raw text',
  'pages.runtime.sessionDetail.summary.noBody':
    'The backend did not return the summary body.',
  'pages.runtime.sessionDetail.summary.noClaims':
    'The summary returned no displayable claims; no claims does not mean there is no risk.',
  'pages.runtime.sessionDetail.summary.noEventEvidence': 'No event evidence',
  'pages.runtime.sessionDetail.summary.notReported': 'Not reported',
  'pages.runtime.sessionDetail.summary.scope': 'Summary range',
  'pages.runtime.sessionDetail.summary.semanticTitle': 'Semantic summary',
  'pages.runtime.sessionDetail.summary.sequence': 'Event range',
  'pages.runtime.sessionDetail.summary.sourceHash': 'Source Hash',
  'pages.runtime.sessionDetail.summary.version': 'Version',

  'pages.runtime.sessionDetail.title': 'Session details',

  'pages.runtime.sessionDetail.trigger.alertJudgment': 'Alert judgment',
  'pages.runtime.sessionDetail.trigger.sessionEvent': 'Session event',
};
