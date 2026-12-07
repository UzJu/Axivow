export default {
  'component.accessControl.domain.actions': 'Incident response',
  'component.accessControl.domain.agentReleases': 'Agent releases',
  'component.accessControl.domain.assessments': 'Security assessment',
  'component.accessControl.domain.assets': 'Assets & Skills',
  'component.accessControl.domain.audit': 'Audit',
  'component.accessControl.domain.dlp': 'Sensitive data',
  'component.accessControl.domain.endpoints': 'Endpoints',
  'component.accessControl.domain.findings': 'Risk findings',
  'component.accessControl.domain.gateway': 'AI Gateway',
  'component.accessControl.domain.installKeys': 'Install keys',
  'component.accessControl.domain.models': 'Model configuration',
  'component.accessControl.domain.openapiKeys': 'OpenAPI keys',
  'component.accessControl.domain.policies': 'Policies',
  'component.accessControl.domain.references': 'Reference catalog',
  'component.accessControl.domain.roles': 'Custom roles',
  'component.accessControl.domain.runtime': 'Runtime evidence',
  'component.accessControl.domain.users': 'Accounts & roles',
  'component.accessControl.permission.actionsCancel': 'Cancel response actions',
  'component.accessControl.permission.actionsIssue':
    'Initiate response actions',
  'component.accessControl.permission.actionsRead': 'View response actions',
  'component.accessControl.permission.actionsRecover': 'Recover and release',
  'component.accessControl.permission.agentReleasesWrite':
    'Upload and publish Agent artifacts',
  'component.accessControl.permission.assessmentsRun':
    'Start security assessments',
  'component.accessControl.permission.assetsApprove': 'Approve assets',
  'component.accessControl.permission.assetsContentRead':
    'View raw Skill content',
  'component.accessControl.permission.assetsRead': 'View AI assets',
  'component.accessControl.permission.auditExport': 'Export audit records',
  'component.accessControl.permission.auditRead': 'View audit logs',
  'component.accessControl.permission.auditVerify':
    'Verify audit chain integrity',
  'component.accessControl.permission.dlpReveal':
    'Reveal sensitive data samples',
  'component.accessControl.permission.endpointsDelete':
    'Delete endpoint records',
  'component.accessControl.permission.endpointsEnroll': 'Enroll new endpoints',
  'component.accessControl.permission.endpointsRead': 'View endpoints',
  'component.accessControl.permission.endpointsRevoke': 'Revoke endpoints',
  'component.accessControl.permission.endpointsUpdate': 'Upgrade endpoints',
  'component.accessControl.permission.findingsRead': 'View risk findings',
  'component.accessControl.permission.findingsTriage': 'Triage risk findings',
  'component.accessControl.permission.gatewayBodyRead':
    'Read raw Gateway request and response bodies',
  'component.accessControl.permission.gatewayRead':
    'View Gateway configuration and traffic',
  'component.accessControl.permission.gatewayWrite':
    'Manage Gateway keys, routes, and publishing',
  'component.accessControl.permission.installKeysWrite':
    'Rotate or revoke install keys',
  'component.accessControl.permission.modelsRead': 'View model configuration',
  'component.accessControl.permission.modelsTest': 'Test model connectivity',
  'component.accessControl.permission.modelsWrite':
    'Manage model configuration',
  'component.accessControl.permission.openapiKeysRead': 'View OpenAPI keys',
  'component.accessControl.permission.openapiKeysWrite':
    'Create and revoke OpenAPI keys',
  'component.accessControl.permission.policiesDraft': 'Edit policy drafts',
  'component.accessControl.permission.policiesPublishBlock':
    'Publish block mode',
  'component.accessControl.permission.policiesPublishObserve':
    'Publish observe mode',
  'component.accessControl.permission.policiesRead': 'View policies',
  'component.accessControl.permission.policiesRollback': 'Roll back policies',
  'component.accessControl.permission.referencesRead':
    'Read reference catalog (model profiles / users / agents / endpoints)',
  'component.accessControl.permission.rolesWrite':
    'Create, edit, and delete custom roles',
  'component.accessControl.permission.runtimeJudgmentRead':
    'View AI judgment results',
  'component.accessControl.permission.runtimeJudgmentRun':
    'Trigger AI judgments',
  'component.accessControl.permission.runtimeRead': 'View runtime events',
  'component.accessControl.permission.runtimeReadSensitive':
    'View sensitive runtime content',
  'component.accessControl.permission.runtimeTriage': 'Triage runtime risks',
  'component.accessControl.permission.usersRead': 'View accounts & roles',
  'component.accessControl.permission.usersWrite': 'Manage accounts & roles',
  'component.accessControl.role.endpointAdmin': 'Endpoint administrator',
  'component.accessControl.role.endpointAdminBlurb':
    'Handles endpoint enrollment, upgrades, revocation, and asset inventory.',
  'component.accessControl.role.platformAdmin': 'Platform administrator',
  'component.accessControl.role.platformAdminBlurb':
    'Manages accounts and access permissions with full security capabilities.',
  'component.accessControl.role.securityAdmin': 'Security administrator',
  'component.accessControl.role.securityAdminBlurb':
    'Owns security assessment, policy publishing, and incident response; does not manage accounts.',
  'component.accessControl.role.securityAnalyst': 'Security analyst',
  'component.accessControl.role.securityAnalystBlurb':
    'Investigates assets, runtime evidence, and risk findings; does not publish policies.',
  'component.accessControl.role.viewer': 'Read-only viewer',
  'component.accessControl.role.viewerBlurb':
    'Views runtime overview and risks without making any changes.',
  'component.securityPage.dataUnavailable': 'Data unavailable',
  'component.securityPage.emptyDescription': 'No data',
  'component.securityPage.loading': 'Loading',
  'pages.actions.actionFailed': 'Operation failed. Please try again.',
  'pages.actions.cancelAction': 'Cancel action',
  'pages.actions.cancelSuccess':
    'Action cancelled; subsequent dispatch will not continue',
  'pages.actions.clearFilters': 'Clear filters',
  'pages.actions.column.completedAt': 'Completed at',
  'pages.actions.column.createdAt': 'Created at',
  'pages.actions.column.state': 'Status',
  'pages.actions.column.target': 'Target',
  'pages.actions.column.type': 'Type',
  'pages.actions.detailLoadFailed': 'Failed to load action details',
  'pages.actions.drawer.title': 'Response action details',
  'pages.actions.duration.hours': '{value} h',
  'pages.actions.duration.minutes': '{value} min',
  'pages.actions.duration.seconds': '{value} s',
  'pages.actions.empty': 'No response actions',
  'pages.actions.emptyFiltered': 'No matching response actions',
  'pages.actions.field.action': 'Action',
  'pages.actions.field.commandId': 'Command ID',
  'pages.actions.field.createdBy': 'Initiated by',
  'pages.actions.field.expiresAt': 'Expires at',
  'pages.actions.field.intentHash': 'Intent hash',
  'pages.actions.field.paramsHash': 'Params hash',
  'pages.actions.field.reason': 'Reason',
  'pages.actions.field.requiredCapability': 'Required capability',
  'pages.actions.field.target': 'Target',
  'pages.actions.filter.allStatuses': 'All statuses',
  'pages.actions.filter.allTargetTypes': 'All target types',
  'pages.actions.filter.allTypes': 'All types',
  'pages.actions.filter.statusAria': 'Filter by action status',
  'pages.actions.filter.targetTypeAria': 'Filter by target type',
  'pages.actions.filter.typeAria': 'Filter by action type',
  'pages.actions.initialEvent': 'Initial event',
  'pages.actions.listLoadFailed': 'Failed to load response actions',
  'pages.actions.listLoadFailedPrevious':
    '{error}. Refresh failed; still showing the previous results.',
  'pages.actions.listLoadFailedRetry':
    'Failed to load response actions. Please try again later.',
  'pages.actions.listLoadFailedWithTime':
    '{error}. Refresh failed; still showing results from {time}.',
  'pages.actions.loadEarlier': 'Load earlier records',
  'pages.actions.loadedCount': 'Loaded {count}',
  'pages.actions.modal.back': 'Back',
  'pages.actions.modal.cancelDescription':
    'Cancelling only prevents subsequent dispatch; commands already acknowledged by the Agent cannot be recalled and their final results are still recorded.',
  'pages.actions.modal.cancelReason': 'Cancellation reason',
  'pages.actions.modal.cancelReasonRequired': 'Enter a cancellation reason',
  'pages.actions.modal.cancelTitle': 'Cancel response action',
  'pages.actions.modal.confirmCancel': 'Confirm cancellation',
  'pages.actions.modal.failed': 'Operation failed',
  'pages.actions.modal.reasonMax': 'Reason cannot exceed 2000 characters',
  'pages.actions.modal.reasonPlaceholder':
    'Explain the basis for this operation; the reason is written to the audit record',
  'pages.actions.modal.recoverDescription':
    'Recovery creates a new recovery command; the original action only moves to recovery_requested and counts as recovered after the Agent acknowledges.',
  'pages.actions.modal.recoverReason': 'Recovery reason',
  'pages.actions.modal.recoverReasonRequired': 'Enter a recovery reason',
  'pages.actions.moreEarlier': ', plus earlier response actions',
  'pages.actions.noEvents':
    'No event records; an empty timeline does not mean the action was not executed.',
  'pages.actions.note.executing':
    'The action is executing and cannot be cancelled; wait for the Agent to report results.',
  'pages.actions.note.needCancelPermission':
    'This status can be cancelled, but requires the actions:cancel permission.',
  'pages.actions.note.needRecoverPermission':
    'This status can be recovered, but requires the actions:recover permission.',
  'pages.actions.note.noActions':
    'This status offers no cancel or recover operation.',
  'pages.actions.overviewUnavailable': 'Action metrics unavailable',
  'pages.actions.parameters': 'Action parameters',
  'pages.actions.reachedEarliest': ', oldest record reached',
  'pages.actions.recoverSuccess':
    'Recovery request submitted; counts as recovered only after Agent acknowledgement',
  'pages.actions.refresh': 'Refresh',
  'pages.actions.retry': 'Retry',
  'pages.actions.sectionSubtitle':
    'Filter by status, type, and target; terminal states cannot be cancelled, and recoverability is decided by the backend',
  'pages.actions.sectionTitle': 'Control actions',
  'pages.actions.startRecover': 'Start recovery',
  'pages.actions.stat.executing': 'Executing',
  'pages.actions.stat.executingNote': 'Executing · executing',
  'pages.actions.stat.failed': 'Failed',
  'pages.actions.stat.failedNote': 'Failed · failed',
  'pages.actions.stat.loaded': '{count} loaded',
  'pages.actions.stat.pagedNote': 'Counted page by page from the action list',
  'pages.actions.stat.total': 'Total actions',
  'pages.actions.state.acknowledged': 'Acknowledged',
  'pages.actions.state.approved': 'Approved',
  'pages.actions.state.cancelled': 'Cancelled',
  'pages.actions.state.dispatched': 'Dispatched',
  'pages.actions.state.executing': 'Executing',
  'pages.actions.state.expired': 'Expired',
  'pages.actions.state.failed': 'Failed',
  'pages.actions.state.partial': 'Partially succeeded',
  'pages.actions.state.recovered': 'Recovered',
  'pages.actions.state.recovering': 'Recovering',
  'pages.actions.state.recoveryRequested': 'Recovery requested',
  'pages.actions.state.requested': 'Requested',
  'pages.actions.state.succeeded': 'Succeeded',
  'pages.actions.state.unsupported': 'Unsupported',
  'pages.actions.state.verified': 'Verified',
  'pages.actions.subtitle':
    'Tracks action status, dispatch, and Agent execution results; dispatch does not mean effective',
  'pages.actions.target.agent': 'Agent',
  'pages.actions.target.deviceGroup': 'Device group',
  'pages.actions.target.endpoint': 'Endpoint',
  'pages.actions.target.endpointGroup': 'Endpoint group',
  'pages.actions.target.session': 'Session',
  'pages.actions.timeline': 'Event timeline',
  'pages.actions.timelineLoadFailed': 'Failed to load event timeline',
  'pages.actions.title': 'Response actions',
  'pages.actions.truncatedSuffix': ' · Statistics truncated',
  'pages.actions.type.killAgent': 'Terminate Agent',
  'pages.actions.type.killSession': 'Terminate session',
  'pages.actions.type.killSwitch': 'Kill switch',
  'pages.actions.type.recover': 'Recover',
  'pages.actions.type.scan': 'Scan now',
  'pages.actions.type.skillDelete': 'Delete Skill',
  'pages.actions.type.skillQuarantine': 'Quarantine Skill',
  'pages.actions.type.skillRestore': 'Restore Skill',
  'pages.actions.type.uninstall': 'Uninstall Agent',
  'pages.actions.type.upgrade': 'Upgrade Agent',
  'pages.actions.unitItems': 'items',
  'pages.actions.updatedAt': 'Updated at {time}',
  'pages.actions.viewDetail': 'Details',
  'pages.actions.viewDetailAria': 'View details for response action {id}',
  'pages.policies.createTitle': 'New policy',
  'pages.policies.currentRevision': 'Current revision',
  'pages.policies.currentRevisionInfo': 'Current revision {revision} · {hash}',
  'pages.policies.headerTitle': 'Policy observe/block',
  'pages.policies.loadFailed': 'Failed to load policy',
  'pages.policies.mode': 'Mode',
  'pages.policies.modeBlock': 'Block',
  'pages.policies.modeNote':
    'Observe only records and does not change behavior; block applies only at synchronous control points the client actually supports. After publishing, the Agent must acknowledge and apply it; until then it is not shown as effective.',
  'pages.policies.modeObserve': 'Observe',
  'pages.policies.name': 'Name',
  'pages.policies.nameLabel': 'Policy name',
  'pages.policies.publishBlock': 'Publish block',
  'pages.policies.publishFailed': 'Publish failed',
  'pages.policies.publishObserve': 'Publish observe',
  'pages.policies.publishedBlock': 'Block policy published',
  'pages.policies.publishedObserve': 'Observe policy published',
  'pages.policies.revisionPlaceholder': 'Revision number',
  'pages.policies.rollbackFailed': 'Rollback failed',
  'pages.policies.rollbackTo': 'Roll back to this revision',
  'pages.policies.rolledBack': 'Rolled back; created revision {revision}',
  'pages.policies.saveAsNew': 'Save as new revision',
  'pages.policies.saveFailed': 'Save failed',
  'pages.policies.saveFirst': 'Save a revision first',
  'pages.policies.savedRevision': 'Saved revision {revision} ({hash})',
  'pages.policies.status': 'Status',
  'pages.policies.yamlTitle': 'Policy YAML',
  'pages.protection.modelAccess.action.allow': 'Allow',
  'pages.protection.modelAccess.action.block': 'Block',
  'pages.protection.modelAccess.action.blockAllowlist':
    'Block (allowlist semantics)',
  'pages.protection.modelAccess.action.observe': 'Observe',
  'pages.protection.modelAccess.addBlockRule': 'Add block rule',
  'pages.protection.modelAccess.addressDrawer.actions':
    'Expected action: {expected}; effective action: {effective}',
  'pages.protection.modelAccess.addressDrawer.addressEvidence':
    'Address / evidence',
  'pages.protection.modelAccess.addressDrawer.agent': 'Agent',
  'pages.protection.modelAccess.addressDrawer.blocked': 'Blocked',
  'pages.protection.modelAccess.addressDrawer.canonicalAddress':
    'Canonical address',
  'pages.protection.modelAccess.addressDrawer.capability':
    'Endpoint receive capability: {label}',
  'pages.protection.modelAccess.addressDrawer.capability.notReported':
    'Egress capability not reported',
  'pages.protection.modelAccess.addressDrawer.capability.pendingReview':
    'Pending verification',
  'pages.protection.modelAccess.addressDrawer.capability.supported':
    'Can receive egress policy',
  'pages.protection.modelAccess.addressDrawer.capability.unsupported':
    'Egress policy unsupported',
  'pages.protection.modelAccess.addressDrawer.capabilityReason': ' ({reason})',
  'pages.protection.modelAccess.addressDrawer.close': 'Close',
  'pages.protection.modelAccess.addressDrawer.deliveredDetail':
    'The endpoint received the policy; delivered does not mean blocked.',
  'pages.protection.modelAccess.addressDrawer.delivery': 'Delivery',
  'pages.protection.modelAccess.addressDrawer.deliveryDistribution':
    'Delivery distribution',
  'pages.protection.modelAccess.addressDrawer.deliveryDistributionValue':
    '{total} endpoints total: delivered {delivered} · withheld {withheld} · not applicable {notApplicable}{unknown}',
  'pages.protection.modelAccess.addressDrawer.drift': 'Drift: {items}',
  'pages.protection.modelAccess.addressDrawer.endpoint': 'Endpoint',
  'pages.protection.modelAccess.addressDrawer.endpointPolicyVersion':
    'Endpoint policy revision',
  'pages.protection.modelAccess.addressDrawer.evidenceLoadError':
    'Failed to read endpoint details',
  'pages.protection.modelAccess.addressDrawer.evidenceLoadFailed':
    'Failed to load endpoint evidence for this address.',
  'pages.protection.modelAccess.addressDrawer.evidenceSource':
    ' · Source: {source}',
  'pages.protection.modelAccess.addressDrawer.evidenceSummary':
    '{total} endpoints total · showing {from}–{to} · {rows} egress evidence rows',
  'pages.protection.modelAccess.addressDrawer.evidenceTitle':
    'Endpoints and execution evidence',
  'pages.protection.modelAccess.addressDrawer.execution': 'Execution',
  'pages.protection.modelAccess.addressDrawer.executionDistribution':
    'Execution distribution',
  'pages.protection.modelAccess.addressDrawer.executionDistributionValue':
    '{total} endpoints total: blocked {blocked} · not enforced {unenforced} · observe only {observe} · allowed {allowed} · no evidence {noEvidence}',
  'pages.protection.modelAccess.addressDrawer.footerNote':
    'Endpoint details come from egress evidence reported by endpoints; summary counts cover only endpoints that reported egress evidence.',
  'pages.protection.modelAccess.addressDrawer.latestEvidence':
    'Latest execution evidence',
  'pages.protection.modelAccess.addressDrawer.latestOnlyNote':
    'When one endpoint reports multiple address paths, the table shows only its latest evidence.',
  'pages.protection.modelAccess.addressDrawer.legacyRule': 'Legacy policy rule',
  'pages.protection.modelAccess.addressDrawer.loadingEvidence':
    'Reading endpoint details…',
  'pages.protection.modelAccess.addressDrawer.moreVersions':
    '{count} more versions',
  'pages.protection.modelAccess.addressDrawer.noEgressEvidence':
    'No egress evidence',
  'pages.protection.modelAccess.addressDrawer.noEgressEvidenceDetail':
    'The endpoint has not reported egress status for this address.',
  'pages.protection.modelAccess.addressDrawer.noEndpointEvidence':
    'No endpoint-level egress evidence',
  'pages.protection.modelAccess.addressDrawer.noEndpointEvidenceHint':
    'No endpoint egress status has been received for this address; the endpoint may not have synced the policy yet, or the address may exist only in summarized data.',
  'pages.protection.modelAccess.addressDrawer.noEndpoints': '0 endpoints total',
  'pages.protection.modelAccess.addressDrawer.noExecutionEvidence':
    'No execution evidence',
  'pages.protection.modelAccess.addressDrawer.noExecutionEvidenceDetail':
    'No endpoint execution-layer records.',
  'pages.protection.modelAccess.addressDrawer.noLayerState': 'No layer state',
  'pages.protection.modelAccess.addressDrawer.noPolicySource':
    "The endpoint has not received the platform egress policy: the delivery layer did not include the egress segment in this endpoint's policy bundle.",
  'pages.protection.modelAccess.addressDrawer.noRules':
    'No rules configured. Without rules this address is not blocked by this policy; actual access is still affected by the default action and endpoint execution layer.',
  'pages.protection.modelAccess.addressDrawer.observedWithTime':
    'Last observed: {observed}{time}',
  'pages.protection.modelAccess.addressDrawer.paginationTotal':
    '{from}–{to} / {total} endpoints',
  'pages.protection.modelAccess.addressDrawer.policyPackage': 'Policy bundle',
  'pages.protection.modelAccess.addressDrawer.policyPackageTooltip':
    'Policy bundle most recently confirmed by the endpoint: {version}. A -eg- segment means the bundle includes the egress policy; its absence means the delivery layer withheld the egress segment.',
  'pages.protection.modelAccess.addressDrawer.policyVersions':
    'Policy revisions',
  'pages.protection.modelAccess.addressDrawer.relatedModels':
    'Related models / collected items',
  'pages.protection.modelAccess.addressDrawer.relatedRules':
    'Related rules {count}',
  'pages.protection.modelAccess.addressDrawer.relatedRulesHint':
    'Rule coverage considers only hosts, ports, and scope; delivery and execution evidence are judged separately.',
  'pages.protection.modelAccess.addressDrawer.reload': 'Reload',
  'pages.protection.modelAccess.addressDrawer.rule': 'Rule',
  'pages.protection.modelAccess.addressDrawer.scope': 'Scope',
  'pages.protection.modelAccess.addressDrawer.scopeMismatch':
    'Rule scope does not overlap reported Agents: rules exist for this address, but their applicable products do not include the Agent observed here; whether they actually match is determined by the endpoint execution layer.',
  'pages.protection.modelAccess.addressDrawer.sourceCollected':
    'Added from collected address',
  'pages.protection.modelAccess.addressDrawer.sourceLine':
    'Policy source {policySource} · evidence source {evidenceSource}',
  'pages.protection.modelAccess.addressDrawer.staleDetail':
    'This evidence predates the current published revision ({time}).',
  'pages.protection.modelAccess.addressDrawer.unknown': 'Unknown',
  'pages.protection.modelAccess.addressDrawer.unknownCount':
    ' · unknown {count}',
  'pages.protection.modelAccess.addressDrawer.unknownSource': 'Unknown',
  'pages.protection.modelAccess.addressDrawer.unnamedEndpoint':
    'Unnamed endpoint',
  'pages.protection.modelAccess.addressDrawer.versionCount':
    'Revision {version}: {count} endpoints',
  'pages.protection.modelAccess.addressDrawer.versionTooltip':
    'The egress policy revision field reported by the endpoint; not the same as the console policy revision.',
  'pages.protection.modelAccess.addressDrawer.viewAllEndpoints':
    'View all in endpoint inventory',
  'pages.protection.modelAccess.addressDrawer.withEgressSegment':
    'with egress segment',
  'pages.protection.modelAccess.addressDrawer.withheldByDelivery':
    'Platform policy withheld at the delivery layer.',
  'pages.protection.modelAccess.addressDrawer.withheldProbeNotice':
    'Policy not delivered; probe results cannot be treated as allow or block conclusions.',
  'pages.protection.modelAccess.addressDrawer.withoutEgressSegment':
    'without egress segment',
  'pages.protection.modelAccess.addresses.addBlock': 'Add block',
  'pages.protection.modelAccess.addresses.addBlockRule':
    'Manually add block rule',
  'pages.protection.modelAccess.addresses.address': 'Model address',
  'pages.protection.modelAccess.addresses.blockRule': 'Block rule',
  'pages.protection.modelAccess.addresses.class': 'Class',
  'pages.protection.modelAccess.addresses.clearSearch': 'Clear search',
  'pages.protection.modelAccess.addresses.configuredAllow': 'Allow configured',
  'pages.protection.modelAccess.addresses.configuredBlock': 'Block configured',
  'pages.protection.modelAccess.addresses.delivery': 'Endpoint delivery',
  'pages.protection.modelAccess.addresses.draft': 'Draft',
  'pages.protection.modelAccess.addresses.emptyHint':
    'After endpoints report model usage, addresses, reporting Agents, rule coverage, and egress evidence will appear here.',
  'pages.protection.modelAccess.addresses.emptyTitle':
    'No model addresses collected yet',
  'pages.protection.modelAccess.addresses.endpointsNotReported':
    'Endpoint count not reported',
  'pages.protection.modelAccess.addresses.endpointsWithEvidence':
    '{count} endpoints with egress evidence',
  'pages.protection.modelAccess.addresses.execution': 'Execution result',
  'pages.protection.modelAccess.addresses.missingAssetsRead':
    'Missing assets:read permission',
  'pages.protection.modelAccess.addresses.missingAssetsReadDetail':
    'This account cannot read collected model addresses. Block rules can still be maintained manually under "Block rules"; validation and publish permissions are independent of asset read permission.',
  'pages.protection.modelAccess.addresses.modelCount':
    '{count} model identities',
  'pages.protection.modelAccess.addresses.noAgent': 'No Agent reported',
  'pages.protection.modelAccess.addresses.noMatch': 'No matching addresses',
  'pages.protection.modelAccess.addresses.noMatchHint':
    'Adjust the search term or clear filters to see all addresses.',
  'pages.protection.modelAccess.addresses.notConfigured': 'Not configured',
  'pages.protection.modelAccess.addresses.notCoveringAgent':
    'Rules do not cover reported Agent',
  'pages.protection.modelAccess.addresses.observeOnly': 'Observe only',
  'pages.protection.modelAccess.addresses.ops': 'Actions',
  'pages.protection.modelAccess.addresses.pageSizeAria': 'Addresses per page',
  'pages.protection.modelAccess.addresses.pageSizeOption': '{size} / page',
  'pages.protection.modelAccess.addresses.products':
    'Reporting endpoints / Agents',
  'pages.protection.modelAccess.addresses.ruleLine':
    '{id}: {hosts} · ports {ports} · {endpoints} · {products}',
  'pages.protection.modelAccess.addresses.searchAria': 'Search model addresses',
  'pages.protection.modelAccess.addresses.searchPlaceholder':
    'Search address, model, or Agent',
  'pages.protection.modelAccess.addresses.title': 'Collected model addresses',
  'pages.protection.modelAccess.addresses.toolbarHint':
    'Aggregates addresses reported by endpoints by host:port. The delivery and execution columns show only endpoint egress evidence; unreported does not mean reachable, nor does it mean not delivered.',
  'pages.protection.modelAccess.addresses.total': '{total} addresses',
  'pages.protection.modelAccess.addresses.truncated':
    'The address list is based on the first 2000 model identities and may be incomplete.',
  'pages.protection.modelAccess.addresses.viewRules': 'View rules',
  'pages.protection.modelAccess.addressesLoadFailed':
    'Failed to load model addresses.',
  'pages.protection.modelAccess.cancel': 'Cancel',
  'pages.protection.modelAccess.collectionSource': 'Collection source',
  'pages.protection.modelAccess.delivery.deliveredDetail':
    '{delivered}/{total} endpoints reported policy delivery. Delivered does not mean blocked; see the execution column.',
  'pages.protection.modelAccess.delivery.noEgressCapability':
    'Endpoint did not declare egress capability',
  'pages.protection.modelAccess.delivery.partial': 'Partially delivered',
  'pages.protection.modelAccess.delivery.partialDetail':
    'Delivered to {delivered}/{total} endpoints; {withheld} not delivered. {hint}',
  'pages.protection.modelAccess.delivery.staleNote':
    'Evidence predates current publish',
  'pages.protection.modelAccess.delivery.unreported': 'Status not reported',
  'pages.protection.modelAccess.delivery.unreportedDetail':
    'The endpoint has not reported egress evidence for this address. Unreported does not mean not delivered, nor does it mean reachable.',
  'pages.protection.modelAccess.delivery.withheldDetail':
    'Not delivered to {withheld}/{total} endpoints. {hint}',
  'pages.protection.modelAccess.deliveryState.delivered': 'Delivered',
  'pages.protection.modelAccess.deliveryState.notApplicable': 'Not applicable',
  'pages.protection.modelAccess.deliveryState.withheld': 'Not delivered',
  'pages.protection.modelAccess.draftPermissionRequired':
    'Missing policies:draft permission; rules cannot be edited',
  'pages.protection.modelAccess.draftRuleRemoved': 'Removed draft rule {id}',
  'pages.protection.modelAccess.endpointStatus.offline': 'Offline',
  'pages.protection.modelAccess.endpointStatus.online': 'Online',
  'pages.protection.modelAccess.endpointStatus.pending': 'Pending enrollment',
  'pages.protection.modelAccess.endpointStatus.revoked': 'Revoked',
  'pages.protection.modelAccess.endpointStatus.unknown': 'Status unknown',
  'pages.protection.modelAccess.execution.allowed': 'Allow observed',
  'pages.protection.modelAccess.execution.allowedDetail':
    '{count} endpoints reported allowed access.',
  'pages.protection.modelAccess.execution.blocked': 'Block observed',
  'pages.protection.modelAccess.execution.blockedDetail':
    '{blocked}/{total} endpoints reported the block layer applied.',
  'pages.protection.modelAccess.execution.noEvidence': 'No execution evidence',
  'pages.protection.modelAccess.execution.noEvidenceDetail':
    'No endpoint execution-layer report received; cannot determine blocked or allowed.',
  'pages.protection.modelAccess.execution.observeDetail':
    '{count} endpoints are in observe mode, recording only without blocking.',
  'pages.protection.modelAccess.execution.observeOnly': 'Observe only',
  'pages.protection.modelAccess.execution.partialBlocked':
    'Some endpoints blocked',
  'pages.protection.modelAccess.execution.pendingDetail':
    'Policy not delivered yet, or endpoints have not reported execution-layer results.',
  'pages.protection.modelAccess.execution.unenforced': 'Not enforced',
  'pages.protection.modelAccess.execution.unenforcedDetail':
    '{count} endpoints require blocking but did not report the applied layer.',
  'pages.protection.modelAccess.failMode.hold': 'Hold rules (fail closed)',
  'pages.protection.modelAccess.failMode.revert': 'Revert rules (fail open)',
  'pages.protection.modelAccess.footerNote':
    'Publishing, delivery, and execution are different facts. After a successful publish, endpoints receive the policy at their next policy sync; "delivered" does not mean "blocked", and actual results follow the endpoint egress evidence in the model address list.',
  'pages.protection.modelAccess.globalSettings': 'Global settings',
  'pages.protection.modelAccess.latestRevision': 'Latest revision #{revision}',
  'pages.protection.modelAccess.latestRevisionHelp':
    "The organization's latest revision; may include unpublished drafts.",
  'pages.protection.modelAccess.layer.config': 'Managed configuration',
  'pages.protection.modelAccess.layer.configHint':
    'Removes addresses from managed product configuration',
  'pages.protection.modelAccess.layer.configLimitation':
    'Applies only to products whose managed configuration is recognized',
  'pages.protection.modelAccess.layer.dns': 'DNS',
  'pages.protection.modelAccess.layer.dnsHint':
    'Blackholes via hosts and local resolver',
  'pages.protection.modelAccess.layer.dnsLimitation':
    'hosts cannot express wildcard hosts; requires the local resolver to take over',
  'pages.protection.modelAccess.layer.ipRules': 'IP rules',
  'pages.protection.modelAccess.layer.ipRulesHint':
    'Writes firewall rules based on resolved results',
  'pages.protection.modelAccess.layer.ipRulesLimitation':
    'Wildcard hosts and unresolved domains cannot be expanded into IP rules',
  'pages.protection.modelAccess.layer.proxy': 'Local proxy',
  'pages.protection.modelAccess.layer.proxyHint':
    'Denies requests by connection and process',
  'pages.protection.modelAccess.layer.proxyLimitation':
    'Only the local proxy can attribute to a process; other layers skip process-scoped rules',
  'pages.protection.modelAccess.layerMode.enforce': 'Enforce',
  'pages.protection.modelAccess.layerMode.off': 'Off',
  'pages.protection.modelAccess.layerState.applied': 'Applied',
  'pages.protection.modelAccess.layerState.failed': 'Apply failed',
  'pages.protection.modelAccess.layerState.off': 'Not enabled',
  'pages.protection.modelAccess.layerState.partial': 'Partially applied',
  'pages.protection.modelAccess.layerState.reverted': 'Reverted',
  'pages.protection.modelAccess.layerState.unsupported': 'Unsupported',
  'pages.protection.modelAccess.loadError':
    'Failed to load model access control policy',
  'pages.protection.modelAccess.loadFailed':
    'Failed to load model access control policy',
  'pages.protection.modelAccess.notReported': 'Not reported',
  'pages.protection.modelAccess.observed.allowed': 'Probe reachable',
  'pages.protection.modelAccess.observed.blockedByProxy':
    'Proxy confirmed block',
  'pages.protection.modelAccess.observed.blockedByResolver':
    'Resolver confirmed block',
  'pages.protection.modelAccess.observed.notEnforcedUnknown':
    'Execution result unconfirmed',
  'pages.protection.modelAccess.observed.removedFromConfig':
    'Address removed from configuration',
  'pages.protection.modelAccess.observedEvidence': 'Last observed: {label}',
  'pages.protection.modelAccess.observedEvidence.withTime':
    'Last observed: {label} · {time}',
  'pages.protection.modelAccess.policyNotLoaded':
    'Policy not loaded; rules cannot be edited yet',
  'pages.protection.modelAccess.policyNotLoadedShort': 'Policy not loaded',
  'pages.protection.modelAccess.publish.addedRules': 'Added rules',
  'pages.protection.modelAccess.publish.after':
    'After: {hosts} · ports {ports} · {endpoints} · {products}',
  'pages.protection.modelAccess.publish.allowlistDescription':
    'When the default action is block, the backend rejects publishing in any mode to avoid blocking all unlisted addresses. Change the default to allow in global settings and add explicit block rules first.',
  'pages.protection.modelAccess.publish.allowlistMode':
    'Allowlist mode is not enabled; cannot publish block.',
  'pages.protection.modelAccess.publish.allowlistTitle':
    'Allowlist mode is not enabled; cannot publish',
  'pages.protection.modelAccess.publish.asBlock': 'Publish as block',
  'pages.protection.modelAccess.publish.asObserve': 'Publish as observe',
  'pages.protection.modelAccess.publish.before':
    'Before: {hosts} · ports {ports} · {endpoints} · {products}',
  'pages.protection.modelAccess.publish.blockAddresses':
    'Blocked addresses in current rules: ',
  'pages.protection.modelAccess.publish.blockCount': '{count} block rules',
  'pages.protection.modelAccess.publish.blockHint':
    'Addresses matching rules are blocked at verified endpoint execution layers. Requires the policies:publish_block permission.',
  'pages.protection.modelAccess.publish.blockNote':
    'Blocking applies only to endpoints that have received and applied the policy; after publishing, still verify endpoint receipts and address execution evidence.',
  'pages.protection.modelAccess.publish.blockSuccess':
    'Console published block policy revision #{revision}{note}; endpoint delivery and actual blocking are subject to receipts',
  'pages.protection.modelAccess.publish.condition': 'Delivery conditions',
  'pages.protection.modelAccess.publish.conditionDetail':
    'Endpoints must run an Agent version that supports egress control (automatically declares policy:egress:v1=supported after installation/upgrade); endpoints that do not declare or explicitly disable the capability are withheld and shown as "not delivered".',
  'pages.protection.modelAccess.publish.currentRevision':
    'Current policy revision #{revision}',
  'pages.protection.modelAccess.publish.deliveryHint':
    'Console publish success, endpoint delivery success, and observed actual blocking are three different states.',
  'pages.protection.modelAccess.publish.deliveryNote':
    '; currently 0/{total} endpoints can receive the egress policy, so rules will be withheld',
  'pages.protection.modelAccess.publish.deliveryTitle':
    'Delivery conditions and receipts',
  'pages.protection.modelAccess.publish.diffBase':
    'Rule changes are relative to published revision #{revision}. If a draft was saved in another window, refresh and re-check.',
  'pages.protection.modelAccess.publish.failed': 'Publish failed',
  'pages.protection.modelAccess.publish.hostsPorts':
    'Hosts {hosts} · ports {ports}',
  'pages.protection.modelAccess.publish.missingBlockPermission':
    ' This account lacks permission to publish block.',
  'pages.protection.modelAccess.publish.missingObservePermission':
    ' This account lacks permission to publish observe.',
  'pages.protection.modelAccess.publish.modifiedRules': 'Modified rules',
  'pages.protection.modelAccess.publish.moreBlockRules': ' and {count} more',
  'pages.protection.modelAccess.publish.noBlockRules':
    'The current policy has no block rules and cannot be published in block mode.',
  'pages.protection.modelAccess.publish.noReceipt':
    'No endpoint egress evidence read yet; after publishing, receipts are visible in the model address list.',
  'pages.protection.modelAccess.publish.noReceivers':
    'No endpoints can currently receive the egress policy: publishing only updates the console revision and waits for receipts, egress rules are withheld by the delivery layer and endpoints will not receive them. After endpoints upgrade to an Agent version that supports egress control and re-report capabilities, delivery happens automatically with no manual configuration change.',
  'pages.protection.modelAccess.publish.noRuleChanges':
    'Rule content is unchanged; this publish only updates the publish mode or republishes identical rules, and still generates a new policy revision and waits for endpoint receipts.',
  'pages.protection.modelAccess.publish.notPublished': 'Not published',
  'pages.protection.modelAccess.publish.observeHint':
    'Delivers the policy and records execution evidence without blocking access; use observe first to confirm endpoint coverage.',
  'pages.protection.modelAccess.publish.observeSuccess':
    'Console published observe policy revision #{revision}{note}; only execution evidence is recorded and access is not blocked',
  'pages.protection.modelAccess.publish.publishedRevision':
    'Published revision {revision}',
  'pages.protection.modelAccess.publish.readiness':
    'Endpoint readiness: {total} endpoints total, {supported} supported · {pending} pending verification · {unsupported} unsupported.',
  'pages.protection.modelAccess.publish.receipt': 'Endpoint receipts',
  'pages.protection.modelAccess.publish.receiptDetail':
    'Among endpoint×address evidence reported by the organization: {blocked} blocked, {unenforced} not enforced, {observe} observe only, {withheld} not delivered. New receipts apply after publishing.',
  'pages.protection.modelAccess.publish.removedNote':
    'Handling after removal: once published, removed rules no longer match. If no other rule matches the address, the default action "{action}" applies; other rules that also match are still evaluated by the endpoint execution layer against the published policy.',
  'pages.protection.modelAccess.publish.removedRules': 'Removed rules',
  'pages.protection.modelAccess.publish.rulesCount': '{count} rules',
  'pages.protection.modelAccess.publish.sectionCount': '{title} ({count})',
  'pages.protection.modelAccess.publish.terminalCapability':
    'Per-endpoint capability',
  'pages.protection.modelAccess.publish.terminalCapabilityDetail':
    'This page does not infer whether an individual endpoint meets delivery conditions; rely on endpoint evidence in the model address details.',
  'pages.protection.modelAccess.publish.title':
    'Publish model access control policy',
  'pages.protection.modelAccess.publishButton': 'Publish…',
  'pages.protection.modelAccess.publishedRevision':
    'Published revision #{revision}',
  'pages.protection.modelAccess.publishedRevisionHelp':
    'The published revision endpoints currently receive. Saving a draft only updates the latest revision and does not change this; the version endpoints actually received is subject to receipts.',
  'pages.protection.modelAccess.readiness.none':
    'All {total} endpoints in the organization have not declared policy:egress:v1=supported ({pending} pending verification, {unsupported} unsupported); the egress policy will be withheld by the delivery layer. After endpoints upgrade to an Agent version that supports egress control and re-report capabilities, delivery happens automatically with no manual configuration change.',
  'pages.protection.modelAccess.readiness.partial':
    'Of {total} endpoints in the organization, {supported} declared they can receive the egress policy; the rest will be withheld.',
  'pages.protection.modelAccess.readonly': 'Read-only',
  'pages.protection.modelAccess.refresh': 'Refresh',
  'pages.protection.modelAccess.retry': 'Retry',
  'pages.protection.modelAccess.rule.actionHint':
    'This form only creates block rules; for observe, choose "Publish as observe" when publishing.',
  'pages.protection.modelAccess.rule.allEndpoints': 'All endpoints',
  'pages.protection.modelAccess.rule.allProducts': 'All products',
  'pages.protection.modelAccess.rule.collectedAddress': 'Collected address',
  'pages.protection.modelAccess.rule.contextHint':
    'The applicable endpoints and products selected below apply only to this rule and do not change collected endpoint or Agent ownership.',
  'pages.protection.modelAccess.rule.createTitle': 'Add block rule',
  'pages.protection.modelAccess.rule.currentScope':
    ' · Scope: {endpoints} · {products}',
  'pages.protection.modelAccess.rule.currentState':
    'Current rule state: {state}',
  'pages.protection.modelAccess.rule.editTitle': 'Edit block rule',
  'pages.protection.modelAccess.rule.endpointCount': '{count}',
  'pages.protection.modelAccess.rule.endpointRequired':
    'Select at least one endpoint',
  'pages.protection.modelAccess.rule.endpointsExtra':
    'All endpoints means every registered endpoint in the organization; specified endpoints match by installation ID.',
  'pages.protection.modelAccess.rule.endpointsWithEvidence':
    'Endpoints with egress evidence',
  'pages.protection.modelAccess.rule.footerNote':
    'Saving rules only updates the draft; validation must be followed by saving and publishing before endpoints receive them.',
  'pages.protection.modelAccess.rule.hostInvalid':
    'Invalid host format: {host}',
  'pages.protection.modelAccess.rule.hostRequired': 'Enter at least one host',
  'pages.protection.modelAccess.rule.hosts': 'Hosts',
  'pages.protection.modelAccess.rule.hostsExtraPrefix':
    'An exact host matches only addresses with the same name; ',
  'pages.protection.modelAccess.rule.hostsExtraSuffix':
    'matches its subdomains (e.g. api.example.com) but not example.com itself. Paths, schemes, and ports are not supported.',
  'pages.protection.modelAccess.rule.hostsPlaceholder':
    'api.example.com or *.relay.example.com',
  'pages.protection.modelAccess.rule.idExtra':
    'Leave empty to generate from the first host and port; query it in the rule list after saving.',
  'pages.protection.modelAccess.rule.idPattern':
    'Only letters, digits, underscores, and hyphens; must start with a letter or digit',
  'pages.protection.modelAccess.rule.idPlaceholder': 'e.g. block-relay-443',
  'pages.protection.modelAccess.rule.keepAction': 'Kept on save: {action}',
  'pages.protection.modelAccess.rule.legacyNote':
    'This is a non-block rule from a legacy policy: new rules support only block; saving this rule keeps its original allow or observe action to avoid unintentionally changing the existing policy.',
  'pages.protection.modelAccess.rule.loadingEndpoints': 'Loading endpoints…',
  'pages.protection.modelAccess.rule.notReportedYet': 'Not reported yet',
  'pages.protection.modelAccess.rule.notSaved': 'Rule not saved',
  'pages.protection.modelAccess.rule.offline': 'Offline',
  'pages.protection.modelAccess.rule.overlapLine':
    '{hosts} · ports {ports} · {endpoints} · {products}',
  'pages.protection.modelAccess.rule.overlapMore':
    '{count} more overlapping rules not expanded.',
  'pages.protection.modelAccess.rule.overlapNote':
    "Overlaps the host or port range of {count} existing rules. The console does not infer precedence among overlapping rules; final handling follows the endpoint execution layer's match against the published policy.",
  'pages.protection.modelAccess.rule.portInvalid': 'Invalid port: {port}',
  'pages.protection.modelAccess.rule.portPlaceholder': 'e.g. 443',
  'pages.protection.modelAccess.rule.ports': 'Ports',
  'pages.protection.modelAccess.rule.portsExtra':
    '1–65535; multiple values allowed. If empty, the backend normalizes to 80 and 443, not all ports.',
  'pages.protection.modelAccess.rule.processExtra':
    'Optional. Only the local proxy layer can attribute by process; DNS, IP rules, and managed configuration layers skip these rules.',
  'pages.protection.modelAccess.rule.processPlaceholder':
    '/usr/bin/curl or process name',
  'pages.protection.modelAccess.rule.processScope':
    'Advanced: limit to process',
  'pages.protection.modelAccess.rule.productRequired':
    'Select at least one product',
  'pages.protection.modelAccess.rule.productScope': 'Applicable Agent products',
  'pages.protection.modelAccess.rule.productsExtra':
    'All products means the rule is not filtered by product; specified products apply only to matching reported Agents.',
  'pages.protection.modelAccess.rule.productsPlaceholder':
    'Select Agent products',
  'pages.protection.modelAccess.rule.reportedAgent': 'Reported Agents',
  'pages.protection.modelAccess.rule.save': 'Save rule',
  'pages.protection.modelAccess.rule.selectEndpoints': 'Select endpoints',
  'pages.protection.modelAccess.rule.selectProducts': 'Select products',
  'pages.protection.modelAccess.rule.selectedEndpoints': 'Specified endpoints',
  'pages.protection.modelAccess.rule.selectedProducts': 'Specified products',
  'pages.protection.modelAccess.rule.unmatchedEndpoint':
    'Unmatched endpoint · {id}',
  'pages.protection.modelAccess.rule.unnamedEndpoint': 'Unnamed endpoint',
  'pages.protection.modelAccess.rule.validateFailed': 'Rule validation failed',
  'pages.protection.modelAccess.ruleAdded':
    'Rule added to draft, not saved yet',
  'pages.protection.modelAccess.ruleAddedNotSaved':
    'Rule added to draft · not saved to the server yet',
  'pages.protection.modelAccess.ruleModified': 'Rule modified, draft not saved',
  'pages.protection.modelAccess.ruleNameExists':
    'Rule name {id} already exists; choose another name',
  'pages.protection.modelAccess.ruleRemovedFromDraft':
    'Removed {id} from draft; until publishing, endpoints still enforce the currently published policy',
  'pages.protection.modelAccess.rules.action': 'Action',
  'pages.protection.modelAccess.rules.addBlockRule': 'Add block rule',
  'pages.protection.modelAccess.rules.addRule': 'Add rule',
  'pages.protection.modelAccess.rules.byInstallId':
    'Matched by installation ID',
  'pages.protection.modelAccess.rules.cannotVerify': 'Cannot verify collection',
  'pages.protection.modelAccess.rules.clearSearch': 'Clear search',
  'pages.protection.modelAccess.rules.collectedAddress': 'Collected address',
  'pages.protection.modelAccess.rules.collectedCount':
    '{count} addresses collected',
  'pages.protection.modelAccess.rules.collectedHelp':
    'Queried against the current address list; rule hosts and ports matched collected addresses.',
  'pages.protection.modelAccess.rules.draftAdded': 'Added in draft',
  'pages.protection.modelAccess.rules.draftModified': 'Modified in draft',
  'pages.protection.modelAccess.rules.edit': 'Edit',
  'pages.protection.modelAccess.rules.emptyDescription':
    'Without rules the policy blocks no addresses. Choose collected addresses from "Model addresses" or manually add domains not collected yet.',
  'pages.protection.modelAccess.rules.emptyTitle': 'No block rules configured',
  'pages.protection.modelAccess.rules.endpoints': 'Applicable endpoints',
  'pages.protection.modelAccess.rules.hosts': 'Hosts / ports',
  'pages.protection.modelAccess.rules.lookupFailedHelp':
    'Address lookup failed; cannot determine whether it is collected.',
  'pages.protection.modelAccess.rules.lookupUnknown':
    'Collection status unknown',
  'pages.protection.modelAccess.rules.missingAssetsRead':
    'Missing assets:read permission; cannot verify whether addresses are collected.',
  'pages.protection.modelAccess.rules.moreHosts': ' and {count} more',
  'pages.protection.modelAccess.rules.name': 'Rule name',
  'pages.protection.modelAccess.rules.noMatch': 'No rules match "{search}".',
  'pages.protection.modelAccess.rules.nonBlockNote':
    'The current policy also contains {count} non-block rules. The new form creates only block rules; legacy allow/observe rules remain displayed with their original actions to avoid accidental deletion or changes when editing.',
  'pages.protection.modelAccess.rules.notCollected': 'Not collected yet',
  'pages.protection.modelAccess.rules.notCollectedHelp':
    'No matching hosts and ports in the current address list; rules and evidence will be linked automatically when the address is collected later.',
  'pages.protection.modelAccess.rules.ops': 'Actions',
  'pages.protection.modelAccess.rules.ports': 'Ports {ports}',
  'pages.protection.modelAccess.rules.products': 'Applicable products',
  'pages.protection.modelAccess.rules.remove': 'Remove',
  'pages.protection.modelAccess.rules.removeBlock': 'Remove block rule',
  'pages.protection.modelAccess.rules.removeBlockTitle':
    'Remove this block rule?',
  'pages.protection.modelAccess.rules.removeCovered':
    'The hosts/ports are still covered by {count} other rules; final handling is decided by the endpoint execution layer, and the console does not infer precedence.',
  'pages.protection.modelAccess.rules.removeDefaultAction':
    'If no other rule covers it, related addresses will use the default action "{action}".',
  'pages.protection.modelAccess.rules.removeDraftOnly':
    'Removal only changes the draft; until publishing, endpoints still enforce the currently published policy.',
  'pages.protection.modelAccess.rules.removeRule': 'Remove rule',
  'pages.protection.modelAccess.rules.removeTitle': 'Remove this rule?',
  'pages.protection.modelAccess.rules.saved': 'Saved',
  'pages.protection.modelAccess.rules.searchAria': 'Search block rules',
  'pages.protection.modelAccess.rules.searchPlaceholder':
    'Search rule, host, product, or source',
  'pages.protection.modelAccess.rules.source': 'Source / collection',
  'pages.protection.modelAccess.rules.sourceCollected':
    'Added from collected address',
  'pages.protection.modelAccess.rules.sourceLegacy': 'Legacy rule',
  'pages.protection.modelAccess.rules.sourceManual': 'Manually added',
  'pages.protection.modelAccess.rules.title': 'Block rules',
  'pages.protection.modelAccess.rules.toolbarHint':
    'Rules added from collected addresses and entered manually appear here. Manually added domains can be saved as drafts and published without collection; rules and evidence are linked automatically when the same address is collected later.',
  'pages.protection.modelAccess.rules.total': '{total} rules',
  'pages.protection.modelAccess.rules.verifying':
    'Verifying collection status…',
  'pages.protection.modelAccess.save.draftSaved':
    'Draft saved as revision #{revision}; delivered to endpoints only after publishing',
  'pages.protection.modelAccess.save.draftSavedCheck':
    'Draft saved as revision #{revision}, not published yet',
  'pages.protection.modelAccess.save.failed': 'Save failed',
  'pages.protection.modelAccess.save.noChanges':
    'Current content matches the saved revision',
  'pages.protection.modelAccess.saveDraft': 'Save draft',
  'pages.protection.modelAccess.scope.allEndpoints': 'All endpoints',
  'pages.protection.modelAccess.scope.allProducts': 'All products',
  'pages.protection.modelAccess.scope.defaultPorts': '80, 443 (default)',
  'pages.protection.modelAccess.scope.endpoints': '{count} specified endpoints',
  'pages.protection.modelAccess.settings.allowlistDesc':
    'When the default action is block, the backend rejects publishing to avoid blocking all unlisted addresses. Change the default to allow and add explicit block rules.',
  'pages.protection.modelAccess.settings.allowlistTitle':
    'Allowlist mode is not enabled',
  'pages.protection.modelAccess.settings.appliedCount': 'Applied {count}',
  'pages.protection.modelAccess.settings.defaultBehavior':
    'Default behavior and execution layers',
  'pages.protection.modelAccess.settings.defaultBehaviorHint':
    'No rule matched, cannot classify at runtime, and policy expiry are three different conditions, each showing the actual action.',
  'pages.protection.modelAccess.settings.defaultBehaviorTitle':
    'Default behavior',
  'pages.protection.modelAccess.settings.draftUnsaved': 'Draft unsaved',
  'pages.protection.modelAccess.settings.expiry': 'Policy expiry',
  'pages.protection.modelAccess.settings.expiryAria': 'Policy expiry behavior',
  'pages.protection.modelAccess.settings.expiryDesc':
    'When endpoints cannot obtain a new policy and the current snapshot expires, the failure mode applies.',
  'pages.protection.modelAccess.settings.expiryHint':
    'Holding rules means fail closed; reverting rules means allow once the policy expires.',
  'pages.protection.modelAccess.settings.failedCount': 'Failed {count}',
  'pages.protection.modelAccess.settings.failedEndpoints':
    '{count} failed to apply; check endpoint logs.',
  'pages.protection.modelAccess.settings.footerNote':
    'Changes only enter the draft; endpoints receive the new policy only after publishing.',
  'pages.protection.modelAccess.settings.invalidDesc':
    'When the default action is block, unclassified addresses cannot be allowed; adjust before validating or publishing.',
  'pages.protection.modelAccess.settings.invalidTitle':
    'This combination does not pass validation',
  'pages.protection.modelAccess.settings.layer': 'Execution layer',
  'pages.protection.modelAccess.settings.layerFooter':
    'Delivery and execution are two states: an execution layer takes effect only after the endpoint actually declares the capability and passes verification. Layers without reported data cannot be judged effective; layers configured off do not execute rules. Only applied/partially applied reports from endpoints enter address execution results.',
  'pages.protection.modelAccess.settings.layerMode': 'Execution mode',
  'pages.protection.modelAccess.settings.layerModeAria':
    '{layer} execution mode',
  'pages.protection.modelAccess.settings.layerOff': 'Configuration off',
  'pages.protection.modelAccess.settings.layerOffStale':
    'Endpoints still report applied; this may be state left by the previous policy.',
  'pages.protection.modelAccess.settings.layerReport': 'Endpoint reports',
  'pages.protection.modelAccess.settings.layersHint':
    'The configuration decides which layers endpoints may execute on; endpoint status comes from endpoint reports. Configuration off, endpoint unsupported, and no reported data are three different states.',
  'pages.protection.modelAccess.settings.layersTitle': 'Execution layers',
  'pages.protection.modelAccess.settings.legacyValue': '{value} (legacy value)',
  'pages.protection.modelAccess.settings.noReport': 'No reported data',
  'pages.protection.modelAccess.settings.partialCount':
    'Partially applied {count}',
  'pages.protection.modelAccess.settings.policyNotLoaded': 'Policy not loaded.',
  'pages.protection.modelAccess.settings.unclassified':
    'Unclassified addresses',
  'pages.protection.modelAccess.settings.unclassifiedAria':
    'Unclassified address action',
  'pages.protection.modelAccess.settings.unclassifiedDesc':
    'Addresses whose ownership cannot be determined at runtime (not the collection state of "manually added but not yet collected").',
  'pages.protection.modelAccess.settings.unclassifiedHint':
    'This field is saved with the policy; current endpoint egress decisions do not read address classification results, and unmatched rules still use the default action above.',
  'pages.protection.modelAccess.settings.unmatched': 'No rule matched',
  'pages.protection.modelAccess.settings.unmatchedAria':
    'Default action when no rule matches',
  'pages.protection.modelAccess.settings.unmatchedDesc':
    'When an address matches no rule, endpoints apply the default action. Allow means permit.',
  'pages.protection.modelAccess.settings.unmatchedHint':
    'Choosing "Block" enables allowlist semantics; the backend does not currently support allowlist publishing, and publishing will fail.',
  'pages.protection.modelAccess.settings.unsupportedCount':
    'Unsupported {count}',
  'pages.protection.modelAccess.settings.unsupportedEndpoints':
    '{count} endpoints unsupported',
  'pages.protection.modelAccess.staleDetail':
    'The latest evidence is from {time}, earlier than the current published revision; it shows endpoint status before publishing and updates when new receipts arrive.',
  'pages.protection.modelAccess.state.loading': 'Loading',
  'pages.protection.modelAccess.state.matchesPublished':
    'Matches published revision',
  'pages.protection.modelAccess.state.notLoaded': 'Not loaded yet',
  'pages.protection.modelAccess.state.savedPendingPublish':
    'Draft saved, pending publish',
  'pages.protection.modelAccess.state.unsaved': 'Unsaved changes',
  'pages.protection.modelAccess.status.blockPublished': 'Published · block',
  'pages.protection.modelAccess.status.draft': 'Draft',
  'pages.protection.modelAccess.status.loading': 'Loading',
  'pages.protection.modelAccess.status.observePublished': 'Published · observe',
  'pages.protection.modelAccess.status.rolledBack': 'Rolled back',
  'pages.protection.modelAccess.status.validated': 'Validated',
  'pages.protection.modelAccess.subtitle':
    'Review model addresses reported by endpoints, or manually add domains, and configure access blocking by endpoint and Agent product.',
  'pages.protection.modelAccess.summary.addressesUnit': 'addresses',
  'pages.protection.modelAccess.summary.aggregated':
    'Aggregating endpoint-reported addresses by host:port',
  'pages.protection.modelAccess.summary.blockRules':
    'Current policy block rules',
  'pages.protection.modelAccess.summary.collected': 'Collected addresses',
  'pages.protection.modelAccess.summary.missingAssetsRead':
    'Missing assets:read permission',
  'pages.protection.modelAccess.summary.rulesNote':
    '{count} rules · actual endpoint revision is subject to receipts',
  'pages.protection.modelAccess.summary.rulesUnit': 'rules',
  'pages.protection.modelAccess.summary.truncated':
    'Based on the first 2000 model identities; may be incomplete',
  'pages.protection.modelAccess.summaryAria': 'Model access control summary',
  'pages.protection.modelAccess.tab.addresses': 'Model addresses',
  'pages.protection.modelAccess.tab.rules': 'Block rules',
  'pages.protection.modelAccess.title': 'Model access control',
  'pages.protection.modelAccess.unpublished': 'Not published yet',
  'pages.protection.modelAccess.validate.button': 'Validate',
  'pages.protection.modelAccess.validate.hasBlock':
    'Validation passed · contains block rules; publishing as observe will not actually block',
  'pages.protection.modelAccess.validate.invalid': 'Policy content is invalid',
  'pages.protection.modelAccess.validate.noBlock':
    'Validation passed · no block rules',
  'pages.protection.modelAccess.validate.success': 'Policy validation passed',
  'pages.protection.modelAccess.withheldHint':
    'Not delivered means the delivery layer did not send egress rules to these endpoints; only endpoints declaring policy:egress:v1=supported receive them.',
  'pages.protection.runtime.context.calculatedAfterSave':
    'Calculated after save',
  'pages.protection.runtime.context.config': 'Configuration',
  'pages.protection.runtime.context.content': 'Content',
  'pages.protection.runtime.context.contextProfileBalanced':
    'balanced (recommended)',
  'pages.protection.runtime.context.contextProfileExtended':
    'extended (longer excerpts)',
  'pages.protection.runtime.context.contextProfileExtra':
    'minimal sends structure only; balanced sends redacted summaries; extended allows longer excerpts.',
  'pages.protection.runtime.context.contextProfileLabel': 'Context profile',
  'pages.protection.runtime.context.contextProfileMinimal':
    'minimal (structure only)',
  'pages.protection.runtime.context.currentSources':
    'The model can currently read: {sources}.',
  'pages.protection.runtime.context.dataPolicyExtra':
    'Sets the upper bound of model context; specific fields are still governed by the content sources below.',
  'pages.protection.runtime.context.dataPolicyLabel':
    'Content collection policy',
  'pages.protection.runtime.context.dataPolicyMetadataOnly':
    'Metadata only (metadata_only)',
  'pages.protection.runtime.context.dataPolicyRedactedExcerpt':
    'Redacted excerpt (redacted_excerpt)',
  'pages.protection.runtime.context.effective': 'Server effective',
  'pages.protection.runtime.context.maxEventsExtra':
    'Upper limit of events selected from session history into the model.',
  'pages.protection.runtime.context.maxEventsLabel': 'Max events',
  'pages.protection.runtime.context.maxEventsRange':
    'Max events must be between 1 and 200',
  'pages.protection.runtime.context.maxEventsRequired': 'Enter the max events',
  'pages.protection.runtime.context.maxInputTokensExtra':
    '0 derives the limit from the judgment model context window; a positive value is an explicit cap. History is trimmed at the limit; current event evidence is never silently dropped.',
  'pages.protection.runtime.context.maxInputTokensLabel':
    'Judgment input limit',
  'pages.protection.runtime.context.maxInputTokensRange':
    'Input limit must be 0 or between 1000 and 1048576 tokens',
  'pages.protection.runtime.context.maxInputTokensRequired':
    'Enter the input limit',
  'pages.protection.runtime.context.memoryExcerptDesc':
    'Historical event excerpts retrieved by relevance',
  'pages.protection.runtime.context.memorySummaryDesc':
    'Session summary index generated by the Worker',
  'pages.protection.runtime.context.metadataOnlyHint':
    'Metadata-only mode sends no prompt body, so the AI cannot judge multi-turn intent; content source settings below are preserved and restored when switching back to redacted excerpts.',
  'pages.protection.runtime.context.profileExtra':
    'Leave empty to use the system default model; the reference must exist as a text model in system settings.',
  'pages.protection.runtime.context.profileLabel': 'Judgment model Profile',
  'pages.protection.runtime.context.syncProfileLabel':
    'Sync judgment model Profile',
  'pages.protection.runtime.context.syncProfileExtra':
    'Used only by synchronous control points; empty reuses the judgment model. Prefer a text profile with a low output cap and independent concurrency.',
  'pages.protection.runtime.context.routingSubtitle':
    'Async deep analysis uses the judgment model; sync control points can use a dedicated low-latency model',
  'pages.protection.runtime.context.routingTitle':
    'Model routing and content policy',
  'pages.protection.runtime.context.ruleObservationDesc':
    'Detector reason/evidence, treated as untrusted content',
  'pages.protection.runtime.context.scopeSubtitle':
    'Controls how much history the model can see and the input limit per judgment',
  'pages.protection.runtime.context.scopeTitle': 'Context scope and length',
  'pages.protection.runtime.context.sourcesNote':
    'The third column "server effective" is calculated from the saved configuration and may be narrowed by the content collection policy. Tool output bodies do not currently enter model input; choosing "redacted excerpt" still processes summaries only.',
  'pages.protection.runtime.context.sourcesSubtitle':
    'Control what the model can read per field; body sources are unavailable in metadata-only mode',
  'pages.protection.runtime.context.sourcesTitle': 'Content sources',
  'pages.protection.runtime.context.toolInputDesc': 'Tool call parameters',
  'pages.protection.runtime.context.toolResultDesc':
    'Tool results; bodies are not used as model input and are processed as summaries at most',
  'pages.protection.runtime.context.userPromptDesc':
    'Prompts and dialogue snippets from the current session',
  'pages.protection.runtime.execution.asyncDescription':
    'After alerts are generated, the Worker calls the AI asynchronously to produce judgments and response suggestions. Async results do not change runtime actions that already occurred, nor revoke blocks already executed.',
  'pages.protection.runtime.execution.asyncOffNote':
    'After disabling, new async judgment tasks are not queued; existing results are kept and alerts still show detection results.',
  'pages.protection.runtime.execution.asyncSubtitle':
    'The Worker analyzes generated alerts and only provides suggestions',
  'pages.protection.runtime.execution.asyncTitle': 'Async alert judgment',
  'pages.protection.runtime.execution.blockScope': 'Block scope',
  'pages.protection.runtime.execution.blockScopeValue':
    'Next controlled action',
  'pages.protection.runtime.execution.canaryExtra':
    'Stable sampling by SHA-256 hash of event request content; 0 or 100 means all events.',
  'pages.protection.runtime.execution.canaryLabel': 'Canary coverage',
  'pages.protection.runtime.execution.canaryOffNote':
    'Affects model calls only when sync fallback is enabled; the current percentage is preserved.',
  'pages.protection.runtime.execution.canaryRange':
    'Coverage must be between 0 and 100',
  'pages.protection.runtime.execution.canaryRequired':
    'Enter the coverage percentage',
  'pages.protection.runtime.execution.disabled': 'Disabled',
  'pages.protection.runtime.execution.enabled': 'Enabled',
  'pages.protection.runtime.execution.failureModeClosed':
    'Fail closed: deny action',
  'pages.protection.runtime.execution.failureModeClosedHint':
    'Fail closed denies actions only when the runtime policy is in block mode and shadow is off.',
  'pages.protection.runtime.execution.failureModeKeptHint':
    'The value is preserved while sync judgment is off and takes effect when re-enabled.',
  'pages.protection.runtime.execution.failureModeLabel': 'Failure mode',
  'pages.protection.runtime.execution.failureModeObserve':
    'Observe: keep original decision',
  'pages.protection.runtime.execution.minConfidenceExtra':
    'Only malicious conclusions at or above this confidence can block; below the threshold only suggestions are kept.',
  'pages.protection.runtime.execution.minConfidenceLabel': 'Minimum confidence',
  'pages.protection.runtime.execution.minConfidenceRange':
    'Confidence must be between 0 and 1',
  'pages.protection.runtime.execution.minConfidenceRequired':
    'Enter the minimum confidence',
  'pages.protection.runtime.execution.noRuntimeChange':
    'Does not change runtime actions',
  'pages.protection.runtime.execution.off': 'Off',
  'pages.protection.runtime.execution.on': 'On',
  'pages.protection.runtime.execution.riskConfiguredShadow':
    'Threshold configured; not enforced in shadow mode',
  'pages.protection.runtime.execution.riskDescription':
    'The session risk score (0–100) covers cumulative risk across the whole session and is calculated and validated separately from per-call model confidence (0–1). This path reads the session risk cache written by the Backend and does not depend on the sync AI switch; it does not block in shadow mode or when the cache is unavailable.',
  'pages.protection.runtime.execution.riskDisabled':
    'Session risk blocking is currently disabled',
  'pages.protection.runtime.execution.riskEnabled':
    'Enabled: block when risk score ≥ {threshold}',
  'pages.protection.runtime.execution.riskSubtitle':
    'Decides whether to block the next step based on cumulative session risk',
  'pages.protection.runtime.execution.riskThresholdExtra':
    '0 disables session risk blocking.',
  'pages.protection.runtime.execution.riskThresholdLabel':
    'Risk score threshold',
  'pages.protection.runtime.execution.riskThresholdRange':
    'Risk threshold must be between 0 and 100',
  'pages.protection.runtime.execution.riskThresholdRequired':
    'Enter the risk threshold',
  'pages.protection.runtime.execution.riskTitle':
    'Session risk block threshold',
  'pages.protection.runtime.execution.sampleTarget': 'Sampling target',
  'pages.protection.runtime.execution.sampleTargetValue':
    'Event requests, not endpoint count',
  'pages.protection.runtime.execution.scoreRange': 'Score range',
  'pages.protection.runtime.execution.shadowCanBlock':
    'Off, can participate in blocking',
  'pages.protection.runtime.execution.shadowDescription':
    'Shadow mode still records model conclusions, but results are not actionable; sync blocking, fail closed, and session risk blocking do not change real actions. Canary only decides which events enter synchronous model calls.',
  'pages.protection.runtime.execution.shadowHelp':
    'Shadow mode is an execution-semantics switch, independent of sync or async: when on, both sync and async judgments still record conclusions, but no conclusion changes real actions.',
  'pages.protection.runtime.execution.shadowLabel': 'Shadow mode',
  'pages.protection.runtime.execution.shadowOff': 'Enforce',
  'pages.protection.runtime.execution.shadowOn': 'Shadow on',
  'pages.protection.runtime.execution.shadowRecordOnly': 'On, record only',
  'pages.protection.runtime.execution.shadowSubtitle':
    'Controls whether model suggestions change real actions and which events sync judgment covers',
  'pages.protection.runtime.execution.shadowTitle':
    'Shadow mode and canary scope',
  'pages.protection.runtime.execution.syncDescription':
    'When the detection chain already yields a block decision, it executes directly without calling the model; when there is no decision or only an allow, the synchronous AI is called before the action executes. The session waits for the model result, bounded by the judgment timeout. When the runtime policy is not in block mode, model conclusions are only recorded and never block.',
  'pages.protection.runtime.execution.syncOffNote':
    'Sync fallback is currently off: timeout, confidence, and failure mode are preserved but not used in execution; sessions do not wait for the model.',
  'pages.protection.runtime.execution.syncSubtitle':
    'Calls the model before action execution when detection has no decision',
  'pages.protection.runtime.execution.syncTitle': 'Sync fallback judgment',
  'pages.protection.runtime.execution.timeoutExtra':
    'The endpoint trims this value to the remaining budget of a single Hook; 2500 ms matches the sync model budget reserved by the endpoint.',
  'pages.protection.runtime.execution.timeoutLabel': 'Judgment timeout',
  'pages.protection.runtime.execution.timeoutRange':
    'Judgment timeout must be between 100 and 180000 ms',
  'pages.protection.runtime.execution.timeoutRequired':
    'Enter the judgment timeout',
  'pages.protection.runtime.execution.trigger': 'Trigger condition',
  'pages.protection.runtime.execution.triggerValue': 'Risk score ≥ threshold',
  'pages.protection.runtime.execution.workerAsync': 'Worker async',
  'pages.protection.runtime.execution.zeroMeaning': 'Meaning of 0',
  'pages.protection.runtime.execution.zeroMeaningValue':
    'No session risk blocking',
  'pages.protection.runtime.impact.asyncOffDetail':
    'Subsequent alerts are no longer queued for async judgment; existing results are kept.',
  'pages.protection.runtime.impact.asyncOffTitle':
    'Disable async alert judgment',
  'pages.protection.runtime.impact.asyncOnDetail':
    'After alerts are generated, the Worker calls the model and only outputs judgments and response suggestions without changing runtime actions that already occurred.',
  'pages.protection.runtime.impact.asyncOnTitle': 'Enable async alert judgment',
  'pages.protection.runtime.impact.canaryDetail':
    'Sampling ratio changes from {before}% to {after}%; {scope} enter sync judgment. Sampling is by event content hash, not endpoint count.',
  'pages.protection.runtime.impact.canaryNarrowTitle':
    'Reduce sync judgment canary',
  'pages.protection.runtime.impact.canaryScopeAll': 'All events',
  'pages.protection.runtime.impact.canaryScopePercent': '{percent}% of events',
  'pages.protection.runtime.impact.canaryWidenTitle':
    'Expand sync judgment canary',
  'pages.protection.runtime.impact.dataPolicyDigestDetail':
    'Allows sending redacted body excerpts to the model; specific fields remain constrained by content source configuration.',
  'pages.protection.runtime.impact.dataPolicyDigestTitle':
    'Model context switched to redacted excerpts',
  'pages.protection.runtime.impact.dataPolicyMetadataDetail':
    'No longer sends prompt bodies to the model; multi-turn intent judgment degrades.',
  'pages.protection.runtime.impact.dataPolicyMetadataTitle':
    'Model context switched to metadata only',
  'pages.protection.runtime.impact.failureClosedDetail':
    'When the model times out or the call fails, denies this action if the original runtime policy is in block mode and shadow is off.',
  'pages.protection.runtime.impact.failureClosedTitle':
    'Failure handling switched to fail closed',
  'pages.protection.runtime.impact.failureObserveDetail':
    'When the model times out or the call fails, keeps the original decision and records the coverage gap.',
  'pages.protection.runtime.impact.failureObserveTitle':
    'Failure handling switched to observe',
  'pages.protection.runtime.impact.memoryOffDetail':
    'No longer collects or reads new memory snapshots; existing memory is cleaned up per data retention policy.',
  'pages.protection.runtime.impact.memoryOffTitle': 'Disable session memory',
  'pages.protection.runtime.impact.memoryOnDetail':
    'Starts collecting bounded session memory for subsequent judgments; existing sessions are not backfilled.',
  'pages.protection.runtime.impact.memoryOnTitle': 'Enable session memory',
  'pages.protection.runtime.impact.riskAdjustDetail':
    'Threshold changes from {before} to {after}.',
  'pages.protection.runtime.impact.riskAdjustTitle':
    'Adjust session risk block threshold',
  'pages.protection.runtime.impact.riskDisableDetail':
    'Subsequent actions are no longer blocked by session risk score.',
  'pages.protection.runtime.impact.riskDisableTitle':
    'Disable session risk blocking',
  'pages.protection.runtime.impact.riskEnableDetail':
    'Blocks the next controlled action when the session risk score reaches {threshold}; this path does not depend on the sync AI switch.',
  'pages.protection.runtime.impact.riskEnableTitle':
    'Enable session risk blocking',
  'pages.protection.runtime.impact.semanticModePrimaryDetail':
    'Semantic findings enter alerting, session risk, and judgment execution paths.',
  'pages.protection.runtime.impact.semanticModePrimaryTitle':
    'Semantic detection switched to Primary',
  'pages.protection.runtime.impact.semanticModeShadowDetail':
    'Semantic findings are stored for display only and do not change alerts, risk scores, or blocking.',
  'pages.protection.runtime.impact.semanticModeShadowTitle':
    'Semantic detection switched to Shadow',
  'pages.protection.runtime.impact.semanticOffDetail':
    'Subsequent events no longer run the semantic detection model.',
  'pages.protection.runtime.impact.semanticOffTitle':
    'Disable semantic detection',
  'pages.protection.runtime.impact.semanticOnDetail':
    'Runs the semantic model per the detection plan; whether conclusions enter execution depends on the run mode.',
  'pages.protection.runtime.impact.semanticOnTitle':
    'Enable semantic detection',
  'pages.protection.runtime.impact.shadowEnforceDetail':
    'Model conclusions that meet confidence and failure-mode requirements can now participate in real blocking.',
  'pages.protection.runtime.impact.shadowEnforceTitle':
    'Switch shadow mode to enforcement',
  'pages.protection.runtime.impact.shadowOffDetail':
    'Sync judgment and session risk blocking are both currently disabled, so real actions do not change for now; enabling either path will follow the new configuration.',
  'pages.protection.runtime.impact.shadowOffTitle': 'Disable shadow mode',
  'pages.protection.runtime.impact.shadowOnDetail':
    'Model conclusions are still recorded but no longer change real actions; sync blocking, fail closed, and session risk blocking are not executed.',
  'pages.protection.runtime.impact.shadowOnTitle': 'Switch to shadow mode',
  'pages.protection.runtime.impact.summaryOffDetail':
    'Subsequent sessions no longer generate new summary indexes.',
  'pages.protection.runtime.impact.summaryOffTitle': 'Disable semantic summary',
  'pages.protection.runtime.impact.summaryOnDetail':
    'The Worker generates summary indexes asynchronously to supplement judgment context.',
  'pages.protection.runtime.impact.summaryOnTitle': 'Enable semantic summary',
  'pages.protection.runtime.impact.syncOffDetail':
    'Subsequent events no longer call the sync model; entered thresholds and timeout values are preserved.',
  'pages.protection.runtime.impact.syncOffTitle':
    'Disable sync fallback judgment',
  'pages.protection.runtime.impact.syncOnDetail':
    'When detection has no decision, the model is called before action execution; the session waits at most {timeout} ms.',
  'pages.protection.runtime.impact.syncOnTitle':
    'Enable sync fallback judgment',
  'pages.protection.runtime.memory.aria': 'Session memory',
  'pages.protection.runtime.memory.association': 'Association',
  'pages.protection.runtime.memory.associationValue':
    'Organization + endpoint + Agent product + native session ID',
  'pages.protection.runtime.memory.contextLimit': 'Memory context limit',
  'pages.protection.runtime.memory.contextLimitExtra':
    'Fixed keys and intents are never trimmed to meet this limit.',
  'pages.protection.runtime.memory.contextLimitLabel': 'Memory context limit',
  'pages.protection.runtime.memory.contextLimitRequired':
    'Enter the memory context limit',
  'pages.protection.runtime.memory.disabledNote':
    'Session memory is currently off: no new memory projections are collected and no memory snapshots are read; existing memory is cleaned up per data retention policy and judgments fall back to the original event window.',
  'pages.protection.runtime.memory.eventCount': '{count} events',
  'pages.protection.runtime.memory.expiry': 'Expiry',
  'pages.protection.runtime.memory.expiryValue':
    'No later than the source event retention period; retention days are not configured separately on this page',
  'pages.protection.runtime.memory.merge': 'Fragment merging',
  'pages.protection.runtime.memory.mergeValue':
    'Hook and Mods fragments are merged by native session and deduplicated',
  'pages.protection.runtime.memory.paramsKeptNote':
    'Values are preserved and take effect immediately after session memory is re-enabled.',
  'pages.protection.runtime.memory.paramsSubtitle':
    'Affects judgment context only while session memory is enabled',
  'pages.protection.runtime.memory.paramsTitle': 'Memory read parameters',
  'pages.protection.runtime.memory.pathAlert': 'Alert judgment',
  'pages.protection.runtime.memory.pathContinuous':
    'Continuous session judgment',
  'pages.protection.runtime.memory.pathSync': 'Sync judgment',
  'pages.protection.runtime.memory.pathsNote':
    'Memory serves only as bounded context and does not replace original event evidence. Sync judgment still uses the current request event as its evidence source; when snapshots are unavailable, context is built from the original event window.',
  'pages.protection.runtime.memory.pathsSubtitle':
    'Memory snapshots are preferred when available; otherwise fall back to the original event window',
  'pages.protection.runtime.memory.pathsTitle': 'Affected judgment paths',
  'pages.protection.runtime.memory.range1000to32000':
    'Must be between 1000 and 32000 tokens',
  'pages.protection.runtime.memory.range1to100': 'Must be between 1 and 100',
  'pages.protection.runtime.memory.range1to200': 'Must be between 1 and 200',
  'pages.protection.runtime.memory.recentWindow': 'Recent window',
  'pages.protection.runtime.memory.recentWindowExtra':
    'Number of recent events read during continuous judgment.',
  'pages.protection.runtime.memory.recentWindowLabel': 'Recent window events',
  'pages.protection.runtime.memory.recentWindowRequired':
    'Enter the window event count',
  'pages.protection.runtime.memory.relevanceExtra':
    'Upper limit after merging matches from tools, paths, URLs, commands, and full-text search.',
  'pages.protection.runtime.memory.relevanceLabel': 'Relevance event limit',
  'pages.protection.runtime.memory.relevanceLimit': 'Relevance limit',
  'pages.protection.runtime.memory.relevanceRequired':
    'Enter the relevance limit',
  'pages.protection.runtime.memory.subtitle':
    'Aggregates historical events by native session to provide bounded context for judgments',
  'pages.protection.runtime.memory.title':
    'Session association and memory scope',
  'pages.protection.runtime.modelProfile.defaultMark': ' (default)',
  'pages.protection.runtime.modelProfile.defaultModel': 'System default model',
  'pages.protection.runtime.modelProfile.loadFailedPlaceholder':
    'Cannot read the model Profile catalog; you can enter a Profile ID manually',
  'pages.protection.runtime.modelProfile.loading':
    'Reading model Profile catalog',
  'pages.protection.runtime.modelProfile.missingProfile':
    '{value} (not in model configuration)',
  'pages.protection.runtime.modelProfile.noEmbedding':
    'No embedding Profile yet; add one under "System settings → Model configuration"',
  'pages.protection.runtime.modelProfile.noText':
    'No text model Profile yet; add one under "System settings → Model configuration"',
  'pages.protection.runtime.overview.activity':
    'Last {hours} h: {succeeded} judgments, {paused} paused by budget protection, {failed} failed',
  'pages.protection.runtime.overview.async': 'Async judgment',
  'pages.protection.runtime.overview.blocking': 'Automatic blocking',
  'pages.protection.runtime.overview.budgetNote':
    'Some sessions hit budget protection and judgment is degraded; it recovers automatically when the window ends, no action needed.',
  'pages.protection.runtime.overview.latest': 'Latest: {time}',
  'pages.protection.runtime.overview.latencyHint':
    'Async detection never blocks actions; synchronous judgment calls the model before the action runs, adding latency and bounded by the judgment timeout; automatic blocking requires synchronous judgment.',
  'pages.protection.runtime.overview.state.async': 'Detecting · async only',
  'pages.protection.runtime.overview.state.off': 'Not enabled',
  'pages.protection.runtime.overview.state.protect':
    'Detecting · automatic blocking',
  'pages.protection.runtime.overview.state.sync': 'Detecting · sync only',
  'pages.protection.runtime.overview.state.sync_async':
    'Detecting · sync + async',
  'pages.protection.runtime.overview.subtitle':
    'Three switches: async judgment, synchronous judgment before actions, and automatic blocking on detected risk.',
  'pages.protection.runtime.overview.sync': 'Synchronous judgment',
  'pages.protection.runtime.overview.title': 'Protection status',
  'pages.protection.runtime.preview.actionCanBlock':
    'Can block when conditions are met',
  'pages.protection.runtime.preview.actionNoChange':
    'Does not change real actions',
  'pages.protection.runtime.preview.actionRecordOnly':
    'Record only, no action change',
  'pages.protection.runtime.preview.aiAsyncOnly': 'Async only',
  'pages.protection.runtime.preview.aiNone': 'No AI calls',
  'pages.protection.runtime.preview.aiSyncAsync': 'Sync + async',
  'pages.protection.runtime.preview.aiSyncOnly': 'Sync only',
  'pages.protection.runtime.preview.async': 'Async judgment',
  'pages.protection.runtime.preview.asyncOff':
    'Does not generate async AI judgments; alerts are shown per detection results.',
  'pages.protection.runtime.preview.asyncOn':
    'After alerts are generated, the Worker calls the AI asynchronously to produce judgments and response suggestions; runtime actions that already occurred are not changed, and blocks are not revoked.',
  'pages.protection.runtime.preview.canarySampled':
    'Sync judgment samples only about {percent}% of events, with stable sampling by event content hash.',
  'pages.protection.runtime.preview.context': 'Model context',
  'pages.protection.runtime.preview.decision': 'Detection decision',
  'pages.protection.runtime.preview.decisionBlocked':
    'Detection already returned a block: execute directly without calling sync AI judgment.',
  'pages.protection.runtime.preview.decisionContinue':
    'Detection has no decision or only an allow: do not call the sync AI and continue with detection results.',
  'pages.protection.runtime.preview.decisionSync':
    'Detection has no decision or only an allow: call the sync AI before action execution; the session waits at most {timeout} ms.',
  'pages.protection.runtime.preview.draftTag': 'Draft behavior preview',
  'pages.protection.runtime.preview.failure': 'Timeout and failure',
  'pages.protection.runtime.preview.failureClosed':
    'Over {timeout} ms or call failure: fail closed; deny this action only when the runtime policy is in block mode and shadow is off.',
  'pages.protection.runtime.preview.failureDisabled':
    'Sync judgment is off; timeout and failure handling do not participate in execution.',
  'pages.protection.runtime.preview.failureObserve':
    'Over {timeout} ms or call failure: keep the original decision and record the coverage gap.',
  'pages.protection.runtime.preview.failureShadowNote':
    'In shadow mode fail closed does not deny actions: model timeout or failure only records the gap and allows the original decision.',
  'pages.protection.runtime.preview.footerNote':
    'The preview only explains confirmed configuration semantics. After saving, subsequent events are processed by the Backend under the new configuration and endpoints apply it after the next policy sync; actual execution results are subject to endpoint reports.',
  'pages.protection.runtime.preview.liveUpdate':
    'Updates with the form even without saving',
  'pages.protection.runtime.preview.metadataOnlyNote':
    'Metadata-only mode: no prompt bodies are sent to the model, so the AI cannot judge multi-turn intent; visible fields follow the actual sources returned by the server.',
  'pages.protection.runtime.preview.modelAsyncOnly':
    'Model conclusions only feed alert judgment and response suggestions, without changing runtime actions that already occurred.',
  'pages.protection.runtime.preview.modelCanBlock':
    'Only malicious conclusions with confidence ≥ {confidence} can escalate to blocking; below the threshold only suggestions are recorded and actions are unchanged.',
  'pages.protection.runtime.preview.modelDisabled':
    'AI judgment is currently disabled; no model calls will be made.',
  'pages.protection.runtime.preview.modelVerdict': 'Model conclusion',
  'pages.protection.runtime.preview.risk': 'Session risk',
  'pages.protection.runtime.preview.riskDisabled':
    'Threshold 0: no session risk blocking of the next action.',
  'pages.protection.runtime.preview.riskEnabled':
    'Block the next controlled action when session risk score ≥ {threshold}; if the cache is unavailable or expired, record the gap and do not block this time.',
  'pages.protection.runtime.preview.riskShadowNote':
    'Shadow mode disables session risk blocking: the threshold is still saved but does not currently change real actions.',
  'pages.protection.runtime.preview.riskShadowSuffix':
    'Not enforced in shadow mode.',
  'pages.protection.runtime.preview.semantic': 'Semantic detection',
  'pages.protection.runtime.preview.semanticPrimary':
    'Primary: semantic findings enter alerting, session risk, and judgment execution paths.',
  'pages.protection.runtime.preview.semanticShadow':
    'Shadow: semantic findings are stored for display only and do not change alerts, risk scores, or blocking.',
  'pages.protection.runtime.preview.shadow': 'Shadow mode',
  'pages.protection.runtime.preview.shadowOff':
    'Off: qualifying model conclusions can participate in real blocking.',
  'pages.protection.runtime.preview.shadowOn':
    'On: model suggestions are still recorded but do not change real actions; sync blocking, fail closed, and session risk blocking are not executed.',
  'pages.protection.runtime.preview.timeoutBudgetNote':
    'The actual wait may be cut off by the endpoint budget: the endpoint trims the judgment timeout to the remaining request budget of a single Hook, and the configured value is only the upper bound.',
  'pages.protection.runtime.preview.title': 'Behavior preview',
  'pages.protection.runtime.preview.waitNoModel':
    'Session does not wait for the model',
  'pages.protection.runtime.preview.waitWithModel':
    'Session waits at most {timeout} ms',
  'pages.protection.runtime.semantic.actionsColumn': 'Actions',
  'pages.protection.runtime.semantic.aria': 'Semantic detection',
  'pages.protection.runtime.semantic.cancel': 'Cancel',
  'pages.protection.runtime.semantic.configure': 'Configure',
  'pages.protection.runtime.semantic.confirm': 'OK',
  'pages.protection.runtime.semantic.disabledNote':
    'Semantic detection is currently off: the semantic model does not run and no family-level findings are produced; the scene parameters below are preserved and take effect when re-enabled.',
  'pages.protection.runtime.semantic.disabledShort': 'Not enabled',
  'pages.protection.runtime.semantic.done': 'Done',
  'pages.protection.runtime.semantic.enabledShort': 'Enabled',
  'pages.protection.runtime.semantic.masterOff': 'Master switch off',
  'pages.protection.runtime.semantic.modeExtra':
    'Shadow only stores results; Primary enters alerting and judgment execution paths.',
  'pages.protection.runtime.semantic.modeLabel': 'Run mode',
  'pages.protection.runtime.semantic.modePrimary': 'Primary (main path)',
  'pages.protection.runtime.semantic.modeShadow': 'Shadow (shadow)',
  'pages.protection.runtime.semantic.paramsColumn': 'Current settings',
  'pages.protection.runtime.semantic.primaryTag':
    'Primary: findings enter alerting, session risk, and judgment execution paths',
  'pages.protection.runtime.semantic.product.add': 'Add product override',
  'pages.protection.runtime.semantic.product.benignTooltip':
    'Confidence when the model finds no risk; does not mean safe',
  'pages.protection.runtime.semantic.product.column': 'Product',
  'pages.protection.runtime.semantic.product.deepFacts': 'Deep fact count',
  'pages.protection.runtime.semantic.product.delete': 'Delete',
  'pages.protection.runtime.semantic.product.deleteDescription':
    'After deletion the product uses the base detection plan; takes effect after clicking "Save configuration" on the page.',
  'pages.protection.runtime.semantic.product.deleteTitle':
    'Delete this product override?',
  'pages.protection.runtime.semantic.product.edit': 'Edit',
  'pages.protection.runtime.semantic.product.editTitle':
    'Edit product override: {product}',
  'pages.protection.runtime.semantic.product.empty':
    'No product-level overrides configured; all products use the base detection plan',
  'pages.protection.runtime.semantic.product.exists':
    'This product already has an override',
  'pages.protection.runtime.semantic.product.fastFacts': 'Fast fact count',
  'pages.protection.runtime.semantic.product.formEmpty':
    'Product code cannot be empty',
  'pages.protection.runtime.semantic.product.formLabel': 'Product code',
  'pages.protection.runtime.semantic.product.formMax':
    'Product code can be at most 64 characters',
  'pages.protection.runtime.semantic.product.formPlaceholder':
    'e.g. claude-code',
  'pages.protection.runtime.semantic.product.formRequired':
    'Enter a product code',
  'pages.protection.runtime.semantic.product.formTooltip':
    'Corresponds to agent_product in events, e.g. claude-code',
  'pages.protection.runtime.semantic.product.minConfidence':
    'Minimum confidence',
  'pages.protection.runtime.semantic.product.mode': 'Run mode',
  'pages.protection.runtime.semantic.product.note':
    'A product override is a complete plan snapshot matched exactly by agent_product (case-insensitive, trimmed). Adding, editing, or deleting only modifies the current form and takes effect after clicking "Save configuration" on the page.',
  'pages.protection.runtime.semantic.product.riskGating': 'Risk gating',
  'pages.protection.runtime.semantic.product.sampling': 'Sampling',
  'pages.protection.runtime.semantic.product.samplingLabel': 'Sampling ratio',
  'pages.protection.runtime.semantic.product.samplingTooltip':
    '0/100 means all events; high-risk facts always enter analysis',
  'pages.protection.runtime.semantic.product.subtitle':
    'Override the base plan by Agent product; products without an override use the base plan',
  'pages.protection.runtime.semantic.product.title':
    'Product-level detection plans',
  'pages.protection.runtime.semantic.product.tokenBudget':
    'Session token budget',
  'pages.protection.runtime.semantic.range0to1': 'Must be between 0 and 1',
  'pages.protection.runtime.semantic.range0to10': 'Must be between 0 and 10',
  'pages.protection.runtime.semantic.range0to100': 'Must be between 0 and 100',
  'pages.protection.runtime.semantic.range1000to10m':
    '0 means automatic, or enter 1000–10000000',
  'pages.protection.runtime.semantic.range1to16': 'Must be between 1 and 16',
  'pages.protection.runtime.semantic.range1to200': 'Must be between 1 and 200',
  'pages.protection.runtime.semantic.range1to3': 'Must be between 1 and 3',
  'pages.protection.runtime.semantic.range1to500': 'Must be between 1 and 500',
  'pages.protection.runtime.semantic.riskGating': 'Risk gating',
  'pages.protection.runtime.semantic.riskGatingExtra':
    'Skips low-information events; instructional content in tool results, sensitive sources, and outbound sinks must enter analysis.',
  'pages.protection.runtime.semantic.scene.baselineName': 'Behavior baseline',
  'pages.protection.runtime.semantic.scene.baselinePurpose':
    'Compares against historical session behavior to identify actions that deviate from the baseline.',
  'pages.protection.runtime.semantic.scene.benignConfidence':
    'Benign confidence',
  'pages.protection.runtime.semantic.scene.benignConfidenceExtra':
    'Confidence when the model finds no risk; does not mean safe.',
  'pages.protection.runtime.semantic.scene.budgetName': 'Budget and sampling',
  'pages.protection.runtime.semantic.scene.budgetPurpose':
    'Limits model calls per turn, session token consumption, and detection coverage.',
  'pages.protection.runtime.semantic.scene.budgetSummary':
    '{calls} per turn · sampling {percent}%',
  'pages.protection.runtime.semantic.scene.confidenceName':
    'Confidence and conclusion limit',
  'pages.protection.runtime.semantic.scene.confidencePurpose':
    'Controls the minimum confidence for conclusions to enter alerting/execution and the maximum output count per run.',
  'pages.protection.runtime.semantic.scene.confidenceSummary':
    'Min {confidence} · {findings} per run',
  'pages.protection.runtime.semantic.scene.counterfactualEnabled':
    'Enable counterfactual',
  'pages.protection.runtime.semantic.scene.counterfactualName':
    'Counterfactual signals',
  'pages.protection.runtime.semantic.scene.counterfactualPurpose':
    'Validates source→sink paths for high-risk conclusions to reduce false positives.',
  'pages.protection.runtime.semantic.scene.criticExtra':
    'Must not be the sole basis for an alert.',
  'pages.protection.runtime.semantic.scene.criticName': 'Metadata Critic',
  'pages.protection.runtime.semantic.scene.criticPurpose':
    'Provides a second opinion from metadata alone; disabled by default.',
  'pages.protection.runtime.semantic.scene.deepEnabled': 'Enable Deep',
  'pages.protection.runtime.semantic.scene.deepMaxFacts': 'Deep fact limit',
  'pages.protection.runtime.semantic.scene.deepName': 'Deep semantic analysis',
  'pages.protection.runtime.semantic.scene.deepPurpose':
    'Performs full family-level analysis for high-risk or fact-rich sessions.',
  'pages.protection.runtime.semantic.scene.embeddingExtra':
    'Choose a model Profile with kind=embedding in system settings.',
  'pages.protection.runtime.semantic.scene.embeddingName':
    'Embedding semantic matching',
  'pages.protection.runtime.semantic.scene.embeddingPlaceholder':
    'Leave empty to use local embedding',
  'pages.protection.runtime.semantic.scene.embeddingPurpose':
    'Provides a vector model for L2 semantic similarity; leave empty to use the local feature-hash.',
  'pages.protection.runtime.semantic.scene.fastEnabled': 'Enable Fast',
  'pages.protection.runtime.semantic.scene.fastMaxFacts': 'Fast fact limit',
  'pages.protection.runtime.semantic.scene.fastName': 'Fast semantic scan',
  'pages.protection.runtime.semantic.scene.fastPurpose':
    'Performs quick risk identification on current facts to decide whether Deep analysis is needed.',
  'pages.protection.runtime.semantic.scene.flowLimit': 'Flow limit',
  'pages.protection.runtime.semantic.scene.flowLimitExtra':
    'Bounded by the model call budget.',
  'pages.protection.runtime.semantic.scene.localFeatureHash':
    'Local feature-hash',
  'pages.protection.runtime.semantic.scene.maxCallsPerTurn':
    'Model calls per turn',
  'pages.protection.runtime.semantic.scene.maxFacts': 'At most {count} facts',
  'pages.protection.runtime.semantic.scene.maxFindingsLabel':
    'Max conclusions per run',
  'pages.protection.runtime.semantic.scene.maxFlows': 'At most {count} flows',
  'pages.protection.runtime.semantic.scene.minConfidence': 'Minimum confidence',
  'pages.protection.runtime.semantic.scene.samplingExtra':
    '0/100 means all events; high-risk facts always enter analysis.',
  'pages.protection.runtime.semantic.scene.samplingLabel':
    'Detection sampling ratio',
  'pages.protection.runtime.semantic.scene.sessionTokenBudget':
    'Session token budget',
  'pages.protection.runtime.semantic.scene.sessionTokenBudgetHint':
    'Measured over a rolling one hour. 0 derives the budget from the judgment model context window (at least 240k tokens); above it, passes degrade to fast incremental analysis. The session_end pass is exempt and the window recovers automatically.',
  'pages.protection.runtime.semantic.scene.sessionTokenBudgetAuto': 'Auto',
  'pages.protection.runtime.semantic.scene.taintExtra':
    'L0/L1 are deterministic analysis and do not depend on the model.',
  'pages.protection.runtime.semantic.scene.taintName': 'Semantic taint',
  'pages.protection.runtime.semantic.scene.taintPurpose':
    'Tracks propagation from untrusted sources to sensitive sinks.',
  'pages.protection.runtime.semantic.sceneColumn': 'Scene',
  'pages.protection.runtime.semantic.sceneDrawerDisabled':
    'The semantic detection master switch is off; the parameters below are preserved but not used in execution.',
  'pages.protection.runtime.semantic.sceneDrawerTitle': 'Configure: {name}',
  'pages.protection.runtime.semantic.scenesSubtitle':
    'Scenes are managed as rows; detailed parameters expand in a drawer',
  'pages.protection.runtime.semantic.scenesTitle':
    'Detection scenes and input scope',
  'pages.protection.runtime.semantic.shadowTag':
    'Shadow: findings are stored for display only and do not change alerts, risk scores, or blocking',
  'pages.protection.runtime.semantic.stat.callsPerTurn': 'Model calls per turn',
  'pages.protection.runtime.semantic.stat.deepFacts': 'Deep fact limit',
  'pages.protection.runtime.semantic.stat.disabled': 'Off',
  'pages.protection.runtime.semantic.stat.enabled': 'On',
  'pages.protection.runtime.semantic.stat.fastFacts': 'Fast fact limit',
  'pages.protection.runtime.semantic.stat.maxFindings':
    'Max conclusions per run',
  'pages.protection.runtime.semantic.stat.sampling': 'Detection sampling',
  'pages.protection.runtime.semantic.stat.samplingNote':
    '0/100 means all events',
  'pages.protection.runtime.semantic.stat.tokenBudget': 'Session token budget',
  'pages.protection.runtime.semantic.statusColumn': 'Status',
  'pages.protection.runtime.semantic.statusSubtitle':
    'Full-chain AI semantic detection; whether conclusions enter execution depends on the run mode',
  'pages.protection.runtime.semantic.statusTitle': 'Semantic detection status',
  'pages.protection.runtime.semantic.unitItems': 'items',
  'pages.protection.runtime.semantic.unitTimes': 'calls',
  'pages.protection.runtime.shared.activeSources': 'Can read {sources}',
  'pages.protection.runtime.shared.metadataOnly':
    'Metadata only; no prompt bodies sent, so the AI cannot judge multi-turn intent',
  'pages.protection.runtime.shared.noBody': 'No body content sent',
  'pages.protection.runtime.shared.source.memoryExcerpt':
    'Session memory excerpt',
  'pages.protection.runtime.shared.source.memorySummary': 'Memory summary',
  'pages.protection.runtime.shared.source.ruleObservation':
    'Detection observation text',
  'pages.protection.runtime.shared.source.toolInput': 'Tool input',
  'pages.protection.runtime.shared.source.toolOutput': 'Tool output',
  'pages.protection.runtime.shared.source.userPrompt': 'User prompt',
  'pages.protection.runtime.shared.sourceMode.bounded': 'Redacted excerpt',
  'pages.protection.runtime.shared.sourceMode.claimsOnly': 'Conclusions only',
  'pages.protection.runtime.shared.sourceMode.digest': 'Digest only',
  'pages.protection.runtime.shared.sourceMode.keysOnly': 'Keys only',
  'pages.protection.runtime.shared.sourceMode.off': 'Do not send',
  'pages.protection.runtime.shared.sourceSeparator': ', ',
  'pages.protection.runtime.shared.sourceSummaryItem': '{source} ({mode})',
  'pages.protection.runtime.shared.unreported': 'Not reported',
  'pages.protection.runtime.summary.aria': 'Semantic summary',
  'pages.protection.runtime.summary.boundaryNote':
    "Summaries enter judgment context as part of session memory; claims must reference events within this segment's input. Original evidence must still be traced back to session events, and summaries cannot be the sole evidence.",
  'pages.protection.runtime.summary.boundarySubtitle':
    'Summaries are indexes only and do not replace original event evidence',
  'pages.protection.runtime.summary.boundaryTitle': 'Consumers and boundaries',
  'pages.protection.runtime.summary.dependency':
    'Current dependencies: session memory {memory}; content collection policy {policy}. Summary is {summary}.',
  'pages.protection.runtime.summary.disabled': 'off',
  'pages.protection.runtime.summary.enabled': 'enabled',
  'pages.protection.runtime.summary.idleTriggerExtra':
    'After a session stops reporting, the Worker generates one final summary beyond this duration.',
  'pages.protection.runtime.summary.idleTriggerLabel': 'Idle trigger',
  'pages.protection.runtime.summary.idleTriggerRange':
    'Must be between 60 and 86400 seconds',
  'pages.protection.runtime.summary.indexOnly': 'Index only',
  'pages.protection.runtime.summary.inputLimitLabel': 'Summary input limit',
  'pages.protection.runtime.summary.maxCallsLabel': 'Calls per session',
  'pages.protection.runtime.summary.maxCallsRange': 'Must be between 1 and 500',
  'pages.protection.runtime.summary.memoryOff': 'off',
  'pages.protection.runtime.summary.memoryOffBlocked':
    'Session memory is off, so semantic summary cannot be enabled; enable session memory first.',
  'pages.protection.runtime.summary.memoryOn': 'on',
  'pages.protection.runtime.summary.metadataOnlyBlocked':
    'The content collection policy is metadata only, so semantic summary cannot be enabled; switch to redacted excerpts first.',
  'pages.protection.runtime.summary.modelSubtitle':
    'Summary model and per-session call budget',
  'pages.protection.runtime.summary.modelTitle': 'Model and budget',
  'pages.protection.runtime.summary.policyDigest': 'redacted excerpt',
  'pages.protection.runtime.summary.policyMetadataOnly': 'metadata only',
  'pages.protection.runtime.summary.profileExtra':
    'Leave empty to use the system default model or deployment configuration.',
  'pages.protection.runtime.summary.profileLabel': 'Summary model Profile',
  'pages.protection.runtime.summary.profilePlaceholder':
    'Leave empty to use the default model',
  'pages.protection.runtime.summary.seconds': 's',
  'pages.protection.runtime.summary.segmentBytesLabel': 'Segment byte limit',
  'pages.protection.runtime.summary.segmentBytesRange':
    'Must be between 4096 and 262144',
  'pages.protection.runtime.summary.segmentEventsExtra':
    'A summary segment is generated after reaching this event count.',
  'pages.protection.runtime.summary.segmentEventsLabel': 'Segment event count',
  'pages.protection.runtime.summary.subtitle':
    'Generated asynchronously by the Worker as an index of session memory',
  'pages.protection.runtime.summary.title': 'Summary generation',
  'pages.protection.runtime.workspace.advanced': 'Advanced settings',
  'pages.protection.runtime.workspace.asyncJudgment': 'Async judgment {state}',
  'pages.protection.runtime.workspace.backToCheck': 'Back to review',
  'pages.protection.runtime.workspace.change': 'Change',
  'pages.protection.runtime.workspace.confirmDescription':
    'After saving, the Backend immediately processes subsequent events under the new configuration and endpoints apply it after the next policy sync. The following changes affect real actions, model call scope, or data egress scope.',
  'pages.protection.runtime.workspace.confirmSave': 'Confirm save',
  'pages.protection.runtime.workspace.confirmTitle':
    'Confirm execution impact before saving',
  'pages.protection.runtime.workspace.editable': 'Editable',
  'pages.protection.runtime.workspace.impact': 'Impact on subsequent events',
  'pages.protection.runtime.workspace.lastSaved': 'Last saved: {time}',
  'pages.protection.runtime.workspace.loadFailed':
    'Failed to read runtime AI judgment configuration',
  'pages.protection.runtime.workspace.loadFailedDetail':
    '{error}. The real configuration is not loaded and saving is disabled; please retry.',
  'pages.protection.runtime.workspace.readonly': 'Read-only access',
  'pages.protection.runtime.workspace.retry': 'Retry',
  'pages.protection.runtime.workspace.retrySave': 'Retry save',
  'pages.protection.runtime.workspace.saveButton': 'Save configuration',
  'pages.protection.runtime.workspace.saveErrorTitle':
    'Save failed; current changes were kept',
  'pages.protection.runtime.workspace.saveFailed':
    'Failed to save runtime AI judgment configuration',
  'pages.protection.runtime.workspace.saved':
    'Configuration saved; subsequent events are processed by the Backend under the new configuration and endpoints apply it after the next policy sync',
  'pages.protection.runtime.workspace.shadowMode': 'Shadow mode',
  'pages.protection.runtime.workspace.statusClean':
    'Matches saved configuration',
  'pages.protection.runtime.workspace.statusDirty': 'Unsaved changes',
  'pages.protection.runtime.workspace.statusError':
    'Failed to read configuration',
  'pages.protection.runtime.workspace.statusLoading': 'Reading configuration',
  'pages.protection.runtime.workspace.subtitle':
    'Configure when AI intervenes, which context it reads, and how judgment results participate in runtime decisions.',
  'pages.protection.runtime.workspace.syncAi': 'Sync AI {state}',
  'pages.protection.runtime.workspace.tabContext': 'Model and context',
  'pages.protection.runtime.workspace.tabExecution': 'Judgment and execution',
  'pages.protection.runtime.workspace.tabMemory': 'Session memory',
  'pages.protection.runtime.workspace.tabSemantic': 'Semantic detection',
  'pages.protection.runtime.workspace.tabSummary': 'Semantic summary',
  'pages.protection.runtime.workspace.title': 'Runtime AI judgment',
  'pages.protection.runtime.workspace.validateFailed':
    'Failed to validate runtime AI judgment configuration',
  'pages.protection.sensitiveData.action.block': 'Block',
  'pages.protection.sensitiveData.action.redact': 'Rewrite',
  'pages.protection.sensitiveData.behavior.blockNotExecutable':
    'Not executable in block mode',
  'pages.protection.sensitiveData.behavior.blockNote': 'Deny on match{suffix}.',
  'pages.protection.sensitiveData.behavior.draftBlock':
    'Draft rule; blocks after publishing.',
  'pages.protection.sensitiveData.behavior.draftRecordOnly':
    'Draft rule; records only after publishing.',
  'pages.protection.sensitiveData.behavior.draftRedact':
    'Draft rule; redacts after publishing.',
  'pages.protection.sensitiveData.behavior.gatewayBlock': 'Gateway block',
  'pages.protection.sensitiveData.behavior.gatewayRedact': 'Gateway redaction',
  'pages.protection.sensitiveData.behavior.issueSuffix': '{issue}; ',
  'pages.protection.sensitiveData.behavior.issueWithDraft':
    '{issue}; must be fixed before publishing.',
  'pages.protection.sensitiveData.behavior.publishedSuffix':
    ' (per published revision)',
  'pages.protection.sensitiveData.behavior.recordOnly': 'Record only',
  'pages.protection.sensitiveData.behavior.recordOnlyNote':
    'Record only, no blocking{suffix}.',
  'pages.protection.sensitiveData.behavior.redactNote':
    'Replace before forwarding on match{suffix}.',
  'pages.protection.sensitiveData.behavior.unpublished': 'Not published',
  'pages.protection.sensitiveData.behavior.unpublishedNote':
    'The policy is not published; rules do not take effect.',
  'pages.protection.sensitiveData.blockIssue.notSync':
    'Block applies only at verified synchronous control points (UserPromptSubmit, PreToolUse, PermissionRequest)',
  'pages.protection.sensitiveData.blockIssue.redactEvent':
    'Rewrite supports only PreToolUse',
  'pages.protection.sensitiveData.blockIssue.redactField':
    'Rewrite fields must start with tool_input',
  'pages.protection.sensitiveData.boundary':
    'The AI Gateway enforces runtime rules; endpoints detect, redact, and report.',
  'pages.protection.sensitiveData.cancel': 'Cancel',
  'pages.protection.sensitiveData.capture.captureExtra':
    'Capture at most 512 bytes of matched content in plaintext into event storage; effective after publishing.',
  'pages.protection.sensitiveData.capture.captureLabel':
    'Capture matched plaintext samples',
  'pages.protection.sensitiveData.capture.draft': 'Draft',
  'pages.protection.sensitiveData.capture.draftChanged':
    'Draft changed, pending publish',
  'pages.protection.sensitiveData.capture.matches':
    'Matches published revision',
  'pages.protection.sensitiveData.capture.neverCreated':
    'No published revision yet',
  'pages.protection.sensitiveData.capture.off': 'Off',
  'pages.protection.sensitiveData.capture.offHint':
    'Off: report redacted content only',
  'pages.protection.sensitiveData.capture.on': 'On',
  'pages.protection.sensitiveData.capture.onHint':
    'On: report truncated plaintext samples',
  'pages.protection.sensitiveData.capture.publishHint':
    'Delivered only after publishing; successful publishing does not mean endpoints have applied it.',
  'pages.protection.sensitiveData.capture.published': 'Currently published',
  'pages.protection.sensitiveData.capture.publishedStill':
    'The published revision remains "{state}"',
  'pages.protection.sensitiveData.capture.revealNote':
    'Only dlp:reveal can view plaintext, and each view is audited; retention follows event storage.',
  'pages.protection.sensitiveData.capture.state': 'State',
  'pages.protection.sensitiveData.capture.unpublished': 'Not published',
  'pages.protection.sensitiveData.capture.unpublishedHint':
    "Not published: Agents use built-in classification and capture plaintext by default; after publishing, this page's settings apply.",
  'pages.protection.sensitiveData.change.added': 'Added',
  'pages.protection.sensitiveData.change.addedCount': 'Added {count}',
  'pages.protection.sensitiveData.change.disabled': 'Disabled',
  'pages.protection.sensitiveData.change.modified': 'Modified',
  'pages.protection.sensitiveData.change.modifiedCount': 'Modified {count}',
  'pages.protection.sensitiveData.change.none': 'No changes',
  'pages.protection.sensitiveData.change.stoppedCount': 'Disabled {count}',
  'pages.protection.sensitiveData.checkAndPublish': 'Review and publish',
  'pages.protection.sensitiveData.detector.accepted':
    'The server accepted this regular expression',
  'pages.protection.sensitiveData.detector.categoryCreateExtra':
    'Each category can have only one detection rule.',
  'pages.protection.sensitiveData.detector.categoryEditExtra':
    'The category ID cannot be changed after creation; saving a built-in category creates an override version.',
  'pages.protection.sensitiveData.detector.categoryPattern':
    'Use lowercase dot-separated naming, e.g. custom.employee_id',
  'pages.protection.sensitiveData.detector.categoryRequired':
    'Enter a category ID',
  'pages.protection.sensitiveData.detector.counterExample':
    'Counterexample (should not match)',
  'pages.protection.sensitiveData.detector.counterMatched':
    'Counterexample also matched (please adjust)',
  'pages.protection.sensitiveData.detector.counterMissed':
    'Counterexample did not match',
  'pages.protection.sensitiveData.detector.createTitle':
    'New custom detection category',
  'pages.protection.sensitiveData.detector.description': 'One-line description',
  'pages.protection.sensitiveData.detector.descriptionPlaceholder':
    'Detection note shown in lists and events',
  'pages.protection.sensitiveData.detector.disabledWarning':
    'Saving a policy with a disabled category is rejected by the backend: the referencing runtime rules must be deleted together. This is confirmed again on save.',
  'pages.protection.sensitiveData.detector.editTitle':
    'Detection category · {name}',
  'pages.protection.sensitiveData.detector.namePlaceholder': 'Employee ID',
  'pages.protection.sensitiveData.detector.nameRequired': 'Enter a name',
  'pages.protection.sensitiveData.detector.pattern': 'Full regular expression',
  'pages.protection.sensitiveData.detector.patternExtra':
    'Uses Go RE2 syntax and is compiled and validated by the server; lookarounds and backreferences are not supported.',
  'pages.protection.sensitiveData.detector.patternRequired':
    'Enter a regular expression',
  'pages.protection.sensitiveData.detector.readonly':
    'Read-only: missing policies:draft permission',
  'pages.protection.sensitiveData.detector.referencedBy':
    'Referenced by {count} runtime rules',
  'pages.protection.sensitiveData.detector.resultSeparator': '; ',
  'pages.protection.sensitiveData.detector.sample':
    'Synthetic sample (should match)',
  'pages.protection.sensitiveData.detector.sampleMatched': 'Sample matched',
  'pages.protection.sensitiveData.detector.sampleMissed':
    'Sample did not match',
  'pages.protection.sensitiveData.detector.testFailed': 'Validation failed',
  'pages.protection.sensitiveData.detector.testMatch': 'Test match',
  'pages.protection.sensitiveData.detector.testNote':
    'Samples are filled with synthetic data; server validation only proves the current sample and does not mean all real-world cases pass.',
  'pages.protection.sensitiveData.detector.validator': 'Additional validation',
  'pages.protection.sensitiveData.detector.validatorLuhn':
    'Luhn check (card numbers)',
  'pages.protection.sensitiveData.detector.validatorNone': 'None',
  'pages.protection.sensitiveData.detector.validatorNoneEmpty':
    'None (empty value)',
  'pages.protection.sensitiveData.detector.validatorPhone':
    'Phone length (8–15 digits)',
  'pages.protection.sensitiveData.detectors.allSources': 'All sources',
  'pages.protection.sensitiveData.detectors.allStates': 'All states',
  'pages.protection.sensitiveData.detectors.builtin': 'Built-in',
  'pages.protection.sensitiveData.detectors.categoryId': 'Category ID',
  'pages.protection.sensitiveData.detectors.create': 'New custom category',
  'pages.protection.sensitiveData.detectors.custom': 'Custom',
  'pages.protection.sensitiveData.detectors.delete': 'Delete',
  'pages.protection.sensitiveData.detectors.deleteAria':
    'Delete category {category}',
  'pages.protection.sensitiveData.detectors.deleteDescription':
    'If referenced by runtime rules, saving the policy will be rejected.',
  'pages.protection.sensitiveData.detectors.deleteTitle':
    'Delete this custom category?',
  'pages.protection.sensitiveData.detectors.detail': 'Details',
  'pages.protection.sensitiveData.detectors.disableDescription':
    'The following {count} runtime rules reference this category. The backend rejects policies that reference disabled categories, so these rules must be deleted together:',
  'pages.protection.sensitiveData.detectors.disableDraftNote':
    'Deletion enters the draft after saving; until publishing, the published revision still runs the original rules.',
  'pages.protection.sensitiveData.detectors.disableOk':
    'Disable and delete rules',
  'pages.protection.sensitiveData.detectors.disableTitle':
    'Disable "{name}" and delete the referencing runtime rules?',
  'pages.protection.sensitiveData.detectors.disabled': 'Disabled',
  'pages.protection.sensitiveData.detectors.enabled':
    'Participates in matching',
  'pages.protection.sensitiveData.detectors.enabledAria':
    '{name} participates in matching',
  'pages.protection.sensitiveData.detectors.group': 'Group',
  'pages.protection.sensitiveData.detectors.groupFilterAria': 'Filter by group',
  'pages.protection.sensitiveData.detectors.groupPlaceholder': 'Group',
  'pages.protection.sensitiveData.detectors.name': 'Name',
  'pages.protection.sensitiveData.detectors.noDescription': 'No description',
  'pages.protection.sensitiveData.detectors.noMatch':
    'No matching detection categories',
  'pages.protection.sensitiveData.detectors.ops': 'Actions',
  'pages.protection.sensitiveData.detectors.searchAria':
    'Search detection categories',
  'pages.protection.sensitiveData.detectors.searchPlaceholder':
    'Search name or category ID',
  'pages.protection.sensitiveData.detectors.source': 'Source',
  'pages.protection.sensitiveData.detectors.sourceFilterAria':
    'Filter by source',
  'pages.protection.sensitiveData.detectors.stateFilterAria': 'Filter by state',
  'pages.protection.sensitiveData.detectors.summary':
    '{total} total · {enabled} participating in matching',
  'pages.protection.sensitiveData.draft.loading': 'Loading',
  'pages.protection.sensitiveData.draft.matchesPublished':
    'Matches published revision',
  'pages.protection.sensitiveData.draft.neverPublished': 'Not published yet',
  'pages.protection.sensitiveData.draft.savedPendingPublish':
    'Draft saved, pending publish',
  'pages.protection.sensitiveData.draft.unsaved': 'Unsaved changes',
  'pages.protection.sensitiveData.draftMode': 'Draft execution mode',
  'pages.protection.sensitiveData.draftTarget': 'Draft target: {mode}',
  'pages.protection.sensitiveData.draftVersion': 'Draft v{revision}',
  'pages.protection.sensitiveData.enumSeparator': ', ',
  'pages.protection.sensitiveData.group.cloud.hint':
    'AWS, GCP, Azure, Alibaba Cloud, Tencent Cloud, and common SaaS tokens',
  'pages.protection.sensitiveData.group.cloud.title':
    'Cloud provider credentials',
  'pages.protection.sensitiveData.group.credential.hint':
    'Assignment-style credentials such as password, token, and api_key',
  'pages.protection.sensitiveData.group.credential.title':
    'Passwords & accounts',
  'pages.protection.sensitiveData.group.finance.hint':
    'IBAN, SWIFT/BIC, and cryptocurrency wallet addresses',
  'pages.protection.sensitiveData.group.finance.title': 'Financial data',
  'pages.protection.sensitiveData.group.other.hint': 'Custom categories',
  'pages.protection.sensitiveData.group.other.title': 'Other categories',
  'pages.protection.sensitiveData.group.pii.hint':
    'National ID, bank card, SSN, passport, email, and phone',
  'pages.protection.sensitiveData.group.pii.title': 'Personal information',
  'pages.protection.sensitiveData.group.secret.hint':
    'PEM private keys, JWTs, connection strings, and authorization headers',
  'pages.protection.sensitiveData.group.secret.title': 'Secrets & private keys',
  'pages.protection.sensitiveData.listSeparator': ', ',
  'pages.protection.sensitiveData.loadFailed':
    'Failed to load sensitive data protection settings',
  'pages.protection.sensitiveData.mode.block': 'Block',
  'pages.protection.sensitiveData.mode.blockAction': 'Block · enforce',
  'pages.protection.sensitiveData.mode.observe': 'Observe',
  'pages.protection.sensitiveData.mode.observeOnly': 'Observe · record only',
  'pages.protection.sensitiveData.modeDescription.block':
    'The AI Gateway blocks or rewrites; endpoints only observe and report.',
  'pages.protection.sensitiveData.modeDescription.observe':
    'Records only, no blocking.',
  'pages.protection.sensitiveData.modeHelpLabel': 'Execution mode help',
  'pages.protection.sensitiveData.permissionHint.block':
    'Publishing block requires the policies:publish_block permission; this account can save drafts and view but cannot publish.',
  'pages.protection.sensitiveData.permissionHint.observe':
    'Publishing observe requires the policies:publish_observe permission; this account can save drafts and view but cannot publish.',
  'pages.protection.sensitiveData.preview.agentSyncNote':
    'All Agents in the organization receive the new signed snapshot at the next policy sync (connection established or bundle version change).',
  'pages.protection.sensitiveData.preview.blockIssues':
    '{count} rules do not meet synchronous control requirements in block mode',
  'pages.protection.sensitiveData.preview.blockIssuesNote':
    'The backend rejects saving a block policy containing these rules. Adjust the event/action, or switch the publish mode back to observe.',
  'pages.protection.sensitiveData.preview.captureDisabled':
    'After publishing, endpoints stop reporting new matched plaintext samples; historical samples remain until the event storage retention period ends.',
  'pages.protection.sensitiveData.preview.captureEnabled':
    'After publishing, endpoints capture up to 512 bytes of plaintext for matched sensitive fields and write it in plaintext to event storage; only users with dlp:reveal can view it, and views are audited. Historical events cannot be backfilled.',
  'pages.protection.sensitiveData.preview.captureHelp':
    'The plaintext capture switch is part of the published content; saving a draft does not change the published revision, and endpoints capture per the new settings only after publishing.',
  'pages.protection.sensitiveData.preview.captureHelpLabel':
    'Plaintext capture help',
  'pages.protection.sensitiveData.preview.captureState':
    'Plaintext capture {state}',
  'pages.protection.sensitiveData.preview.captureTitle': 'Plaintext capture',
  'pages.protection.sensitiveData.preview.captureUnchanged':
    'Plaintext capture switch unchanged (current draft: {state}).',
  'pages.protection.sensitiveData.preview.captureWarning':
    'Enabling plaintext capture writes matched content in plaintext to event storage; confirm permissions and retention policy.',
  'pages.protection.sensitiveData.preview.changed': 'Changed',
  'pages.protection.sensitiveData.preview.counterExample': 'Counterexample',
  'pages.protection.sensitiveData.preview.description': 'Description',
  'pages.protection.sensitiveData.preview.detectorAdded':
    'Added and participating in matching.',
  'pages.protection.sensitiveData.preview.detectorDisabled':
    'Stopped matching; referencing rules must be deleted together.',
  'pages.protection.sensitiveData.preview.detectorRemoved':
    'Removed; no longer participates in matching.',
  'pages.protection.sensitiveData.preview.detectorUpdated':
    'Configuration updated; still participating in matching.',
  'pages.protection.sensitiveData.preview.detectorUpdatedDisabled':
    'Configuration updated but currently disabled.',
  'pages.protection.sensitiveData.preview.detectorsHelp':
    'Categories define what counts as sensitive; endpoints detect by category and report redacted content.',
  'pages.protection.sensitiveData.preview.detectorsHelpLabel':
    'Detection category execution help',
  'pages.protection.sensitiveData.preview.detectorsNoChange':
    'No changes; using the published {count} detection categories.',
  'pages.protection.sensitiveData.preview.detectorsTitle':
    'Detection categories',
  'pages.protection.sensitiveData.preview.enabled': 'Enabled',
  'pages.protection.sensitiveData.preview.enabledState': 'Enabled state',
  'pages.protection.sensitiveData.preview.executionNote':
    '{note}; endpoints only detect and report redacted content.',
  'pages.protection.sensitiveData.preview.gatewayBlock': 'AI Gateway block',
  'pages.protection.sensitiveData.preview.gatewayEffective':
    'Gateway effective',
  'pages.protection.sensitiveData.preview.gatewayEffectiveNote':
    'Runtime rules apply only to model requests/responses that pass through the Gateway; after publishing the policy, publish the configuration under AI Gateway → Models & Routes before the Gateway loads the new detection rules.',
  'pages.protection.sensitiveData.preview.gatewayRedact':
    'AI Gateway redaction',
  'pages.protection.sensitiveData.preview.generatedOnSave': 'Generated on save',
  'pages.protection.sensitiveData.preview.issueBlocked':
    '{issue}; saving a block policy will be rejected by the backend.',
  'pages.protection.sensitiveData.preview.nextPublish': 'This publish',
  'pages.protection.sensitiveData.preview.noChanges':
    'No configuration changes. Continuing republishes the current revision.',
  'pages.protection.sensitiveData.preview.noDescription': 'Not provided',
  'pages.protection.sensitiveData.preview.noPublishBlockPermission':
    'No permission to publish block',
  'pages.protection.sensitiveData.preview.noPublishObservePermission':
    'No permission to publish observe',
  'pages.protection.sensitiveData.preview.notRedactable': 'Not rewritable',
  'pages.protection.sensitiveData.preview.notSet': 'Not set',
  'pages.protection.sensitiveData.preview.pattern': 'Pattern',
  'pages.protection.sensitiveData.preview.policyObserve':
    'Publish mode: observe',
  'pages.protection.sensitiveData.preview.publishBlock':
    'Save and publish as block',
  'pages.protection.sensitiveData.preview.publishFailedNote':
    'The draft was kept; the published revision and endpoint configuration were not modified.',
  'pages.protection.sensitiveData.preview.publishObserve':
    'Save and publish as observe',
  'pages.protection.sensitiveData.preview.published': 'Published',
  'pages.protection.sensitiveData.preview.receipt': 'Endpoint receipts',
  'pages.protection.sensitiveData.preview.receiptNote':
    'Successful publishing does not mean endpoints have acknowledged and applied it; receipts are based only on endpoint heartbeats.',
  'pages.protection.sensitiveData.preview.recordOnly': 'Record only (would_*)',
  'pages.protection.sensitiveData.preview.redactable': 'Rewritable',
  'pages.protection.sensitiveData.preview.removedNote':
    'No longer effective after publishing; endpoints still detect by category.',
  'pages.protection.sensitiveData.preview.ruleLevelBlock': 'Rule-level block',
  'pages.protection.sensitiveData.preview.ruleLevelObserve':
    'Rule-level observe',
  'pages.protection.sensitiveData.preview.ruleMode': 'Rule-level mode',
  'pages.protection.sensitiveData.preview.rulesHelpLabel':
    'Runtime rule execution help',
  'pages.protection.sensitiveData.preview.rulesNoChange':
    'No changes; using the published {count} runtime rules.',
  'pages.protection.sensitiveData.preview.sample': 'Positive sample',
  'pages.protection.sensitiveData.preview.scopeHelp':
    'Console publish success, endpoint delivery success, and actual execution are three different states.',
  'pages.protection.sensitiveData.preview.scopeHelpLabel':
    'Delivery and effectiveness help',
  'pages.protection.sensitiveData.preview.scopeTitle':
    'Delivery scope and effective timing',
  'pages.protection.sensitiveData.preview.thisTime': 'This time',
  'pages.protection.sensitiveData.preview.title': 'Review and publish · {mode}',
  'pages.protection.sensitiveData.preview.unnamed': 'Unnamed',
  'pages.protection.sensitiveData.preview.validator': 'Validator',
  'pages.protection.sensitiveData.gatewayPendingPublish':
    'AI Gateway detection rules changed but the bundle is not published yet; publish the configuration under AI Gateway → Models & Routes to apply them',
  'pages.protection.sensitiveData.publishBlockSuccess':
    'Block policy v{revision} published; Agents receive it at the next policy sync, see "Agent sync" for endpoint receipts',
  'pages.protection.sensitiveData.publishFailed': 'Publish failed',
  'pages.protection.sensitiveData.publishObserveSuccess':
    'Observe policy v{revision} published; matches are only recorded and runtime behavior is unchanged',
  'pages.protection.sensitiveData.publishedBlock': 'Published block',
  'pages.protection.sensitiveData.publishedObserve': 'Published observe',
  'pages.protection.sensitiveData.readonly':
    'Read-only: missing policies:draft',
  'pages.protection.sensitiveData.retry': 'Retry',
  'pages.protection.sensitiveData.rule.actionRequired': 'Select a match action',
  'pages.protection.sensitiveData.rule.anyField': 'Any visible field',
  'pages.protection.sensitiveData.rule.createTitle': 'New runtime rule',
  'pages.protection.sensitiveData.rule.detectorRequired':
    'Select a detection category',
  'pages.protection.sensitiveData.rule.editTitle': 'Edit runtime rule · {id}',
  'pages.protection.sensitiveData.rule.endpointHelpLabel': 'Endpoint execution',
  'pages.protection.sensitiveData.rule.endpointOnly':
    'Endpoints only detect and report by category; they do not execute runtime rules.',
  'pages.protection.sensitiveData.rule.event': 'Event',
  'pages.protection.sensitiveData.rule.eventOutOfCatalog':
    '{event} · event outside catalog',
  'pages.protection.sensitiveData.rule.eventRequired': 'Select an event',
  'pages.protection.sensitiveData.rule.eventSyncOption':
    '{event} · synchronous control point',
  'pages.protection.sensitiveData.rule.field': 'Field',
  'pages.protection.sensitiveData.rule.fieldExtra':
    'Leave empty for any visible field; rewrite must use a tool_input prefix.',
  'pages.protection.sensitiveData.rule.footerNote':
    'Rules enter the draft after saving; after publishing, the AI Gateway enforces the publish mode. Observe only records would_block / would_redact without blocking or rewriting.',
  'pages.protection.sensitiveData.rule.hitAction': 'Match action',
  'pages.protection.sensitiveData.rule.idExists': 'Rule name already exists',
  'pages.protection.sensitiveData.rule.idExtra':
    'Also used as the unique rule ID; cannot be changed after creation.',
  'pages.protection.sensitiveData.rule.idRequired': 'Enter a rule name',
  'pages.protection.sensitiveData.rule.incompatible':
    'The effective mode is block, so this rule does not meet execution requirements',
  'pages.protection.sensitiveData.rule.inheritMode':
    'Inherit publish mode: {mode}',
  'pages.protection.sensitiveData.rule.inheritModeShort':
    'Inherit publish mode',
  'pages.protection.sensitiveData.rule.priorityExtra':
    'Used for list ordering and governance; the Gateway enforces per field by action strength.',
  'pages.protection.sensitiveData.rule.redactFieldError':
    'Rewrite supports only tool_input and its subfields',
  'pages.protection.sensitiveData.rule.redactable': 'tool_input rewritable',
  'pages.protection.sensitiveData.rule.replacement': 'Replacement placeholder',
  'pages.protection.sensitiveData.rule.replacementRequired':
    'Rewrite requires a placeholder',
  'pages.protection.sensitiveData.rule.saveToDraft': 'Save to draft',
  'pages.protection.sensitiveData.rules.action': 'Action',
  'pages.protection.sensitiveData.rules.actionFilterAria': 'Filter by action',
  'pages.protection.sensitiveData.rules.actionPlaceholder': 'Action',
  'pages.protection.sensitiveData.rules.create': 'New runtime rule',
  'pages.protection.sensitiveData.rules.createEmpty': 'New runtime rule',
  'pages.protection.sensitiveData.rules.currentBehavior': 'Current behavior',
  'pages.protection.sensitiveData.rules.deleteAria': 'Delete rule {id}',
  'pages.protection.sensitiveData.rules.deleteDescription':
    'Stops taking effect after saving and publishing; the published revision is unchanged until republished.',
  'pages.protection.sensitiveData.rules.deleteTitle':
    'Delete this runtime rule?',
  'pages.protection.sensitiveData.rules.deleteTooltip': 'Delete (disable)',
  'pages.protection.sensitiveData.rules.detector': 'Detection category',
  'pages.protection.sensitiveData.rules.edit': 'Edit',
  'pages.protection.sensitiveData.rules.editAria': 'Edit rule {id}',
  'pages.protection.sensitiveData.rules.emptyDescription':
    'There are currently {builtin} built-in categories and {enabled} participating in matching.',
  'pages.protection.sensitiveData.rules.emptyHelp':
    'When no rules are configured, the Gateway enforces the publish mode while endpoints only detect and report redacted content without blocking.',
  'pages.protection.sensitiveData.rules.emptyHelpLabel': 'Empty rules help',
  'pages.protection.sensitiveData.rules.emptyTitle': 'No runtime rules',
  'pages.protection.sensitiveData.rules.enabled': 'Enabled state',
  'pages.protection.sensitiveData.rules.enabledHint':
    'Runtime rules have no separate enable switch; deleting a rule stops it from taking effect in subsequent publishes.',
  'pages.protection.sensitiveData.rules.enabledTag': 'Enabled',
  'pages.protection.sensitiveData.rules.eventAndField': 'Event and field',
  'pages.protection.sensitiveData.rules.eventFilterAria': 'Filter by event',
  'pages.protection.sensitiveData.rules.eventPlaceholder': 'Event',
  'pages.protection.sensitiveData.rules.name': 'Rule name',
  'pages.protection.sensitiveData.rules.noMatch': 'No matching runtime rules',
  'pages.protection.sensitiveData.rules.observeOnly': 'Observe only',
  'pages.protection.sensitiveData.rules.ops': 'Actions',
  'pages.protection.sensitiveData.rules.priority': 'Priority',
  'pages.protection.sensitiveData.rules.priorityHint':
    'Used for list ordering and governance; the Gateway enforces per field by action strength (block > rewrite > record).',
  'pages.protection.sensitiveData.rules.ruleLevelBlock': 'Rule-level block',
  'pages.protection.sensitiveData.rules.ruleLevelObserve': 'Rule-level observe',
  'pages.protection.sensitiveData.rules.searchAria': 'Search runtime rules',
  'pages.protection.sensitiveData.rules.searchPlaceholder':
    'Search rule name, category, or event',
  'pages.protection.sensitiveData.rules.syncPoint': 'Synchronous control point',
  'pages.protection.sensitiveData.rules.total': '{count} total',
  'pages.protection.sensitiveData.rules.viewDetectors':
    'View detection categories',
  'pages.protection.sensitiveData.saveDraft': 'Save draft',
  'pages.protection.sensitiveData.saveDraftSuccess':
    'Draft v{revision} saved ({hash}); delivered only after publishing',
  'pages.protection.sensitiveData.saveFailed': 'Save failed',
  'pages.protection.sensitiveData.summary.builtin': 'Built-in categories',
  'pages.protection.sensitiveData.summary.custom': 'Custom',
  'pages.protection.sensitiveData.summary.enabled': 'Participating',
  'pages.protection.sensitiveData.summary.rules': 'Runtime rules',
  'pages.protection.sensitiveData.sync.error':
    'Failed to read endpoint sync status.',
  'pages.protection.sensitiveData.sync.label': 'Agent sync',
  'pages.protection.sensitiveData.sync.noEndpoints':
    'No registered endpoints in the organization; sync status cannot be determined.',
  'pages.protection.sensitiveData.sync.noPermission':
    'Missing endpoints:read permission; endpoint heartbeat receipts cannot be read.',
  'pages.protection.sensitiveData.sync.notPublished':
    'No policy published yet; after publishing, sync status is determined from endpoint heartbeat receipts.',
  'pages.protection.sensitiveData.sync.partial':
    '{parts}. Sync status comes from endpoint heartbeats; unreported does not mean failed.',
  'pages.protection.sensitiveData.sync.refresh': 'Refresh Agent sync status',
  'pages.protection.sensitiveData.sync.staleCount': 'Pending sync {count}',
  'pages.protection.sensitiveData.sync.synced':
    'Received policy revision receipts from {synced}/{total} endpoints, all at or above the published revision. Receipts only mean endpoints received the bundle, not that every rule was verified in execution.',
  'pages.protection.sensitiveData.sync.syncedCount': 'Synced {count}',
  'pages.protection.sensitiveData.sync.tag.error': 'Sync status read failed',
  'pages.protection.sensitiveData.sync.tag.noEndpoints':
    'No registered endpoints',
  'pages.protection.sensitiveData.sync.tag.partial': 'Synced {synced}/{total}',
  'pages.protection.sensitiveData.sync.tag.synced':
    'Agent synced {synced}/{total}',
  'pages.protection.sensitiveData.sync.tag.unreported':
    'Sync status unreported',
  'pages.protection.sensitiveData.sync.unknown':
    'Endpoints have not reported a determinable policy revision receipt.',
  'pages.protection.sensitiveData.sync.unparsedCount': 'Undeterminable {count}',
  'pages.protection.sensitiveData.sync.unreportedCount': 'Unreported {count}',
  'pages.protection.sensitiveData.syncNotRead':
    'Endpoint sync status not read yet',
  'pages.protection.sensitiveData.syncReadFailed':
    'Failed to read endpoint sync status',
  'pages.protection.sensitiveData.tab.capture': 'Capture settings',
  'pages.protection.sensitiveData.tab.detectors':
    'Detection categories {count}',
  'pages.protection.sensitiveData.tab.rules': 'Runtime rules {count}',
  'pages.protection.sensitiveData.tab.rulesTitle': 'Runtime rules',
  'pages.protection.sensitiveData.title': 'Sensitive data protection',
  'pages.protection.sensitiveData.unpublished': 'Not published',
  'pages.protection.sensitiveData.version': 'Version {revision}',
};
