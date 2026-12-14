export default {
  'component.pagedFooter.total': 'Total {count} {unit}',

  'component.resourceSelect.agent.currentGroup': 'Current value',
  'component.resourceSelect.agent.empty': 'No registered agents',
  'component.resourceSelect.agent.fallbackPlaceholder':
    'Unable to load the agent reference directory; enter the ID manually',
  'component.resourceSelect.agent.installationGroup':
    'Endpoint agent installation ID',
  'component.resourceSelect.agent.installationLabel': 'Installation {id}',
  'component.resourceSelect.agent.instanceGroup': 'Observed agent instances',
  'component.resourceSelect.agent.loading': 'Loading agent reference directory',
  'component.resourceSelect.agent.placeholder':
    'Select agent instance / installation ID',
  'component.resourceSelect.agent.unknownProduct': 'Unknown product',
  'component.resourceSelect.agent.unmatched': ' (no matching instance)',
  'component.resourceSelect.endpoint.empty': 'No endpoints',
  'component.resourceSelect.endpoint.fallbackPlaceholder':
    'Unable to load the endpoint reference directory; enter the ID manually',
  'component.resourceSelect.endpoint.loading':
    'Loading endpoint reference directory',
  'component.resourceSelect.endpoint.placeholder': 'Select endpoint',
  'component.resourceSelect.endpoint.unmatched': ' (no matching endpoint)',
  'component.resourceSelect.user.disabled': ' (disabled)',
  'component.resourceSelect.user.empty': 'No users',
  'component.resourceSelect.user.fallbackPlaceholder':
    'Unable to load the user reference directory; enter the user ID manually',
  'component.resourceSelect.user.loading': 'Loading user reference directory',
  'component.resourceSelect.user.placeholder': 'Select user',
  'component.resourceSelect.user.unmatched': ' (no matching user)',

  'component.endpointIdentity.owner': 'Owner: {owner}',
  'component.endpointIdentity.unregistered': 'Owner: not registered',

  'pages.endpoints.action.assignDepartment': 'Assign department',
  'pages.endpoints.action.assignOwner': 'Assign owner',
  'pages.endpoints.action.clearSelection': 'Clear selection',
  'pages.endpoints.action.delete': 'Delete',
  'pages.endpoints.action.installAgent': 'Register and install agent',
  'pages.endpoints.action.refresh': 'Refresh assets',
  'pages.endpoints.action.revoke': 'Revoke',
  'pages.endpoints.action.scan': 'Scan now',
  'pages.endpoints.action.uninstall': 'Uninstall',
  'pages.endpoints.action.upgrade': 'Upgrade',
  'pages.endpoints.alert.departmentsDesc':
    '{error}. Department filtering and bulk assignment are unavailable for now; the endpoint list is unaffected.',
  'pages.endpoints.alert.departmentsTitle': 'Failed to load departments',
  'pages.endpoints.alert.listDesc':
    '{note}The current list is incomplete; it does not mean there are no more endpoints.',
  'pages.endpoints.alert.listTitle': 'Failed to load endpoints',
  'pages.endpoints.alert.riskDesc':
    '{error}. The risk column shows "Risk not loaded"; this does not mean the endpoint has no risks.',
  'pages.endpoints.alert.riskTitle': 'Failed to load risk summary',
  'pages.endpoints.alert.statsDesc':
    '{error}. The summary at the top may be incomplete; the list is unaffected.',
  'pages.endpoints.alert.statsTitle': 'Failed to load asset statistics',
  'pages.endpoints.alert.summaryDesc':
    '{error}. Coverage, component and model columns may be empty; this does not mean the endpoint has no assets.',
  'pages.endpoints.alert.summaryTitle':
    'Failed to load endpoint inventory summary',
  'pages.endpoints.assignment.assignDescMulti':
    'Overwrites the current department of these endpoints; a partial failure does not roll back endpoints that succeeded.',
  'pages.endpoints.assignment.assignDescSingle':
    'Assignment only changes organizational ownership and does not affect agent status.',
  'pages.endpoints.assignment.assignFailed': 'Assignment failed',
  'pages.endpoints.assignment.batchDepartmentTitle':
    'Bulk assign {count} endpoints',
  'pages.endpoints.assignment.currentDepartment': 'Current department',
  'pages.endpoints.assignment.departmentError': 'Bulk assignment failed',
  'pages.endpoints.assignment.departmentPartial':
    'Assigned {updated}; {failed} failed',
  'pages.endpoints.assignment.departmentSuccess':
    'Assigned {updated} endpoints to {target}',
  'pages.endpoints.assignment.departmentTitle': 'Assign department',
  'pages.endpoints.assignment.failureLabel':
    '{updated} succeeded, {failed} failed',
  'pages.endpoints.assignment.notSelected': 'Not selected',
  'pages.endpoints.assignment.okAssign': 'Confirm assignment',
  'pages.endpoints.assignment.partialFailure':
    'Failed to process some endpoints: {summary}',
  'pages.endpoints.assignment.retryFailed': 'Retry failed items',
  'pages.endpoints.assignment.selectDepartment': 'Select department',
  'pages.endpoints.assignment.setUnassigned':
    'Set to unassigned (clear department)',
  'pages.endpoints.assignment.targetDepartment': 'Target department',
  'pages.endpoints.assignment.targetDepartmentAria': 'Target department',
  'pages.endpoints.column.actions': 'Actions',
  'pages.endpoints.column.agent': 'AI Agent',
  'pages.endpoints.column.agentVersion': 'Agent version',
  'pages.endpoints.column.assets': 'Asset summary',
  'pages.endpoints.column.coverage': 'Collection coverage',
  'pages.endpoints.column.department': 'Department',
  'pages.endpoints.column.hostname': 'Endpoint',
  'pages.endpoints.column.lastHeartbeat': 'Last heartbeat',
  'pages.endpoints.column.model': 'Model endpoints',
  'pages.endpoints.column.os': 'OS',
  'pages.endpoints.column.owner': 'Owner',
  'pages.endpoints.column.risk': 'Risk',
  'pages.endpoints.column.riskTooltip':
    'Aggregates risk evidence from observed assets on this endpoint, takes the highest severity and counts by source; it does not mean the endpoint itself was scanned.',
  'pages.endpoints.column.spool': 'Pending queue',
  'pages.endpoints.column.spoolTooltip':
    'Number of events queued locally on the endpoint that have not been reported successfully; sustained growth may indicate a problem with the Backend connection.',
  'pages.endpoints.column.status': 'Status',
  'pages.endpoints.column.targetVersion': 'Target version',
  'pages.endpoints.confirm.defaultReasonRevoke': 'Administrator revocation',
  'pages.endpoints.confirm.defaultReasonUninstall':
    'Administrator-initiated uninstall',
  'pages.endpoints.confirm.reasonRequired': 'Please provide a reason',
  'pages.endpoints.confirm.revokeDispatched':
    'Revocation request dispatched; the status will not change to revoked until the endpoint reports back',
  'pages.endpoints.confirm.revokeFailed':
    'Failed to dispatch revocation request',
  'pages.endpoints.confirm.uninstallDispatched':
    'Uninstall task dispatched; the status will not change to uninstalled until the endpoint reports back',
  'pages.endpoints.confirm.uninstallFailed':
    'Failed to dispatch uninstall task',
  'pages.endpoints.coverage.complete': 'Complete',
  'pages.endpoints.coverage.limited': 'Coverage complete',
  'pages.endpoints.coverage.limitedTooltip':
    '{count} platform limitations, not missed scans: {reason}',
  'pages.endpoints.coverage.partial': 'Partial',
  'pages.endpoints.coverage.partialTooltip':
    '{incomplete} scopes incomplete: {reason}',
  'pages.endpoints.coverage.unknown': 'Not reported',
  'pages.endpoints.delete.body':
    'This permanently deletes "{hostname}" and its observed assets, sessions and runtime events; it cannot be recovered. Audit records are retained.',
  'pages.endpoints.delete.failed':
    'Delete failed: only revoked or uninstalled endpoints can be deleted',
  'pages.endpoints.delete.reasonPlaceholder':
    'Deletion reason (written to audit)',
  'pages.endpoints.delete.success': 'Endpoint deleted',
  'pages.endpoints.delete.title': 'Delete endpoint',
  'pages.endpoints.department.assign': 'Assign',
  'pages.endpoints.department.unassigned': 'Unassigned',
  'pages.endpoints.departmentFilter.ariaLabel': 'Filter by department',
  'pages.endpoints.departmentFilter.empty': 'No departments',
  'pages.endpoints.departmentFilter.includeChildren': 'Include sub-departments',
  'pages.endpoints.departmentFilter.placeholder': 'All departments',
  'pages.endpoints.departmentFilter.unassigned': 'Unassigned endpoints',
  'pages.endpoints.dialog.reasonLabel': 'Reason',
  'pages.endpoints.dialog.reasonPlaceholder': 'Reason (recorded in audit log)',
  'pages.endpoints.drawer.detailTitle': 'Endpoint details',
  'pages.endpoints.error.departmentsLoad': 'Failed to load departments',
  'pages.endpoints.error.inventoryLoad': 'Failed to load endpoint details',
  'pages.endpoints.error.refreshInventory':
    'Failed to refresh endpoint details',
  'pages.endpoints.error.statsLoad': 'Failed to load asset statistics',
  'pages.endpoints.error.summaryLoad':
    'Failed to load endpoint inventory summary',
  'pages.endpoints.filter.current': 'Current filter: {summary}',
  'pages.endpoints.filter.includeChildrenSuffix':
    ' (including sub-departments)',
  'pages.endpoints.filter.osAria': 'OS',
  'pages.endpoints.filter.osPlaceholder': 'All systems',
  'pages.endpoints.filter.productAria': 'Filter AI agents',
  'pages.endpoints.filter.productPlaceholder': 'All AI agents',
  'pages.endpoints.filter.searchAria': 'Search endpoints and assets',
  'pages.endpoints.filter.searchPlaceholder':
    'Search endpoints, owners, agents or paths',
  'pages.endpoints.filter.statusAria': 'Endpoint status',
  'pages.endpoints.filter.statusPlaceholder': 'All statuses',
  'pages.endpoints.footer.unitEndpoints': 'endpoints',
  'pages.endpoints.install.adminPowerShell': 'Administrator PowerShell',
  'pages.endpoints.install.arch': 'Architecture',
  'pages.endpoints.install.buildSource': 'Build source',
  'pages.endpoints.install.copied': 'Copied',
  'pages.endpoints.install.copyCommand': 'Copy command',
  'pages.endpoints.install.currentArtifact': 'Current artifact',
  'pages.endpoints.install.devicePlatform': 'Device platform',
  'pages.endpoints.install.department': 'Department',
  'pages.endpoints.install.departmentHint':
    'Devices installed with this key are assigned to the department automatically; assignment does not change permissions or policies.',
  'pages.endpoints.install.departmentLoadFailed': 'Failed to load departments',
  'pages.endpoints.install.departmentPlaceholder':
    'No department (organization-level)',
  'pages.endpoints.install.departmentScope': 'Department: {name}',
  'pages.endpoints.install.orgScope': 'Organization-level',
  'pages.endpoints.install.retry': 'Retry',
  'pages.endpoints.install.installKey': 'Install key',
  'pages.endpoints.install.keyIncluded':
    'axik_{prefix}… · unlimited devices · embedded in the command',
  'pages.endpoints.install.keyLoading': 'Loading install key…',
  'pages.endpoints.install.keyReusableHint':
    'The same command works on multiple devices; reinstalling or upgrading reuses the existing device and does not create a new record.',
  'pages.endpoints.install.keyRotated':
    'Install key rotated; the old key is now invalid',
  'pages.endpoints.install.keyUnavailable': 'Install key unavailable',
  'pages.endpoints.install.keyUnavailableHint':
    'A deployment command cannot be generated while the install key is unavailable.',
  'pages.endpoints.install.keyUnavailableTitle':
    'Install key temporarily unavailable',
  'pages.endpoints.install.loadKeyFailed': 'Failed to load install key',
  'pages.endpoints.install.loadReleasesFailed':
    'Failed to load release information',
  'pages.endpoints.install.localBuild': 'Local build',
  'pages.endpoints.install.localBuildNote':
    'Local build artifacts only verify SHA-256 integrity and are not release-signed; suitable for development and testing. Use pipeline-built artifacts for external distribution.',
  'pages.endpoints.install.manualAcceptanceNote':
    'Installation, OS permissions, upgrades and uninstalls must be manually verified on the target machine; see docs/operations/agent-manual-test.md.',
  'pages.endpoints.install.manualDownload': 'Download artifact',
  'pages.endpoints.install.manualDownloadHint':
    'The one-line command already includes the download; manual download is usually unnecessary.',
  'pages.endpoints.install.noArtifact':
    'No artifact available for this platform',
  'pages.endpoints.install.noPublishedArtifact':
    'No published artifact for this platform',
  'pages.endpoints.install.notPublishedAdminDesc':
    'Upload the tar.gz bundle produced by the release pipeline (containing release-index.yaml and artifacts); it becomes installable after validation.',
  'pages.endpoints.install.notPublishedTitle':
    'This deployment has not published artifacts for {os}/{arch}',
  'pages.endpoints.install.notPublishedUserDesc':
    'Ask a platform administrator to upload the release bundle or deliver artifacts with the deployment, then refresh.',
  'pages.endpoints.install.platformDesc':
    'Artifacts are published per platform and architecture; the install script detects the OS and architecture on the target machine automatically.',
  'pages.endpoints.install.platformHeading': 'Platform and architecture',
  'pages.endpoints.install.preparingCommand': 'Preparing deployment command…',
  'pages.endpoints.install.publishFailed': 'Failed to publish artifact',
  'pages.endpoints.install.publishSuccess': 'Published {count} artifacts',
  'pages.endpoints.install.refreshReleases': 'Refresh release information',
  'pages.endpoints.install.releaseBuild': 'Release build',
  'pages.endpoints.install.releaseBuildWithIdentity':
    'Release build ({identity})',
  'pages.endpoints.install.reviewCommand':
    '# Download and review the script before running',
  'pages.endpoints.install.reviewCommandWithKey':
    '# Download and review the script before running (the command already includes the install key)',
  'pages.endpoints.install.reviewThenRun': 'Review the script, then run',
  'pages.endpoints.install.rotateKey': 'Rotate key',
  'pages.endpoints.install.rotateKeyFailed': 'Failed to rotate install key',
  'pages.endpoints.install.selectManually':
    'Please select the command manually and copy it',
  'pages.endpoints.install.selectionHint':
    'Command selected; press Ctrl+C (Cmd+C on macOS) to copy',
  'pages.endpoints.install.stepAfter': 'After install',
  'pages.endpoints.install.stepDeviceAppears':
    'Device appears in the endpoint list',
  'pages.endpoints.install.stepDeviceAppearsDesc':
    'Status becomes online within about 10 seconds.',
  'pages.endpoints.install.stepExecute': 'Run the installer',
  'pages.endpoints.install.stepFda': 'macOS Full Disk Access',
  'pages.endpoints.install.stepFdaDesc':
    'When projects are under Desktop / Documents / Downloads, grant Full Disk Access to axivow-agent; otherwise project files will be reported as coverage gaps.',
  'pages.endpoints.install.stepPlatform': 'Choose platform',
  'pages.endpoints.install.stepVerifyAssets': 'Verify assets and version',
  'pages.endpoints.install.stepVerifyAssetsDesc':
    'Open the endpoint details and confirm assets, discovery scope and agent version have been reported.',
  'pages.endpoints.install.subtitle':
    'Download, verify, install and register with a single command',
  'pages.endpoints.install.terminal': 'Terminal',
  'pages.endpoints.install.title': 'Register and install agent',
  'pages.endpoints.install.uploadBundle': 'Upload release bundle',
  'pages.endpoints.install.uploadBundleTooltip':
    'Upload release bundle (tar.gz containing release-index.yaml and artifacts)',
  'pages.endpoints.install.verifyCollapse':
    'Verify and troubleshoot: artifacts, scripts and OS permissions',
  'pages.endpoints.install.verifyHeading': 'Confirm the device is online',
  'pages.endpoints.install.version': 'Version',
  'pages.endpoints.modal.confirmTitleRevoke': 'Confirm device token revocation',
  'pages.endpoints.modal.confirmTitleUninstall':
    'Confirm remote uninstall dispatch',
  'pages.endpoints.modal.dispatchRevokeTitle': 'Dispatch revocation',
  'pages.endpoints.modal.dispatchUninstallTitle': 'Dispatch uninstall task',
  'pages.endpoints.modal.okDispatchRevoke': 'Dispatch revocation',
  'pages.endpoints.modal.okUninstall': 'Dispatch uninstall',
  'pages.endpoints.modal.revokeBody':
    'The device token of {hostname} will be revoked; the endpoint must re-register to report again.',
  'pages.endpoints.modal.revokeConfirmBody':
    'Revoke the endpoint identity of "{hostname}". Dispatching the request does not mean the endpoint is revoked; the status changes only after the endpoint reports back.',
  'pages.endpoints.modal.revokeFailed': 'Revocation failed',
  'pages.endpoints.modal.revokeSuccess': 'Device token revoked',
  'pages.endpoints.modal.uninstallBody':
    'A remote uninstall will be dispatched to {hostname}. The agent removes itself after cleanup; the final result depends on the endpoint status.',
  'pages.endpoints.modal.uninstallConfirmBody':
    'Dispatch an uninstall to "{hostname}". Dispatching the task does not mean the endpoint is uninstalled; the status changes only after the endpoint reports back.',
  'pages.endpoints.modal.uninstallPending':
    'Uninstall task dispatched (pending)',
  'pages.endpoints.model.attention': 'Needs attention',
  'pages.endpoints.model.total': '{count} total',
  'pages.endpoints.owner.accountLabel': 'Account / employee ID (optional)',
  'pages.endpoints.owner.accountPlaceholder': 'e.g. lichen or E1024',
  'pages.endpoints.owner.accountTooLong':
    'Account/employee ID cannot exceed 64 characters',
  'pages.endpoints.owner.assignDepartment': 'Assign department',
  'pages.endpoints.owner.batchTitle': 'Bulk register owner ({count} endpoints)',
  'pages.endpoints.owner.bulkError': 'Failed to set owners in bulk',
  'pages.endpoints.owner.cardTitle': 'Ownership',
  'pages.endpoints.owner.cardTooltip':
    'The owner is the employee name, not a login account; ownership is used only for organizational governance and filtering and does not change endpoint visibility, policy enforcement or permissions.',
  'pages.endpoints.owner.changeDepartment': 'Change department',
  'pages.endpoints.owner.changeOwner': 'Change owner',
  'pages.endpoints.owner.changeTitle': 'Change owner',
  'pages.endpoints.owner.clearCheckbox': 'Clear owner (set to unregistered)',
  'pages.endpoints.owner.clearOk': 'Clear owner',
  'pages.endpoints.owner.clearSuccess':
    'Cleared the owner of {updated} endpoints',
  'pages.endpoints.owner.departmentLabel': 'Department',
  'pages.endpoints.owner.departmentsLoadFailed':
    'Failed to load department tree',
  'pages.endpoints.owner.descMulti':
    'Overwrites the current owner of these endpoints; duplicate names are allowed.',
  'pages.endpoints.owner.descSingle':
    'Owner and department assignment are independent.',
  'pages.endpoints.owner.hint':
    'The owner is the employee name used for display and lookup, not a login account.',
  'pages.endpoints.owner.label': 'Owner',
  'pages.endpoints.owner.nameLabel': 'Owner (employee name)',
  'pages.endpoints.owner.namePlaceholder': 'e.g. Li Chen',
  'pages.endpoints.owner.nameRequired': 'Please enter an owner',
  'pages.endpoints.owner.nameTooLong': 'Name cannot exceed 64 characters',
  'pages.endpoints.owner.noDepartmentsDesc':
    'Create departments under "System management → Organization directory" first, then assign endpoints.',
  'pages.endpoints.owner.noDepartmentsTitle': 'No departments available',
  'pages.endpoints.owner.notFilled': 'Not filled',
  'pages.endpoints.owner.notRegistered': 'Unregistered',
  'pages.endpoints.owner.partialSuccess':
    'Processed {updated}; {failed} failed',
  'pages.endpoints.owner.registerOwner': 'Register owner',
  'pages.endpoints.owner.saveFailed': 'Save failed',
  'pages.endpoints.owner.saveOk': 'Save owner',
  'pages.endpoints.owner.setSuccess':
    'Set the owner of {updated} endpoints to {name}',
  'pages.endpoints.owner.setTarget':
    'Set the owner of {count} endpoints to: {name}',
  'pages.endpoints.risk.action.viewAlerts': 'View alerts',
  'pages.endpoints.risk.action.viewFinding': 'View assessment',
  'pages.endpoints.risk.alertsDesc':
    'These alerts occurred on this endpoint and relate to agent sessions and hook events; they do not automatically correspond to a specific installed component.',
  'pages.endpoints.risk.alertsEmpty': 'This endpoint has no runtime alerts.',
  'pages.endpoints.risk.alertsLoadFailed': 'Failed to load runtime alerts',
  'pages.endpoints.risk.alertsTag': 'Endpoint runtime alerts {count}',
  'pages.endpoints.risk.alertsTitle': 'Runtime alerts',
  'pages.endpoints.risk.assetType.agent': 'AI Agent',
  'pages.endpoints.risk.assetType.mcpServer': 'MCP Server',
  'pages.endpoints.risk.assetType.modelEndpoint': 'Model endpoint',
  'pages.endpoints.risk.assetType.skill': 'Skill',
  'pages.endpoints.risk.column.actions': 'Actions',
  'pages.endpoints.risk.column.asset': 'Asset',
  'pages.endpoints.risk.column.basis': 'Detection basis',
  'pages.endpoints.risk.column.lastSeen': 'Last seen',
  'pages.endpoints.risk.column.location': 'Location',
  'pages.endpoints.risk.column.result': 'Result',
  'pages.endpoints.risk.column.risk': 'Risk',
  'pages.endpoints.risk.column.severity': 'Severity',
  'pages.endpoints.risk.column.status': 'Status',
  'pages.endpoints.risk.findingsDesc':
    'From Skill static/sandbox assessment; duplicate results for the same asset version are merged by rule and location.',
  'pages.endpoints.risk.findingsEmpty':
    'No risks found for assets observed on this endpoint; this does not mean the assets are safe.',
  'pages.endpoints.risk.findingsLoadFailed': 'Failed to load risk findings',
  'pages.endpoints.risk.findingsTag': 'Related findings {count}',
  'pages.endpoints.risk.findingsTitle': 'Asset risk findings',
  'pages.endpoints.risk.locationMissing': 'No location provided',
  'pages.endpoints.risk.ruleIdTooltip': 'Rule ID: {ruleId}',
  'pages.endpoints.risk.summaryNote':
    'Findings relate to assets observed on this endpoint; alerts relate to the endpoint scope. Neither implies the same Skill or the same operation.',
  'pages.endpoints.scan.confirmContent':
    'Dispatch an asset scan to "{hostname}". This only creates a scan task; assets update after the endpoint reports.',
  'pages.endpoints.scan.confirmOk': 'Dispatch scan',
  'pages.endpoints.scan.confirmTitle': 'Dispatch scan task',
  'pages.endpoints.scan.failed': 'Failed to dispatch scan command',
  'pages.endpoints.scan.success':
    'Scan command dispatched; assets will appear after refresh',
  'pages.endpoints.selection.selectedPrefix': 'Selected',
  'pages.endpoints.selection.selectedSuffix': 'endpoints',
  'pages.endpoints.status.degraded': 'Degraded',
  'pages.endpoints.status.offline': 'Offline',
  'pages.endpoints.status.online': 'Online',
  'pages.endpoints.status.registered': 'Registered (not online)',
  'pages.endpoints.status.revoked': 'Revoked',
  'pages.endpoints.status.rollback': 'Rolling back',
  'pages.endpoints.status.uninstalling': 'Uninstalling',
  'pages.endpoints.status.uninstalled': 'Uninstalled',
  'pages.endpoints.status.uninstallFailed': 'Uninstall failed',
  'pages.endpoints.status.uninstallPartial': 'Partially uninstalled',
  'pages.endpoints.status.upgradeFailed': 'Upgrade failed',
  'pages.endpoints.status.upgradePending': 'Upgrade pending',
  'pages.endpoints.status.upgrading': 'Upgrading',
  'pages.endpoints.subtitle':
    'Track AI agents, components and runtime evidence from endpoint machines; owners and department assignments are maintained here.',
  'pages.endpoints.table.title': 'Endpoints',
  'pages.endpoints.title': 'Endpoint assets',
  'pages.endpoints.upgrade.failed': 'Failed to dispatch upgrade task',
  'pages.endpoints.upgrade.manualPlaceholder':
    'Release index unavailable; enter the version manually',
  'pages.endpoints.upgrade.modalTitle': 'Upgrade endpoint',
  'pages.endpoints.upgrade.selectPlaceholder':
    'Select a version from the release index',
  'pages.endpoints.upgrade.success': 'Upgrade task dispatched (pending)',
  'pages.endpoints.upgrade.targetVersion': 'Target version',
  'pages.endpoints.upgradeStage.applying': 'Applying',
  'pages.endpoints.upgradeStage.dispatchedWaiting':
    'Dispatched · awaiting report',
  'pages.endpoints.upgradeStage.downloading': 'Downloading',
  'pages.endpoints.upgradeStage.offered': 'Accepted by endpoint',
  'pages.endpoints.upgradeStage.unknown': 'Unknown status',
  'pages.endpoints.upgradeStage.verifying': 'Verifying',
  'pages.endpoints.upgradeStatus.acknowledged': 'Dispatched',
  'pages.endpoints.upgradeStatus.approved': 'Pending dispatch',
  'pages.endpoints.upgradeStatus.authorized': 'Pending dispatch',
  'pages.endpoints.upgradeStatus.cancelled': 'Cancelled',
  'pages.endpoints.upgradeStatus.confirmed': 'Confirmed',
  'pages.endpoints.upgradeStatus.dispatched': 'Dispatched',
  'pages.endpoints.upgradeStatus.dispatching': 'Dispatching',
  'pages.endpoints.upgradeStatus.executing': 'In progress',
  'pages.endpoints.upgradeStatus.expired': 'Expired',
  'pages.endpoints.upgradeStatus.failed': 'Upgrade failed',
  'pages.endpoints.upgradeStatus.requested': 'Pending dispatch',
  'pages.endpoints.upgradeStatus.rolledBack': 'Rolled back',
  'pages.endpoints.upgradeStatus.succeeded': 'Upgrade succeeded',
  'pages.endpoints.upgradeStatus.unsupported': 'Unsupported',
  'pages.endpoints.upgradeTooltip.reason': 'Latest report: {reason}',
  'pages.endpoints.upgradeTooltip.stage': 'Current stage: {stage}',
  'pages.endpoints.upgradeTooltip.status': 'Upgrade status: {label}',
  'pages.endpoints.upgradeTooltip.updatedAt': 'Updated at: {time}',

  'pages.rollouts.action.abort': 'Abort',
  'pages.rollouts.action.abortHint':
    'After aborting, no new offers are delivered; endpoints not yet offered and offered-but-not-executed are marked skipped; endpoints already in the download/replace stage continue and report back via the agent.',
  'pages.rollouts.action.backToList': 'Back to list',
  'pages.rollouts.action.create': 'Create rollout',
  'pages.rollouts.action.pause': 'Pause',
  'pages.rollouts.action.pauseHint':
    'After pausing, no new batches are activated and no new offers are materialized; offers already materialized but not yet delivered may still arrive, and delivered upgrades complete on the agent.',
  'pages.rollouts.action.promote': 'Promote next batch',
  'pages.rollouts.action.promoteHint':
    'Promotion is only possible after all endpoints in the current batch reach a terminal state; while endpoints are still running the server returns 409 and does not advance early.',
  'pages.rollouts.action.resume': 'Resume',
  'pages.rollouts.action.resumeHint':
    'Resuming reactivates the current batch. If the rollout was paused because its execution window has ended, the worker pauses it again on the next scan; create a new rollout to keep upgrading.',
  'pages.rollouts.action.rollback': 'Plan-level rollback',
  'pages.rollouts.action.rollbackHint':
    'Create a reverse rollout at the rollback version; downgrade offers are generated only for endpoints that were verified in the source rollout and report agent:upgrade_offer_v2. Other endpoints are excluded.',
  'pages.rollouts.action.start': 'Start',
  'pages.rollouts.action.startHint':
    'Start batch 1 and deliver upgrade offers to its endpoints. You can still pause or abort afterwards.',
  'pages.rollouts.alert.loadDesc':
    '{note}The current list is incomplete; it does not mean there are no more rollouts.',
  'pages.rollouts.alert.loadTitle': 'Failed to load rollouts',
  'pages.rollouts.alert.noAccessDesc':
    'Viewing rollouts requires the endpoints:read permission.',
  'pages.rollouts.alert.noAccessTitle': 'Access denied',
  'pages.rollouts.column.actions': 'Actions',
  'pages.rollouts.column.createdAt': 'Created at',
  'pages.rollouts.column.endpoint': 'Endpoint',
  'pages.rollouts.column.error': 'Error summary',
  'pages.rollouts.column.execStatus': 'Execution status',
  'pages.rollouts.column.fromVersion': 'From version',
  'pages.rollouts.column.groups': 'Target device groups / endpoints',
  'pages.rollouts.column.osArch': 'OS / architecture',
  'pages.rollouts.column.progress': 'Verification progress',
  'pages.rollouts.column.stage': 'Current stage',
  'pages.rollouts.column.targetEndpointsLabel': 'Target endpoints',
  'pages.rollouts.column.targetVersion': 'Target version',
  'pages.rollouts.column.updated': 'Last updated',
  'pages.rollouts.column.wave': 'Batch',
  'pages.rollouts.confirm.reasonRequired': 'Please provide a reason',
  'pages.rollouts.count.endpoints': '{count} endpoints',
  'pages.rollouts.detail.noAccessSubtitle': 'View rollout details',
  'pages.rollouts.detail.notStarted': 'Not started',
  'pages.rollouts.detail.paused': 'Paused',
  'pages.rollouts.detail.statusPlaceholder': 'All statuses',
  'pages.rollouts.detail.subtitle':
    'Target version v{version} · created at {time}',
  'pages.rollouts.detail.targetStatusAria': 'Endpoint status',
  'pages.rollouts.detail.targetsLoadFailed':
    'Failed to load endpoint execution data',
  'pages.rollouts.detail.viewFullId': 'See details for the full ID',
  'pages.rollouts.detail.waitingWindow':
    'Waiting for the execution window to start',
  'pages.rollouts.detail.waveActivated': 'Batch {seq} activated · 0 delivered',
  'pages.rollouts.detail.waveActive':
    'Batch {seq} in progress · {pending} pending delivery',
  'pages.rollouts.detail.waveAria': 'Batch',
  'pages.rollouts.detail.waveCompleted': 'Batch {seq} completed',
  'pages.rollouts.detail.wavePlaceholder': 'All batches',
  'pages.rollouts.drawer.actionId': 'Related action',
  'pages.rollouts.drawer.errorCode': 'Error code',
  'pages.rollouts.drawer.errorDetail': 'Error details',
  'pages.rollouts.drawer.noHostname': 'Hostname not returned',
  'pages.rollouts.drawer.offeredAt': 'Offered at',
  'pages.rollouts.drawer.restartedAt': 'Restarted at',
  'pages.rollouts.drawer.stage': 'Stage',
  'pages.rollouts.drawer.status': 'Status',
  'pages.rollouts.drawer.title': 'Endpoint execution receipt',
  'pages.rollouts.drawer.verifiedAt': 'Verified at',
  'pages.rollouts.empty.loadFailed': 'Failed to load; no data available',
  'pages.rollouts.empty.noAccess':
    'You do not have permission to view rollouts',
  'pages.rollouts.empty.noVersionMatch':
    'No rollouts match this target version',
  'pages.rollouts.empty.none': 'No rollouts yet',
  'pages.rollouts.error.load': 'Failed to load rollout',
  'pages.rollouts.error.loadTitle': 'Failed to load rollout',
  'pages.rollouts.filter.statusAria': 'Rollout status',
  'pages.rollouts.filter.statusPlaceholder': 'All statuses',
  'pages.rollouts.filter.versionAria': 'Target version',
  'pages.rollouts.filter.versionPlaceholder': 'All target versions',
  'pages.rollouts.footer.unitEndpoints': 'endpoints',
  'pages.rollouts.footer.unitPlans': 'rollouts',
  'pages.rollouts.groups.scopeFallback': 'By endpoint scope',
  'pages.rollouts.listSeparator': ', ',
  'pages.rollouts.message.actionFailed': '{action} failed',
  'pages.rollouts.message.actionSubmitted':
    '{action} request submitted; the status changes only after the endpoint reports back',
  'pages.rollouts.message.rollbackCreated':
    'Reverse rollback rollout created; start it in the reverse rollout',
  'pages.rollouts.modal.ok': 'Confirm execution',
  'pages.rollouts.modal.reasonLabel':
    'Reason (required, recorded in audit log)',
  'pages.rollouts.modal.reasonPlaceholder': 'Reason (recorded in audit log)',
  'pages.rollouts.nextStep.aborted':
    'The rollout was aborted{reason}. Endpoints not yet offered were skipped; endpoints in the execution stage still complete and report back via the agent.',
  'pages.rollouts.nextStep.activatedNoDelivery':
    'Batch {seq} is activated but no endpoint has entered delivery yet; the API did not return a specific scheduling reason.',
  'pages.rollouts.nextStep.activeAuto':
    'Batch {seq} is in progress. After all endpoints in this batch finish, the Worker advances to the next batch automatically based on the deployment-configured dwell interval.',
  'pages.rollouts.nextStep.activeManual':
    'Batch {seq} is in progress. After all endpoints in this batch finish, click "Promote next batch" to continue.',
  'pages.rollouts.nextStep.completed':
    'The rollout is complete; all batches have finished.',
  'pages.rollouts.nextStep.idle':
    'No batch is in progress; waiting to advance.',
  'pages.rollouts.nextStep.notStarted':
    'The rollout has been created but not started. Click "Start" to activate batch 1 and deliver upgrade offers to its endpoints.',
  'pages.rollouts.nextStep.paused':
    'The rollout is paused{reason}. Pausing does not withdraw materialized offers (those materialized but not yet delivered may still arrive); resuming continues the current batch, and a pause caused by the window ending does not auto-advance.',
  'pages.rollouts.nextStep.reasonSuffix': ': {reason}',
  'pages.rollouts.nextStep.rolledBack': 'The rollout was rolled back.',
  'pages.rollouts.nextStep.waitingWindow':
    'Auto-advance takes effect after the execution window starts ({time}); manual promotion is not restricted by the window.',
  'pages.rollouts.nextStep.waitingWindowStart':
    'Batch 1 will start automatically after the execution window starts ({time}); manual promotion is not restricted by the window.',
  'pages.rollouts.nextStep.waveDone':
    'Batch {seq} is complete; waiting to promote the next batch.',
  'pages.rollouts.pauseReason.failureThreshold':
    'Failure rate exceeded the threshold; paused automatically',
  'pages.rollouts.pauseReason.windowElapsed':
    'Execution window ended; paused automatically',
  'pages.rollouts.progress.executing': '{count} executing',
  'pages.rollouts.progress.failed': '{count} failed',
  'pages.rollouts.progress.noDataTooltip':
    'The list API did not return progress data',
  'pages.rollouts.progress.offered': '{count} delivered',
  'pages.rollouts.progress.pending': '{count} pending delivery',
  'pages.rollouts.progress.restarted': '{count} awaiting verification',
  'pages.rollouts.progress.title': 'Verification progress',
  'pages.rollouts.progress.verified': '{verified}/{total} verified',
  'pages.rollouts.section.targets': 'Endpoint execution',
  'pages.rollouts.section.waveHint':
    'Click a batch to filter the endpoints below; endpoint and verification counts are computed by the server',
  'pages.rollouts.section.waveProgress': 'Batch progress',
  'pages.rollouts.stage.executing': 'Executing',
  'pages.rollouts.stage.failed': 'Failed',
  'pages.rollouts.stage.offered': 'Delivered',
  'pages.rollouts.stage.pending': 'Pending delivery',
  'pages.rollouts.stage.restarted': 'Awaiting verification',
  'pages.rollouts.stage.rolledBack': 'Rolled back',
  'pages.rollouts.stage.skipped': 'Skipped',
  'pages.rollouts.stage.verified': 'Verified',
  'pages.rollouts.stageText.applying': 'Replacing',
  'pages.rollouts.stageText.downloading': 'Downloading',
  'pages.rollouts.stageText.offered': 'Delivered',
  'pages.rollouts.stageText.restarted': 'Restarted',
  'pages.rollouts.stageText.verifying': 'Verifying',
  'pages.rollouts.state.notStarted': 'Not started',
  'pages.rollouts.state.unspecified': 'Not specified',
  'pages.rollouts.status.aborted': 'Aborted',
  'pages.rollouts.status.active': 'In progress',
  'pages.rollouts.status.completed': 'Completed',
  'pages.rollouts.status.paused': 'Paused',
  'pages.rollouts.status.rolledBack': 'Rolled back',
  'pages.rollouts.subtitle':
    'Roll out new agent versions to device groups in staged batches; creation starts batch 1 and later batches advance automatically by default',
  'pages.rollouts.summary.advance': 'Advance mode',
  'pages.rollouts.summary.auto': 'Automatic',
  'pages.rollouts.summary.createdAt': 'Created at',
  'pages.rollouts.summary.creator': 'Created by',
  'pages.rollouts.summary.currentWave': 'Current batch',
  'pages.rollouts.summary.manual': 'Manual',
  'pages.rollouts.summary.rollbackVersion': 'Rollback version',
  'pages.rollouts.summary.scope': 'Target device groups',
  'pages.rollouts.summary.startedAt': 'Started at',
  'pages.rollouts.summary.status': 'Rollout status',
  'pages.rollouts.summary.targetVersion': 'Target version',
  'pages.rollouts.summary.threshold': 'Failure threshold',
  'pages.rollouts.summary.thresholdValue':
    '{percent}% (effective with automatic advance)',
  'pages.rollouts.summary.title': 'Rollout summary',
  'pages.rollouts.summary.total': 'Target endpoints',
  'pages.rollouts.summary.window': 'Execution window',
  'pages.rollouts.targetStatus.acknowledged': 'Acknowledged',
  'pages.rollouts.targetStatus.applying': 'Replacing',
  'pages.rollouts.targetStatus.downloading': 'Downloading',
  'pages.rollouts.targetStatus.failed': 'Failed',
  'pages.rollouts.targetStatus.offered': 'Delivered',
  'pages.rollouts.targetStatus.pending': 'Pending delivery',
  'pages.rollouts.targetStatus.restarted': 'Restarted, awaiting confirmation',
  'pages.rollouts.targetStatus.rolledBack': 'Rolled back',
  'pages.rollouts.targetStatus.skipped': 'Skipped',
  'pages.rollouts.targetStatus.verified': 'Verified',
  'pages.rollouts.targets.empty': 'No matching endpoints',
  'pages.rollouts.title': 'Rollouts',
  'pages.rollouts.wave.noTargets': 'No target endpoints',
  'pages.rollouts.wave.waveNumber': 'Batch {seq}',
  'pages.rollouts.waveStatus.active': 'In progress',
  'pages.rollouts.waveStatus.completed': 'Completed',
  'pages.rollouts.waveStatus.failed': 'Failed',
  'pages.rollouts.waveStatus.paused': 'Paused',
  'pages.rollouts.waveStatus.pending': 'Not started',
  'pages.rollouts.waveTable.completedAt': 'Completed {time}',
  'pages.rollouts.waveTable.empty': 'No batches yet',
  'pages.rollouts.waveTable.filtering': 'Filtering',
  'pages.rollouts.waveTable.ratio': 'Percent / actual endpoints',
  'pages.rollouts.waveTable.startedAt': 'Started {time}',
  'pages.rollouts.waveTable.status': 'Status',
  'pages.rollouts.waveTable.times': 'Start / completion time',
  'pages.rollouts.waveTable.verifiedFailed': 'Verified / failed',
  'pages.rollouts.waveTable.wave': 'Batch',
  'pages.rollouts.window.unlimited': 'Unlimited',
  'pages.rollouts.wizard.addWave': 'Add batch',
  'pages.rollouts.wizard.advanceMode': 'Advance mode',
  'pages.rollouts.wizard.affectedEndpoints': ' ({count} endpoints affected)',
  'pages.rollouts.wizard.afterCreate': 'Behavior after creation',
  'pages.rollouts.wizard.afterCreateDesc':
    'The rollout is created as "in progress, not started" and does not deliver anything automatically; click "Start" on the detail page to activate batch 1.',
  'pages.rollouts.wizard.afterCreateDescAuto':
    'After creation, batch 1 starts automatically and upgrade offers are delivered (if the execution window has not started, the Worker starts it when the window opens); later batches advance automatically after all endpoints in the current batch finish.',
  'pages.rollouts.wizard.applyHalfSplit': 'Use two batches of 50%',
  'pages.rollouts.wizard.artifactAvailability':
    'Target artifact availability: ',
  'pages.rollouts.wizard.artifactCovered':
    'The target-version artifact in the release index covers all platforms in scope.',
  'pages.rollouts.wizard.autoAdvance': 'Automatic advance',
  'pages.rollouts.wizard.autoAdvanceExtra':
    'On by default: after creation batch 1 starts automatically (if the execution window has not started, the Worker starts it when the window opens), and the Worker advances later batches using the deployment-configured dwell interval after the current batch finishes; the execution window and failure threshold apply only in this mode. Off: an administrator starts and promotes manually from the detail page.',
  'pages.rollouts.wizard.byArch': 'Architecture',
  'pages.rollouts.wizard.byOs': 'OS',
  'pages.rollouts.wizard.byVersion': 'From version',
  'pages.rollouts.wizard.candidateEndpoints': 'Candidate endpoints',
  'pages.rollouts.wizard.checking': 'Running preflight check…',
  'pages.rollouts.wizard.conditionsTitle': 'Advance conditions',
  'pages.rollouts.wizard.create': 'Create rollout',
  'pages.rollouts.wizard.createFailed': 'Failed to create rollout',
  'pages.rollouts.wizard.createHintBlocked':
    'Creation is enabled after the preflight check passes',
  'pages.rollouts.wizard.createHintReady':
    'After creation the rollout is in progress but not started and delivers nothing automatically',
  'pages.rollouts.wizard.createHintReadyAuto':
    'Creation starts batch 1 automatically and delivers upgrade offers; if the execution window has not started, it starts when the window opens',
  'pages.rollouts.wizard.createNoRollout':
    'Creation failed: the server did not return a rollout',
  'pages.rollouts.wizard.createOnlyHint':
    'Clicking "Create rollout" only saves the rollout and delivers no offers to any endpoint.',
  'pages.rollouts.wizard.createOnlyHintAuto':
    'Clicking "Create rollout" creates the rollout, starts batch 1 automatically and delivers upgrade offers; if the execution window has not started, it starts when the window opens.',
  'pages.rollouts.wizard.created':
    'Rollout created; start batch 1 from the detail page (target version v{version})',
  'pages.rollouts.wizard.createdAutoPending':
    'Rollout created; batch 1 will start automatically when the execution window opens (target version v{version})',
  'pages.rollouts.wizard.createdStarted':
    'Rollout created and batch 1 started (target version v{version})',
  'pages.rollouts.wizard.excludedAlreadyOnVersionReason':
    ' (already at or above the target version; skipped automatically)',
  'pages.rollouts.wizard.deleteWaveAria': 'Delete batch {index}',
  'pages.rollouts.wizard.determinedAfterPreflight':
    'Determined after preflight',
  'pages.rollouts.wizard.excludedEndpoints': 'Excluded endpoints',
  'pages.rollouts.wizard.exclusionReasons': 'Exclusion reasons',
  'pages.rollouts.wizard.expectedEndpoints': 'Estimated endpoints',
  'pages.rollouts.wizard.failureThreshold': 'Failure threshold (%)',
  'pages.rollouts.wizard.failureThresholdExtra':
    'Effective only when automatic advance is on and the Worker is running: failure rate = failed ÷ (failed + verified + rolled back + skipped). The Worker pauses the rollout automatically when the rate strictly exceeds the threshold. The threshold is stored as a rollout parameter and shown with the rollout.',
  'pages.rollouts.wizard.failureThresholdRequired':
    'Please enter a failure threshold',
  'pages.rollouts.wizard.groups': 'Device groups',
  'pages.rollouts.wizard.groupsExtra':
    'A snapshot of target endpoints is saved at creation; later device group changes do not affect this rollout.',
  'pages.rollouts.wizard.groupsPlaceholder': 'Select device groups',
  'pages.rollouts.wizard.groupsRequired': 'Select at least one device group',
  'pages.rollouts.wizard.halfSplitHint':
    'To cover endpoints in every batch, use two batches of 50%.',
  'pages.rollouts.wizard.loadOptionsFailed':
    'Failed to load release versions or device groups',
  'pages.rollouts.wizard.next': 'Next',
  'pages.rollouts.wizard.noPreflight':
    'No preflight result is available; run the preflight check again.',
  'pages.rollouts.wizard.notSelected': 'Not selected',
  'pages.rollouts.wizard.optionsLoadFailedDesc':
    '{error}. Fix the issue, then close and reopen the window to retry.',
  'pages.rollouts.wizard.optionsLoadFailedTitle':
    'Failed to load release index or device groups',
  'pages.rollouts.wizard.percentPlaceholder': 'Percent',
  'pages.rollouts.wizard.percentRequired': 'Please enter a percentage',
  'pages.rollouts.wizard.preflightBlocked':
    'Preflight check failed: creating with the current scope would be rejected by the backend. Resolve the exclusions above first.',
  'pages.rollouts.wizard.preflightFailed': 'Preflight check failed',
  'pages.rollouts.wizard.preflightFailedDesc':
    '. Return to the previous step and adjust the version, scope or batch ratios.',
  'pages.rollouts.wizard.preflightFailedTitle': 'Preflight check failed',
  'pages.rollouts.wizard.preflightPassed': 'Preflight check passed',
  'pages.rollouts.wizard.preflightPassedDesc':
    '. Confirm the scope below and create the rollout; creation delivers nothing automatically.',
  'pages.rollouts.wizard.preflightPassedDescAuto':
    '. Confirm the scope below and create the rollout; automatic mode starts batch 1 immediately and delivers upgrade offers (if the execution window has not started, it starts when the window opens).',
  'pages.rollouts.wizard.previous': 'Previous',
  'pages.rollouts.wizard.recheck': 'Run preflight again',
  'pages.rollouts.wizard.rollbackVersion': 'Rollback version (optional)',
  'pages.rollouts.wizard.rollbackVersionAria': 'Rollback version',
  'pages.rollouts.wizard.rollbackVersionExtra':
    'Leave empty for "not specified". Plan-level rollback is a separate action on the detail page: a reverse rollout is created at that version and applies only to endpoints that were verified and report agent:upgrade_offer_v2.',
  'pages.rollouts.wizard.rollbackVersionShort': 'Rollback version',
  'pages.rollouts.wizard.stepPreflight': 'Preflight and confirm',
  'pages.rollouts.wizard.stepScope': 'Version and scope',
  'pages.rollouts.wizard.stepWaves': 'Batches and advancement',
  'pages.rollouts.wizard.targetVersion': 'Target version',
  'pages.rollouts.wizard.targetVersionRequired':
    'Select a target version from the release index',
  'pages.rollouts.wizard.thresholdShort': 'Failure threshold',
  'pages.rollouts.wizard.title': 'Create rollout',
  'pages.rollouts.wizard.upgradableCount': 'Upgradable endpoints',
  'pages.rollouts.wizard.upgradableEndpoints': 'Upgradable endpoints',
  'pages.rollouts.wizard.waveActual': 'Actual endpoints',
  'pages.rollouts.wizard.waveAtLeastOne': 'At least one batch is required',
  'pages.rollouts.wizard.waveColumn': 'Batch',
  'pages.rollouts.wizard.waveComposition': 'Batch composition',
  'pages.rollouts.wizard.wavePercent': 'Batch percentage',
  'pages.rollouts.wizard.wavePercentAria': 'Batch {index} percentage',
  'pages.rollouts.wizard.wavePreview': 'Batch preview',
  'pages.rollouts.wizard.waveRatioLabel': 'Batch ratios',
  'pages.rollouts.wizard.waveTooMany':
    'At most {max} batches; currently {count}',
  'pages.rollouts.wizard.waveTotal': 'Total {total}%',
  'pages.rollouts.wizard.waveTotalInvalid':
    'The current total is {total}%; it must equal 100%',
  'pages.rollouts.wizard.waveTotalSuffix': ', must equal 100%',
  'pages.rollouts.wizard.wavesDesc':
    'Ratios are allocated cumulatively against the target-endpoint snapshot taken at preflight; the last batch takes the remainder. Endpoints in each batch are delivered only after that batch is activated.',
  'pages.rollouts.wizard.wavesTitle': 'Batch division',
  'pages.rollouts.wizard.windowExtra':
    'Selected in the browser local time zone ({timeZone}); leave empty for no time limit.',
  'pages.rollouts.wizard.windowLabel': 'Execution window (optional)',
  'pages.rollouts.wizard.windowShort': 'Execution window',
  'pages.rollouts.wizard.windowTooltip':
    'The window constrains automatic advance only. Nothing advances automatically before the window starts; if the rollout is still unfinished when the window ends, the Worker pauses it automatically (pause_reason=window_elapsed). After pausing, no new batches are activated and no new offers are materialized; offers already materialized but not yet delivered may still arrive, and endpoints already downloading/replacing continue and report back via the agent. Manual promotion, pausing and resuming are not restricted by the window.',
  'pages.rollouts.wizard.windowTooltipAria': 'Execution window help',
  'pages.rollouts.wizard.zeroTargetWaves':
    'Batch {seqs} has no target endpoints: activating it delivers nothing. With auto advance the worker skips it; otherwise you must promote to the next batch.',
  'pages.rollouts.wizard.zeroTargetWavesPreview':
    'Batch {seqs} has no target endpoints. To upgrade one endpoint first, use two batches of 50%.',

  'pages.assets.alert.listDesc':
    '{note}The current list is incomplete; it does not mean there are no more products.',
  'pages.assets.alert.listTitle': 'Failed to load AI product list',
  'pages.assets.alert.riskDesc':
    '{error}. The risk column shows "Risk not loaded"; this does not mean the asset has no risks.',
  'pages.assets.alert.riskTitle': 'Failed to load risk summary',
  'pages.assets.alert.statsDesc':
    '{error}. The summary at the top may be incomplete; the list is unaffected.',
  'pages.assets.alert.statsTitle': 'Failed to load asset statistics',
  'pages.assets.approval.approveAsset': 'Approve asset',
  'pages.assets.approval.approveDesc':
    'Approval confirms that the asset is manually accepted; review the risks first.',
  'pages.assets.approval.approveOk': 'Approve',
  'pages.assets.approval.approveTitle': 'Approve this asset?',
  'pages.assets.approval.revokeDesc':
    'After revocation the asset returns to the unapproved state.',
  'pages.assets.approval.revokeOk': 'Revoke approval',
  'pages.assets.approval.revokeTitle': 'Revoke approval for this asset?',
  'pages.assets.approval.updateFailed': 'Failed to update approval',
  'pages.assets.approval.updated': 'Approval status updated',
  'pages.assets.column.actions': 'Actions',
  'pages.assets.column.componentCount': '{count} components',
  'pages.assets.column.composition': 'Component composition',
  'pages.assets.column.coverage': 'Coverage',
  'pages.assets.column.endpoints': 'Endpoints',
  'pages.assets.column.modelAddress': 'Model addresses',
  'pages.assets.column.product': 'AI product',
  'pages.assets.column.risk': 'Risk',
  'pages.assets.column.riskTruncated':
    'Risks aggregated from the first 200 components only',
  'pages.assets.column.viewEndpointsComponents':
    'View endpoints and components',
  'pages.assets.detail.agentTitle': 'Agent details',
  'pages.assets.detail.assetCount': '{count} total',
  'pages.assets.detail.columnActions': 'Actions',
  'pages.assets.detail.columnAssets': 'Assets',
  'pages.assets.detail.columnCoverage': 'Coverage gaps',
  'pages.assets.detail.columnEndpoint': 'Endpoint',
  'pages.assets.detail.columnOs': 'OS',
  'pages.assets.detail.componentAssets': 'Component assets',
  'pages.assets.detail.componentCount': '{count} total',
  'pages.assets.detail.coveredEndpoints': 'Covered endpoints',
  'pages.assets.detail.governance': 'Asset governance',
  'pages.assets.detail.installPositions': 'Install locations',
  'pages.assets.detail.observations':
    'Endpoint observations (including history)',
  'pages.assets.detail.observedEndpoints': 'Observed endpoints',
  'pages.assets.detail.summaryError':
    'Failed to load endpoint asset details; asset columns on the current page may be empty.',
  'pages.assets.detail.versions': 'Versions',
  'pages.assets.detail.viewEndpoint': 'View endpoint',
  'pages.assets.drawer.approval': 'Approval',
  'pages.assets.drawer.approved': 'Approved',
  'pages.assets.drawer.createdAt': 'Created at',
  'pages.assets.drawer.endpointTitle': 'Endpoint details',
  'pages.assets.drawer.governanceTitle': 'Asset governance',
  'pages.assets.drawer.notApproved': 'Not approved',
  'pages.assets.drawer.type': 'Type',
  'pages.assets.empty.products':
    'No AI Agent products yet; they appear here after endpoints report',
  'pages.assets.error.assetLoad': 'Failed to load asset details',
  'pages.assets.error.hostLoad': 'Failed to load endpoint details',
  'pages.assets.error.statsLoad': 'Failed to load asset statistics',
  'pages.assets.filter.endpointAria': 'Endpoint',
  'pages.assets.filter.endpointPlaceholder': 'All endpoints (searchable)',
  'pages.assets.filter.searchAria': 'Search AI assets',
  'pages.assets.filter.searchPlaceholder':
    'Search AI products, agents or components',
  'pages.assets.footer.unitEndpoints': 'endpoints',
  'pages.assets.footer.unitProducts': 'products',
  'pages.assets.governance.columnActions': 'Actions',
  'pages.assets.governance.columnAsset': 'Asset',
  'pages.assets.governance.columnPath': 'Path',
  'pages.assets.governance.columnSource': 'Source',
  'pages.assets.governance.count': '{shown} / {total} assets',
  'pages.assets.governance.empty': 'This endpoint has no governable assets',
  'pages.assets.governance.searchAria': 'Search assets',
  'pages.assets.governance.searchPlaceholder':
    'Search asset name, type or path',
  'pages.assets.governance.versionApproval': 'Versions and approval',
  'pages.assets.install.none':
    'No installation detected · integration/configuration files only',
  'pages.assets.install.positions': '{total} install locations',
  'pages.assets.install.unreadable': 'Installation evidence unreadable',
  'pages.assets.subtitle':
    'Agent-centric view of endpoint distribution, component inventory and installation evidence',
  'pages.assets.title': 'AI Agent assets',
  'pages.assets.unattributed.componentCount': '{count} components',
  'pages.assets.unattributed.desc':
    'These components do not report agent_product and cannot be attributed to any AI Agent product; they are listed separately here and excluded from AI Agent product statistics.',
  'pages.assets.unattributed.loadFailed':
    'Failed to load unattributed components',
  'pages.assets.unattributed.loadFailedDesc':
    '{note}The list is incomplete; it does not mean these are the only components.',
  'pages.assets.versionUnknown': 'Version unknown',

  'pages.directory.action.addChild': 'Add sub-department',
  'pages.directory.action.adjust': 'Change department',
  'pages.directory.action.createFirstRoot': 'Create root department',
  'pages.directory.action.createRoot': 'New root department',
  'pages.directory.action.more': 'More actions',
  'pages.directory.action.move': 'Move',
  'pages.directory.action.rename': 'Rename',
  'pages.directory.batch.adjust': 'Change department',
  'pages.directory.batch.selected': '{count} selected',
  'pages.directory.children.columnName': 'Sub-department',
  'pages.directory.children.direct': 'Direct endpoints',
  'pages.directory.children.empty': 'No sub-departments yet',
  'pages.directory.children.enter': 'Open',
  'pages.directory.children.total': 'Endpoints including sub-departments',
  'pages.directory.column.actions': 'Actions',
  'pages.directory.column.agentVersion': 'Agent version',
  'pages.directory.column.department': 'Department',
  'pages.directory.column.hostname': 'Endpoint',
  'pages.directory.column.os': 'OS',
  'pages.directory.column.owner': 'Owner',
  'pages.directory.column.status': 'Online status',
  'pages.directory.department.unassigned': 'Unassigned',
  'pages.directory.delete.blockedOk': 'Cannot delete',
  'pages.directory.delete.blockedTitle': 'Cannot delete department',
  'pages.directory.delete.deleteFailed': 'Failed to delete department',
  'pages.directory.delete.deleted': 'Deleted department "{path}"',
  'pages.directory.delete.directEndpoints':
    '{count} endpoints are directly assigned to this department; choose how to handle them.',
  'pages.directory.delete.failedTitle': 'Delete failed',
  'pages.directory.delete.hasChildren':
    'This department still has {count} sub-departments',
  'pages.directory.delete.hasChildrenDesc':
    'Move or delete the sub-departments first, then delete this department.',
  'pages.directory.delete.irreversible': 'Deletion cannot be undone.',
  'pages.directory.delete.noDirectEndpoints':
    'No endpoints are directly assigned to this department.',
  'pages.directory.delete.ok': 'Delete department',
  'pages.directory.delete.path': 'Department path: {path}',
  'pages.directory.delete.reassignParent': 'Move to parent department',
  'pages.directory.delete.title': 'Delete department',
  'pages.directory.delete.unassign': 'Set to unassigned',
  'pages.directory.empty.noDepartments': 'No departments yet',
  'pages.directory.empty.noDepartmentsDetailHint':
    'After creating a root department you can add sub-departments and assign endpoints from the endpoint list.',
  'pages.directory.empty.noDepartmentsHint':
    'Create a root department first, then assign endpoints to it.',
  'pages.directory.empty.selectDepartment': 'Select a department',
  'pages.directory.empty.selectDepartmentHint':
    'Select a department from the tree on the left to see its endpoints, sub-departments and statistics.',
  'pages.directory.endpoints.dataNotLoaded': 'Endpoint data not loaded',
  'pages.directory.endpoints.empty':
    'This department has no directly assigned endpoints',
  'pages.directory.endpoints.emptyTotal':
    'Neither this department nor its sub-departments have endpoints',
  'pages.directory.endpoints.loadFailed': 'Failed to load endpoints',
  'pages.directory.endpoints.loadFailedDesc':
    '{error}. The current table is incomplete; it does not mean there are no endpoints.',
  'pages.directory.error.detailLoadFailed':
    'Failed to load organization directory',
  'pages.directory.error.detailLoadFailedHint':
    'Both the department tree and statistics are unavailable; retry. Failures must not be presented as an empty directory.',
  'pages.directory.error.treeLoad': 'Failed to load department tree',
  'pages.directory.error.treeLoadDesc':
    '{error}. It is not possible to confirm whether departments exist; failures must not be presented as an empty directory.',
  'pages.directory.form.createOk': 'Create department',
  'pages.directory.form.createTitle': 'New department',
  'pages.directory.form.created': 'Created department "{path}"',
  'pages.directory.form.department': 'Department',
  'pages.directory.form.moveHint':
    'Endpoints in the department move with it; policy, rollout and registration code references are unchanged.',
  'pages.directory.form.moveOk': 'Confirm move',
  'pages.directory.form.moveTitle': 'Move department',
  'pages.directory.form.moveToRootPlaceholder': 'Move to root level',
  'pages.directory.form.moved':
    'Department moved; endpoints move with it, and policy and rollout references are unchanged',
  'pages.directory.form.nameLabel': 'Department name',
  'pages.directory.form.namePlaceholder': 'e.g. Platform team',
  'pages.directory.form.nameRequired': 'Please enter a department name',
  'pages.directory.form.nameTooLong': 'Name cannot exceed 64 characters',
  'pages.directory.form.newDepartment': 'New department',
  'pages.directory.form.parentLabel': 'Parent department',
  'pages.directory.form.pathPreview': 'Path preview',
  'pages.directory.form.renameTitle': 'Rename department',
  'pages.directory.form.renamed': 'Department name updated',
  'pages.directory.form.rootPlaceholder': 'None (root department)',
  'pages.directory.form.rootPreview': '{name} (root department)',
  'pages.directory.form.saveFailed': 'Failed to save department',
  'pages.directory.form.saveFailedTitle': 'Save failed',
  'pages.directory.move.origin': 'Original path',
  'pages.directory.move.target': 'Target path',
  'pages.directory.owner.notRegistered': 'Unregistered',
  'pages.directory.scope.descendants': 'Including sub-departments {count}',
  'pages.directory.scope.direct': 'This department only {count}',
  'pages.directory.stat.children': 'Sub-departments',
  'pages.directory.stat.directEndpoints': 'Directly assigned endpoints',
  'pages.directory.stat.totalEndpoints': 'Endpoints including sub-departments',
  'pages.directory.status.offline': 'Offline',
  'pages.directory.status.online': 'Online',
  'pages.directory.status.revoked': 'Revoked',
  'pages.directory.status.rollback': 'Rolling back',
  'pages.directory.status.uninstalling': 'Uninstalling',
  'pages.directory.status.upgradeFailed': 'Upgrade failed',
  'pages.directory.status.upgrading': 'Upgrading',
  'pages.directory.subtitle':
    'Maintain the enterprise department tree and assign endpoints to departments; assignment is used only for organizational governance and filtering and does not change permissions.',
  'pages.directory.summary.line':
    '{departments} departments · {assigned} assigned endpoints · {unassigned} unassigned endpoints',
  'pages.directory.tabs.children': 'Sub-departments',
  'pages.directory.tabs.endpoints': 'Endpoints',
  'pages.directory.title': 'Organization directory',
  'pages.directory.tree.addChild': 'Add sub-department',
  'pages.directory.tree.addChildAria': 'Add a sub-department under "{name}"',
  'pages.directory.tree.clearSearch': 'Clear search',
  'pages.directory.tree.count': 'Including sub-departments: {count}',
  'pages.directory.tree.noMatch': 'No matching departments',
  'pages.directory.tree.noMatchHint':
    'Try another keyword, or clear the search.',
  'pages.directory.tree.refreshAria': 'Refresh department tree',
  'pages.directory.tree.searchAria': 'Search departments',
  'pages.directory.unassigned.countLine': '{count} unassigned endpoints',
  'pages.directory.unassigned.empty': 'All endpoints are assigned',
  'pages.directory.unassigned.hint':
    '. Unassigned endpoints are not included in any department view; once assigned they can be filtered by department.',
  'pages.directory.unassigned.loadFailed':
    'Failed to load unassigned endpoints',
  'pages.directory.unassigned.loadFailedDesc':
    '{error}. The current list is incomplete; it does not mean there are no unassigned endpoints.',
  'pages.directory.unassigned.title': 'Unassigned endpoints',
};
