export default {
  'component.sessionTrace.labels.action.alert': 'Alert',
  'component.sessionTrace.labels.action.allow': 'Allow',
  'component.sessionTrace.labels.action.block': 'Block',
  'component.sessionTrace.labels.action.detected': 'Detect only',
  'component.sessionTrace.labels.action.notApplied': 'Not applied',
  'component.sessionTrace.labels.action.observe': 'Observe',
  'component.sessionTrace.labels.action.redact': 'Redact',
  'component.sessionTrace.labels.action.wouldBlock': 'Would block',
  'component.sessionTrace.labels.action.wouldRedact': 'Would redact',
  'component.sessionTrace.labels.capability.disabled': 'Disabled',
  'component.sessionTrace.labels.capability.enabled': 'Enabled',
  'component.sessionTrace.labels.capability.failed': 'Failed',
  'component.sessionTrace.labels.capability.pendingReview': 'Pending review',
  'component.sessionTrace.labels.capability.permissionDenied':
    'Permission denied',
  'component.sessionTrace.labels.capability.staticOnly': 'Static only',
  'component.sessionTrace.labels.capability.supported': 'Supported',
  'component.sessionTrace.labels.capability.unknown': 'Unknown',
  'component.sessionTrace.labels.capability.unsupported': 'Unsupported',
  'component.sessionTrace.labels.kind.event': 'Event',
  'component.sessionTrace.labels.kind.policy': 'Policy',
  'component.sessionTrace.labels.kind.session': 'Session',
  'component.sessionTrace.labels.kind.subagent': 'Subagent',
  'component.sessionTrace.labels.kind.tool': 'Tool',
  'component.sessionTrace.labels.kind.turn': 'Turn',
  'component.sessionTrace.labels.kind.unknown': 'Unknown',
  'component.sessionTrace.labels.pairing.exact': 'Exact pairing',
  'component.sessionTrace.labels.pairing.inferred': 'Inferred pairing',
  'component.sessionTrace.labels.pairing.none': 'Unpaired',
  'component.sessionTrace.labels.role.decision': 'Policy decision',
  'component.sessionTrace.labels.role.point': 'Observation point',
  'component.sessionTrace.labels.role.sessionEnd': 'Session end',
  'component.sessionTrace.labels.role.sessionStart': 'Session start',
  'component.sessionTrace.labels.role.subagentEnd': 'Subagent end',
  'component.sessionTrace.labels.role.subagentStart': 'Subagent start',
  'component.sessionTrace.labels.role.toolEnd': 'Tool end',
  'component.sessionTrace.labels.role.toolStart': 'Tool start',
  'component.sessionTrace.labels.role.turnEnd': 'Turn end',
  'component.sessionTrace.labels.role.turnStart': 'Turn start',
  'component.sessionTrace.labels.status.blocked': 'Blocked',
  'component.sessionTrace.labels.status.ended': 'Ended',
  'component.sessionTrace.labels.status.error': 'Failed',
  'component.sessionTrace.labels.status.incomplete': 'Incomplete',
  'component.sessionTrace.labels.status.interrupted': 'Interrupted',
  'component.sessionTrace.labels.status.ok': 'Completed',
  'component.sessionTrace.labels.status.observed': 'Observed',
  'component.sessionTrace.labels.status.pending': 'Pending receipt',
  'component.sessionTrace.labels.status.running': 'Active',
  'component.sessionTrace.labels.surface.cli': 'CLI',
  'component.sessionTrace.labels.surface.desktop': 'Desktop',
  'component.sessionTrace.labels.surface.hook': 'Hook',
  'component.sessionTrace.labels.surface.ide': 'IDE',
  'component.sessionTrace.labels.surface.plugin': 'Plugin',
  'component.sessionTrace.labels.unknown': 'Unknown',
  'component.sessionTrace.buildGraph.unnamedEvent': '(Unnamed event)',
  'component.sessionTrace.canvas.aggregateTools':
    'Aggregate tool calls with the same name',
  'component.sessionTrace.canvas.collapsedTools':
    ' · {count} tool nodes aggregated',
  'component.sessionTrace.canvas.emptyDescription':
    'No events in this session can form nodes yet. Switch to Events or Coverage to check collection.',
  'component.sessionTrace.canvas.emptyTitle': 'No session trace to display',
  'component.sessionTrace.canvas.focus': 'Execution graph level',
  'component.sessionTrace.canvas.focusFromConversation':
    'Node located from conversation',
  'component.sessionTrace.canvas.fullChainOption':
    'Full chain · {spans} intervals · {points} point events',
  'component.sessionTrace.canvas.largeGraphNote':
    'The full chain has {count} nodes, ordered by parent-child hierarchy and time. Scroll or zoom to inspect; selecting a Turn above only focuses the view.',
  'component.sessionTrace.canvas.listSeparator': ', ',
  'component.sessionTrace.canvas.pointsUsedBySpans':
    'All events in this session form execution intervals (such as Pre/Post tool pairing); there are no separate point events. Zero point events does not mean no events occurred.',
  'component.sessionTrace.canvas.showPointEvents': 'Show raw point events',
  'component.sessionTrace.canvas.summaryFull':
    'Full chain: {spans} intervals · {points} point events',
  'component.sessionTrace.canvas.summaryTurn':
    'Current Turn: {spans} intervals · {points} point events',
  'component.sessionTrace.canvas.turnOption':
    '{label} · {time} · {spans} intervals',
  'component.sessionTrace.canvas.unknown.line':
    '{reason}: {total} events · {names}{more}',
  'component.sessionTrace.canvas.unknown.moreKinds':
    ' and {count} more event kinds',
  'component.sessionTrace.canvas.unknown.otherFamily':
    'Non-primary event family (the session has multiple integration families; the main graph renders only the primary family chain)',
  'component.sessionTrace.canvas.unknown.unmapped':
    'The current adapter does not declare this event',
  'component.sessionTrace.canvas.unknown.unplaced':
    'The event time falls outside all execution intervals',
  'component.sessionTrace.canvas.unknownFooter':
    'Raw records are available on the Events tab; exclusion from the main graph does not mean the event did not occur.',
  'component.sessionTrace.canvas.unknownTitle':
    '{count} events not included in the main graph',
  'component.sessionTrace.conversation.coverage.assistantText':
    'Assistant response',
  'component.sessionTrace.conversation.coverage.prompt': 'User input',
  'component.sessionTrace.conversation.coverage.toolIo': 'Tool call',
  'component.sessionTrace.conversation.coverageState.notObserved':
    'Not collected',
  'component.sessionTrace.conversation.coverageState.observed': 'Collected',
  'component.sessionTrace.conversation.coverageState.partial':
    'Partially collected',
  'component.sessionTrace.conversation.coverageState.permissionDenied':
    'No permission',
  'component.sessionTrace.conversation.coverageState.redacted': 'Redacted',
  'component.sessionTrace.conversation.coverageState.truncated': 'Truncated',
  'component.sessionTrace.conversation.coverageState.unavailable':
    'Unavailable',
  'component.sessionTrace.conversation.policy': 'Policy',
  'component.sessionTrace.conversation.systemEvent': 'System event',
  'component.sessionTrace.conversation.textState.notObserved': 'Not collected',
  'component.sessionTrace.conversation.textState.permissionDenied':
    'Hidden by permission',
  'component.sessionTrace.conversation.textState.redacted': 'Redacted',
  'component.sessionTrace.conversation.textState.truncated': 'Truncated',
  'component.sessionTrace.conversation.toolStatus.error': 'Failed',
  'component.sessionTrace.conversation.toolStatus.inferred': 'Inferred pairing',
  'component.sessionTrace.conversation.toolStatus.ok': 'Succeeded',
  'component.sessionTrace.conversationItem.assistant': 'Assistant',
  'component.sessionTrace.conversationItem.collapse': 'Collapse',
  'component.sessionTrace.conversationItem.copied': 'Copied',
  'component.sessionTrace.conversationItem.copyMarkdown': 'Copy Markdown',
  'component.sessionTrace.conversationItem.duration': 'Duration',
  'component.sessionTrace.conversationItem.emptyText': 'No content to display.',
  'component.sessionTrace.conversationItem.expand': 'Show full text',
  'component.sessionTrace.conversationItem.inputSummary': 'Input summary',
  'component.sessionTrace.conversationItem.jumpToGraph':
    'Jump to execution graph',
  'component.sessionTrace.conversationItem.loadRawFailed':
    'Failed to load raw event',
  'component.sessionTrace.conversationItem.moreEvents':
    '{count} more related events; view them on the Events tab.',
  'component.sessionTrace.conversationItem.notObserved': 'Not collected',
  'component.sessionTrace.conversationItem.notObservedDescription':
    'This item has no content to display; not collected does not mean it did not occur.',
  'component.sessionTrace.conversationItem.notReported': 'Not reported',
  'component.sessionTrace.conversationItem.outputSummary': 'Output summary',
  'component.sessionTrace.conversationItem.permissionDenied':
    'Hidden by permission',
  'component.sessionTrace.conversationItem.permissionHintMiddle':
    ' to request the ',
  'component.sessionTrace.conversationItem.permissionHintPrefix':
    'Hidden by permission. Go to ',
  'component.sessionTrace.conversationItem.permissionHintSuffix':
    ' permission.',
  'component.sessionTrace.conversationItem.policyJudgment': 'Policy judgment',
  'component.sessionTrace.conversationItem.rawEventWithId':
    'Raw event {eventId}',
  'component.sessionTrace.conversationItem.rawEvents': 'Raw event',
  'component.sessionTrace.conversationItem.roleManagement': 'Role management',
  'component.sessionTrace.conversationItem.systemEvent': 'System event',
  'component.sessionTrace.conversationItem.tool': 'Tool',
  'component.sessionTrace.conversationItem.toolCall': 'Tool call',
  'component.sessionTrace.conversationItem.toolPermissionDenied':
    'Tool input/output hidden by permission',
  'component.sessionTrace.conversationItem.user': 'User',
  'component.sessionTrace.conversationView.coverageLabel': 'Coverage: ',
  'component.sessionTrace.conversationView.coverageUnknown':
    'Coverage state not reported',
  'component.sessionTrace.conversationView.emptyDescription':
    'Events may not have arrived yet, or the current window has no projectable messages; not collected does not mean it did not occur.',
  'component.sessionTrace.conversationView.emptyPermissionDescription':
    'The current role lacks the runtime:read_sensitive permission; request it in role management and reopen the session.',
  'component.sessionTrace.conversationView.emptyPermissionTitle':
    'Conversation content hidden by permission',
  'component.sessionTrace.conversationView.emptyTitle':
    'No displayable conversation collected yet',
  'component.sessionTrace.conversationView.emptyUnavailableDescription':
    'This product may not declare message roles, or user input has not been collected yet; check the Coverage, Timeline, and Events tabs.',
  'component.sessionTrace.conversationView.emptyUnavailableTitle':
    'This product does not collect conversation content',
  'component.sessionTrace.conversationView.errorDescription':
    'The execution graph, timeline, and events tabs remain available for investigation.',
  'component.sessionTrace.conversationView.errorTitle':
    'Conversation failed to load: {detail}',
  'component.sessionTrace.conversationView.incompleteDescription':
    'Conversation coverage includes partial collection or truncation; missing parts do not mean "did not occur". Check the timeline, events, and coverage tabs.',
  'component.sessionTrace.conversationView.incompleteTitle':
    'Results may be incomplete',
  'component.sessionTrace.conversationView.loadFailed':
    'Failed to load conversation',
  'component.sessionTrace.conversationView.loadMore': 'Load more',
  'component.sessionTrace.conversationView.loadMoreFailed':
    'Failed to load more conversation',
  'component.sessionTrace.conversationView.loadingMore':
    'Loading more conversation…',
  'component.sessionTrace.conversationView.noMore': 'No more conversation',
  'component.sessionTrace.conversationView.permissionMissingPrefix':
    'The current role lacks ',
  'component.sessionTrace.conversationView.permissionMissingSuffix':
    ', so user/assistant content cannot be viewed. Request permission in role management and reopen the session.',
  'component.sessionTrace.conversationView.permissionTitle':
    'Some content hidden by permission',
  'component.sessionTrace.coverage.capabilityNotReported':
    'Endpoint did not report this event capability',
  'component.sessionTrace.coverage.capabilityTitle':
    'Endpoint capabilities and trust',
  'component.sessionTrace.coverage.column.action': 'Action',
  'component.sessionTrace.coverage.column.capability': 'Capability',
  'component.sessionTrace.coverage.column.event': 'Event',
  'component.sessionTrace.coverage.column.node': 'Node',
  'component.sessionTrace.coverage.column.observedCount': 'Observations',
  'component.sessionTrace.coverage.column.reason': 'Reason',
  'component.sessionTrace.coverage.column.role': 'Role',
  'component.sessionTrace.coverage.column.state': 'State',
  'component.sessionTrace.coverage.column.version': 'Version',
  'component.sessionTrace.coverage.intro':
    'Coverage comes from "Profile declaration × endpoint capability × actual observation". Capabilities without a state are shown as Unknown.',
  'component.sessionTrace.coverage.noCapabilities':
    'The endpoint did not report a capability snapshot for this product.',
  'component.sessionTrace.coverage.noProfiles':
    'This product does not declare a Trace Profile yet, so the capability and coverage matrix cannot be generated. Events remain available on the Timeline / Events tabs.',
  'component.sessionTrace.coverage.zeroUnobserved': '0 (not observed)',
  'component.sessionTrace.detailDrawer.close': 'Close',
  'component.sessionTrace.detailDrawer.duration': 'Duration',
  'component.sessionTrace.detailDrawer.end': 'End',
  'component.sessionTrace.detailDrawer.fidelity': 'Fidelity',
  'component.sessionTrace.detailDrawer.kind': 'Node type',
  'component.sessionTrace.detailDrawer.loadRaw': 'Load raw event',
  'component.sessionTrace.detailDrawer.loadRawFailed':
    'Failed to load raw event',
  'component.sessionTrace.detailDrawer.members': 'Aggregated members',
  'component.sessionTrace.detailDrawer.nativeEvent': 'Native event',
  'component.sessionTrace.detailDrawer.nodeDetail': 'Node details',
  'component.sessionTrace.detailDrawer.pairingConfidence': 'Pairing confidence',
  'component.sessionTrace.detailDrawer.product': 'Product',
  'component.sessionTrace.detailDrawer.rawEventBody': 'Raw event body',
  'component.sessionTrace.detailDrawer.start': 'Start',
  'component.sessionTrace.detailDrawer.status': 'Status',
  'component.sessionTrace.detailDrawer.statusObserved': 'Observed',
  'component.sessionTrace.detailDrawer.structuredAttributes':
    'Structured attributes',
  'component.sessionTrace.nodes.eventCount': '{count} events',
  'component.sessionTrace.nodes.promptNotLoaded': 'User input not loaded',
  'component.sessionTrace.nodes.promptNotObserved': '—',
  'component.sessionTrace.nodes.promptPermissionDenied':
    'No permission to view',
  'component.sessionTrace.nodes.spanCount': '{count} intervals',
  'component.sessionTrace.observability.backToTerminal':
    'Back to terminal session',
  'component.sessionTrace.observability.missing':
    'Session does not exist or access is denied',
  'component.sessionTrace.observability.refresh': 'Refresh',
  'component.sessionTrace.observability.refreshFailed':
    'Refresh failed; showing the last successful result',
  'component.sessionTrace.observability.relatedAlerts':
    'Related alerts {count}',
  'component.sessionTrace.observability.session': 'Session',
  'component.sessionTrace.timeline.empty':
    'No runtime events received for this session yet; an empty list does not mean it passed security checks.',
  'component.sessionTrace.timeline.family.lifecycle': 'Lifecycle',
  'component.sessionTrace.timeline.family.other': 'Other',
  'component.sessionTrace.timeline.family.policy': 'Policy',
  'component.sessionTrace.timeline.family.prompt': 'Prompt',
  'component.sessionTrace.timeline.family.tool': 'Tool',
  'component.sessionTrace.timeline.fields': 'Fields',
  'component.sessionTrace.timeline.pageSummary':
    '{count} events · Page {page}/{pageCount}',
  'component.sessionTrace.timeline.policyDecision': 'Policy decision',
  'component.sessionTrace.view.loadConversationFailed':
    'Failed to load conversation',
  'component.sessionTrace.waterfall.allRanges': 'All intervals · {count}',
  'component.sessionTrace.waterfall.empty':
    'This product has not generated execution intervals yet; view raw events in the timeline.',
  'component.sessionTrace.waterfall.emptyTurn':
    'This Turn has no intervals to display',
  'component.sessionTrace.waterfall.focusedByTurn': ' · Focused by Turn',
  'component.sessionTrace.waterfall.range': 'Waterfall range',
  'component.sessionTrace.waterfall.turnRange': '{label} · {count} intervals',
  'component.sessionTrace.waterfall.visibleRanges':
    'Showing {visible} / {total} intervals',
  'component.sessionTrace.workspace.column.event': 'Event',
  'component.sessionTrace.workspace.column.nativeToolId': 'Native tool ID',
  'component.sessionTrace.workspace.column.normalizedFields':
    'Structured fields',
  'component.sessionTrace.workspace.column.product': 'Product',
  'component.sessionTrace.workspace.column.surface': 'Surface',
  'component.sessionTrace.workspace.column.time': 'Time',
  'component.sessionTrace.workspace.field.hookInstall': 'Hook installation',
  'component.sessionTrace.workspace.field.hookTrust': 'Hook trust',
  'component.sessionTrace.workspace.field.lastActivity': 'Last activity',
  'component.sessionTrace.workspace.field.osUser': 'OS user',
  'component.sessionTrace.workspace.field.runCount': 'Runs',
  'component.sessionTrace.workspace.field.started': 'Start',
  'component.sessionTrace.workspace.field.status': 'Status',
  'component.sessionTrace.workspace.field.surface': 'Entry point',
  'component.sessionTrace.workspace.field.version': 'Version',
  'component.sessionTrace.workspace.field.workspace': 'Workspace',
  'component.sessionTrace.workspace.noPolicyDecisions':
    'This session has no policy judgments. Observe mode only records and does not change behavior.',
  'component.sessionTrace.workspace.noProfileDescription':
    'Axivow does not generate an execution graph for products without a Profile. View raw events on the Timeline / Events tabs; no execution graph does not mean no activity.',
  'component.sessionTrace.workspace.noProfileTitle':
    'This product has no session trace profile yet',
  'component.sessionTrace.workspace.notDeclared': 'Not declared',
  'component.sessionTrace.workspace.notReported': 'Not reported',
  'component.sessionTrace.workspace.notVerified':
    'Not verified on a real machine',
  'component.sessionTrace.workspace.policy.action': 'Action',
  'component.sessionTrace.workspace.policy.controlPoint': 'Control point',
  'component.sessionTrace.workspace.policy.executionStatus': 'Execution status',
  'component.sessionTrace.workspace.policy.reason': 'Reason',
  'component.sessionTrace.workspace.policy.rule': 'Rule',
  'component.sessionTrace.workspace.rawEventCount': '{count} raw events',
  'component.sessionTrace.workspace.sessionInfo': 'Session info',
  'component.sessionTrace.workspace.status.active': 'Active',
  'component.sessionTrace.workspace.status.ended': 'Ended',
  'component.sessionTrace.workspace.status.resumed': 'Resumed',
  'component.sessionTrace.workspace.tab.conversation': 'Conversation',
  'component.sessionTrace.workspace.tab.coverage': 'Coverage',
  'component.sessionTrace.workspace.tab.events': 'Events',
  'component.sessionTrace.workspace.tab.graph': 'Execution graph',
  'component.sessionTrace.workspace.tab.policies': 'Policies',
  'component.sessionTrace.workspace.tab.timeline': 'Timeline',
  'component.sessionTrace.workspace.tab.waterfall': 'Waterfall',
  'pages.runtime.sessions.adapters.capabilityNotReported':
    'Endpoint did not report this event capability',
  'pages.runtime.sessions.adapters.judgmentAdvice':
    'AI judgment recommendation; not necessarily executed.',
  'pages.runtime.sessions.adapters.judgmentConclusion':
    'AI judgment: {verdict} (risk score {score})',
  'pages.runtime.sessions.adapters.judgmentRule': 'AI judgment',
  'pages.runtime.sessions.adapters.shadowAdvice':
    'Shadow mode: recommendation recorded, nothing executed.',
  'pages.runtime.sessions.adapters.judgmentTitle': 'AI judgment · {verdict}',
  'pages.runtime.sessions.adapters.judgmentTitleFailed': 'AI judgment · Failed',
  'pages.runtime.sessions.adapters.judgmentTitleRiskGate':
    'AI judgment · Low-risk skipped',
  'pages.runtime.sessions.adapters.judgmentTitleBudget':
    'AI judgment · Budget skipped',
  'pages.runtime.sessions.adapters.unknown': 'Unknown',
  'pages.runtime.sessions.adapters.profileMissing':
    'This product does not declare a Trace Profile yet, so the coverage matrix cannot be generated.',
  'pages.runtime.sessions.adapters.title.agentReply': 'Agent reply',
  'pages.runtime.sessions.adapters.title.toolCall': 'Tool call',
  'pages.runtime.sessions.adapters.title.userInput': 'User input',
  'pages.runtime.sessions.adapters.verdict.benign': 'Benign',
  'pages.runtime.sessions.adapters.verdict.malicious': 'Malicious',
  'pages.runtime.sessions.adapters.verdict.suspicious': 'Suspicious',
  'pages.runtime.sessions.adapters.verdict.undetermined': 'Undetermined',
  'pages.runtime.sessions.bridge.conversationLoadFailed':
    'Conversation failed to load: {error}. Replay only includes events already loaded.',
  'pages.runtime.sessions.bridge.conversationTruncated':
    'Conversation events exceed the load limit; replay is incomplete. View more events in the session trace.',
  'pages.runtime.sessions.bridge.detailLoadFailed':
    'Failed to load session details: {error}',
  'pages.runtime.sessions.bridge.judgmentLoadFailed':
    'Failed to load AI judgment: {error}. "No judgment" does not mean no risk.',
  'pages.runtime.sessions.bridge.notReported': 'Not reported',
  'pages.runtime.sessions.browser.approx': 'Approximate',
  'pages.runtime.sessions.browser.clearFilters': 'Clear filters',
  'pages.runtime.sessions.browser.empty':
    'No sessions match the current filters',
  'pages.runtime.sessions.browser.export': 'Export',
  'pages.runtime.sessions.browser.exportUnavailable':
    'Session export will be available in a later release',
  'pages.runtime.sessions.browser.hits': 'Hits',
  'pages.runtime.sessions.browser.hitsApprox': 'Approx. hits',
  'pages.runtime.sessions.browser.jump': 'Go',
  'pages.runtime.sessions.browser.jumpSessionId': 'Jump to session ID',
  'pages.runtime.sessions.browser.listSummary':
    '{count} sessions · Page {current}/{total}',
  'pages.runtime.sessions.browser.listTitle': 'Session list',
  'pages.runtime.sessions.browser.loadingSessions': 'Loading sessions',
  'pages.runtime.sessions.browser.maxPages': 'Up to {max} pages',
  'pages.runtime.sessions.browser.newSessions': '{count} new sessions',
  'pages.runtime.sessions.browser.newSessionsUnavailable':
    'New session count unavailable: {error}',
  'pages.runtime.sessions.browser.pageOf': 'Page {current} / {total}',
  'pages.runtime.sessions.browser.rangeLabel': 'Time range',
  'pages.runtime.sessions.browser.refresh': 'Refresh',
  'pages.runtime.sessions.browser.refreshFailed':
    'Refresh failed; showing previous data: {error}',
  'pages.runtime.sessions.browser.retry': 'Retry',
  'pages.runtime.sessions.browser.subtitle':
    'Browse sessions by endpoint, user, agent product, and time; view conversations, session traces, and collection coverage.',
  'pages.runtime.sessions.browser.summaryRefreshFailed':
    'Summary refresh failed; showing the previous counts: {error}',
  'pages.runtime.sessions.browser.summaryUnavailable':
    'Summary counts unavailable: {error}',
  'pages.runtime.sessions.browser.title': 'Agent sessions',
  'pages.runtime.sessions.browser.totalApprox': 'About {count} total',
  'pages.runtime.sessions.browser.truncated':
    'Results exceed the browsable range; at most the first {max} pages are shown. Narrow the time range or add endpoint/product filters.',
  'pages.runtime.sessions.browser.view.sessions': 'Sessions',
  'pages.runtime.sessions.browser.view.terminals': 'Endpoints',
  'pages.runtime.sessions.browser.viewLabel': 'View',
  'pages.runtime.sessions.browser.widenRange': 'Widen time range',
  'pages.runtime.sessions.browser.workspaceEmpty':
    'Select a session on the left to view its conversation, session trace, and collection coverage',
  'pages.runtime.sessions.browser.workspaceLabel': 'Session workspace',
  'pages.runtime.sessions.coverage.agent': 'Agent',
  'pages.runtime.sessions.coverage.column.lastReport': 'Last reported',
  'pages.runtime.sessions.coverage.column.note': 'Note',
  'pages.runtime.sessions.coverage.column.rawEvents': 'Raw events',
  'pages.runtime.sessions.coverage.column.source': 'Source',
  'pages.runtime.sessions.coverage.column.state': 'Collection state',
  'pages.runtime.sessions.coverage.column.unrecognized': 'Unrecognized',
  'pages.runtime.sessions.coverage.eventCount': '{count} events',
  'pages.runtime.sessions.coverage.lastReport': 'Last report',
  'pages.runtime.sessions.coverage.notTriggered': 'Not triggered',
  'pages.runtime.sessions.coverage.notTriggeredNote':
    '{count} registered events did not occur in this session and are not counted as collection gaps.',
  'pages.runtime.sessions.coverage.rawEvents': 'Raw events',
  'pages.runtime.sessions.coverage.reported': 'Reported',
  'pages.runtime.sessions.coverage.reportedRatio':
    '{reported} / {total} reported',
  'pages.runtime.sessions.coverage.sources': 'Sources',
  'pages.runtime.sessions.coverage.terminal': 'Endpoint',
  'pages.runtime.sessions.coverage.totalSources': 'Total sources',
  'pages.runtime.sessions.coverage.unrecognized': 'Unrecognized events',
  'pages.runtime.sessions.coverage.unrecognizedStat': 'Unrecognized',
  'pages.runtime.sessions.detail.blockedTimes': '{count} blocks',
  'pages.runtime.sessions.detail.collectionAnomaly': 'Collection anomaly',
  'pages.runtime.sessions.detail.copyLink': 'Copy link',
  'pages.runtime.sessions.detail.eventCounts':
    '{count} events · {unknown} unrecognized',
  'pages.runtime.sessions.detail.highestRisk': 'Highest {level}',
  'pages.runtime.sessions.detail.lastReport': 'Last report',
  'pages.runtime.sessions.detail.rawEvents': 'Raw events',
  'pages.runtime.sessions.detail.riskBlocked': 'Risks / blocked',
  'pages.runtime.sessions.detail.sessionId': 'Session ID',
  'pages.runtime.sessions.detail.source': 'Source',
  'pages.runtime.sessions.detail.startedWithDuration':
    'Started {started} · {duration}',
  'pages.runtime.sessions.detail.summary': 'Session summary',
  'pages.runtime.sessions.detail.tab.coverage': 'Collection details',
  'pages.runtime.sessions.detail.tab.judgment': 'Security judgment',
  'pages.runtime.sessions.detail.tab.replay': 'Session replay',
  'pages.runtime.sessions.detail.tab.trace': 'Session trace',
  'pages.runtime.sessions.detail.terminalWithStatus': 'Endpoint{status}',
  'pages.runtime.sessions.detail.user': 'User {user}',
  'pages.runtime.sessions.detail.viewTerminal': 'View endpoint',
  'pages.runtime.sessions.evidence.callArgs': 'Call arguments',
  'pages.runtime.sessions.evidence.dispositionChain': 'Disposition chain',
  'pages.runtime.sessions.evidence.duration': 'Duration',
  'pages.runtime.sessions.evidence.end': 'End',
  'pages.runtime.sessions.evidence.eventId': 'Event ID / sequence',
  'pages.runtime.sessions.evidence.eventSource': 'Event source',
  'pages.runtime.sessions.evidence.executionReceipt':
    'Execution receipt · {receipt}',
  'pages.runtime.sessions.evidence.judgmentSummary': 'Judgment summary',
  'pages.runtime.sessions.evidence.kind': 'Evidence type',
  'pages.runtime.sessions.evidence.kind.event': 'Raw event',
  'pages.runtime.sessions.evidence.kind.item': 'Replay behavior node',
  'pages.runtime.sessions.evidence.kind.judgment': 'AI judgment',
  'pages.runtime.sessions.evidence.kind.node': 'Execution graph node · {kind}',
  'pages.runtime.sessions.evidence.kind.span': 'Execution interval · {kind}',
  'pages.runtime.sessions.evidence.masked': 'Masked',
  'pages.runtime.sessions.evidence.maskedByDefault': 'Masked by default',
  'pages.runtime.sessions.evidence.nativeEvent': 'Native event',
  'pages.runtime.sessions.evidence.noLinkedEvent':
    'This node has no linked raw event',
  'pages.runtime.sessions.evidence.noObservedEnd': 'End not observed',
  'pages.runtime.sessions.evidence.nodeAttributes': 'Node attributes',
  'pages.runtime.sessions.evidence.nodeStatus': 'Node status',
  'pages.runtime.sessions.evidence.nodeStatus.observed': 'Observed',
  'pages.runtime.sessions.evidence.observedAt': 'Observed at',
  'pages.runtime.sessions.evidence.pairing': 'Pairing confidence',
  'pages.runtime.sessions.evidence.raw': 'Original text',
  'pages.runtime.sessions.evidence.rawEvent': 'Raw event',
  'pages.runtime.sessions.evidence.rawNote':
    'Event {id} · Sensitive fields are toggled only in the local prototype; in production, access must follow permission and audit policies.',
  'pages.runtime.sessions.evidence.receipt.confirmed': 'Confirmed',
  'pages.runtime.sessions.evidence.receipt.notRequired': 'No receipt required',
  'pages.runtime.sessions.evidence.receipt.pending': 'Pending confirmation',
  'pages.runtime.sessions.evidence.recognized': 'Recognized',
  'pages.runtime.sessions.evidence.result': 'Execution result',
  'pages.runtime.sessions.evidence.resultValue': 'Return value',
  'pages.runtime.sessions.evidence.severity': 'Risk level',
  'pages.runtime.sessions.evidence.spanAttributes': 'Span attributes',
  'pages.runtime.sessions.evidence.spanStatus': 'Span status',
  'pages.runtime.sessions.evidence.start': 'Start',
  'pages.runtime.sessions.evidence.status.blocked': 'Blocked',
  'pages.runtime.sessions.evidence.status.error': 'Failed',
  'pages.runtime.sessions.evidence.status.ok': 'Completed',
  'pages.runtime.sessions.evidence.status.pending': 'Pending receipt',
  'pages.runtime.sessions.evidence.status.running': 'Running',
  'pages.runtime.sessions.evidence.systemDecision':
    'System decision · {action}',
  'pages.runtime.sessions.evidence.target': 'Target',
  'pages.runtime.sessions.evidence.title': 'Evidence details',
  'pages.runtime.sessions.evidence.title.event': 'Raw event · {name}',
  'pages.runtime.sessions.evidence.title.node': 'Execution node · {label}',
  'pages.runtime.sessions.evidence.title.span': 'Execution interval · {name}',
  'pages.runtime.sessions.evidence.unrecognized': 'Unrecognized',
  'pages.runtime.sessions.filters.endpointChip': 'Endpoint {id}',
  'pages.runtime.sessions.filters.order.oldest': 'Oldest activity',
  'pages.runtime.sessions.filters.order.recent': 'Recent activity',
  'pages.runtime.sessions.filters.orderLabel': 'Order',
  'pages.runtime.sessions.filters.productLabel': 'Agent product',
  'pages.runtime.sessions.filters.productPlaceholder': 'All agent products',
  'pages.runtime.sessions.filters.quick.active': 'Active',
  'pages.runtime.sessions.filters.quick.all': 'All',
  'pages.runtime.sessions.filters.quick.ended': 'Ended',
  'pages.runtime.sessions.filters.quick.gap': 'Has gaps',
  'pages.runtime.sessions.filters.quick.risk': 'Has risks',
  'pages.runtime.sessions.filters.searchLabel': 'Search sessions',
  'pages.runtime.sessions.filters.searchPlaceholder':
    'Search title, session ID, endpoint, or user',
  'pages.runtime.sessions.filters.userChip': 'User {user}',
  'pages.runtime.sessions.inspector.detectionTitle':
    'AI semantic detection findings',
  'pages.runtime.sessions.inspector.noNativeSessionId':
    'This session did not report a native session ID, so alerts cannot be linked.',
  'pages.runtime.sessions.inspector.permissionDescription':
    'Requires runtime:judgment_read. Without permission, nothing is rendered as empty or fabricated.',
  'pages.runtime.sessions.inspector.permissionTitle':
    'No permission to view judgments',
  'pages.runtime.sessions.inspector.relatedAlerts': 'View related alerts',
  'pages.runtime.sessions.inspector.tab.detection': 'Detection',
  'pages.runtime.sessions.inspector.tab.memory': 'Memory',
  'pages.runtime.sessions.inspector.tab.risk': 'Risk',
  'pages.runtime.sessions.judgment.empty':
    'This session has no security judgments',
  'pages.runtime.sessions.judgment.failed': 'Judgment failed',
  'pages.runtime.sessions.judgment.hasReceipt': 'Has execution receipt',
  'pages.runtime.sessions.judgment.jumpToReplay': 'Locate in replay',
  'pages.runtime.sessions.judgment.none': 'None',
  'pages.runtime.sessions.judgment.noAction': 'No action dispatched',
  'pages.runtime.sessions.judgment.notAnalyzed': 'Not analyzed',
  'pages.runtime.sessions.judgment.shadow': 'Shadow',
  'pages.runtime.sessions.judgment.shadowNoAction':
    'Shadow mode produces no execution action',
  'pages.runtime.sessions.judgment.shadowOnly': 'Shadow mode, not executed',
  'pages.runtime.sessions.judgment.receiptDetail': 'Receipt: {detail}',
  'pages.runtime.sessions.judgment.receiptMissing':
    'Execution receipt not reported',
  'pages.runtime.sessions.judgment.receiptPending':
    'Dispatched · Awaiting confirmation',
  'pages.runtime.sessions.judgment.referencedContext': 'Referenced context',
  'pages.runtime.sessions.judgment.relatedBehavior': 'Related behavior',
  'pages.runtime.sessions.judgment.suggestedAction': 'AI suggested action',
  'pages.runtime.sessions.judgment.suggestion': 'Recommend {action} · {rule}',
  'pages.runtime.sessions.judgment.unavailable':
    'Judgment unavailable; session security cannot be determined from it',
  'pages.runtime.sessions.judgment.viewEvidence': 'View evidence',
  'pages.runtime.sessions.list.blockedCount': 'Blocked {count}',
  'pages.runtime.sessions.list.duration': 'Duration',
  'pages.runtime.sessions.list.empty': 'No sessions match the current filters',
  'pages.runtime.sessions.list.gapCount': 'Gaps {count}',
  'pages.runtime.sessions.list.riskCount': 'Risks {count}',
  'pages.runtime.sessions.list.unknownUser': 'Unknown user',
  'pages.runtime.sessions.memoryCompact.available': 'Available',
  'pages.runtime.sessions.memoryCompact.empty': 'No session memory yet',
  'pages.runtime.sessions.memoryCompact.eventCoverage': 'Event coverage',
  'pages.runtime.sessions.memoryCompact.eventsPurged':
    'Source events were purged under the retention policy; the original content of key events cannot be retrieved.',
  'pages.runtime.sessions.memoryCompact.keyEvents': 'Key events',
  'pages.runtime.sessions.memoryCompact.loadFailed':
    'Failed to load session memory',
  'pages.runtime.sessions.memoryCompact.missingFields':
    '{count} fields missing',
  'pages.runtime.sessions.memoryCompact.noExtraMarks':
    'No additional coverage marks',
  'pages.runtime.sessions.memoryCompact.noKeyEvents':
    'No fixed key events matched; an empty list does not mean no risk.',
  'pages.runtime.sessions.memoryCompact.permissionDescription':
    'Requires runtime:judgment_read to view session memory.',
  'pages.runtime.sessions.memoryCompact.permissionTitle':
    'No permission to view judgments',
  'pages.runtime.sessions.memoryCompact.retry': 'Retry',
  'pages.runtime.sessions.memoryCompact.summary': 'Summary',
  'pages.runtime.sessions.memoryCompact.summaryUnavailableNote':
    'Summary unavailable · Source {source}. This means no summary is available; it does not mean there is no risk.',
  'pages.runtime.sessions.memoryCompact.title': 'Session memory',
  'pages.runtime.sessions.memoryCompact.truncatedSections':
    '{count} sections truncated',
  'pages.runtime.sessions.memoryCompact.unavailable': 'Unavailable',
  'pages.runtime.sessions.memoryCompact.ungraded': 'Ungraded',
  'pages.runtime.sessions.memoryCompact.viewFull': 'View full memory',
  'pages.runtime.sessions.model.countLarge': '{value}B',
  'pages.runtime.sessions.model.countMedium': '{value}M',
  'pages.runtime.sessions.model.countSmall': '{value}K',
  'pages.runtime.sessions.model.duration.hoursMinutes': '{hours}h {minutes}m',
  'pages.runtime.sessions.model.duration.milliseconds': '{value} ms',
  'pages.runtime.sessions.model.duration.minutes': '{minutes}m',
  'pages.runtime.sessions.model.duration.minutesSeconds':
    '{minutes}m {seconds}s',
  'pages.runtime.sessions.model.duration.seconds': '{value}s',
  'pages.runtime.sessions.model.duration.secondsOnly': '{seconds}s',
  'pages.runtime.sessions.model.group.active': 'Active',
  'pages.runtime.sessions.model.group.earlier': 'Earlier',
  'pages.runtime.sessions.model.group.today': 'Today',
  'pages.runtime.sessions.model.group.yesterday': 'Yesterday',
  'pages.runtime.sessions.model.noFidelity': 'No profile',
  'pages.runtime.sessions.model.sessionTitleFallback': 'Session {id}',
  'pages.runtime.sessions.model.status.active': 'Active',
  'pages.runtime.sessions.model.status.ended': 'Ended',
  'pages.runtime.sessions.model.status.resumed': 'Resumed',
  'pages.runtime.sessions.model.status.stale': 'Stale',
  'pages.runtime.sessions.model.status.unknown': 'Unknown',
  'pages.runtime.sessions.model.time.hoursAgo': '{hours}h ago',
  'pages.runtime.sessions.model.time.justNow': 'Just now',
  'pages.runtime.sessions.model.time.minutesAgo': '{minutes}m ago',
  'pages.runtime.sessions.model.time.yesterday': 'Yesterday {time}',
  'pages.runtime.sessions.model.trust.notRequired': 'Trust not required',
  'pages.runtime.sessions.model.trust.trusted': 'Trusted',
  'pages.runtime.sessions.model.trust.unknown': 'Unknown',
  'pages.runtime.sessions.model.trust.untrusted': 'Untrusted',
  'pages.runtime.sessions.model.unknownTerminal': 'Unknown endpoint',
  'pages.runtime.sessions.newSessions.missingSnapshotTime':
    'Session snapshot time is missing; new sessions cannot be counted.',
  'pages.runtime.sessions.overview.activityDescription':
    'Statistics come from built execution intervals and raw events; data not collected is shown as not reported rather than 0.',
  'pages.runtime.sessions.overview.activityTitle': 'Activity summary',
  'pages.runtime.sessions.overview.actualBlocked': 'Actually blocked',
  'pages.runtime.sessions.overview.agentProduct': 'Agent product',
  'pages.runtime.sessions.overview.conversationUnavailable':
    'Conversation not loaded or access denied; coverage fields cannot be confirmed.',
  'pages.runtime.sessions.overview.coverage.assistant': 'Assistant response',
  'pages.runtime.sessions.overview.coverage.fieldMissing':
    'Conversation response did not provide this field',
  'pages.runtime.sessions.overview.coverage.prompt': 'User input',
  'pages.runtime.sessions.overview.coverage.resultNotObserved':
    'When the result is not observed it can only be marked unobserved; success or failure cannot be inferred',
  'pages.runtime.sessions.overview.coverage.toolCall': 'Tool call',
  'pages.runtime.sessions.overview.coverage.toolResult': 'Tool result',
  'pages.runtime.sessions.overview.coverageButton': 'Collection coverage',
  'pages.runtime.sessions.overview.coverageDescription':
    'Coverage describes only collection capability and actual observations; it does not mean the session passed security checks. Unreported capabilities are treated as unknown.',
  'pages.runtime.sessions.overview.coverageGaps': 'Collection gaps',
  'pages.runtime.sessions.overview.coverageTitle': 'Coverage boundaries',
  'pages.runtime.sessions.overview.decisionCount':
    '{count} decisions (not necessarily executed)',
  'pages.runtime.sessions.overview.entryTitle': 'Related entries',
  'pages.runtime.sessions.overview.eventsEvidenceButton': 'Events and evidence',
  'pages.runtime.sessions.overview.fidelity': 'Fidelity',
  'pages.runtime.sessions.overview.hookInstall': 'Hook installation',
  'pages.runtime.sessions.overview.hookTrust': 'Hook trust',
  'pages.runtime.sessions.overview.noEvents':
    'No runtime events received yet; an empty list does not mean it passed security checks.',
  'pages.runtime.sessions.overview.noNativeSessionId':
    'This session did not report a native session ID, so alerts cannot be linked.',
  'pages.runtime.sessions.overview.noProfileDescription':
    'No execution graph or waterfall intervals will be generated; raw events, timeline, and event table remain available. No session trace does not mean no activity.',
  'pages.runtime.sessions.overview.noProfileTitle':
    'This product does not declare a Trace Profile',
  'pages.runtime.sessions.overview.notLinked': 'Not linked',
  'pages.runtime.sessions.overview.notReported': 'Not reported',
  'pages.runtime.sessions.overview.openTerminal': 'Open endpoint',
  'pages.runtime.sessions.overview.osUser': 'OS user',
  'pages.runtime.sessions.overview.pairingPolicy': 'Pairing policy',
  'pages.runtime.sessions.overview.policyDecisions': 'Policy decisions',
  'pages.runtime.sessions.overview.policyDecisionsButton': 'Policy decisions',
  'pages.runtime.sessions.overview.policyJudgment': 'Policy judgment',
  'pages.runtime.sessions.overview.profile': 'Profile',
  'pages.runtime.sessions.overview.profileTitle': 'Observability profile',
  'pages.runtime.sessions.overview.purpose': 'One-line purpose',
  'pages.runtime.sessions.overview.rawEvents': 'Raw events',
  'pages.runtime.sessions.overview.recentActivity': 'Recent activity',
  'pages.runtime.sessions.overview.relatedAlerts': 'Related alerts',
  'pages.runtime.sessions.overview.riskTitle': 'Risk summary',
  'pages.runtime.sessions.overview.runCount': 'Runs',
  'pages.runtime.sessions.overview.runtimeRisk': 'Runtime risks',
  'pages.runtime.sessions.overview.status': 'Status',
  'pages.runtime.sessions.overview.subagents': 'Subagents',
  'pages.runtime.sessions.overview.summaryTitle': 'Session summary',
  'pages.runtime.sessions.overview.surface': 'Surface',
  'pages.runtime.sessions.overview.terminal': 'Endpoint',
  'pages.runtime.sessions.overview.toolCalls': 'Tool calls',
  'pages.runtime.sessions.overview.turns': 'Turns',
  'pages.runtime.sessions.overview.undeclared': 'Not declared',
  'pages.runtime.sessions.overview.unrecognizedEvents': 'Unrecognized events',
  'pages.runtime.sessions.overview.verified': 'Verified on a real machine',
  'pages.runtime.sessions.overview.verifiedNo':
    'Not verified on a real machine',
  'pages.runtime.sessions.overview.verifiedYes': 'Verified',
  'pages.runtime.sessions.overview.viewConversation': 'View conversation',
  'pages.runtime.sessions.overview.viewCoverage': 'View coverage matrix',
  'pages.runtime.sessions.overview.viewEvents': 'View events',
  'pages.runtime.sessions.overview.viewGraph': 'View execution graph',
  'pages.runtime.sessions.overview.viewRiskContext': 'View risk context',
  'pages.runtime.sessions.overview.viewTimeline': 'View timeline',
  'pages.runtime.sessions.overview.workspace': 'Working directory',
  'pages.runtime.sessions.queryError.forbidden':
    'You do not have permission to view these sessions.',
  'pages.runtime.sessions.queryError.pageOutOfRange':
    'Page number is out of range; return to an available page or narrow the time range.',
  'pages.runtime.sessions.queryError.snapshotExpired':
    'The query snapshot expired; refresh and query again.',
  'pages.runtime.sessions.queryError.timeout':
    'Query timed out; narrow the time range or add filters.',
  'pages.runtime.sessions.queryError.tooBroad':
    'Query range is too broad; narrow the time range or add endpoint/product filters.',
  'pages.runtime.sessions.queryError.unauthenticated':
    'Your session has expired; sign in again.',
  'pages.runtime.sessions.queryError.unknown':
    'Session query failed; try again later.',
  'pages.runtime.sessions.range.1h': 'Last 1 hour',
  'pages.runtime.sessions.range.24h': 'Last 24 hours',
  'pages.runtime.sessions.range.30d': 'Last 30 days',
  'pages.runtime.sessions.range.7d': 'Last 7 days',
  'pages.runtime.sessions.replay.aiDetectedAnomaly': 'AI detected an anomaly',
  'pages.runtime.sessions.replay.aiDetectedRisk': 'AI detected risky behavior',
  'pages.runtime.sessions.replay.behaviorCount': '{count} behaviors',
  'pages.runtime.sessions.replay.blockPending':
    'Block dispatched · Awaiting confirmation',
  'pages.runtime.sessions.replay.blockSucceeded': 'Block succeeded',
  'pages.runtime.sessions.replay.blockedTimes': '{count} blocks',
  'pages.runtime.sessions.replay.clickForDetails':
    'Click to view parameters and raw event',
  'pages.runtime.sessions.replay.collectionNoteTitle':
    'Collection note: this is not a complete replay',
  'pages.runtime.sessions.replay.noTurns': 'No turns to replay',
  'pages.runtime.sessions.replay.referencedEvidence': 'Referenced evidence',
  'pages.runtime.sessions.replay.status.blocked': 'Blocked',
  'pages.runtime.sessions.replay.status.error': 'Failed',
  'pages.runtime.sessions.replay.status.ok': 'Completed',
  'pages.runtime.sessions.replay.status.pending': 'Pending receipt',
  'pages.runtime.sessions.replay.systemAction': 'System {action}',
  'pages.runtime.sessions.replay.telemetryGroup':
    'General telemetry events · {count}',
  'pages.runtime.sessions.replay.turn': 'Turn {index}',
  'pages.runtime.sessions.replay.viewCoverage': 'View collection details',
  'pages.runtime.sessions.riskCompact.actualBlocked': 'Actually blocked',
  'pages.runtime.sessions.riskCompact.aiJudgment': 'AI judgment',
  'pages.runtime.sessions.riskCompact.allPolicies': 'All policies',
  'pages.runtime.sessions.riskCompact.controlPointNotReported':
    'Control point not reported',
  'pages.runtime.sessions.riskCompact.coverageGaps': 'Coverage gaps',
  'pages.runtime.sessions.riskCompact.noJudgmentPermission':
    'No AI judgment permission (runtime:judgment_read)',
  'pages.runtime.sessions.riskCompact.noJudgments':
    'This session has no policy judgments.',
  'pages.runtime.sessions.riskCompact.policyJudgments': 'Policy judgments',
  'pages.runtime.sessions.riskCompact.recentJudgments':
    'Recent policy judgments',
  'pages.runtime.sessions.riskCompact.ruleNotReported': 'Rule not reported',
  'pages.runtime.sessions.riskCompact.runtimeRisk': 'Runtime risks',
  'pages.runtime.sessions.summary.active': 'Active',
  'pages.runtime.sessions.summary.approx': 'Approximate',
  'pages.runtime.sessions.summary.coverageGaps': 'Collection gaps',
  'pages.runtime.sessions.summary.onlineEndpoints': 'Online endpoints',
  'pages.runtime.sessions.summary.risky': 'Runtime policy hits',
  'pages.runtime.sessions.summary.total': 'Total sessions',
  'pages.runtime.sessions.terminalDetail.activeCount': '{count} active',
  'pages.runtime.sessions.terminalDetail.agentSessionCount':
    '{agents} agent instances · {sessions} sessions',
  'pages.runtime.sessions.terminalDetail.agentsAndSessions':
    'Agents and sessions',
  'pages.runtime.sessions.terminalDetail.backToList': 'Back to endpoint list',
  'pages.runtime.sessions.terminalDetail.blockedCount': 'Blocked {count}',
  'pages.runtime.sessions.terminalDetail.collapse': 'Collapse',
  'pages.runtime.sessions.terminalDetail.coverageGap': 'Collection gaps',
  'pages.runtime.sessions.terminalDetail.currentTerminal': 'Current endpoint',
  'pages.runtime.sessions.terminalDetail.emptyDescription':
    'An online endpoint only means the probe heartbeat is healthy; a session trace becomes available after session events are produced.',
  'pages.runtime.sessions.terminalDetail.emptyTitle':
    'No agent sessions observed on this endpoint yet',
  'pages.runtime.sessions.terminalDetail.lastSeen': 'Last online',
  'pages.runtime.sessions.terminalDetail.loadMore': 'Load more sessions',
  'pages.runtime.sessions.terminalDetail.loadMoreFailed':
    'Failed to load more sessions',
  'pages.runtime.sessions.terminalDetail.loadedProgress':
    'Loaded {loaded} / {total}',
  'pages.runtime.sessions.terminalDetail.noMatchingSessions':
    'No matching sessions',
  'pages.runtime.sessions.terminalDetail.noObservableSessions':
    'No sessions to observe; the endpoint is online but no agent session events have been collected.',
  'pages.runtime.sessions.terminalDetail.notReported': 'Not reported',
  'pages.runtime.sessions.terminalDetail.os': 'OS',
  'pages.runtime.sessions.terminalDetail.overview': 'Endpoint overview',
  'pages.runtime.sessions.terminalDetail.refresh': 'Refresh',
  'pages.runtime.sessions.terminalDetail.riskCount': '{count} risks',
  'pages.runtime.sessions.terminalDetail.runtimeRisk': 'Runtime risks',
  'pages.runtime.sessions.terminalDetail.searchPlaceholder':
    'Search product, instance, user, or session',
  'pages.runtime.sessions.terminalDetail.searchSessions': 'Search sessions',
  'pages.runtime.sessions.terminalDetail.selectSession':
    'Select a session on the left to view its session trace',
  'pages.runtime.sessions.terminalDetail.sessionCount':
    '{visible} / {total} sessions',
  'pages.runtime.sessions.terminalDetail.sessionCountShort': '{count} sessions',
  'pages.runtime.sessions.terminalDetail.sessionStatus': 'Session status',
  'pages.runtime.sessions.terminalDetail.sessions': 'Sessions',
  'pages.runtime.sessions.terminalDetail.sessionsWithActive':
    '{sessions} ({active} active)',
  'pages.runtime.sessions.terminalDetail.status.abnormal': 'Abnormal',
  'pages.runtime.sessions.terminalDetail.status.active': 'Active',
  'pages.runtime.sessions.terminalDetail.status.all': 'All states',
  'pages.runtime.sessions.terminalDetail.status.ended': 'Ended',
  'pages.runtime.sessions.terminalDetail.status.offline': 'Offline',
  'pages.runtime.sessions.terminalDetail.status.online': 'Online',
  'pages.runtime.sessions.terminalDetail.status.resumed':
    'Resumed (end not observed)',
  'pages.runtime.sessions.terminalDetail.switchTerminal': 'Switch endpoint',
  'pages.runtime.sessions.terminalDetail.terminalMissing':
    'Endpoint does not exist or access is denied',
  'pages.runtime.sessions.terminalDetail.terminalOption':
    '{hostname} · {count} sessions · {id}',
  'pages.runtime.sessions.terminalDetail.tooltip.active':
    'Active · End not observed',
  'pages.runtime.sessions.terminalDetail.tooltip.ended': 'Ended',
  'pages.runtime.sessions.terminalDetail.tooltip.resumed':
    'Resumed · End not observed',
  'pages.runtime.sessions.terminalDetail.unknownSurface': 'Unknown entry point',
  'pages.runtime.sessions.terminalDetail.userLabel': 'User {id}',
  'pages.runtime.sessions.terminals.aggregateUnavailable':
    'Session aggregation temporarily unavailable',
  'pages.runtime.sessions.terminals.aggregateUnavailableDescription':
    'Endpoint metadata remains available; session counts and risk/gap counts show as "—" and do not mean 0.',
  'pages.runtime.sessions.terminals.column.endpoint': 'Endpoint',
  'pages.runtime.sessions.terminals.column.lastSeen': 'Last activity',
  'pages.runtime.sessions.terminals.column.os': 'OS',
  'pages.runtime.sessions.terminals.column.products': 'Agent products',
  'pages.runtime.sessions.terminals.column.risk': 'Risks / gaps',
  'pages.runtime.sessions.terminals.column.sessions': 'Sessions',
  'pages.runtime.sessions.terminals.column.status': 'Status',
  'pages.runtime.sessions.terminals.fallbackName': 'Endpoint {id}',
  'pages.runtime.sessions.terminals.gapCount': 'Gaps {count}',
  'pages.runtime.sessions.terminals.loadFailed': 'Failed to load endpoint data',
  'pages.runtime.sessions.terminals.loadFailedDescription':
    'Unable to read endpoint metadata or session aggregation; try again later.',
  'pages.runtime.sessions.terminals.noSessions': 'No sessions',
  'pages.runtime.sessions.terminals.none': 'None',
  'pages.runtime.sessions.terminals.retry': 'Retry',
  'pages.runtime.sessions.terminals.riskCount': 'Risks {count}',
  'pages.runtime.sessions.terminals.sessionCount':
    '{active} active / {total} total',
  'pages.runtime.sessions.terminals.status.degraded': 'Abnormal',
  'pages.runtime.sessions.terminals.status.offline': 'Offline',
  'pages.runtime.sessions.terminals.status.online': 'Online',
  'pages.runtime.sessions.terminals.status.unknown': 'Unknown',
  'pages.runtime.sessions.terminals.total': '{total} endpoints',
  'pages.runtime.sessions.terminals.viewLabel': 'Endpoint view',
  'pages.runtime.sessions.traceView.column.event': 'Event',
  'pages.runtime.sessions.traceView.column.fields': 'Structured fields',
  'pages.runtime.sessions.traceView.column.observedAt': 'Observed at',
  'pages.runtime.sessions.traceView.column.sequence': 'Sequence',
  'pages.runtime.sessions.traceView.column.source': 'Source',
  'pages.runtime.sessions.traceView.events': 'Events',
  'pages.runtime.sessions.traceView.graph': 'Execution graph',
  'pages.runtime.sessions.traceView.recognized': 'Recognized',
  'pages.runtime.sessions.traceView.summary':
    '{spans} execution intervals · {events} raw events',
  'pages.runtime.sessions.traceView.unknownSuffix': ' · {count} unrecognized',
  'pages.runtime.sessions.traceView.unrecognized': 'Unrecognized',
  'pages.runtime.sessions.traceView.viewLabel': 'Session trace view',
  'pages.runtime.sessions.traceView.waterfall': 'Waterfall',
  'pages.runtime.sessions.types.range.1h': 'Last 1 hour',
  'pages.runtime.sessions.types.range.24h': 'Last 24 hours',
  'pages.runtime.sessions.types.range.30d': 'Last 30 days',
  'pages.runtime.sessions.types.range.7d': 'Last 7 days',
  'pages.runtime.sessions.utils.action.alert': 'Alert',
  'pages.runtime.sessions.utils.action.allow': 'Allow',
  'pages.runtime.sessions.utils.action.block': 'Block',
  'pages.runtime.sessions.utils.action.none': 'No disposition',
  'pages.runtime.sessions.utils.action.redact': 'Redact',
  'pages.runtime.sessions.utils.collection.notReported': 'Not reported',
  'pages.runtime.sessions.utils.collection.notReported.description':
    'No event from this source was received in this session.',
  'pages.runtime.sessions.utils.collection.notTriggered': 'Not triggered',
  'pages.runtime.sessions.utils.collection.notTriggered.description':
    'This event is registered but did not occur in this session; it is not a collection gap.',
  'pages.runtime.sessions.utils.collection.reported': 'Reported',
  'pages.runtime.sessions.utils.collection.reported.description':
    'Events from this source have been received.',
  'pages.runtime.sessions.utils.collection.unrecognized':
    'Received, not yet recognized',
  'pages.runtime.sessions.utils.collection.unrecognized.description':
    'Raw events received, but their semantics are not yet recognized by the event catalog.',
  'pages.runtime.sessions.utils.daysAgo': '{days}d ago',
  'pages.runtime.sessions.utils.hoursAgo': '{hours}h ago',
  'pages.runtime.sessions.utils.justNow': 'Just now',
  'pages.runtime.sessions.utils.mask.privateKey': ' [Private key redacted]',
  'pages.runtime.sessions.utils.mask.redacted': ' [Redacted]',
  'pages.runtime.sessions.utils.mask.truncated':
    ' {preview}… (truncated, {length} characters total)',
  'pages.runtime.sessions.utils.minutesAgo': '{minutes}m ago',
  'pages.runtime.sessions.utils.noObservedEnd': 'End not observed',
  'pages.runtime.sessions.utils.notReported': 'Not reported',
  'pages.runtime.sessions.utils.receipt.confirmed': 'Has execution receipt',
  'pages.runtime.sessions.utils.receipt.none': 'No disposition',
  'pages.runtime.sessions.utils.receipt.notRequired': 'No receipt required',
  'pages.runtime.sessions.utils.receipt.pending':
    'Dispatched · Pending receipt',
  'pages.runtime.sessions.utils.severity.high': 'High',
  'pages.runtime.sessions.utils.severity.low': 'Low',
  'pages.runtime.sessions.utils.severity.medium': 'Medium',
  'pages.runtime.sessions.utils.status.active': 'Active',
  'pages.runtime.sessions.utils.status.ended': 'Ended',
  'pages.runtime.sessions.utils.status.noObservedEnd': 'End not observed',
  'pages.runtime.sessions.utils.terminalStatus.degraded': 'Abnormal',
  'pages.runtime.sessions.utils.terminalStatus.offline': 'Offline',
  'pages.runtime.sessions.utils.terminalStatus.online': 'Online',
  'pages.runtime.sessions.utils.yesterday': 'Yesterday {time}',
  'pages.runtime.sessions.workbench.agentProduct': 'Agent product',
  'pages.runtime.sessions.workbench.allAgents': 'All agents',
  'pages.runtime.sessions.workbench.allTerminals': 'All endpoints',
  'pages.runtime.sessions.workbench.allTime': 'All time',
  'pages.runtime.sessions.workbench.allUsers': 'All users',
  'pages.runtime.sessions.workbench.blockedCount': 'Blocked {count}',
  'pages.runtime.sessions.workbench.clearFilters': 'Clear filters',
  'pages.runtime.sessions.workbench.clipboardUnavailable':
    'Clipboard is unavailable in this environment; copy the address bar link manually',
  'pages.runtime.sessions.workbench.collectionAnomaly': 'Collection anomaly',
  'pages.runtime.sessions.workbench.copied': 'Session link copied',
  'pages.runtime.sessions.workbench.copiedWithEvent':
    'Session link copied and the current event located',
  'pages.runtime.sessions.workbench.currentFilters': 'Current filters',
  'pages.runtime.sessions.workbench.dataSnapshot': 'Data snapshot {time}',
  'pages.runtime.sessions.workbench.empty':
    'No sessions match the current filters',
  'pages.runtime.sessions.workbench.ip': 'IP',
  'pages.runtime.sessions.workbench.lastReport': 'Last reported {time}',
  'pages.runtime.sessions.workbench.lastReportLabel': 'Last reported',
  'pages.runtime.sessions.workbench.listSummary':
    'About {total} sessions · Page {page}/{totalPages}',
  'pages.runtime.sessions.workbench.listTitle': 'Session list',
  'pages.runtime.sessions.workbench.listTruncated':
    'There are {total} sessions in the current range; the list shows the most recent {shown}.',
  'pages.runtime.sessions.workbench.noTerminalReported':
    'This session did not report an endpoint',
  'pages.runtime.sessions.workbench.noTerminalSessions':
    'No sessions for this endpoint in the current time range',
  'pages.runtime.sessions.workbench.os': 'OS',
  'pages.runtime.sessions.workbench.quick.active': 'Active',
  'pages.runtime.sessions.workbench.quick.all': 'All sessions',
  'pages.runtime.sessions.workbench.quick.anomaly': 'Collection anomaly',
  'pages.runtime.sessions.workbench.quick.ended': 'Ended',
  'pages.runtime.sessions.workbench.quick.risky': 'Has risks',
  'pages.runtime.sessions.workbench.rangeTooWide':
    'The query time range cannot exceed 30 days',
  'pages.runtime.sessions.workbench.refresh': 'Refresh',
  'pages.runtime.sessions.workbench.refreshFailed':
    'Refresh failed; showing previous data: {error}',
  'pages.runtime.sessions.workbench.riskCount': 'Risks {count}',
  'pages.runtime.sessions.workbench.scopeSessions': 'Sessions in scope',
  'pages.runtime.sessions.workbench.search': 'Search',
  'pages.runtime.sessions.workbench.searchChip': 'Search "{query}"',
  'pages.runtime.sessions.workbench.searchLabel': 'Search sessions',
  'pages.runtime.sessions.workbench.searchPlaceholder':
    'Search title / session ID / endpoint / user; a full ID opens directly',
  'pages.runtime.sessions.workbench.selectTerminal':
    'Select an endpoint to view sessions',
  'pages.runtime.sessions.workbench.sessionCount': '{count} sessions',
  'pages.runtime.sessions.workbench.sessionListButton': 'Session list {total}',
  'pages.runtime.sessions.workbench.subtitle':
    'Locate sessions, replay agent behavior, view real-time AI judgments and dispositions, and trace back to raw evidence.',
  'pages.runtime.sessions.workbench.summaryUnavailable':
    'Summary counts unavailable: {error}',
  'pages.runtime.sessions.workbench.terminal': 'Endpoint',
  'pages.runtime.sessions.workbench.terminalChip': 'Endpoint {name}',
  'pages.runtime.sessions.workbench.terminalCount': '{count} endpoints',
  'pages.runtime.sessions.workbench.terminalId': 'Endpoint ID',
  'pages.runtime.sessions.workbench.terminalWithStatus': 'Endpoint{status}',
  'pages.runtime.sessions.workbench.terminalsTitle': 'Endpoints',
  'pages.runtime.sessions.workbench.title': 'Agent sessions',
  'pages.runtime.sessions.workbench.user': 'User',
  'pages.runtime.sessions.workbench.userChip': 'User {user}',
  'pages.runtime.sessions.workbench.view.sessions': 'By session',
  'pages.runtime.sessions.workbench.view.terminals': 'By endpoint',
  'pages.runtime.sessions.workbench.viewLabel': 'Page view',
  'pages.runtime.sessions.workbench.widenRange': 'Widen time range',
  'pages.runtime.sessions.workbench.workspaceEmpty':
    'Select a session on the left to view replay, session trace, and security judgment',
  'pages.runtime.sessions.workbenchDetail.loadConversationFailed':
    'Failed to load conversation',
  'pages.runtime.sessions.workbenchDetail.loadJudgmentFailed':
    'Failed to load judgment',
  'pages.runtime.sessions.workspace.agentProduct': 'Agent product',
  'pages.runtime.sessions.workspace.alertCount': '{count} alerts',
  'pages.runtime.sessions.workspace.blocked': 'Blocked',
  'pages.runtime.sessions.workspace.blockedNotReported': 'Blocks not reported',
  'pages.runtime.sessions.workspace.clipboardUnavailable':
    'Clipboard is unavailable in this environment; copy the address bar link manually',
  'pages.runtime.sessions.workspace.copied': 'Session link copied',
  'pages.runtime.sessions.workspace.copyFailed':
    'Copy failed; copy the address bar link manually',
  'pages.runtime.sessions.workspace.copyLink': 'Copy link',
  'pages.runtime.sessions.workspace.countWithLabel': '{count} {label}',
  'pages.runtime.sessions.workspace.cwd': 'Working directory',
  'pages.runtime.sessions.workspace.cwdNotReported':
    'Working directory not reported',
  'pages.runtime.sessions.workspace.detailsAndProfile':
    'Session details and profile',
  'pages.runtime.sessions.workspace.duration': 'Duration {duration}',
  'pages.runtime.sessions.workspace.durationLabel': 'Duration',
  'pages.runtime.sessions.workspace.durationObserved': 'Duration (observed)',
  'pages.runtime.sessions.workspace.fidelity': 'Fidelity',
  'pages.runtime.sessions.workspace.gap': 'Gaps',
  'pages.runtime.sessions.workspace.gapNotReported': 'Gaps not reported',
  'pages.runtime.sessions.workspace.hookInstall': 'Hook installation',
  'pages.runtime.sessions.workspace.hookTrust': 'Hook trust',
  'pages.runtime.sessions.workspace.hookTrustWithState': 'Hook trust {state}',
  'pages.runtime.sessions.workspace.labelNotReported': '{label} not reported',
  'pages.runtime.sessions.workspace.nodeDetails': 'Node details',
  'pages.runtime.sessions.workspace.notFound':
    'Session does not exist or access is denied',
  'pages.runtime.sessions.workspace.notLinked': 'Not linked',
  'pages.runtime.sessions.workspace.notReported': 'Not reported',
  'pages.runtime.sessions.workspace.notVerified':
    'Not verified on a real machine',
  'pages.runtime.sessions.workspace.openTerminal': 'Open endpoint',
  'pages.runtime.sessions.workspace.osUser': 'OS user {user}',
  'pages.runtime.sessions.workspace.osUserLabel': 'OS user',
  'pages.runtime.sessions.workspace.pairingPolicy': 'Pairing policy',
  'pages.runtime.sessions.workspace.profile': 'Profile',
  'pages.runtime.sessions.workspace.profileUndeclared': 'Profile not declared',
  'pages.runtime.sessions.workspace.refresh': 'Refresh',
  'pages.runtime.sessions.workspace.refreshFailedBanner':
    'Refresh failed; showing the last successful result',
  'pages.runtime.sessions.workspace.refreshFailedInline':
    'Refresh failed; showing the previous result',
  'pages.runtime.sessions.workspace.relatedAlerts': 'Related alerts {count}',
  'pages.runtime.sessions.workspace.relatedAlertsLabel': 'Related alerts',
  'pages.runtime.sessions.workspace.risk': 'Risks',
  'pages.runtime.sessions.workspace.riskBlockedGap': 'Risks / blocks / gaps',
  'pages.runtime.sessions.workspace.riskNotReported': 'Risks not reported',
  'pages.runtime.sessions.workspace.run': 'Run',
  'pages.runtime.sessions.workspace.startNotReported':
    'Start time not reported',
  'pages.runtime.sessions.workspace.startedAt': 'Started {time}',
  'pages.runtime.sessions.workspace.status': 'Status',
  'pages.runtime.sessions.workspace.status.active': 'Active · End not observed',
  'pages.runtime.sessions.workspace.status.ended': 'Ended',
  'pages.runtime.sessions.workspace.status.resumed':
    'Resumed · End not observed',
  'pages.runtime.sessions.workspace.status.stale': 'Stale',
  'pages.runtime.sessions.workspace.surface': 'Surface',
  'pages.runtime.sessions.workspace.tab.assurance': 'Judgment',
  'pages.runtime.sessions.workspace.tab.conversation': 'Conversation',
  'pages.runtime.sessions.workspace.tab.coverage': 'Coverage',
  'pages.runtime.sessions.workspace.tab.events': 'Events',
  'pages.runtime.sessions.workspace.tab.graph': 'Execution graph',
  'pages.runtime.sessions.workspace.tab.overview': 'Overview',
  'pages.runtime.sessions.workspace.tab.policy': 'Policies',
  'pages.runtime.sessions.workspace.tab.timeline': 'Timeline',
  'pages.runtime.sessions.workspace.tab.waterfall': 'Waterfall',
  'pages.runtime.sessions.workspace.terminal': 'Endpoint',
  'pages.runtime.sessions.workspace.terminalNotReported':
    'Endpoint not reported',
  'pages.runtime.sessions.workspace.trustNotReported': 'Trust not reported',
  'pages.runtime.sessions.workspace.undeclared': 'Not declared',
  'pages.runtime.sessions.workspace.version': 'Version',
};
