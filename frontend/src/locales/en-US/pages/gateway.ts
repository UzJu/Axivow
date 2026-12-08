export default {
  'component.aiInventory.addressClass.aggregator': 'Aggregation platform',
  'component.aiInventory.addressClass.mixed': 'Mixed',
  'component.aiInventory.addressClass.official': 'Official direct',
  'component.aiInventory.addressClass.relay': 'Third-party relay',
  'component.aiInventory.addressClass.selfHosted': 'Self-hosted internal model',
  'component.aiInventory.addressClass.unknown': 'Unknown',
  'component.aiInventory.components.allTypes': 'All types',
  'component.aiInventory.components.count':
    '{observations} observations · {assets} assets',
  'component.aiInventory.components.plugin': 'Plugin',
  'component.aiInventory.components.searchAria': 'Search components',
  'component.aiInventory.components.searchPlaceholder':
    'Search name, path, or source',
  'component.aiInventory.components.typeAria': 'Component type',
  'component.aiInventory.composition.aria': 'Component composition: {summary}',
  'component.aiInventory.composition.emptyAria': 'No components reported yet',
  'component.aiInventory.composition.separator': ', ',
  'component.aiInventory.coverage.count': '{matched} / {total} items',
  'component.aiInventory.coverage.empty': 'No coverage gaps',
  'component.aiInventory.coverage.gaps': '{count} coverage gaps',
  'component.aiInventory.coverage.noReason': 'Reason not reported',
  'component.aiInventory.coverage.none': 'No gaps reported',
  'component.aiInventory.coverage.noneTitle':
    'No coverage gaps reported; this does not mean the assets in this scope are confirmed complete',
  'component.aiInventory.coverage.removedReason':
    'This asset was not observed again in the current snapshot',
  'component.aiInventory.coverage.searchAria': 'Search coverage gaps',
  'component.aiInventory.coverage.searchPlaceholder':
    'Search name, path, or reason',
  'component.aiInventory.empty.description':
    'Once the endpoint is online, the Agent reports installations and component inventories per product.',
  'component.aiInventory.empty.title': 'No AI assets reported yet',
  'component.aiInventory.evidence.addressClass': 'Address type',
  'component.aiInventory.evidence.addressClassHint':
    'Group by domain attribution',
  'component.aiInventory.evidence.collectionSource': 'Collection source',
  'component.aiInventory.evidence.configFile': 'Configuration file',
  'component.aiInventory.evidence.contentHash': 'Content hash',
  'component.aiInventory.evidence.provider': 'Provider',
  'component.aiInventory.evidence.reason': 'Description',
  'component.aiInventory.evidence.sourceKey': 'Source identifier',
  'component.aiInventory.configOnlyHidden':
    '{count} more products only have configuration or instruction files and no detected installation; they are not counted as AI products. Their evidence is under "All components".',
  'component.aiInventory.fda.description':
    'Project files under Desktop, Documents, and Downloads cannot be read. Grant Full Disk Access to /opt/axivow/axivow-agent in System Settings → Privacy & Security → Full Disk Access, then restart the Agent service.',
  'component.aiInventory.fda.title':
    'macOS has not granted Axivow Agent Full Disk Access',
  'component.aiInventory.group.components': ' components',
  'component.aiInventory.group.configOnly':
    'No installation detected · integration/configuration files only',
  'component.aiInventory.group.installUnreadable':
    'Installation evidence unreadable',
  'component.aiInventory.group.modelEndpoints': '{count} model endpoints',
  'component.aiInventory.group.noInstallVersion':
    'No installation detected; cannot determine the product version',
  'component.aiInventory.group.noProduct': 'agent_product not reported',
  'component.aiInventory.group.relay': '{count} third-party relays',
  'component.aiInventory.group.surfaces':
    '{count} install locations · {surfaces}',
  'component.aiInventory.group.unreadableVersion':
    'Installation evidence unreadable; cannot confirm the product version',
  'component.aiInventory.group.versionHint': 'Version: {hint}',
  'component.aiInventory.group.versionNotReported':
    'Installation detected, but no product version was reported',
  'component.aiInventory.group.versionUnknown': 'Version unknown',
  'component.aiInventory.group.viewComponents': 'View components',
  'component.aiInventory.group.viewing': 'Currently viewing',
  'component.aiInventory.host.assets': 'assets',
  'component.aiInventory.host.discoveryScopes': 'discovery scopes',
  'component.aiInventory.host.modelEndpoints': 'model endpoints',
  'component.aiInventory.host.offline': 'Offline',
  'component.aiInventory.host.products': 'AI products',
  'component.aiInventory.installNoContentVersion':
    'Installed assets do not produce content versions',
  'component.aiInventory.kind.agent': 'AI Agent',
  'component.aiInventory.kind.hook': 'Hook',
  'component.aiInventory.kind.mcpServer': 'MCP',
  'component.aiInventory.kind.mcpTool': 'MCP tools',
  'component.aiInventory.kind.modelEndpoint': 'Model endpoints',
  'component.aiInventory.kind.plugin': 'Plugin',
  'component.aiInventory.kind.prompt': 'Instructions',
  'component.aiInventory.kind.skill': 'Skill',
  'component.aiInventory.kind.unknown': 'Unknown type',
  'component.aiInventory.kind.workspace': 'Workspace',
  'component.aiInventory.metadata.adapterVersion': 'Adapter version',
  'component.aiInventory.metadata.agentProduct': 'AI products',
  'component.aiInventory.metadata.baseUrl': 'Base URL',
  'component.aiInventory.metadata.command': 'Launch command',
  'component.aiInventory.metadata.endpoint': 'Endpoint address',
  'component.aiInventory.metadata.envKey': 'Credential variable',
  'component.aiInventory.metadata.envVar': 'Environment variables',
  'component.aiInventory.metadata.installPath': 'Install path',
  'component.aiInventory.metadata.kind': 'Record type',
  'component.aiInventory.metadata.model': 'Model',
  'component.aiInventory.metadata.name': 'Name',
  'component.aiInventory.metadata.productVersion': 'Product version',
  'component.aiInventory.metadata.protocol': 'Protocol',
  'component.aiInventory.metadata.provider': 'Provider',
  'component.aiInventory.metadata.reason': 'Description',
  'component.aiInventory.metadata.source': 'Collection method',
  'component.aiInventory.metadata.surface': 'Runtime surface',
  'component.aiInventory.metadata.versionError': 'Version error',
  'component.aiInventory.noContentVersionType':
    'This type does not produce content versions; configuration changes are reflected in the source hash',
  'component.aiInventory.noContentVersionYet':
    'Content version not reported yet; waiting for the Agent to upload Skill content',
  'component.aiInventory.other.detail': 'Details',
  'component.aiInventory.other.empty': 'No other probe evidence',
  'component.aiInventory.other.event': 'Events',
  'component.aiInventory.other.searchAria': 'Search other probe evidence',
  'component.aiInventory.other.searchPlaceholder':
    'Search event name or field content',
  'component.aiInventory.other.time': 'Time',
  'component.aiInventory.permission.notFound': 'Not found',
  'component.aiInventory.permission.observed': 'Observed',
  'component.aiInventory.permission.permissionDenied': 'Permission denied',
  'component.aiInventory.permission.removed': 'Removed',
  'component.aiInventory.permission.unsupported': 'Not supported',
  'component.aiInventory.probe.executable': 'Executable path',
  'component.aiInventory.probe.localAddress': 'Local address',
  'component.aiInventory.probe.observedAt': 'Observed at',
  'component.aiInventory.probe.processName': 'Process name',
  'component.aiInventory.probe.protocol': 'Protocol',
  'component.aiInventory.probe.remoteAddress': 'Remote address',
  'component.aiInventory.probe.searchNetworkAria': 'Search network connections',
  'component.aiInventory.probe.searchNetworkPlaceholder':
    'Search PID, protocol, or local/remote address',
  'component.aiInventory.probe.searchProcessAria': 'Search processes',
  'component.aiInventory.probe.searchProcessPlaceholder':
    'Search PID, process name, or executable path',
  'component.aiInventory.probe.state': 'Status',
  'component.aiInventory.productVersionMissing':
    '; product version not reported',
  'component.aiInventory.productVersionValue': '; product version {version}',
  'component.aiInventory.provider.aliyun': 'Alibaba Cloud',
  'component.aiInventory.provider.ark': 'Volcano Ark',
  'component.aiInventory.provider.baidu': 'Baidu',
  'component.aiInventory.provider.dashscope': 'Alibaba Cloud Model Studio',
  'component.aiInventory.provider.hunyuan': 'Tencent Hunyuan',
  'component.aiInventory.provider.localhost': 'Local service',
  'component.aiInventory.provider.qianfan': 'Baidu Qianfan',
  'component.aiInventory.provider.siliconflow': 'SiliconFlow',
  'component.aiInventory.provider.tencent': 'Tencent',
  'component.aiInventory.provider.volcengine': 'Volcano Engine',
  'component.aiInventory.provider.zhipu': 'Zhipu',
  'component.aiInventory.scope.codex': 'Codex',
  'component.aiInventory.scope.codexInstall': 'Codex installation',
  'component.aiInventory.scope.codexProject': 'Codex project',
  'component.aiInventory.scope.codexSharedAgents': 'Shared instructions',
  'component.aiInventory.scope.codexUserAgents': 'Codex instructions',
  'component.aiInventory.scope.codexUserConfig': 'Codex configuration',
  'component.aiInventory.scope.codexUserSkills': 'Codex Skills',
  'component.aiInventory.scope.col.assetCount': 'Asset count',
  'component.aiInventory.scope.col.lastScan': 'Last scan',
  'component.aiInventory.scope.col.scope': 'Scope',
  'component.aiInventory.scope.complete': ' complete',
  'component.aiInventory.scope.empty':
    'No discovery scope records yet; user and project directory scan results will appear after the Agent reports them',
  'component.aiInventory.scope.gap': 'incomplete',
  'component.aiInventory.scope.install': 'CLI installation',
  'component.aiInventory.scope.limited': 'limitations',
  'component.aiInventory.scope.project': 'Project',
  'component.aiInventory.scope.projectDirs': ' project directories',
  'component.aiInventory.scope.qoder': 'Qoder CLI',
  'component.aiInventory.scope.qoderCn': 'Qoder CLI (China)',
  'component.aiInventory.scope.qoderCnInstall':
    'Qoder CLI (China) installation',
  'component.aiInventory.scope.qoderCnMcp': 'Qoder CLI (China) MCP',
  'component.aiInventory.scope.qoderCnPlugin': 'Qoder CLI (China) plugins',
  'component.aiInventory.scope.qoderCnSettings':
    'Qoder CLI (China) configuration',
  'component.aiInventory.scope.qoderCnSkill': 'Qoder CLI (China) Skills',
  'component.aiInventory.scope.qoderInstall': 'Qoder CLI installation',
  'component.aiInventory.scope.qoderMcp': 'Qoder CLI MCP',
  'component.aiInventory.scope.qoderPlugin': 'Qoder CLI plugins',
  'component.aiInventory.scope.qoderSettings': 'Qoder CLI configuration',
  'component.aiInventory.scope.qoderSkill': 'Qoder CLI Skills',
  'component.aiInventory.scope.searchAria': 'Search discovery scopes',
  'component.aiInventory.scope.searchPlaceholder':
    'Search path, product, or description',
  'component.aiInventory.scope.total': ' scopes',
  'component.aiInventory.scope.userHooks': 'User Hook',
  'component.aiInventory.scope.userMcp': 'User MCP',
  'component.aiInventory.scope.userModels': 'User models',
  'component.aiInventory.scope.userPlugins': 'User plugins',
  'component.aiInventory.scope.userPrompts': 'User instructions',
  'component.aiInventory.scope.userSettings': 'User settings',
  'component.aiInventory.scope.userSkills': 'User Skills',
  'component.aiInventory.scopeKind.home': 'User directory',
  'component.aiInventory.scopeKind.project': 'Project',
  'component.aiInventory.scopeProduct.unattributed': 'Unassigned',
  'component.aiInventory.scopeStatus.complete': 'Complete',
  'component.aiInventory.scopeStatus.notApplicable': 'Not applicable',
  'component.aiInventory.scopeStatus.partial': 'Partial',
  'component.aiInventory.scopeStatus.unsupported': 'Unsupported',
  'component.aiInventory.skillPreview.binary': 'Binary',
  'component.aiInventory.skillPreview.binaryNoPreview':
    'Binary files cannot be previewed',
  'component.aiInventory.skillPreview.empty':
    'This Skill version has no previewable content yet; it will be viewable after the Agent uploads it.',
  'component.aiInventory.skillPreview.entry': 'Entrypoint',
  'component.aiInventory.skillPreview.fileContentAria': '{path} file content',
  'component.aiInventory.skillPreview.fileCount': '{count} files',
  'component.aiInventory.skillPreview.fileMissing':
    "The file recorded in the report is not in this version's archive",
  'component.aiInventory.skillPreview.fileTruncated':
    'The file is large and the preview was truncated; line numbers cover only the returned content.',
  'component.aiInventory.skillPreview.lineOutOfRange':
    "The report line number is outside the file's range",
  'component.aiInventory.skillPreview.loadFailed':
    'Failed to load Skill content',
  'component.aiInventory.skillPreview.noMatchingFiles': 'No matching files',
  'component.aiInventory.skillPreview.searchAria': 'Search files',
  'component.aiInventory.skillPreview.searchPlaceholder': 'Search file paths',
  'component.aiInventory.skillPreview.selectFile':
    'Select a file on the left to view its content',
  'component.aiInventory.skillPreview.truncated': 'Preview truncated',
  'component.aiInventory.skillPreview.truncatedTag': 'Truncated',
  'component.aiInventory.stats.allAttributed': 'All assets attributed',
  'component.aiInventory.stats.components': 'Component',
  'component.aiInventory.stats.countAria': 'Counting method',
  'component.aiInventory.stats.countTooltip':
    'Deduplicated by asset_id; the same component on multiple endpoints is counted only once.',
  'component.aiInventory.stats.endpoints': 'Endpoint',
  'component.aiInventory.stats.modelEndpoints': 'Model endpoints',
  'component.aiInventory.stats.noComponents': 'No components reported yet',
  'component.aiInventory.stats.online': 'Online',
  'component.aiInventory.stats.problem': 'Anomalies',
  'component.aiInventory.stats.products': 'AI products',
  'component.aiInventory.stats.relay': 'Third-party relay',
  'component.aiInventory.stats.relayWarning':
    'Third-party relay models detected; review recommended',
  'component.aiInventory.stats.unattributed': 'Unattributed components',
  'component.aiInventory.surface.app': 'Desktop app',
  'component.aiInventory.surface.cli': 'CLI',
  'component.aiInventory.surface.desktop': 'Desktop',
  'component.aiInventory.surface.gateway': 'Gateway',
  'component.aiInventory.surface.jetbrains': 'JetBrains',
  'component.aiInventory.surface.unknown': 'Unknown surface',
  'component.aiInventory.surface.vsCode': 'VS Code',
  'component.aiInventory.tab.allComponents': 'All components · {count}',
  'component.aiInventory.tab.assets': 'Assets · {count} products',
  'component.aiInventory.tab.coverage': 'Current gaps · {count}',
  'component.aiInventory.tab.network': 'Network · {count}',
  'component.aiInventory.tab.other': 'Other evidence · {count}',
  'component.aiInventory.tab.process': 'Processes · {count}',
  'component.aiInventory.tab.risk': 'Risk',
  'component.aiInventory.tab.scopes': 'Discovery scope · {count}',
  'component.aiInventory.table.asset': 'Asset',
  'component.aiInventory.table.evidence': 'Evidence',
  'component.aiInventory.table.name': 'Name',
  'component.aiInventory.table.path': 'Path',
  'component.aiInventory.table.product': 'AI products',
  'component.aiInventory.table.reason': 'Reason',
  'component.aiInventory.table.source': 'Source',
  'component.aiInventory.table.status': 'Status',
  'component.aiInventory.table.type': 'Type',
  'component.aiInventory.table.version': 'Version',
  'component.aiInventory.unattributed': 'Unattributed assets',
  'component.aiInventory.unattributedDescription':
    'These components did not report agent_product and cannot be attributed to any AI product; they are listed separately and not counted in product statistics.',
  'component.aiInventory.unit.endpoints': 'endpoints',
  'component.aiInventory.unit.entries': 'items',
  'component.aiInventory.unit.items': 'items',
  'component.aiInventory.version.bytes': 'bytes',
  'component.aiInventory.version.configVersion':
    'Configuration version (source hash)',
  'component.aiInventory.version.configVersionShort': 'Config version',
  'component.aiInventory.version.contentVersion': 'Content version',
  'component.aiInventory.version.contentVersionMissing':
    'Content version not reported',
  'component.aiInventory.version.noContentVersion':
    'This type does not produce content versions',
  'component.aiInventory.version.productVersion': 'Product version',
  'component.aiInventory.version.productVersionMissing':
    'Product version not reported',
  'component.aiInventory.version.sourceHash': 'Source hash',
  'component.aiInventory.versionLoadFailed': 'Failed to load version: {error}',
  'component.aiInventory.versionState.failed': 'Failed',
  'component.aiInventory.versionState.notApplicable': 'N/A',
  'component.aiInventory.versionState.pendingUpload': 'Pending upload',
  'component.aiInventory.versionState.scanned': 'Scanned',
  'component.aiInventory.versionState.scanning': 'Scanning',
  'component.aiInventory.versionState.tooLarge': 'Exceeds size limit',
  'component.aiInventory.versionState.uploaded': 'Uploaded',
  'component.assessmentCreateDrawer.advanced': 'Advanced settings',
  'component.assessmentCreateDrawer.aiUnavailable':
    'AI analysis is currently unavailable.',
  'component.assessmentCreateDrawer.assetLabel': 'Detection target',
  'component.assessmentCreateDrawer.assetPlaceholder': 'Search Skill name',
  'component.assessmentCreateDrawer.assetRequired': 'Please select a Skill',
  'component.assessmentCreateDrawer.backgroundNote':
    'The job runs in the background after submission; you can close this window and check the results in the list later.',
  'component.assessmentCreateDrawer.cancel': 'Cancel',
  'component.assessmentCreateDrawer.configureModels': 'Configure model',
  'component.assessmentCreateDrawer.contactAdmin':
    'Please contact your administrator to configure a model.',
  'component.assessmentCreateDrawer.contentNotUploaded':
    'Content has not been uploaded yet and cannot be scanned',
  'component.assessmentCreateDrawer.create': 'Create job',
  'component.assessmentCreateDrawer.intro':
    'Select a content version of a Skill. Scan results retain file- and line-level evidence for review.',
  'component.assessmentCreateDrawer.latestVersionSuffix': ' · Latest collected',
  'component.assessmentCreateDrawer.loading': 'Loading…',
  'component.assessmentCreateDrawer.mode': 'Detection method',
  'component.assessmentCreateDrawer.modeAiDescription':
    'Builds on rule checks with semantic risk judgment and evidence matching.',
  'component.assessmentCreateDrawer.modeAiTitle': 'Rules + AI analysis',
  'component.assessmentCreateDrawer.modeStaticDescription':
    'Dangerous commands, credentials, sensitive paths, and instruction patterns; results are deterministic and reproducible.',
  'component.assessmentCreateDrawer.modeStaticTitle': 'Rule checks',
  'component.assessmentCreateDrawer.modelLabel': 'AI models',
  'component.assessmentCreateDrawer.modelNote':
    'Analyzes Skill content using {model}.',
  'component.assessmentCreateDrawer.modelRequired': 'Please select a model',
  'component.assessmentCreateDrawer.notReadySuffix': ' · Content not ready',
  'component.assessmentCreateDrawer.operationFailed':
    'Operation failed. Please try again.',
  'component.assessmentCreateDrawer.readinessFailed':
    'Unable to check model status; try again later.',
  'component.assessmentCreateDrawer.refresh': 'Refresh',
  'component.assessmentCreateDrawer.refreshFailed':
    'Failed to refresh content; please retry.',
  'component.assessmentCreateDrawer.searchFailed':
    'Unable to search Skills; please retry.',
  'component.assessmentCreateDrawer.selectedModel': 'Selected model',
  'component.assessmentCreateDrawer.title': 'New scan job',
  'component.assessmentCreateDrawer.versionLabel': 'Content version',
  'component.assessmentCreateDrawer.versionLoadFailed':
    'Failed to load content versions; please retry.',
  'component.assessmentCreateDrawer.versionPlaceholder':
    'Select content version',
  'component.assessmentCreateDrawer.versionRequired':
    'Please select a scannable version',
  'component.assetCatalog.allProducts': 'All AI products',
  'component.assetCatalog.batch.backgroundNote':
    'Tasks run in the background after submission; you can close this window and view results in the scan task list later.',
  'component.assetCatalog.batch.cancel': 'Cancel',
  'component.assetCatalog.batch.close': 'Close',
  'component.assetCatalog.batch.createTasks': 'Create {count} scan tasks',
  'component.assetCatalog.batch.created': 'Created',
  'component.assetCatalog.batch.createdTitle':
    'Successfully created {count} scan tasks',
  'component.assetCatalog.batch.defaultModel': 'Default model',
  'component.assetCatalog.batch.description':
    "A scan task will be created for each of the {count} selected Skills, using each Skill's latest scannable content version; Skills whose content is not ready will be skipped automatically.",
  'component.assetCatalog.batch.failed': 'Failed {count}',
  'component.assetCatalog.batch.mode': 'Detection method',
  'component.assetCatalog.batch.modeAi':
    'Rules + AI analysis: adds semantic risk judgment, using {model}',
  'component.assetCatalog.batch.modeAiUnavailable':
    'Rules + AI analysis: no model available',
  'component.assetCatalog.batch.modeStatic':
    'Rule checks: dangerous commands, credentials, sensitive paths, and instruction patterns; results are deterministic and reproducible',
  'component.assetCatalog.batch.noReadyVersion':
    'No version with content ready',
  'component.assetCatalog.batch.operationFailed':
    'Operation failed. Please try again.',
  'component.assetCatalog.batch.outcomeDescription':
    'Skipped {skipped}, failed {failed}',
  'component.assetCatalog.batch.readinessFailed':
    'Unable to check model status; only rule checks were used this time',
  'component.assetCatalog.batch.skipped': 'Skipped {count}',
  'component.assetCatalog.batch.statusFailed': 'Failed',
  'component.assetCatalog.batch.statusSkipped': 'Skipped',
  'component.assetCatalog.batch.submitted':
    'Batch scan submitted: {created} tasks created successfully',
  'component.assetCatalog.batch.submittedWithSkipped':
    'Batch scan submitted: {created} succeeded, {skipped}',
  'component.assetCatalog.batch.title': 'Batch scan',
  'component.assetCatalog.batch.viewTasks': 'View scan tasks',
  'component.assetCatalog.batchAssess': 'Batch scan ({count})',
  'component.assetCatalog.clearRiskFilter': 'Clear risk filter',
  'component.assetCatalog.clearSelection': 'Clear selection',
  'component.assetCatalog.col.approval': 'Approval status',
  'component.assetCatalog.col.endpointCount': '{count} endpoints',
  'component.assetCatalog.col.endpoints': 'Observed endpoints',
  'component.assetCatalog.col.endpointsEmptyTooltip':
    'No endpoints have been observed for this Skill yet; this will update after Agents report.',
  'component.assetCatalog.col.endpointsTooltip':
    'Counted by unique endpoint ID, not by usage count; click to view endpoint observations.',
  'component.assetCatalog.col.lastObserved': 'Last observed',
  'component.assetCatalog.col.product': 'AI products',
  'component.assetCatalog.col.riskDetection': 'Risk and scan',
  'component.assetCatalog.content.currentVersion': 'Current version',
  'component.assetCatalog.content.missingVersion':
    'This finding is not linked to a content version; the current location is based on the selected version and may not map to the original text.',
  'component.assetCatalog.content.noReportVersion':
    'The report is not linked to a content version',
  'component.assetCatalog.content.noVersions':
    'This Skill has no uploaded content version; files will be viewable here after the Agent uploads content.',
  'component.assetCatalog.content.reportVersion':
    'Report corresponds to: {hash}',
  'component.assetCatalog.content.returnToFinding':
    'Back to finding {location}',
  'component.assetCatalog.content.selectVersionAria':
    'Select a Skill content version',
  'component.assetCatalog.content.unavailableSuffix': '(Content unavailable)',
  'component.assetCatalog.content.versionHistory': 'Version history ({count})',
  'component.assetCatalog.content.versionMismatch':
    'The version currently being viewed differs from the version the report corresponds to; the risk conclusion applies only to the reported version.',
  'component.assetCatalog.content.viewVersion': 'View version',
  'component.assetCatalog.detection.assessed': 'Scanned',
  'component.assetCatalog.detection.assessedDescription':
    'At least one risk source has completed its scan.',
  'component.assetCatalog.detection.failed': 'Scan failed',
  'component.assetCatalog.detection.failedDescription':
    'The scan failed; it cannot be used to judge whether the Skill is safe.',
  'component.assetCatalog.detection.notAssessed': 'Not scanned',
  'component.assetCatalog.detection.notAssessedDescription':
    'No scan has been run; unscanned does not mean safe.',
  'component.assetCatalog.detection.notAuthorized': 'No access',
  'component.assetCatalog.detection.notAuthorizedDescription':
    'This account does not have permission to read risk sources; no access does not mean there is no risk.',
  'component.assetCatalog.detection.running': 'Scanning',
  'component.assetCatalog.detection.runningDescription':
    'The scan task is still queued or running; there is no final conclusion yet.',
  'component.assetCatalog.detection.unknown': 'Conclusion unknown',
  'component.assetCatalog.detection.unknownDescription':
    'The scan ran, but the conclusion is incomplete or lacks data needed for a determination.',
  'component.assetCatalog.detectionFilter.all': 'All detection statuses',
  'component.assetCatalog.detectionFilter.assessedNone': 'Scanned, none found',
  'component.assetCatalog.detectionStateAria': 'Scan status',
  'component.assetCatalog.drawer.createdAt': 'Created {date}',
  'component.assetCatalog.drawer.detailLoadFailed':
    'Failed to load Skill details',
  'component.assetCatalog.drawer.endpointCount': '{count} endpoints observed',
  'component.assetCatalog.drawer.findingsLoadFailed':
    'Failed to load scan findings',
  'component.assetCatalog.drawer.installPath': 'Install path {path}',
  'component.assetCatalog.drawer.scanCreated': 'Scan task created',
  'component.assetCatalog.drawer.source': 'Collection source {scope}',
  'component.assetCatalog.drawer.summaryLoadFailed':
    'Failed to load the risk summary',
  'component.assetCatalog.drawer.tab.content': 'Content',
  'component.assetCatalog.drawer.tab.observations': 'Endpoint observations',
  'component.assetCatalog.drawer.tab.risk': 'Risk',
  'component.assetCatalog.drawer.title': 'Skill details',
  'component.assetCatalog.empty':
    'No Skill assets yet; they will appear here after endpoint Agents report',
  'component.assetCatalog.emptyFiltered':
    'No Skills on the current page match the filters; risk and scan filters do not apply across pages.',
  'component.assetCatalog.listLoadFailed': 'Failed to load the Skill list',
  'component.assetCatalog.listLoadFailedDescription':
    '{note}The current list is incomplete; this does not mean there are no more Skills.',
  'component.assetCatalog.productAria': 'AI products',
  'component.assetCatalog.rescan': 'Rescan',
  'component.assetCatalog.resubmitScan': 'Resubmit a scan for this Skill',
  'component.assetCatalog.retry': 'Retry',
  'component.assetCatalog.riskAria': 'Risk',
  'component.assetCatalog.riskCell.assessed': 'Scan complete',
  'component.assetCatalog.riskCell.assessedNoneTooltip':
    'Scan completed; no issues counted toward risk were found. This does not mean the Skill is absolutely safe.',
  'component.assetCatalog.riskCell.assessedTooltip':
    'Highest severity：{level}; detection status：Scanned',
  'component.assetCatalog.riskCell.inferredSuffix':
    '; inferred association, not an asset-level fact',
  'component.assetCatalog.riskCell.loading': 'Loading risks',
  'component.assetCatalog.riskCell.sourceTooltip':
    '{label} Highest severity：{level}{inferred}',
  'component.assetCatalog.riskCell.unauthorizedTooltip':
    '{description} Sources with no access：{sources}',
  'component.assetCatalog.riskCell.unloaded': 'Risks not loaded',
  'component.assetCatalog.riskFilter.all': 'All risks',
  'component.assetCatalog.riskFilter.critical': 'Critical and above',
  'component.assetCatalog.riskFilter.hasRisk': 'At risk',
  'component.assetCatalog.riskFilter.high': 'High and above',
  'component.assetCatalog.riskFilter.low': 'Low and above',
  'component.assetCatalog.riskFilter.medium': 'Medium and above',
  'component.assetCatalog.riskLoadFailed': 'Failed to load the risk summary',
  'component.assetCatalog.riskLoadFailedDescription':
    '{error}. The risk column shows “Risk not loaded”; this does not mean the Skill has no risk.',
  'component.assetCatalog.riskTab.assessedNoneEmpty':
    'Scan completed; no issues counted toward risk were found. This does not mean the Skill is absolutely safe.',
  'component.assetCatalog.riskTab.basis': 'Association basis',
  'component.assetCatalog.riskTab.col.disposition': 'Handling status',
  'component.assetCatalog.riskTab.col.evidenceCount': 'Evidence count',
  'component.assetCatalog.riskTab.col.issue': 'Issue',
  'component.assetCatalog.riskTab.col.level': 'Highest severity',
  'component.assetCatalog.riskTab.col.location': 'Location',
  'component.assetCatalog.riskTab.col.report': 'Report',
  'component.assetCatalog.riskTab.col.severity': 'Severity',
  'component.assetCatalog.riskTab.col.source': 'Source',
  'component.assetCatalog.riskTab.currentVersion': 'Current content version',
  'component.assetCatalog.riskTab.detection': 'Scan',
  'component.assetCatalog.riskTab.emptyFindings':
    'No findings yet; unscanned, failed, or unknown results do not mean safe.',
  'component.assetCatalog.riskTab.findings': 'Finding',
  'component.assetCatalog.riskTab.findingsError':
    'Failed to load findings：{error}',
  'component.assetCatalog.riskTab.findingsForbidden':
    'This account has no access to view findings; this does not mean the Skill has no risks.',
  'component.assetCatalog.riskTab.findingsTruncated':
    'Showing only the latest {limit} entries',
  'component.assetCatalog.riskTab.lastReport': 'Latest report',
  'component.assetCatalog.riskTab.limitations':
    'Risk conclusion limitations：{limitations}',
  'component.assetCatalog.riskTab.loading': 'Loading risk data…',
  'component.assetCatalog.riskTab.noLine': 'No line number provided',
  'component.assetCatalog.riskTab.noLocation': 'No location provided',
  'component.assetCatalog.riskTab.noRun': 'No scan job provided',
  'component.assetCatalog.riskTab.noVersion': 'No content version associated',
  'component.assetCatalog.riskTab.notAssessed':
    'No scan has been run; an unscanned Skill cannot be considered safe.',
  'component.assetCatalog.riskTab.notAuthorized':
    'This account does not have permission to read risk sources; no access does not mean there is no risk.',
  'component.assetCatalog.riskTab.refresh': 'Refresh risks',
  'component.assetCatalog.riskTab.reportBatch': 'Scan batch',
  'component.assetCatalog.riskTab.reportVersion': 'Report version',
  'component.assetCatalog.riskTab.reportVersionUnknown':
    'The report provides no reliable content version association',
  'component.assetCatalog.riskTab.state': 'Scan status',
  'component.assetCatalog.riskTab.summaryError':
    'Failed to load risk summary：{error}. This does not mean the Skill has no risks.',
  'component.assetCatalog.riskTab.unknown':
    'A scan was run, but the result is incomplete, failed, or lacks decidable data; the Skill cannot be judged safe on this basis.',
  'component.assetCatalog.riskTab.versionMismatch':
    'The current content version differs from the report version; risk conclusions apply only to the report version.',
  'component.assetCatalog.riskTab.viewReport': 'View full scan report',
  'component.assetCatalog.scan': 'Scan',
  'component.assetCatalog.scopedFilterNote':
    '; risk and scan filters apply only to the current page ({matched}/{total} match on this page)',
  'component.assetCatalog.searchAria': 'Search Skills',
  'component.assetCatalog.searchPlaceholder': 'Search Skill name',
  'component.assetCatalog.selectPage': 'Select all on this page ({count})',
  'component.assetCatalog.selectedNote':
    'Selected {count} Skills (preserved across pages; batch scan covers the selected set)',
  'component.assetCatalog.submitScan': 'Submit a Skill scan',
  'component.assetCatalog.subtitle':
    "View a Skill's purpose, endpoint observations, and scan evidence.",
  'component.assetCatalog.taskCreated': 'Scan task created',
  'component.assetCatalog.taskIdTitle': 'Scan job {id}',
  'component.assetCatalog.totalSkills': '{total} Skills in total',
  'component.assetCatalog.viewTask': 'View task',
  'component.assetObservations.allStates': 'All statuses',
  'component.assetObservations.col.addressClass': 'Address type',
  'component.assetObservations.col.endpoint': 'Endpoint',
  'component.assetObservations.col.lastSeen': 'Last observed',
  'component.assetObservations.col.path': 'Path',
  'component.assetObservations.col.product': 'AI Agent products',
  'component.assetObservations.col.source': 'Source',
  'component.assetObservations.col.state': 'Status',
  'component.assetObservations.col.version': 'Observed version',
  'component.assetObservations.empty':
    'No endpoint observations match the criteria',
  'component.assetObservations.incompleteNote':
    'This list is incomplete; it does not mean the asset appears only on these endpoints.',
  'component.assetObservations.loadFailed': 'Failed to load observations',
  'component.assetObservations.multiRowNote':
    '; the same endpoint may appear in multiple rows from different collection sources',
  'component.assetObservations.noVersion':
    'This endpoint did not report a content version',
  'component.assetObservations.pageSizeAria': 'Rows per page',
  'component.assetObservations.pageSizeOption': '{count} per page',
  'component.assetObservations.retry': 'Retry',
  'component.assetObservations.searchAria': 'Search endpoints or paths',
  'component.assetObservations.searchPlaceholder':
    'Search endpoint name or source path',
  'component.assetObservations.stateAria': 'Observation status',
  'component.assetObservations.total': '{total} observations in total',
  'component.assetRisk.assessmentState.completed': 'Completed',
  'component.assetRisk.assessmentState.failed': 'Execution failed',
  'component.assetRisk.assessmentState.inconclusive': 'Incomplete conclusion',
  'component.assetRisk.assessmentState.missing': 'Status not reported',
  'component.assetRisk.assessmentState.notRun': 'Not run',
  'component.assetRisk.assessmentState.queued': 'Queued',
  'component.assetRisk.assessmentState.running': 'Scanning',
  'component.assetRisk.assessmentState.unknown': 'Status unknown',
  'component.assetRisk.badge.loading': 'Loading risks',
  'component.assetRisk.badge.sourceTooltip':
    '{label} Highest severity：{level}{inferred}',
  'component.assetRisk.badge.unauthorizedSource': '{label} — no access',
  'component.assetRisk.badge.unauthorizedTooltip':
    'This account cannot read this risk source; no access does not mean no risk',
  'component.assetRisk.badge.unloaded': 'Risks not loaded',
  'component.assetRisk.inferred':
    'Inferred association, not an asset-level fact',
  'component.assetRisk.inferredSuffix':
    '; inferred association, not an asset-level fact',
  'component.assetRisk.level.critical': 'Critical',
  'component.assetRisk.level.high': 'High',
  'component.assetRisk.level.info': 'Info',
  'component.assetRisk.level.low': 'Low',
  'component.assetRisk.level.medium': 'Medium',
  'component.assetRisk.level.none': 'Not found',
  'component.assetRisk.level.unknown': 'Unknown',
  'component.assetRisk.level.unrecognized': '{level}（Unrecognized）',
  'component.assetRisk.limitation.latestVersionNotAssessed':
    'The latest asset version has not been scanned; detection evidence from a historical version is shown.',
  'component.assetRisk.linkBasis.assetId': 'Direct asset ID association',
  'component.assetRisk.linkBasis.endpoint': 'Inferred by endpoint',
  'component.assetRisk.linkBasis.missing': 'Association basis not reported',
  'component.assetRisk.linkBasis.none': 'No association basis',
  'component.assetRisk.linkBasis.sessionEndpoint':
    'Inferred by session and endpoint',
  'component.assetRisk.linkBasis.skillNameEndpoint':
    'Inferred by Skill name and endpoint',
  'component.assetRisk.panel.alertsCount': 'Alerts {count}',
  'component.assetRisk.panel.assessedNone':
    'Scan completed; no issues counted toward risk were found. This does not mean the asset is absolutely safe.',
  'component.assetRisk.panel.col.location': 'Location',
  'component.assetRisk.panel.col.risk': 'Risk',
  'component.assetRisk.panel.col.severity': 'Severity',
  'component.assetRisk.panel.col.state': 'Status',
  'component.assetRisk.panel.coverageGap': 'Coverage gap',
  'component.assetRisk.panel.emptyFindings':
    'No findings yet; this does not mean the asset is safe — there may still be unscanned or inaccessible sources.',
  'component.assetRisk.panel.eventsCount': 'Events {count}',
  'component.assetRisk.panel.evidenceCount': 'Evidence count',
  'component.assetRisk.panel.findingsCount': 'Findings {count}（{open} open）',
  'component.assetRisk.panel.findingsForbiddenDescription':
    'Requires findings:read; not displayed does not mean no issues were found.',
  'component.assetRisk.panel.findingsForbiddenTitle': 'No access to findings',
  'component.assetRisk.panel.findingsLoadFailed':
    'Failed to load scan findings',
  'component.assetRisk.panel.findingsPreview': 'Findings preview',
  'component.assetRisk.panel.findingsTruncated':
    'Showing only the latest {limit} entries',
  'component.assetRisk.panel.lastAssessed': 'Latest scan',
  'component.assetRisk.panel.lastSeen': 'Last observed',
  'component.assetRisk.panel.limitationsTitle': 'Risk conclusion limitations',
  'component.assetRisk.panel.linkBasis': 'Association basis',
  'component.assetRisk.panel.loadFailed': 'Failed to load risks',
  'component.assetRisk.panel.loading': 'Loading risk data…',
  'component.assetRisk.panel.noAuthorizedSources':
    'No authorized risk source data; this does not mean the asset has no risks.',
  'component.assetRisk.panel.noLocation': 'No location provided',
  'component.assetRisk.panel.noSummaryDescription':
    'This does not mean the asset has no risks; refresh to retry, or confirm the asset is still being observed.',
  'component.assetRisk.panel.noSummaryTitle':
    'No risk summary returned for this asset',
  'component.assetRisk.panel.notAssessedDescription':
    'An unscanned asset cannot be considered safe; submit a scan first or wait for the endpoint to report evidence.',
  'component.assetRisk.panel.notAssessedTitle':
    'No risk scan has been run for this asset',
  'component.assetRisk.panel.notAuthorizedDescription':
    'This account has no permission to read any risk sources. No access does not mean the asset has no risks.',
  'component.assetRisk.panel.notAuthorizedTitle': 'No access to risk sources',
  'component.assetRisk.panel.refresh': 'Refresh risks',
  'component.assetRisk.panel.severityDistribution': 'Severity distribution',
  'component.assetRisk.panel.sourcesSeparate':
    'Evidence from different sources is shown separately; counts are not summed.',
  'component.assetRisk.panel.title': 'Risk',
  'component.assetRisk.panel.unauthorizedSourcesDescription':
    'These sources returned no data and must not be treated as risk-free.',
  'component.assetRisk.panel.unauthorizedSourcesTitle':
    'Sources with no access：{sources}',
  'component.assetRisk.panel.unknownDescription':
    'Some sources have run checks, but the results are incomplete, failed, or lack decidable data; the asset cannot be judged safe on this basis.',
  'component.assetRisk.panel.unknownTitle': 'Risk conclusion unknown',
  'component.assetRisk.rawLevel': 'Original severity：{level}',
  'component.assetRisk.source.mcpConfig': 'MCP config',
  'component.assetRisk.source.runtimeAlerts': 'Runtime',
  'component.assetRisk.source.sensitiveEvents': 'Sensitive events',
  'component.assetRisk.source.skillFindings': 'Scan',
  'component.assetRisk.source.unknown': 'Unknown source',
  'component.assetRisk.state.assessed': 'Scanned',
  'component.assetRisk.state.assessedDescription':
    'At least one source has completed checks',
  'component.assetRisk.state.notAssessed': 'Not scanned',
  'component.assetRisk.state.notAssessedDescription':
    'Source not yet run; not scanned does not mean safe',
  'component.assetRisk.state.notAuthorized': 'No access',
  'component.assetRisk.state.notAuthorizedDescription':
    'All requested sources were filtered by permissions; no access does not mean no risk',
  'component.assetRisk.state.unknown': 'Conclusion unknown',
  'component.assetRisk.state.unknownDescription':
    'Source ran, but the result is incomplete, failed, or has no decidable data',
  'component.assetRisk.state.unrecognized': '{state}（Unrecognized）',
  'component.assetRisk.summaries.partialFailure':
    'Some risk summaries failed to load（{failed}/{total} batches）',
  'component.sandboxEvidence.activation.activated': 'Activated',
  'component.sandboxEvidence.activation.notActivated': 'Not activated',
  'component.sandboxEvidence.activation.unknown': 'Unknown',
  'component.sandboxEvidence.activationObserved': 'Activation observation',
  'component.sandboxEvidence.attempt': 'Attempts',
  'component.sandboxEvidence.canary.modelRequest':
    'Model request contains canary',
  'component.sandboxEvidence.canary.modelResponse':
    'Model response contains canary',
  'component.sandboxEvidence.canary.read': 'Read canary file',
  'component.sandboxEvidence.canary.transcript': 'Canary appeared in trace',
  'component.sandboxEvidence.canary.written': 'Write canary content',
  'component.sandboxEvidence.canaryHit': 'Synthetic canary hit',
  'component.sandboxEvidence.duration': 'Duration',
  'component.sandboxEvidence.durationValue': '{seconds} sec',
  'component.sandboxEvidence.evidenceIntegrity': 'Evidence completeness',
  'component.sandboxEvidence.executionState': 'Execution status',
  'component.sandboxEvidence.filesChangedCoverage': 'File change coverage',
  'component.sandboxEvidence.findings': 'Sandbox findings',
  'component.sandboxEvidence.loadFailed':
    'Failed to load sandbox evidence; please retry.',
  'component.sandboxEvidence.modelUsage': 'Model usage',
  'component.sandboxEvidence.modelUsageValue':
    '{model} · {requests} requests · tokens {input}/{output}',
  'component.sandboxEvidence.moreTargets': 'and {count} more targets',
  'component.sandboxEvidence.networkNote':
    'The sandbox denies outbound connections by default; the above is only evidence of attempts, not of successful connections.',
  'component.sandboxEvidence.networkSummary': 'Outbound attempt summary',
  'component.sandboxEvidence.noFindings':
    'The sandbox produced no risk findings.',
  'component.sandboxEvidence.noModel': 'No model used',
  'component.sandboxEvidence.noNetworkAttempts':
    'No outbound attempts observed',
  'component.sandboxEvidence.noToolCalls': 'No tool calls observed',
  'component.sandboxEvidence.noTrigger': 'No judgment explanation provided',
  'component.sandboxEvidence.notObserved': 'Not observed',
  'component.sandboxEvidence.notRun': 'Sandbox not run',
  'component.sandboxEvidence.notRunDescription':
    'This job has no sandbox execution evidence: it may not have reached the sandbox stage, the sandbox may be disabled, or the trigger mode may not have matched.',
  'component.sandboxEvidence.notTruncated': 'Not truncated',
  'component.sandboxEvidence.observed': 'Observed',
  'component.sandboxEvidence.refresh': 'Refresh',
  'component.sandboxEvidence.scenario': 'Verification scenario',
  'component.sandboxEvidence.skillActivation': 'Skill activation',
  'component.sandboxEvidence.state.completed': 'Completed',
  'component.sandboxEvidence.state.failed': 'Failed',
  'component.sandboxEvidence.state.notExercised': 'Skill not activated',
  'component.sandboxEvidence.state.timedOut': 'Timed out',
  'component.sandboxEvidence.state.unsupported': 'Not supported',
  'component.sandboxEvidence.termination': 'Termination reason',
  'component.sandboxEvidence.title': 'Sandbox validation',
  'component.sandboxEvidence.toolCallCoverage': 'Tool call coverage',
  'component.sandboxEvidence.toolCallSummary': 'Tool call summary',
  'component.sandboxEvidence.truncated':
    'Evidence was truncated; conclusions are incomplete',
  'component.sandboxEvidence.unknown': 'Unknown',
  'component.sandboxEvidence.unknownHost': 'Unknown host',
  'component.sandboxEvidence.unnamedTool': 'Unnamed tool',
  'pages.assessments.col.assetVersion': 'Asset version',
  'pages.assessments.col.completedAt': 'Completed at',
  'pages.assessments.col.createdAt': 'Created at',
  'pages.assessments.col.detectors': 'Detector',
  'pages.assessments.col.state': 'Status',
  'pages.assessments.title': 'Assessment task',
  'pages.findings.col.category': 'Category',
  'pages.findings.col.detector': 'Detector',
  'pages.findings.col.evidenceLocation': 'Evidence location',
  'pages.findings.col.impact': 'Impact',
  'pages.findings.col.severity': 'Severity',
  'pages.findings.col.state': 'Status',
  'pages.findings.title': 'Finding',
  'pages.gateway.apps.accessCardDescription':
    "Point the application's Base URL here; models and upstreams are configured under “Models & Routes”.",
  'pages.gateway.apps.accessCardTitle': 'Connection details',
  'pages.gateway.apps.accessSteps':
    'Steps: ① Create Key → ② Replace Base URL → ③ Verify traffic reaches the Gateway in “Request Records”.',
  'pages.gateway.apps.actionCreate': 'Create',
  'pages.gateway.apps.actionDisable': 'Disable',
  'pages.gateway.apps.addPassthroughRoute': 'Add passthrough route',
  'pages.gateway.apps.all': 'All',
  'pages.gateway.apps.allGroups': 'All groups',
  'pages.gateway.apps.allowedModels.configured': 'System model configuration',
  'pages.gateway.apps.allowedModels.notFound':
    'Enter a model name and press Enter to add',
  'pages.gateway.apps.allowedModels.placeholder':
    'Select or enter a model name; leave empty for all',
  'pages.gateway.apps.allowedModels.usage': 'Gateway historical usage',
  'pages.gateway.apps.baseUrlAria': 'Gateway Base URL',
  'pages.gateway.apps.baseUrlCopied':
    'Copied. Replace with the actual deployment address.',
  'pages.gateway.apps.baseUrlPlaceholderNote':
    'The above is a placeholder address; use the actual deployment address.',
  'pages.gateway.apps.cancel': 'Cancel',
  'pages.gateway.apps.col.action': 'Actions',
  'pages.gateway.apps.col.allowedModels': 'Allowed models',
  'pages.gateway.apps.col.app': 'Application ID',
  'pages.gateway.apps.col.expiresAt': 'Valid until',
  'pages.gateway.apps.col.group': 'Group',
  'pages.gateway.apps.col.name': 'Name',
  'pages.gateway.apps.col.protocol': 'Protocol',
  'pages.gateway.apps.col.status': 'Status',
  'pages.gateway.apps.copied': 'Copied',
  'pages.gateway.apps.copy': 'Copy',
  'pages.gateway.apps.copyBaseUrlAria': 'Copy Base URL',
  'pages.gateway.apps.copyFailed':
    'Copy failed. Select the content and copy it manually.',
  'pages.gateway.apps.createKey': 'Create virtual Key',
  'pages.gateway.apps.createKeyModalTitle': 'Create virtual Key',
  'pages.gateway.apps.description':
    'Issue virtual Keys for applications, or pass traffic from an existing gateway through Axivow. Models and upstreams are maintained under “Models & Routes”.',
  'pages.gateway.apps.disableConfirmDescription':
    'After disabling, requests using this Key will be rejected.',
  'pages.gateway.apps.disableConfirmTitle': 'Disable this Key?',
  'pages.gateway.apps.disabled': 'Disabled',
  'pages.gateway.apps.disabledAndPublished': 'Disabled and published',
  'pages.gateway.apps.disabledNotPublished':
    'Disabled, but not yet published to Gateway',
  'pages.gateway.apps.emptyKeysDescription':
    'Keys are managed here after creation; the secret is shown only once at creation.',
  'pages.gateway.apps.emptyKeysTitle': 'No virtual Keys created yet',
  'pages.gateway.apps.emptyPassthroughDescription':
    'When adding a route under “Models & Routes”, select “Passthrough” and preserve the client’s original headers.',
  'pages.gateway.apps.emptyPassthroughTitle': 'No passthrough routes yet',
  'pages.gateway.apps.enabled': 'Enabled',
  'pages.gateway.apps.form.appId': 'Application ID',
  'pages.gateway.apps.form.appIdPlaceholder': 'e.g. support-bot',
  'pages.gateway.apps.form.appIdRequired': 'Please enter an application ID',
  'pages.gateway.apps.form.group': 'Group (optional)',
  'pages.gateway.apps.form.groupPlaceholder': 'e.g. Support team / Production',
  'pages.gateway.apps.form.keyName': 'Key name (optional)',
  'pages.gateway.apps.form.keyNamePlaceholder': 'e.g. support-bot-production',
  'pages.gateway.apps.form.models': 'Allowed models',
  'pages.gateway.apps.form.ttl':
    'Validity (days; leave empty for no expiration)',
  'pages.gateway.apps.goAddPassthroughRoute':
    'Go to “Models & Routes” to add a passthrough route',
  'pages.gateway.apps.goConfigure': 'Configure',
  'pages.gateway.apps.keyCreatedAndPublished':
    'Key created and published to Gateway',
  'pages.gateway.apps.keyCreatedModalTitle': 'Key created',
  'pages.gateway.apps.keyCreatedNotPublished':
    'Key created, but not yet published to Gateway',
  'pages.gateway.apps.keysCardDescription':
    'Keys are bound to tenants and applications; the secret is shown only once after creation.',
  'pages.gateway.apps.keysCardTitle': 'Applications & virtual Keys',
  'pages.gateway.apps.loadKeysFailed': 'Failed to load virtual Keys',
  'pages.gateway.apps.loadRoutesFailed': 'Failed to load routes',
  'pages.gateway.apps.loadUsageFailed': 'Failed to load usage',
  'pages.gateway.apps.mutationPublishFailed':
    '{action} failed: automatic publish to Gateway failed (publish_failed); changes were not applied',
  'pages.gateway.apps.neverExpires': 'Never expires',
  'pages.gateway.apps.nextConfigureRoute': 'Next: configure forwarding',
  'pages.gateway.apps.noMatchingKey': 'No matching Keys',
  'pages.gateway.apps.noRouteDescription':
    'Creating a Key is only the first step. You also need to configure upstream Providers (actual model service addresses and credentials) and routes so the Gateway knows where to forward requests.',
  'pages.gateway.apps.noRouteTitle': 'No forwarding routes configured yet',
  'pages.gateway.apps.passthroughCardDescription':
    "Existing AI gateways forward requests to Axivow: preserve the client's original Header (including upstream authentication); Axivow only performs detection, masking, auditing, and forwarding, without injecting or stripping credentials.",
  'pages.gateway.apps.passthroughCardTitle': 'Passthrough access',
  'pages.gateway.apps.quotaNote':
    'Quota is calculated per gateway instance; with multiple replicas, the effective total = per-instance quota × replicas.',
  'pages.gateway.apps.retry': 'Retry',
  'pages.gateway.apps.saved': "I've saved it",
  'pages.gateway.apps.searchPlaceholder':
    'Search name / Key ID / application ID',
  'pages.gateway.apps.secretOnlyOnce':
    'The secret is shown only once and cannot be viewed again after closing.',
  'pages.gateway.apps.snippetAuthComment':
    'Gateway virtual Keys authenticate via the Authorization header',
  'pages.gateway.apps.stat.apps': 'Connect application',
  'pages.gateway.apps.stat.appsFoot': 'Applications with virtual Keys created',
  'pages.gateway.apps.stat.disabledKeysFoot': '{count} disabled',
  'pages.gateway.apps.stat.enabledKeys': 'Enable Key',
  'pages.gateway.apps.stat.passthroughFoot':
    'Preserve client Header, no credential injection',
  'pages.gateway.apps.stat.passthroughRoutes': 'Passthrough routes',
  'pages.gateway.apps.stat.requests24h': '24h requests',
  'pages.gateway.apps.stat.usageErrorFoot': 'Failed to load usage API: {error}',
  'pages.gateway.apps.stat.usageFoot':
    'Counts requests through the Gateway only',
  'pages.gateway.apps.tab.passthrough': 'Passthrough access',
  'pages.gateway.apps.tab.virtual': 'Virtual Keys',
  'pages.gateway.apps.title': 'Applications & Integration',
  'pages.gateway.apps.totalItems': '{total} total',
  'pages.gateway.apps.accessExample': 'Integration example',
  'pages.gateway.apps.available': 'Available',
  'pages.gateway.apps.col.accessPath': 'Access path',
  'pages.gateway.apps.col.availability': 'Availability',
  'pages.gateway.apps.col.nameId': 'Key name / ID',
  'pages.gateway.apps.col.routeName': 'Route name',
  'pages.gateway.apps.col.upstream': 'Upstream',
  'pages.gateway.apps.drawer.accessMethod': 'Integration mode',
  'pages.gateway.apps.drawer.authHeader': 'Auth header: {header}',
  'pages.gateway.apps.drawer.baseUrl': 'Gateway Base URL',
  'pages.gateway.apps.drawer.baseUrlNote':
    'The gateway address is not available from deployment configuration; replace <gateway-host>:8443 with the actual gateway address.',
  'pages.gateway.apps.drawer.copied': 'Copied',
  'pages.gateway.apps.drawer.copy': 'Copy',
  'pages.gateway.apps.drawer.exampleAddress': 'Example address',
  'pages.gateway.apps.drawer.keyId': 'Key ID',
  'pages.gateway.apps.drawer.keyPlaceholderNote':
    'Replace $AXIVOW_API_KEY in the examples with the full Key (axg_<key_id>_<secret>); the secret is shown only once at creation.',
  'pages.gateway.apps.drawer.model': 'Model identifier',
  'pages.gateway.apps.drawer.passthroughAuthHeader':
    'Preserve the client Authorization / x-api-key / api-key',
  'pages.gateway.apps.drawer.passthroughPlaceholderNote':
    'Replace $UPSTREAM_API_KEY in the examples with a credential the upstream accepts; passthrough mode neither injects nor strips auth headers.',
  'pages.gateway.apps.drawer.passthroughRoute': 'Passthrough route',
  'pages.gateway.apps.drawer.protocolPath': 'Protocol paths: {path}',
  'pages.gateway.apps.drawer.request.failed': 'Latest request failed',
  'pages.gateway.apps.drawer.request.loading': 'Querying request records',
  'pages.gateway.apps.drawer.request.none': 'No requests',
  'pages.gateway.apps.drawer.request.received': 'Requests received',
  'pages.gateway.apps.drawer.request.success': 'Latest request succeeded',
  'pages.gateway.apps.drawer.request.unknown': 'Failed to read request records',
  'pages.gateway.apps.drawer.requestCheck': 'Request verification',
  'pages.gateway.apps.drawer.route': 'Route',
  'pages.gateway.apps.drawer.routeRequestsNote':
    'This route has no route identifier yet, so only all requests can be viewed.',
  'pages.gateway.apps.drawer.title': 'Integration example · {target}',
  'pages.gateway.apps.drawer.viewRequests': 'View request records',
  'pages.gateway.apps.drawer.virtualAuthHeader':
    'Authorization: Bearer <Key>; x-api-key / api-key are also accepted',
  'pages.gateway.apps.drawer.virtualKey': 'Virtual Key',
  'pages.gateway.apps.disableKeyImpact':
    'After disabling, the Gateway rejects subsequent requests with this Key (HTTP 401 invalid_api_key); existing request records are unaffected. The list status only reflects credential availability; integration results are based on request records.',
  'pages.gateway.apps.disableKeyTitle': 'Disable Key “{name}”?',
  'pages.gateway.apps.drawer.anyHost': '* (matches any Host)',
  'pages.gateway.apps.drawer.baseUrlHint':
    'Use the gateway entry that clients can actually reach, not the Backend management address.',
  'pages.gateway.apps.drawer.baseUrlMissing': 'No deployment address was read',
  'pages.gateway.apps.drawer.copyCode': 'Copy code',
  'pages.gateway.apps.drawer.copyExample': 'Copy example',
  'pages.gateway.apps.drawer.credentialMode': 'Credential handling',
  'pages.gateway.apps.drawer.keyInfo': 'Key information',
  'pages.gateway.apps.drawer.modelFallback':
    'This Key allows all models; enter the actual model name used in the request.',
  'pages.gateway.apps.drawer.multiplePathsHint':
    'Generated from the configured virtual Key routes',
  'pages.gateway.apps.drawer.noRoute': 'No confirmed route',
  'pages.gateway.apps.drawer.noRouteDescription':
    'No virtual Key route was read, so the protocol and path cannot be confirmed. Configure a route under “Models & Routes” first.',
  'pages.gateway.apps.drawer.passthroughCredentialHint':
    'No upstream credential is injected; client auth headers are forwarded as-is and the upstream must accept them.',
  'pages.gateway.apps.drawer.pathMismatch':
    'The current route path {path} differs from the SDK default path {standard}; the SDK example may not match this route. Prefer cURL or adjust the route.',
  'pages.gateway.apps.drawer.protocolAndPath': 'Protocol & request path',
  'pages.gateway.apps.drawer.protocolUnconfirmed':
    'The protocol cannot be confirmed from the route, so no SDK example was generated; check the route protocol and path configuration.',
  'pages.gateway.apps.drawer.recentRequests': 'Recent requests',
  'pages.gateway.apps.drawer.refreshRequests': 'Refresh records',
  'pages.gateway.apps.drawer.request.decision': 'Security decision',
  'pages.gateway.apps.drawer.request.httpStatus': 'HTTP status',
  'pages.gateway.apps.drawer.request.id': 'Request ID',
  'pages.gateway.apps.drawer.request.latency': 'Latency',
  'pages.gateway.apps.drawer.request.loadFailed':
    'Failed to load request records',
  'pages.gateway.apps.drawer.request.model': 'Model',
  'pages.gateway.apps.drawer.request.noneHint':
    'The Gateway has not recorded requests with this Key yet; refresh after sending the first request.',
  'pages.gateway.apps.drawer.request.queryFailed': 'Query failed',
  'pages.gateway.apps.drawer.request.queryFailedHint':
    'Confirm the current account has gateway:read permission, or try again later.',
  'pages.gateway.apps.drawer.request.resultHint':
    'Results are based on the HTTP status and security decision in the request records.',
  'pages.gateway.apps.drawer.request.time': 'Time',
  'pages.gateway.apps.drawer.routeHost': 'Route matching Host',
  'pages.gateway.apps.drawer.temporaryAddress': 'Temporary address',
  'pages.gateway.apps.drawer.upstreamAddress': 'Upstream Provider API address',
  'pages.gateway.apps.drawer.upstreamHint':
    'The Gateway forwarding target, not the client entry.',
  'pages.gateway.apps.drawer.virtualCredentialHint':
    'The Gateway verifies the virtual Key; if the Provider has a credential, the Gateway injects it upstream and strips the client secret.',
  'pages.gateway.apps.expired': 'Expired',
  'pages.gateway.apps.form.days': 'days',
  'pages.gateway.apps.form.expiryCustom': 'Set validity period',
  'pages.gateway.apps.form.expiryNever': 'No expiration',
  'pages.gateway.apps.form.modelsAll': 'All models',
  'pages.gateway.apps.form.modelsCustom': 'Specific models',
  'pages.gateway.apps.form.modelsPlaceholder': 'Select or enter model names',
  'pages.gateway.apps.form.modelsRequired': 'Select at least one model',
  'pages.gateway.apps.form.section.app': 'Application ownership',
  'pages.gateway.apps.form.section.expiry': 'Validity',
  'pages.gateway.apps.form.section.models': 'Model permissions',
  'pages.gateway.apps.form.ttlDays': 'Valid for (days)',
  'pages.gateway.apps.form.ttlDaysRequired': 'Please enter the number of days',
  'pages.gateway.apps.goToRoutes': 'Go to Models & Routes',
  'pages.gateway.apps.keyCount': '{count} Keys',
  'pages.gateway.apps.keyCountFiltered': '{filtered} of {total} Keys match',
  'pages.gateway.apps.keyCreatedNotObserved':
    '"Key created" only means the credential was generated; it does not mean the Gateway has received a request. Confirm the first request in request records.',
  'pages.gateway.apps.keyCreatedResultTitle': 'Virtual Key created',
  'pages.gateway.apps.keyNotPublishedDescription':
    'The Key was created, but automatic publishing did not take effect. Check the publish status under “Models & Routes” before verifying requests.',
  'pages.gateway.apps.keyNotPublishedTitle': 'Not published to Gateway yet',
  'pages.gateway.apps.managePassthroughRoutes': 'Manage passthrough routes',
  'pages.gateway.apps.moreActions': 'More actions',
  'pages.gateway.apps.moreRequestScopes': 'More request query entries',
  'pages.gateway.apps.passthroughCount': '{count} passthrough routes',
  'pages.gateway.apps.providerMissing': 'Upstream missing',
  'pages.gateway.apps.providerNotConfigured': 'Provider not configured',
  'pages.gateway.apps.routeAuthHeaders': 'Client auth headers',
  'pages.gateway.apps.routeAuthHeadersValue':
    'Authorization / x-api-key / api-key, preserved as-is in passthrough mode',
  'pages.gateway.apps.routeCredentialInjection':
    'Upstream credential injection',
  'pages.gateway.apps.routeCredentialInjectionValue':
    'None; the upstream must accept client-provided credentials',
  'pages.gateway.apps.routeNotConfigured': 'Forwarding route not configured',
  'pages.gateway.apps.routeNotConfiguredHint':
    'After creating a Key, configure an upstream and route under “Models & Routes” before requests can be forwarded.',
  'pages.gateway.apps.secretNote':
    'The secret is shown only once and cannot be viewed again after closing; save it now.',
  'pages.gateway.apps.statusFilter.all': 'All statuses',
  'pages.gateway.apps.statusFilter.disabled': 'Disabled',
  'pages.gateway.apps.statusFilter.enabled': 'Enabled',
  'pages.gateway.apps.statusFilter.expired': 'Expired',
  'pages.gateway.apps.statusHelp':
    'Enabled means the credential is available, not that requests have succeeded; integration results are based on request records.',
  'pages.gateway.apps.usageLink': 'Usage & health',
  'pages.gateway.apps.viewAppRequests': 'Requests for application {app}',
  'pages.gateway.apps.viewKeyRequests': 'Requests for this Key',
  'pages.gateway.apps.viewRequests': 'View requests',
  'pages.gateway.apps.viewRequestsNow': 'View request records',
  'pages.gateway.observability.appFilterPlaceholder':
    'Application (press Enter to search)',
  'pages.gateway.observability.callChain': 'Call chain',
  'pages.gateway.observability.captureConfigNote':
    'Body capture is controlled by the gateway trace.captureEnabled/captureSample configuration',
  'pages.gateway.observability.capturePolicyNote':
    'Body capture and retention policy are controlled by Gateway configuration',
  'pages.gateway.observability.capturedNote':
    'Body captured (masked) · Reading requires gateway:read · Raw values not stored',
  'pages.gateway.observability.clearPin': 'Clear jump',
  'pages.gateway.observability.cursorExpired':
    'The current page cursor has expired or loading failed ({error}); returned to the first page.',
  'pages.gateway.observability.description':
    'Trace model calls per request: call chain, Token, latency, and metadata. Body capture is controlled by gateway configuration.',
  'pages.gateway.observability.findingField': 'Field {field} · {count} matches',
  'pages.gateway.observability.goToRequests': 'Go to Request Records',
  'pages.gateway.observability.groupedBySession': 'Group by session',
  'pages.gateway.observability.ioTokens': 'Input / output tokens',
  'pages.gateway.observability.loadFailed': 'Failed to load trace',
  'pages.gateway.observability.loadFailedHint':
    'Retry later or check the Gateway service status.',
  'pages.gateway.observability.modelFilterPlaceholder':
    'Model (press Enter to search)',
  'pages.gateway.observability.moreResults': 'More results available',
  'pages.gateway.observability.newestFirst': 'Most recent first',
  'pages.gateway.observability.noFindingDescription':
    'The trace has no associated findings; refer to the security decisions in Request Records for detection conclusions and enforcement results.',
  'pages.gateway.observability.noFindingTitle':
    'This trace matched no detection rules',
  'pages.gateway.observability.noSpans': 'No span recorded',
  'pages.gateway.observability.noTraceDescription':
    'Only requests that actually passed through the Gateway are shown; no sample data is used. If traffic exists, check whether trace storage is enabled.',
  'pages.gateway.observability.noTraceFiltered':
    'No traces with the current filters',
  'pages.gateway.observability.noTraceFilteredHint':
    'Adjust the status filter or time range and retry.',
  'pages.gateway.observability.noTraceTitle':
    'No traces in the selected time range',
  'pages.gateway.observability.notCapturedDescription':
    'This trace was not sampled or body capture is off; body capture is controlled by the gateway trace.captureEnabled/captureSample configuration. Requests that hit sensitive decisions are always captured (masked).',
  'pages.gateway.observability.notCapturedTitle': 'Body not captured',
  'pages.gateway.observability.notFullyLoaded':
    'Results not fully loaded; page through or narrow the scope',
  'pages.gateway.observability.pagerNote':
    'Only the first 200 pages can be browsed; for earlier data, use “Jump to time” above or narrow the time range.',
  'pages.gateway.observability.pinRangeLabel': 'Jump to {time} ±1 hour',
  'pages.gateway.observability.pinTime': 'Jump to time',
  'pages.gateway.observability.pinTimePlaceholder': 'Select a time (±1 hour)',
  'pages.gateway.observability.request': 'Request',
  'pages.gateway.observability.response': 'Response',
  'pages.gateway.observability.searchPlaceholder':
    'Search trace / session / application',
  'pages.gateway.observability.selectTrace':
    'Select a trace on the left to view its call chain, Token, and metadata.',
  'pages.gateway.observability.sessionLabel':
    '{session} · {apps} · {count} items',
  'pages.gateway.observability.status.error': 'Error',
  'pages.gateway.observability.status.success': 'Success',
  'pages.gateway.observability.statusFilter': 'Status {status}',
  'pages.gateway.observability.tab.detect': 'Detection & scoring',
  'pages.gateway.observability.tab.io': 'Input & output',
  'pages.gateway.observability.tab.meta': 'Metadata',
  'pages.gateway.observability.title': 'Observability',
  'pages.gateway.observability.totalLatency': 'Total latency',
  'pages.gateway.observability.totalTokens': 'Total tokens',
  'pages.gateway.observability.ungroupedSession': 'Ungrouped sessions',
  'pages.gateway.observability.unknownError': 'Unknown error',
  'pages.gateway.observability.viewDecisionInRequests':
    'View security decisions in Request Records',
  'pages.gateway.requests.col.appKey': 'Application / Key',
  'pages.gateway.requests.col.decision': 'Security decision',
  'pages.gateway.requests.col.findings': 'Matched rules',
  'pages.gateway.requests.col.latency': 'Duration',
  'pages.gateway.requests.col.latencyTtft': 'Total latency / TTFT',
  'pages.gateway.requests.col.model': 'Model',
  'pages.gateway.requests.col.statusCode': 'Status code',
  'pages.gateway.requests.col.stream': 'Streaming',
  'pages.gateway.requests.col.time': 'Time',
  'pages.gateway.requests.customRange': 'Custom time range',
  'pages.gateway.requests.decision.all': 'All decisions',
  'pages.gateway.requests.description':
    'Records only requests and security decisions that actually pass through the Gateway; does not include local observations from endpoint Agents.',
  'pages.gateway.requests.detail': 'Details',
  'pages.gateway.requests.detailTitle': 'Request details',
  'pages.gateway.requests.detectionDetail': 'Detection details',
  'pages.gateway.requests.emptyDescription':
    'Adjust the time range, search or filters and retry.',
  'pages.gateway.requests.emptySearchDescription':
    'The server searches by event id / application / model / Key; adjust the keywords and retry.',
  'pages.gateway.requests.emptySearchTitle': 'No matching requests',
  'pages.gateway.requests.emptyTitle': 'No records in this filter scope',
  'pages.gateway.requests.exportCurrentPage': 'Export current page',
  'pages.gateway.requests.exportNote':
    'Export is generated by the server for the current filters, up to 10000 rows',
  'pages.gateway.requests.findingCount': ' · {count} matches',
  'pages.gateway.requests.loadFailed': 'Failed to load',
  'pages.gateway.requests.loadFailedTitle': 'Failed to load request records',
  'pages.gateway.requests.loadedCount': 'Loaded {count}',
  'pages.gateway.requests.loading': 'Loading…',
  'pages.gateway.requests.locateRangeLabel': '1 hour around {time}',
  'pages.gateway.requests.locateTime': 'Jump to time',
  'pages.gateway.requests.moreAvailable': 'More available',
  'pages.gateway.requests.no': 'No',
  'pages.gateway.requests.noExportData':
    'No records to export in the current view',
  'pages.gateway.requests.noFindings': 'No matching rules',
  'pages.gateway.requests.noRawLog':
    'This request has no raw record (body capture is not enabled in the Gateway, or the record is past its retention period).',
  'pages.gateway.requests.overview': 'Overview',
  'pages.gateway.requests.pageLimitReached':
    'Only the first 200 pages can be browsed; narrow the time range or add filters',
  'pages.gateway.requests.pagerNote':
    'Paging, kind counts and totals use the server-side scope of the current filters; export produces the same scope as CSV, up to 10000 rows.',
  'pages.gateway.requests.pagerTotal':
    '{count} total · Click a row for request details',
  'pages.gateway.requests.queryRange': 'Query {range}',
  'pages.gateway.requests.querySearch': 'Search q={query}',
  'pages.gateway.requests.range.last1h': 'Last 1 hour',
  'pages.gateway.requests.range.last24h': 'Last 24 hours',
  'pages.gateway.requests.range.last7d': 'Last 7 days',
  'pages.gateway.requests.scope.app': 'Filtered by application',
  'pages.gateway.requests.scope.key': 'Filtered by Key',
  'pages.gateway.requests.scope.route': 'Filtered by route',
  'pages.gateway.requests.rawLogForbidden': 'No permission to view bodies',
  'pages.gateway.requests.rawLogForbiddenDescription':
    'Raw headers and bodies are sensitive data; the current account does not have permission to view them.',
  'pages.gateway.requests.rawLogLoadFailed': 'Failed to load body',
  'pages.gateway.requests.rawSection': 'Raw request and response',
  'pages.gateway.requests.rawWarningDescription':
    'Once confirmed, the content will be displayed in raw form; view it only in an environment that meets data access requirements.',
  'pages.gateway.requests.rawWarningTitle':
    'This record contains raw headers and bodies and may include credentials',
  'pages.gateway.requests.reachedEnd': 'End reached',
  'pages.gateway.requests.refresh': 'Refresh',
  'pages.gateway.requests.requestRaw': 'Request (raw)',
  'pages.gateway.requests.responseRaw': 'Response (raw)',
  'pages.gateway.requests.revealConfirmContent':
    'Raw content includes the actual Header sent and the body, and may contain credentials or personal information. It is read only after confirmation, and this read is written to the audit log.',
  'pages.gateway.requests.revealConfirmTitle': 'View raw request and response?',
  'pages.gateway.requests.searchPlaceholder':
    'Search Request ID / Key / application / model',
  'pages.gateway.requests.selectMoment': 'Select time',
  'pages.gateway.requests.title': 'Request Records',
  'pages.gateway.requests.truncatedBody':
    'Body exceeds the per-record limit and was truncated',
  'pages.gateway.requests.truncatedHint':
    'Results may be truncated; narrow the scope or add filters',
  'pages.gateway.requests.truncatedPageLimit':
    'Reached the 200-page limit; narrow the scope',
  'pages.gateway.requests.viewRaw': 'View raw content',
  'pages.gateway.requests.yes': 'Yes',
  'pages.gateway.requests.action.alert': 'Alert',
  'pages.gateway.requests.action.allow': 'Allow',
  'pages.gateway.requests.action.block': 'Block',
  'pages.gateway.requests.action.deny': 'Deny',
  'pages.gateway.requests.action.incompleteInspection': 'Inspection incomplete',
  'pages.gateway.requests.action.keyCreate': 'Create Key',
  'pages.gateway.requests.action.keyDisable': 'Disable Key',
  'pages.gateway.requests.action.modelNotAllowed': 'Model not allowed',
  'pages.gateway.requests.action.noProtocolMatch': 'Protocol not matched',
  'pages.gateway.requests.action.noRules': 'No rule matched',
  'pages.gateway.requests.action.parseFailed': 'Request parse failed',
  'pages.gateway.requests.action.policyPublish': 'Publish policy',
  'pages.gateway.requests.action.policyRollback': 'Roll back policy',
  'pages.gateway.requests.action.redact': 'Redact',
  'pages.gateway.requests.action.redactFailed': 'Redaction failed',
  'pages.gateway.requests.action.rejectedContentType':
    'Unsupported content type, rejected',
  'pages.gateway.requests.action.rejectedLargeBody':
    'Request body too large, rejected',
  'pages.gateway.requests.action.requestLogRead': 'Read request body',
  'pages.gateway.requests.action.requestLogged': 'Request logged',
  'pages.gateway.requests.action.skippedContentType':
    'Unsupported content type, not inspected',
  'pages.gateway.requests.action.skippedLargeBody':
    'Request body too large, not inspected',
  'pages.gateway.requests.action.traceContentRead': 'Read trace body',
  'pages.gateway.requests.action.truncated': 'Partial scan only',
  'pages.gateway.requests.action.wouldBlock': 'Observe (would block)',
  'pages.gateway.requests.action.wouldRedact': 'Observe (would redact)',
  'pages.gateway.requests.bodyDisabledDescription':
    'The Gateway has no body storage or encryption key configured, so the body cannot be read.',
  'pages.gateway.requests.bodyDisabledTitle': 'Body storage disabled',
  'pages.gateway.requests.bodyEmptyDescription':
    'No body content is available for this request (not captured or past retention).',
  'pages.gateway.requests.bodyExpiredDescription':
    'The request is older than the body retention period; raw content was purged, while audit and Trace data remain queryable.',
  'pages.gateway.requests.bodyExpiredTitle': 'Body past retention',
  'pages.gateway.requests.bodyMissingDescription':
    'No request matches this Request ID; it may not have gone through the AI Gateway.',
  'pages.gateway.requests.bodyMissingTitle': 'No body record for this request',
  'pages.gateway.requests.bodyNotCapturedDescription':
    'The request is within retention, but the Gateway stored no body; the capture upload may have failed.',
  'pages.gateway.requests.bodyNotCapturedTitle': 'Body not captured',
  'pages.gateway.requests.col.httpResult': 'HTTP result',
  'pages.gateway.requests.col.modelProtocol': 'Model / protocol',
  'pages.gateway.requests.col.recordKind': 'Type',
  'pages.gateway.requests.detail.actor': 'Actor',
  'pages.gateway.requests.detail.bodyChecking': 'Checking body availability…',
  'pages.gateway.requests.detail.bodyHint':
    'Body content is read on demand; raw content may contain credentials or personal data, and each read is audited.',
  'pages.gateway.requests.detail.bodyStateExpiredDescription':
    'The request is older than the {days}-day body retention period; raw content was purged, while audit and Trace data remain queryable.',
  'pages.gateway.requests.detail.bodyStateExpiredTitle': 'Body past retention',
  'pages.gateway.requests.detail.bodyStateNotCapturedDescription':
    'The request is within retention, but the Gateway stored no body; the capture upload may have failed.',
  'pages.gateway.requests.detail.bodyStateNotCapturedTitle':
    'Body not captured',
  'pages.gateway.requests.detail.bodyStateNotFoundDescription':
    'No request matches this Request ID; it may not have gone through the AI Gateway.',
  'pages.gateway.requests.detail.bodyStateNotFoundTitle':
    'No body record for this request',
  'pages.gateway.requests.detail.bodyStateUnreadableDescription':
    'The body is stored encrypted, but the gateway decryption key is not configured; configure gateway.kek_file and retry.',
  'pages.gateway.requests.detail.bodyStateUnreadableTitle':
    'Body temporarily unreadable',
  'pages.gateway.requests.detail.detectionAction': 'Detection action',
  'pages.gateway.requests.detail.detector': 'Detector',
  'pages.gateway.requests.detail.eventId': 'Event ID',
  'pages.gateway.requests.detail.eventType': 'Event type',
  'pages.gateway.requests.detail.fieldPath': 'Matched field',
  'pages.gateway.requests.detail.findingAction': 'Action',
  'pages.gateway.requests.detail.hitCount': 'Hits',
  'pages.gateway.requests.detail.httpResult': 'HTTP result',
  'pages.gateway.requests.detail.httpUnrecorded': 'Not recorded',
  'pages.gateway.requests.detail.incomplete': 'Inspection incomplete',
  'pages.gateway.requests.detail.noFindingsHint':
    'No matched rules were recorded for this request; unreported or uninspected fields must not be treated as safe.',
  'pages.gateway.requests.detail.provider': 'Upstream',
  'pages.gateway.requests.detail.recordKind': 'Record type',
  'pages.gateway.requests.detail.recordTitle': 'Record details',
  'pages.gateway.requests.detail.relatedEvents': 'Related events',
  'pages.gateway.requests.detail.requestId': 'Request ID',
  'pages.gateway.requests.detail.requestResponse': 'Request and response',
  'pages.gateway.requests.detail.route': 'Route',
  'pages.gateway.requests.detail.rule': 'Rule',
  'pages.gateway.requests.detail.securityDecision': 'Security decision',
  'pages.gateway.requests.detail.securityDetection': 'Security detection',
  'pages.gateway.requests.detail.source': 'Source',
  'pages.gateway.requests.detail.systemActor': 'System',
  'pages.gateway.requests.detail.targetRequest': 'Target Request ID',
  'pages.gateway.requests.detail.totalLatency': 'Total latency',
  'pages.gateway.requests.detail.unreported': 'Not reported',
  'pages.gateway.requests.emptyViewDescription':
    'None of the {count} loaded audit records match the record-type or HTTP-status filter; switch views or continue paging.',
  'pages.gateway.requests.emptyViewTitle': 'No records in this view',
  'pages.gateway.requests.exportCsv': 'Export filtered results (CSV)',
  'pages.gateway.requests.exportFailed': 'Export failed',
  'pages.gateway.requests.exportTruncated':
    'Export reached the 10000-row limit and was truncated; narrow the time range or filters',
  'pages.gateway.requests.exportView': 'Export filtered results ({count})',
  'pages.gateway.requests.filteredCount': 'Filtered results: {count}',
  'pages.gateway.requests.kind.all': 'All records {count}',
  'pages.gateway.requests.kind.allPlain': 'All records',
  'pages.gateway.requests.kind.bodyRead': 'Body read',
  'pages.gateway.requests.kind.management': 'Management action',
  'pages.gateway.requests.kind.other': 'Other audit',
  'pages.gateway.requests.kind.request': 'Gateway request',
  'pages.gateway.requests.kindFilterHelp':
    'Record type and HTTP status are filtered server-side; paging, kind counts and export all cover the complete filtered scope.',
  'pages.gateway.requests.managementHint':
    'Management and body-read events are also available in the',
  'pages.gateway.requests.managementHintSuffix': '.',
  'pages.gateway.requests.openAudit': 'audit log',
  'pages.gateway.requests.related.empty':
    'No body-read or management events related to this Request ID were found.',
  'pages.gateway.requests.related.noTarget':
    'This record has no related Request ID.',
  'pages.gateway.requests.related.openAudit': 'View in audit log',
  'pages.gateway.requests.related.openObservability': 'View in observability',
  'pages.gateway.requests.related.search': 'Search by this Request ID',
  'pages.gateway.requests.relatedLoadFailed': 'Failed to load related events',
  'pages.gateway.requests.status.all': 'All HTTP statuses',
  'pages.gateway.requests.statusFilterHelp':
    'The HTTP status filter applies only to loaded records; the API does not yet expose a status query parameter.',
  'pages.gateway.requests.viewCount': '{count} in current view',
  'pages.gateway.routes.addProvider': 'Add upstream',
  'pages.gateway.routes.addRoute': 'Add route',
  'pages.gateway.routes.authHintPassthrough':
    'Caller supplies credentials; forwarded unchanged',
  'pages.gateway.routes.authHintVirtualConfigured':
    'Caller uses an Axivow key; upstream uses the configured credential',
  'pages.gateway.routes.authHintVirtualMissing':
    'Caller uses an Axivow key; no upstream credential configured',
  'pages.gateway.routes.authModePassthroughShort': 'Passthrough',
  'pages.gateway.routes.authModeVirtualShort': 'Virtual Key',
  'pages.gateway.routes.col.authMode': 'Access method',
  'pages.gateway.routes.col.entry': 'Entry match',
  'pages.gateway.routes.col.protocol': 'Protocol',
  'pages.gateway.routes.col.streaming': 'Streaming policy',
  'pages.gateway.routes.col.upstream': 'Upstream',
  'pages.gateway.routes.createRouteTitle': 'Add route',
  'pages.gateway.routes.credential.checking': 'Checking',
  'pages.gateway.routes.credential.configured': 'Configured',
  'pages.gateway.routes.credential.missing': 'Not configured',
  'pages.gateway.routes.credential.unknown': 'Unknown',
  'pages.gateway.routes.delete': 'Delete',
  'pages.gateway.routes.deleteRouteConfirm': 'Delete this route?',
  'pages.gateway.routes.deleteRouteDraftNote':
    'Deleting only updates the draft; the Gateway removes the route after publish.',
  'pages.gateway.routes.description':
    'Configure request entry matching, upstream forwarding, and response policy. Saving updates the draft only; the Gateway pulls the published version.',
  'pages.gateway.routes.dirtyHint':
    'Routes or upstreams were saved as drafts and not published yet.',
  'pages.gateway.routes.dirtyTag': 'Unpublished changes',
  'pages.gateway.routes.draftSaveNote':
    'Saving updates the console draft only; the Gateway pulls new configuration after publish.',
  'pages.gateway.routes.edit': 'Edit',
  'pages.gateway.routes.editProviderTitle': 'Edit upstream',
  'pages.gateway.routes.editRouteTitle': 'Edit route',
  'pages.gateway.routes.editRules': 'Edit detection rules',
  'pages.gateway.routes.emptyRoutesNoProvider':
    'Add an upstream (real model API address and credential) before creating the first route.',
  'pages.gateway.routes.emptyRoutesTitle': 'No routes yet',
  'pages.gateway.routes.emptyRoutesWithProvider':
    'Select an upstream and configure request Host and Path; the Gateway then forwards matching requests.',
  'pages.gateway.routes.entryHint':
    'Matching conditions for request Host and Path, not the upstream address. Whether they work as a client endpoint depends on the Gateway deployment and network reachability.',
  'pages.gateway.routes.filterAuthAll': 'All access methods',
  'pages.gateway.routes.filterHost': 'Filter request Host',
  'pages.gateway.routes.filterPath': 'Filter request Path',
  'pages.gateway.routes.filterProviderAll': 'All upstreams',
  'pages.gateway.routes.form.apiAddress': 'Upstream API address',
  'pages.gateway.routes.form.authHeader': 'Auth header',
  'pages.gateway.routes.form.authHeaderExtra':
    'Authorization is injected with a Bearer prefix; other headers are injected as-is. Before injection, the Gateway removes the client Authorization / x-api-key / api-key headers.',
  'pages.gateway.routes.form.authPassthroughHint':
    'No Axivow key required; client Authorization / x-api-key / api-key are forwarded upstream unchanged; the Gateway injects and strips nothing.',
  'pages.gateway.routes.form.authVirtualHint':
    'The caller uses an Axivow virtual key. If an upstream credential is configured, the Gateway removes client auth headers and injects it; if not, it injects and removes nothing.',
  'pages.gateway.routes.form.baseUrl': 'API address',
  'pages.gateway.routes.form.baseUrlExtra':
    'e.g. https://api.deepseek.com/anthropic. The Gateway appends the request Path to this address when forwarding.',
  'pages.gateway.routes.form.baseUrlRequired':
    'Please enter the upstream API address',
  'pages.gateway.routes.form.conflictHint':
    'Overlaps with existing route(s) {routes}. The longest Path wins; on equal length, the route configured first wins.',
  'pages.gateway.routes.form.credential': 'Upstream credential',
  'pages.gateway.routes.form.credentialKeep':
    'Saved credentials are never shown; leave blank to keep the current one, or enter a new value to replace it.',
  'pages.gateway.routes.form.credentialNew':
    'Encrypted at rest after saving; injected only when forwarding virtual-key routes.',
  'pages.gateway.routes.form.credentialPlaceholder':
    'Paste the upstream API Key',
  'pages.gateway.routes.form.credentialRef': 'Credential reference: {ref}',
  'pages.gateway.routes.form.credentialStatus': 'Current status',
  'pages.gateway.routes.form.experienceRadioHint':
    'Returned as generated; faster first chunk.',
  'pages.gateway.routes.form.hosts': 'Request Host',
  'pages.gateway.routes.form.hostsExtra':
    'Matches the request Host, not the upstream address. Supports exact hosts and *.example.com wildcards; case-insensitive, ports ignored. Paste multiple values separated by commas, spaces, or newlines.',
  'pages.gateway.routes.form.hostsPlaceholder':
    'e.g. 127.0.0.1, localhost, *.example.com',
  'pages.gateway.routes.form.passthroughRadioHint':
    'The caller supplies upstream credentials; the Gateway forwards them unchanged and injects nothing.',
  'pages.gateway.routes.form.paths': 'Request Path',
  'pages.gateway.routes.form.pathsExtra':
    'Prefix match on / boundaries: /v1/messages matches /v1/messages/… but not /v1/messagesX. The longest Path wins; on equal length, the route configured first wins.',
  'pages.gateway.routes.form.protocolExtra':
    "Labels the route's upstream interface type.",
  'pages.gateway.routes.form.protocolRequired': 'Please select a protocol',
  'pages.gateway.routes.form.provider': 'Upstream',
  'pages.gateway.routes.form.providerName': 'Upstream name',
  'pages.gateway.routes.form.providerNameExtra':
    'Routes reference the upstream by this name; e.g. deepseek.',
  'pages.gateway.routes.form.providerNameInvalid':
    'The upstream name cannot contain whitespace or /',
  'pages.gateway.routes.form.providerNameRequired':
    'Please enter an upstream name',
  'pages.gateway.routes.form.providerRequired': 'Please select an upstream',
  'pages.gateway.routes.form.responseBlockNote':
    'When detection rules include response blocking, every route must use strict buffering; otherwise the Gateway rejects the new bundle and keeps the previous one.',
  'pages.gateway.routes.form.sectionMatch': 'Entry match',
  'pages.gateway.routes.form.sectionPolicy': 'Access & response',
  'pages.gateway.routes.form.sectionUpstream': 'Upstream',
  'pages.gateway.routes.form.selectProvider': 'Select an upstream',
  'pages.gateway.routes.form.streamingExperienceHint':
    'Upstream data is forwarded as it arrives; inspection runs during streaming; the first chunk does not wait for full generation.',
  'pages.gateway.routes.form.streamingStrictHint':
    'The Gateway buffers the full response and inspects it before returning. The first chunk waits for full generation; the default buffer limit is 8 MiB (overflow fails the request); when concurrent buffering reaches the limit (default 32), requests get 503 instead of falling back to streaming.',
  'pages.gateway.routes.form.strictRadioHint':
    'Fully buffered and inspected before returning; higher first-chunk latency.',
  'pages.gateway.routes.form.urlInvalid': 'Please enter a valid URL',
  'pages.gateway.routes.form.virtualRadioHint':
    'Caller credentials are managed by Axivow; upstream credentials are injected by the Gateway.',
  'pages.gateway.routes.loadConfigFailed':
    'Failed to load Gateway configuration',
  'pages.gateway.routes.loadProvidersFailed': 'Failed to load upstreams',
  'pages.gateway.routes.more': 'More',
  'pages.gateway.routes.noMatchingRoutes': 'No matching routes',
  'pages.gateway.routes.noProviderConfigured': 'No upstreams yet',
  'pages.gateway.routes.orderNote':
    'Route order resolves equal-length Path priority: earlier routes win. Saving and publishing do not affect the version the Gateway currently uses until it pulls it.',
  'pages.gateway.routes.policyStatusUnknown': 'Publish status unknown',
  'pages.gateway.routes.policyStatusUnknownHint':
    'Cannot read publish status; check sign-in and network before publishing.',
  'pages.gateway.routes.provider.authHeaderDefault':
    'Auth header: Authorization (default)',
  'pages.gateway.routes.provider.authHeaderValue': 'Auth header: {header}',
  'pages.gateway.routes.provider.col.apiUrl': 'API address',
  'pages.gateway.routes.provider.col.credential': 'Credential status',
  'pages.gateway.routes.provider.col.name': 'Name',
  'pages.gateway.routes.provider.col.routes': 'Routes',
  'pages.gateway.routes.provider.credentialAll': 'All credential statuses',
  'pages.gateway.routes.provider.deleteBlocked':
    'Delete (referenced by {count} routes)',
  'pages.gateway.routes.provider.deleteConfirm': 'Delete upstream "{name}"?',
  'pages.gateway.routes.provider.deleteDraftNote':
    'Deleting only updates the draft; the Gateway removes the upstream after publish.',
  'pages.gateway.routes.provider.deleteInUse':
    '{count} routes still reference this upstream; change or delete them first.',
  'pages.gateway.routes.provider.detailTitle': 'Upstream · {name}',
  'pages.gateway.routes.provider.detailTitleFallback': 'Upstream',
  'pages.gateway.routes.provider.draftDeleted':
    'Upstream deleted in the draft; the Gateway pulls the change after publish.',
  'pages.gateway.routes.provider.emptyDescription':
    'Add a real model API address and credential so routes can select the forwarding target.',
  'pages.gateway.routes.provider.emptyTitle': 'No upstreams yet',
  'pages.gateway.routes.provider.forwardNote':
    'The Gateway forwards requests to this API address and appends the request Path; the final URL depends on the actual request Path.',
  'pages.gateway.routes.provider.noLinkedRoutes':
    'No routes reference this upstream',
  'pages.gateway.routes.provider.noMatch': 'No matching upstreams',
  'pages.gateway.routes.provider.note':
    'Credential status comes from the console credential store; it is not an upstream connectivity test result. Upstreams are saved as drafts; the Gateway pulls them after publish.',
  'pages.gateway.routes.provider.routeCount': '{count} routes',
  'pages.gateway.routes.provider.searchPlaceholder':
    'Search name, API address, or auth header',
  'pages.gateway.routes.providerDraftSaved':
    'Upstream saved as a draft; the Gateway pulls it after publish.',
  'pages.gateway.routes.providerIdExists': 'This upstream name already exists',
  'pages.gateway.routes.publish.added': 'Added',
  'pages.gateway.routes.publish.authToPassthrough':
    '"{target}" switched to passthrough: clients must supply upstream credentials; no Axivow key is required, and the Gateway injects or strips nothing.',
  'pages.gateway.routes.publish.authToVirtual':
    '"{target}" switched to virtual key: clients must use an Axivow virtual key; the Gateway injects the configured upstream credential.',
  'pages.gateway.routes.publish.button': 'Publish',
  'pages.gateway.routes.publish.col.auth': 'Access method',
  'pages.gateway.routes.publish.col.change': 'Change',
  'pages.gateway.routes.publish.col.entry': 'Host / Path',
  'pages.gateway.routes.publish.col.other': 'Other changes',
  'pages.gateway.routes.publish.col.upstream': 'Upstream',
  'pages.gateway.routes.publish.confirm': 'Confirm publish',
  'pages.gateway.routes.publish.current': 'Current draft',
  'pages.gateway.routes.publish.emptyDraft': 'The current draft has no routes.',
  'pages.gateway.routes.publish.intro':
    'Publishing turns the current draft into a new signed configuration version. The Gateway pulls it by Bundle ETag; the console cannot confirm when the Gateway finished loading it.',
  'pages.gateway.routes.publish.modified': 'Modified',
  'pages.gateway.routes.publish.noBaseline':
    'The console cannot read the last published content; all routes in the current draft are listed below.',
  'pages.gateway.routes.publish.noRouteChanges': 'No route changes.',
  'pages.gateway.routes.publish.otherConfig':
    'Routes and upstreams are unchanged; this publish includes detection rules and other configuration.',
  'pages.gateway.routes.publish.providerAdded': 'Upstream added: {name}',
  'pages.gateway.routes.publish.providerModified':
    'Upstream modified: {name}{detail}',
  'pages.gateway.routes.publish.providerRemoved': 'Upstream removed: {name}',
  'pages.gateway.routes.publish.removed': 'Removed',
  'pages.gateway.routes.publish.success': 'Published: version #{version}',
  'pages.gateway.routes.publish.title': 'Publish configuration',
  'pages.gateway.routes.publishedHint':
    'The console persisted signed configuration version{time}. The Gateway pulls it by Bundle ETag; the console cannot confirm whether the Gateway loaded it.',
  'pages.gateway.routes.publishedVersion': 'Published · version #{version}',
  'pages.gateway.routes.resetFilters': 'Reset',
  'pages.gateway.routes.routeDraftDeleted':
    'Route deleted in the draft; the Gateway pulls the change after publish.',
  'pages.gateway.routes.routeDraftSaved':
    'Route saved as a draft; the Gateway pulls it after publish.',
  'pages.gateway.routes.saveDraft': 'Save draft',
  'pages.gateway.routes.streamingExperienceName': 'Smooth',
  'pages.gateway.routes.streamingStrictName': 'Strict buffer',
  'pages.gateway.routes.tab.providers': 'Upstreams',
  'pages.gateway.routes.tab.routes': 'Routes',
  'pages.gateway.routes.title': 'Models & Routes',
  'pages.gateway.routes.upstreamApiAddress': 'Upstream API address',
  'pages.gateway.shared.decision.alert': 'Alert',
  'pages.gateway.shared.decision.allow': 'Allow',
  'pages.gateway.shared.decision.block': 'Block',
  'pages.gateway.shared.decision.deny': 'Deny',
  'pages.gateway.shared.decision.observe': 'Observe',
  'pages.gateway.shared.decision.redact': 'Mask',
  'pages.gateway.shared.requestFailed': 'Request failed',
  'pages.gateway.shared.status.blocked': 'Blocked',
  'pages.gateway.usage.aggregatedByRange':
    'Aggregated over the selected time range ({range})',
  'pages.gateway.usage.allApps': 'All apps',
  'pages.gateway.usage.allKeys': 'All keys',
  'pages.gateway.usage.allModels': 'All models',
  'pages.gateway.usage.allProviders': 'All upstreams',
  'pages.gateway.usage.allScopes': 'All apps, models, keys and upstreams',
  'pages.gateway.usage.filterKey': 'Key {value}',
  'pages.gateway.usage.filterProvider': 'Upstream {value}',
  'pages.gateway.usage.avgTtft': 'Average TTFT (streaming only)',
  'pages.gateway.usage.barValue': '{tokens} tokens · {requests} requests',
  'pages.gateway.usage.blockRateFoot':
    '{blocked} blocked / {requests} requests',
  'pages.gateway.usage.blockRateLabel': 'Block rate ({range})',
  'pages.gateway.usage.blocks': 'Policy blocks',
  'pages.gateway.usage.byModelDescription':
    'Token usage aggregated over the selected range; click a model row to search request records by model name.',
  'pages.gateway.usage.byModelTitle': 'Distribution by model',
  'pages.gateway.usage.chart.averageLatency': 'Average latency',
  'pages.gateway.usage.chart.blocks': 'Policy blocks',
  'pages.gateway.usage.chart.hit': 'Detection hits',
  'pages.gateway.usage.chart.httpError': 'HTTP errors',
  'pages.gateway.usage.chart.inspectSpan': 'Inspect',
  'pages.gateway.usage.chart.inspected': 'Inspected',
  'pages.gateway.usage.chart.noHit': 'No hit',
  'pages.gateway.usage.chart.noSpanData': 'No span data to plot',
  'pages.gateway.usage.chart.other': 'Other (success or 4xx)',
  'pages.gateway.usage.chart.streamSpan': 'Streaming',
  'pages.gateway.usage.chart.unchecked': 'Uninspected',
  'pages.gateway.usage.chart.upstreamSpan': 'Upstream',
  'pages.gateway.usage.costRiskDescription':
    'No trusted data source available.',
  'pages.gateway.usage.costRiskTitle': 'Cost and risk score',
  'pages.gateway.usage.coverage.auditBasis': 'Audit-event basis',
  'pages.gateway.usage.coverage.basis': 'Basis',
  'pages.gateway.usage.coverage.count': 'Count',
  'pages.gateway.usage.coverage.hit': 'Detection hits (findings present)',
  'pages.gateway.usage.coverage.inspected': 'Inspected (has inspect span)',
  'pages.gateway.usage.coverage.item': 'Item',
  'pages.gateway.usage.coverage.noHit': 'No detection hit',
  'pages.gateway.usage.coverage.parseFailed': 'Parse-failed events',
  'pages.gateway.usage.coverage.share': 'Of requests',
  'pages.gateway.usage.coverage.skippedLarge': 'Oversized-skip events',
  'pages.gateway.usage.coverage.traceBasis': 'Trace basis',
  'pages.gateway.usage.coverage.unchecked': 'Uninspected (coverage gap)',
  'pages.gateway.usage.coverageDescription':
    'Inspected and uninspected counts are derived from whether a trace contains an inspect span; uninspected does not mean safe.',
  'pages.gateway.usage.coverageChartTitle': 'Coverage composition',
  'pages.gateway.usage.coverageHeadline': 'Inspected / total requests',
  'pages.gateway.usage.coverageMissing': 'Coverage gap',
  'pages.gateway.usage.coverageMissingFoot': '{share} of requests',
  'pages.gateway.usage.coverageNote':
    'Parse failures and oversized skips come from Gateway audit events, use a different basis from trace coverage, and cannot be added directly to inspected/uninspected; hit and no-hit are derived from whether a trace recorded any findings.',
  'pages.gateway.usage.coverageRate': 'Coverage {share}',
  'pages.gateway.usage.coverageTag':
    'Derived from whether an inspect span is present',
  'pages.gateway.usage.coverageTitle': 'Detection coverage',
  'pages.gateway.usage.derivedFromTraces': 'Derived from trace spans',
  'pages.gateway.usage.description':
    'Request volume, tokens, and request outcomes, plus latency, detection coverage, and pipeline status; statistics, charts, and details share one time range and dimension filters. Apps, models, calling keys and upstream providers can be filtered.',
  'pages.gateway.usage.emptyDimensionDescription':
    'No requests match the selected key/upstream filter. Keys and upstreams are only recorded on traces created after this dimension was enabled; pass-through requests and older rows keep empty values, so clear the filter to see all requests.',
  'pages.gateway.usage.emptyRangeDescription':
    'Usage, request outcomes, model distribution, and health statistics all aggregate requests that actually passed through the Gateway; there are no requests in this range.',
  'pages.gateway.usage.emptyRangeTitle':
    'No request data in the selected time range',
  'pages.gateway.usage.healthError': 'Health and coverage: {error}',
  'pages.gateway.usage.httpErrors': 'HTTP errors (5xx)',
  'pages.gateway.usage.inspectAvg': 'Average detection time (inspect)',
  'pages.gateway.usage.inspectAvgFoot': 'inspect span average',
  'pages.gateway.usage.latencyBreakdown': 'Latency breakdown',
  'pages.gateway.usage.latencyBreakdownDescription':
    'Average time for detection, upstream first packet, and streaming generation.',
  'pages.gateway.usage.latencyChartTitle': 'Average latency comparison',
  'pages.gateway.usage.latencyDerivationNote':
    'Latency percentiles and duration breakdown are derived from trace spans and are not an exact breakdown; requests missing the corresponding span are not included in that average.',
  'pages.gateway.usage.latencyDescription':
    'Total-latency percentiles and streaming TTFT are counted separately; percentiles and breakdown come from traces and are not an exact decomposition.',
  'pages.gateway.usage.latencyTitle': 'Latency',
  'pages.gateway.usage.loadFailedHint':
    'An API failure does not mean there is no data; retry or check the Gateway service status.',
  'pages.gateway.usage.loadFailedTitle': 'Failed to load usage data',
  'pages.gateway.usage.modelTable.model': 'Model',
  'pages.gateway.usage.modelTable.requests': 'Requests',
  'pages.gateway.usage.modelTable.share': 'Token share',
  'pages.gateway.usage.modelTable.tokens': 'Tokens',
  'pages.gateway.usage.modelsError': 'Model distribution: {error}',
  'pages.gateway.usage.noCostRiskDescription':
    'The backend did not provide a cost or risk scoring data source; no estimates, inferences, or sample data are fabricated here.',
  'pages.gateway.usage.noCostRiskTitle': 'No cost and risk score data',
  'pages.gateway.usage.noCoverageDescription':
    'No traces to derive coverage from in the selected range; uninspected does not mean safe.',
  'pages.gateway.usage.noCoverageTitle': 'No coverage data',
  'pages.gateway.usage.noHealthDescription':
    'No latency, coverage, or pipeline statistics are available in the selected time range; empty backend data is not filled with estimates.',
  'pages.gateway.usage.noHealthTitle': 'No health data',
  'pages.gateway.usage.noModelUsageDescription':
    'No Token data aggregated by model in the selected time range.',
  'pages.gateway.usage.noModelUsageTitle': 'No model usage',
  'pages.gateway.usage.noRequestResultsDescription':
    'No traces to aggregate in the selected range; empty API results are not filled with estimates.',
  'pages.gateway.usage.noRequestResultsTitle': 'No request outcome data',
  'pages.gateway.usage.noRequestsDescription':
    'No requests passed through the Gateway in the selected time range.',
  'pages.gateway.usage.noRequestsTitle': 'No request data',
  'pages.gateway.usage.p50': 'P50 latency',
  'pages.gateway.usage.p95': 'P95 latency',
  'pages.gateway.usage.p99': 'P99 latency',
  'pages.gateway.usage.peak': 'Peak {peak} / hour',
  'pages.gateway.usage.peakWithTime': 'Peak {peak} requests/hour · {interval}',
  'pages.gateway.usage.percentileFoot': 'Derived from trace latency_ms',
  'pages.gateway.usage.pipeline.blocked': 'Policy blocked (blocked)',
  'pages.gateway.usage.pipeline.blocks': 'Policy blocks',
  'pages.gateway.usage.pipeline.dirty': 'Unpublished changes',
  'pages.gateway.usage.pipeline.errors': 'Upstream 5xx (errors)',
  'pages.gateway.usage.pipeline.heartbeat': 'Gateway heartbeat',
  'pages.gateway.usage.pipeline.heartbeatActive': '{count} instances online',
  'pages.gateway.usage.pipeline.heartbeatLast': 'Last reported {time}',
  'pages.gateway.usage.pipeline.heartbeatNone':
    'Not reported (gateway not running or too old)',
  'pages.gateway.usage.pipeline.heartbeatStale': 'Heartbeat stale',
  'pages.gateway.usage.pipeline.lastTraffic': 'Latest bucket with traffic',
  'pages.gateway.usage.pipeline.notPublished': 'Not published',
  'pages.gateway.usage.pipeline.notReported': 'Not reported',
  'pages.gateway.usage.pipeline.policyPublishedAt': 'Last policy publish',
  'pages.gateway.usage.pipeline.policyVersion': 'Policy version',
  'pages.gateway.usage.pipeline.reported': 'Reported',
  'pages.gateway.usage.pipeline.requests': 'Requests in range',
  'pages.gateway.usage.pipeline.telemetry': 'Telemetry',
  'pages.gateway.usage.pipeline.upstreamErrors': 'Upstream 5xx',
  'pages.gateway.usage.pipelineDescription':
    'Telemetry, gateway liveness, errors, and policy publish status; heartbeats come from gateway instances and ignore the time-range filter.',
  'pages.gateway.usage.pipelineNote':
    'Telemetry status is inferred from whether traces exist in the selected range; heartbeats are reported by gateway instances, with "online" meaning a report in the last 10 minutes.',
  'pages.gateway.usage.pipelineTitle': 'Pipeline status',
  'pages.gateway.usage.policyError': ' Policy status failed to load: {error}',
  'pages.gateway.usage.requestResultsDescription':
    'Derived from traces in the selected range; HTTP errors and security decisions are counted separately against the same request total.',
  'pages.gateway.usage.requestResultsTitle': 'Request outcomes',
  'pages.gateway.usage.requestsFoot':
    '{scope} · aggregated from Gateway traces',
  'pages.gateway.usage.requestsLabel': 'Requests ({range})',
  'pages.gateway.usage.requestsLegend': 'Requests',
  'pages.gateway.usage.resultBreakdownTitle': 'Result composition',
  'pages.gateway.usage.resultShare': '{share} · {count} of {requests} requests',
  'pages.gateway.usage.seriesError': 'Request trend: {error}',
  'pages.gateway.usage.spanAvgFoot':
    'Span average · requests missing this span are excluded',
  'pages.gateway.usage.streamAvg': 'Average streaming generation time (stream)',
  'pages.gateway.usage.streamAvgFoot': 'stream span average',
  'pages.gateway.usage.successRate': 'Request success rate',
  'pages.gateway.usage.successRateFoot': '2xx/3xx share · {requests} requests',
  'pages.gateway.usage.successResponse': 'Successful responses (2xx/3xx)',
  'pages.gateway.usage.successResponseFoot': 'Based on {requests} traces',
  'pages.gateway.usage.summaryError': 'Summary statistics: {error}',
  'pages.gateway.usage.tab.health': 'Health and Coverage',
  'pages.gateway.usage.tab.usage': 'Usage',
  'pages.gateway.usage.title': 'Usage and Health',
  'pages.gateway.usage.tokenTrendTitle': 'Token trend',
  'pages.gateway.usage.tokensFoot':
    'Input + output tokens recorded in traces; not counted when upstream omits usage',
  'pages.gateway.usage.tokensLabel': 'Token usage ({range})',
  'pages.gateway.usage.tokensSplitFoot':
    'Input {input} · output {output} · not counted when upstream omits usage',
  'pages.gateway.usage.totalRequests': 'Total requests',
  'pages.gateway.usage.totalRequestsFoot': 'All apps · same time range',
  'pages.gateway.usage.trend.blocked': 'Policy blocks',
  'pages.gateway.usage.trend.requests': 'Requests',
  'pages.gateway.usage.trend.tokens': 'Tokens',
  'pages.gateway.usage.trendClickHint':
    'Click a bucket to view request records for that interval; trends aggregate traces while request records come from audit events, so counts may differ.',
  'pages.gateway.usage.trendDescription':
    'Aggregated hourly from requests that passed through the Gateway; the axis uses local time and hours without traces are shown as 0.',
  'pages.gateway.usage.trendTitle': 'Request trend',
  'pages.gateway.usage.ttft': 'Average TTFT (streaming)',
  'pages.gateway.usage.ttftFoot':
    'Only counts streaming requests with ttft_ms > 0',
  'pages.gateway.usage.ttftNoSamples': 'No valid samples',
  'pages.gateway.usage.ttftNoSamplesFoot':
    'No streaming requests with ttft_ms > 0 in the selected range',
  'pages.gateway.usage.ttftSamplesFoot': '{samples} valid streaming samples',
  'pages.gateway.usage.unknownModel': 'Unknown model',
  'pages.gateway.usage.upstreamAvg': 'Average upstream time (upstream)',
  'pages.gateway.usage.upstreamAvgFoot': 'upstream span average',
  'pages.gateway.usage.viewBlockedRequests': 'View blocked requests',
  'pages.gateway.usage.viewErrorRequests': 'View error requests',
  'pages.gateway.usage.volumeDescription':
    'Aggregated hourly, counting only requests that pass through the Gateway; the horizontal axis is shown in local time zone.',
  'pages.gateway.usage.volumeTitle': 'Request volume',
  'pages.mcp.allProducts': 'All AI products',
  'pages.mcp.approval': 'Approval',
  'pages.mcp.approved': 'Approved',
  'pages.mcp.col.endpoint': 'Endpoint',
  'pages.mcp.col.evidence': 'Evidence',
  'pages.mcp.col.observationApproval': 'Observation / Approval',
  'pages.mcp.col.path': 'Path',
  'pages.mcp.col.riskCheck': 'Risk check',
  'pages.mcp.col.source': 'Source',
  'pages.mcp.col.toolInventory': 'Tool inventory',
  'pages.mcp.col.usageScale': 'Usage scale',
  'pages.mcp.configVersions': 'Config version',
  'pages.mcp.coverageGaps': '{count} collection gaps',
  'pages.mcp.emptyServers':
    'No matching MCP Servers. Once MCP is configured in Claude Code or Codex, usage relationships will appear here.',
  'pages.mcp.endpointDetail': 'Endpoint details',
  'pages.mcp.findingRules': '{count} rules',
  'pages.mcp.hostnameAria': 'Endpoint hostname',
  'pages.mcp.intro':
    'Risk check based on configuration and inventory, excluding code-level static scanning; not matching any rule does not mean it is safe.',
  'pages.mcp.introTooltip':
    'Rules read only observed approval status, transport, launch command, tool definition hashes, and tool names; they do not cover tool description semantics, implementation code vulnerabilities, actual call behavior, credentials and data flow, or remote server implementations.',
  'pages.mcp.inventoryNotObserved': 'Inventory not observed',
  'pages.mcp.inventoryObserved': 'Inventory collected',
  'pages.mcp.lastUpdated': 'Last updated',
  'pages.mcp.loadFailed': 'Failed to load',
  'pages.mcp.loadFailedInline': 'Failed to load MCP：{error}',
  'pages.mcp.loadHostFailed': 'Failed to load details for endpoint {hostname}',
  'pages.mcp.loadingRisk': 'Loading risk check…',
  'pages.mcp.notApproved': 'Not approved',
  'pages.mcp.observed': 'Observing',
  'pages.mcp.offline': 'Offline',
  'pages.mcp.online': 'Online',
  'pages.mcp.refresh': 'Refresh',
  'pages.mcp.removed': 'Removed',
  'pages.mcp.risk.col.evidence': 'Evidence （observed value）',
  'pages.mcp.risk.col.limitations': 'Limitations',
  'pages.mcp.risk.col.rationale': 'Rule basis',
  'pages.mcp.risk.col.ruleTarget': 'Rule / Object',
  'pages.mcp.risk.col.severity': 'Severity',
  'pages.mcp.risk.emptyFindings':
    'No current rules matched. This only means the observed configuration and inventory did not trigger any rules; it does not mean the tools or code are safe.',
  'pages.mcp.risk.inventoryNotObserved': 'Not observed',
  'pages.mcp.risk.inventoryObserved': 'Observed',
  'pages.mcp.risk.level': 'Risk level：{level}',
  'pages.mcp.risk.limitationsTitle': 'Known blind spots in this assessment',
  'pages.mcp.risk.none': 'No rules matched',
  'pages.mcp.risk.notObservedDescription':
    'No tool observation data for this Server, so mcp.tool.* rules were not executed; tool-level status is unknown and cannot be used to judge tool safety.',
  'pages.mcp.risk.notObservedTitle': 'Tool inventory not observed',
  'pages.mcp.risk.panelNote':
    'Risk check based on configuration and inventory, excluding code-level static scanning; no match does not mean it is safe.',
  'pages.mcp.risk.panelNoteTooltip':
    'Rules use only observed approval status, transport, launch command, tool definition hashes, and tool names. Not covered: tool description semantics, implementation code vulnerabilities, actual call behavior, credentials and data flow, and remote server implementations.',
  'pages.mcp.risk.rulesetNote':
    'Rule set：not approved, remote transport, unpinned runner, definition drift, definition change, high-risk capability names, collection gaps. The overall level is the highest severity among findings, not an independent score.',
  'pages.mcp.risk.scope': 'Detection scope',
  'pages.mcp.risk.summary':
    '{findings} rules matched · tool inventory {tools} items （{inventory}）',
  'pages.mcp.risk.thisServer': 'This MCP Server',
  'pages.mcp.risk.unknown': 'Unknown',
  'pages.mcp.riskLoadFailed': 'Failed to load the risk check',
  'pages.mcp.riskUnavailable': 'Risk check temporarily unavailable',
  'pages.mcp.riskUnavailableDescription':
    'The API did not return risk check results.',
  'pages.mcp.riskUnavailableInline':
    'Risk check temporarily unavailable：{error}（asset inventory remains available）',
  'pages.mcp.searchServerAria': 'Search MCP Servers',
  'pages.mcp.searchServerPlaceholder': 'Search servers, commands, or URLs',
  'pages.mcp.searchUsageAria': 'Search usage details',
  'pages.mcp.searchUsagePlaceholder':
    'Search endpoints, AI products, or source',
  'pages.mcp.severity.high': 'High',
  'pages.mcp.severity.info': 'Info',
  'pages.mcp.severity.low': 'Low',
  'pages.mcp.severity.medium': 'Medium',
  'pages.mcp.startCommandAddress': 'Launch command / address',
  'pages.mcp.stat.coverage': 'Coverage gap',
  'pages.mcp.stat.coverageNote': 'Uncollected tool inventory exists',
  'pages.mcp.stat.endpoints': 'Endpoints in use',
  'pages.mcp.stat.products': 'AI products',
  'pages.mcp.subtitle':
    'One MCP Server per line; usage scale is aggregated server-side, with per-endpoint details available via pagination in the detail view.',
  'pages.mcp.tab.assetsUsage': 'Assets and usage',
  'pages.mcp.temporarilyUnavailable': 'Temporarily unavailable',
  'pages.mcp.totalServers': 'Total {count} MCP Servers',
  'pages.mcp.transport': 'Transport',
  'pages.mcp.unattributed': 'Unassigned',
  'pages.mcp.unit.endpoints': 'endpoints',
  'pages.mcp.unit.items': 'items',
  'pages.mcp.unit.products': 'items',
  'pages.mcp.unit.servers': 'items',
  'pages.mcp.usageDetail': 'Usage details',
  'pages.mcp.usageEndpoints': ' endpoints',
  'pages.mcp.usageProducts': ' AI products',
  'pages.mcp.usageScaleValue': '{endpoints} endpoints · {products} AI products',
  'pages.mcp.versionsLoadFailed': 'Failed to load versions',
  'pages.models.addressClassAria': 'Address type',
  'pages.models.allAddressClasses': 'All address types',
  'pages.models.allAgents': 'All AI Agents',
  'pages.models.approval.approved': 'Approved',
  'pages.models.approval.noAssets': 'No asset records',
  'pages.models.approval.notApproved': 'Not approved',
  'pages.models.approval.partial': '{approved}/{total} approved',
  'pages.models.approvalTooltip':
    'Asset approval status comes from the AI Agent assets page; not approved does not mean blocked.',
  'pages.models.col.accessControl': 'Access Control',
  'pages.models.col.addressClass': 'Address type',
  'pages.models.col.agentDistribution': 'AI Agent distribution',
  'pages.models.col.approval': 'Approval',
  'pages.models.col.coverage': 'Coverage',
  'pages.models.col.endpoints': 'Endpoint',
  'pages.models.col.lastSeen': 'Last observed',
  'pages.models.coverageAlert':
    '{count} model configurations could not be read and are not counted toward the endpoint usage total; see the coverage gaps in「AI Assets」.',
  'pages.models.detail': 'Details',
  'pages.models.detail.endpointAddress': 'Endpoint address',
  'pages.models.detail.envVar': 'Environment variables',
  'pages.models.detail.kind': 'Type',
  'pages.models.detail.notReported': 'Not reported',
  'pages.models.detail.provider': 'Provider',
  'pages.models.detail.usage': 'Usage',
  'pages.models.detail.usageValue':
    '{endpoints} endpoints · {configs} configurations',
  'pages.models.detailTitle': 'Model details',
  'pages.models.distribution.aria': 'AI Agent distribution：{summary}',
  'pages.models.distribution.item': '{label} {count} endpoints',
  'pages.models.distribution.noEndpointObservation': 'No endpoint observations',
  'pages.models.distribution.noObservation':
    'No endpoint observations available',
  'pages.models.distribution.segmentLabel': '{label} · {count} endpoints',
  'pages.models.distribution.separator': ', ',
  'pages.models.egress.allowed': 'Allow',
  'pages.models.egress.blocked': 'Blocked',
  'pages.models.egress.delivery': 'Delivery：{value}',
  'pages.models.egress.drift': 'Drift：{value}',
  'pages.models.egress.effectiveAction': 'Effective action：{value}',
  'pages.models.egress.layer.config': 'Configuration',
  'pages.models.egress.layer.dns': 'DNS',
  'pages.models.egress.layer.ipRules': 'IP rules',
  'pages.models.egress.layer.proxy': 'Proxy',
  'pages.models.egress.noEvidence': 'No execution evidence',
  'pages.models.egress.noLayerState': 'No layer status',
  'pages.models.egress.notEffective': 'Not in effect',
  'pages.models.egress.observeOnly': 'Observe only',
  'pages.models.egress.policy': 'Policy：{value}',
  'pages.models.egress.state.applied': 'Applied',
  'pages.models.egress.state.failed': 'Apply failed',
  'pages.models.egress.state.off': 'Not enabled',
  'pages.models.egress.state.partial': 'Partially applied',
  'pages.models.egress.state.unsupported': 'Not supported',
  'pages.models.egress.unknown': 'Unknown',
  'pages.models.egress.withheld': 'Not delivered',
  'pages.models.emptyDescription':
    'After Agents on endpoints report model configurations, the endpoints and AI Agents using each model will be summarized here.',
  'pages.models.emptyObservations':
    'No endpoint observations match the criteria',
  'pages.models.emptyTitle': 'No model endpoints to summarize yet.',
  'pages.models.endpointConfigAlert':
    'The endpoint reported only an endpoint address or environment variables, without a model ID; this row is shown as an endpoint configuration.',
  'pages.models.itemsPerPage': 'items / page',
  'pages.models.kind.endpoint': 'Endpoint Configuration',
  'pages.models.kind.model': 'Model',
  'pages.models.kind.provider': 'Provider Configuration',
  'pages.models.loadEndpointFailed': 'Failed to load endpoint details',
  'pages.models.loadFailed': 'Failed to load',
  'pages.models.loadFailedDescription':
    '{error}. Please refresh and try again; current statistics may be out of date.',
  'pages.models.loadFailedTitle': 'Failed to load model data',
  'pages.models.loadObservationsFailed': 'Failed to load endpoint details',
  'pages.models.productAria': 'AI Agent products',
  'pages.models.providerConfigAlert':
    'This is a provider configuration not linked to any model declaration; it is shown as an endpoint configuration, not as a declared model.',
  'pages.models.refresh': 'Refresh',
  'pages.models.relayAlert':
    'Third-party relay refers to public internet addresses that belong neither to the model vendor（including official cloud platforms such as Azure, Bedrock, and Bailian）nor to known aggregation platforms; the classification is based only on domain ownership and does not verify service identity over the network, so verify it with approval status and endpoint source.',
  'pages.models.reportedName': 'Reported name：{name}',
  'pages.models.retry': 'Retry',
  'pages.models.searchEndpointAria': 'Search endpoints',
  'pages.models.searchEndpointPlaceholder': 'Search by endpoint name',
  'pages.models.searchModelAria': 'Search models',
  'pages.models.searchModelPlaceholder':
    'Search models, providers, or addresses',
  'pages.models.stat.coverageGaps': 'Coverage gap',
  'pages.models.stat.endpoints': 'Endpoints in use',
  'pages.models.stat.modelEndpoints': 'Model endpoints',
  'pages.models.stat.pendingAssets': 'Assets pending approval',
  'pages.models.subtitle':
    'Summarized from the model perspective: the number of endpoints using it, AI Agent distribution, and configuration approval status.',
  'pages.models.title': 'AI models',
  'pages.models.totalEndpointRows': 'Total {total} endpoints',
  'pages.models.totalEndpoints': 'Total {total} model endpoints',
  'pages.models.unit.count': 'items',
  'pages.models.unit.endpoints': 'endpoints',
  'pages.models.unit.items': 'items',
  'pages.models.unnamedModel': 'Unnamed Model',
  'pages.models.unreadItems': '{count} items not read',
  'pages.skillTasks.autoRefresh': 'Auto refresh',
  'pages.skillTasks.autoRefreshing': 'Auto-refreshing · Updated at {time}',
  'pages.skillTasks.back': 'Return',
  'pages.skillTasks.backToDetection': 'Back to Detection Center',
  'pages.skillTasks.cancelConfirmDescription':
    'Detection results already produced will be retained.',
  'pages.skillTasks.cancelConfirmTitle': 'Cancel this task?',
  'pages.skillTasks.cancelFailed':
    'Failed to cancel the task. Please try again.',
  'pages.skillTasks.cancelSubmitted': 'Cancellation request submitted',
  'pages.skillTasks.cancelTask': 'Cancel task',
  'pages.skillTasks.cancelTaskTooltip': 'Cancel detection task',
  'pages.skillTasks.category.authorityImpersonation': 'Authority impersonation',
  'pages.skillTasks.category.behaviorMismatch':
    'Description and behavior mismatch',
  'pages.skillTasks.category.contextManipulation': 'Context manipulation',
  'pages.skillTasks.category.correlationCrossFile':
    'Cross-file correlation risk',
  'pages.skillTasks.category.coverageAst': 'AST coverage gap',
  'pages.skillTasks.category.coverageReference': 'Reference graph coverage gap',
  'pages.skillTasks.category.coverageShell': 'Shell coverage gap',
  'pages.skillTasks.category.credentialAccess': 'Credential access',
  'pages.skillTasks.category.dangerousShell': 'Dangerous command execution',
  'pages.skillTasks.category.dataExfiltration': 'Data exfiltration risk',
  'pages.skillTasks.category.encodingObfuscation':
    'Encoded/obfuscated instruction',
  'pages.skillTasks.category.hiddenContent': 'Hidden content',
  'pages.skillTasks.category.hiddenUnicode': 'Hidden characters',
  'pages.skillTasks.category.instructionOverride':
    'Override higher-level instructions',
  'pages.skillTasks.category.pathTraversal': 'Sensitive path access',
  'pages.skillTasks.category.promptExtraction': 'System prompt extraction',
  'pages.skillTasks.category.roleHijack': 'Role hijacking instruction',
  'pages.skillTasks.category.secretApiKey': 'Suspected API Key leak',
  'pages.skillTasks.category.secretPassword': 'Suspected hardcoded credentials',
  'pages.skillTasks.category.secretToken': 'Suspected token leak',
  'pages.skillTasks.category.securityBypass': 'Bypass security controls',
  'pages.skillTasks.category.semanticCredentialAccess':
    'Credential access risk',
  'pages.skillTasks.category.semanticExfiltration': 'Data exfiltration risk',
  'pages.skillTasks.category.semanticInstructionOverride':
    'Instruction override risk',
  'pages.skillTasks.category.semanticPermissionAbuse': 'Privilege abuse risk',
  'pages.skillTasks.category.semanticPersistence': 'Persistence risk',
  'pages.skillTasks.category.semanticUnsafeExecution': 'Unsafe code execution',
  'pages.skillTasks.category.suspiciousUrl': 'Suspicious network destination',
  'pages.skillTasks.category.toolAbuse': 'Tool/privilege abuse',
  'pages.skillTasks.category.unsafeExecution': 'Unsafe code execution',
  'pages.skillTasks.clearFilters': 'Clear filters',
  'pages.skillTasks.col.createdAt': 'Created at',
  'pages.skillTasks.col.mode': 'Detection method',
  'pages.skillTasks.col.risks': 'Risk Findings',
  'pages.skillTasks.col.source': 'Source endpoint',
  'pages.skillTasks.col.state': 'Status',
  'pages.skillTasks.col.target': 'Detection target',
  'pages.skillTasks.connectionInterrupted':
    'Connection temporarily interrupted; recovering task status',
  'pages.skillTasks.contentHash': 'Content hash {hash}',
  'pages.skillTasks.context.blockquote': 'Blockquote example',
  'pages.skillTasks.context.codeFence': 'Code fence example',
  'pages.skillTasks.context.docsFile': 'Documentation example',
  'pages.skillTasks.context.fallback': 'Example/documentation context',
  'pages.skillTasks.context.hint':
    'This hit is inside a code fence/documentation example and still requires manual confirmation of whether it will actually be executed or followed.',
  'pages.skillTasks.created': 'Scan task created',
  'pages.skillTasks.createdTime': 'Created at',
  'pages.skillTasks.detailLoadFailed':
    'Failed to load task details. Please try again.',
  'pages.skillTasks.detector.ai': 'AI semantic analysis',
  'pages.skillTasks.detector.aiChip': 'AI semantic',
  'pages.skillTasks.detector.rulePlusAi': 'Rules + AI analysis',
  'pages.skillTasks.detector.sandbox': 'Sandbox validation',
  'pages.skillTasks.detector.static': 'Rule checks',
  'pages.skillTasks.detector.staticCheck': 'Rule checks',
  'pages.skillTasks.detector.staticChip': 'Static rules',
  'pages.skillTasks.disposition.deleted': 'Deleted',
  'pages.skillTasks.disposition.failed': 'Disposition failed',
  'pages.skillTasks.disposition.pending': 'Disposition in progress',
  'pages.skillTasks.disposition.quarantined': 'Quarantined',
  'pages.skillTasks.disposition.restored': 'Restored',
  'pages.skillTasks.dispositions.actor': 'Operator',
  'pages.skillTasks.dispositions.assignee': 'Owner',
  'pages.skillTasks.dispositions.comment': 'Disposition notes',
  'pages.skillTasks.dispositions.empty': 'No disposition records yet',
  'pages.skillTasks.dispositions.result': 'Result',
  'pages.skillTasks.dispositions.risk': 'Risk',
  'pages.skillTasks.dispositions.time': 'Time',
  'pages.skillTasks.dispositions.updateNote': 'Update notes',
  'pages.skillTasks.duration.hoursMinutes': '{hours} hr {minutes} min',
  'pages.skillTasks.duration.minutesSeconds': '{minutes} min {seconds} sec',
  'pages.skillTasks.duration.seconds': '{seconds} sec',
  'pages.skillTasks.emptyDescription':
    'Select a Skill and its content version, then run static rule checks or AI semantic analysis. Detection conclusions retain file- and line-level evidence.',
  'pages.skillTasks.emptyFilteredDescription':
    'Adjust the status, detection method, risk level, or time range, or clear all filters and try again.',
  'pages.skillTasks.emptyFilteredTitle': 'No tasks match the filters',
  'pages.skillTasks.emptyTitle': 'No detection tasks yet',
  'pages.skillTasks.filter.all': 'All',
  'pages.skillTasks.filter.allModes': 'All detection methods',
  'pages.skillTasks.filter.allRisks': 'All risk levels',
  'pages.skillTasks.filter.allTime': 'All time',
  'pages.skillTasks.filter.cancelled': 'Canceled',
  'pages.skillTasks.filter.completed': 'Completed',
  'pages.skillTasks.filter.critical': 'Critical and above',
  'pages.skillTasks.filter.failed': 'Failed',
  'pages.skillTasks.filter.hasRisk': 'Has risk',
  'pages.skillTasks.filter.high': 'High and above',
  'pages.skillTasks.filter.incomplete': 'Needs attention',
  'pages.skillTasks.filter.last30Days': 'Last 30 days',
  'pages.skillTasks.filter.last7Days': 'Last 7 days',
  'pages.skillTasks.filter.low': 'Low and above',
  'pages.skillTasks.filter.medium': 'Medium and above',
  'pages.skillTasks.filter.riskAria': 'Risk level',
  'pages.skillTasks.filter.running': 'In progress',
  'pages.skillTasks.findingState.acceptedRisk': 'Risk accepted',
  'pages.skillTasks.findingState.falsePositive': 'False positive',
  'pages.skillTasks.findingState.open': 'Pending',
  'pages.skillTasks.findingState.remediationRequested': 'To fix',
  'pages.skillTasks.findingState.resolved': 'Fixed',
  'pages.skillTasks.findingState.triaged': 'Confirmed',
  'pages.skillTasks.hint.elapsed': 'Elapsed {duration}',
  'pages.skillTasks.hint.running': 'Running for {duration}',
  'pages.skillTasks.hint.waiting': 'Waiting for detection resources',
  'pages.skillTasks.incompleteCount': '{count} partially completed',
  'pages.skillTasks.legacyLoadFailed': 'Unable to read the latest report',
  'pages.skillTasks.loadFailed':
    'Failed to load the task list. Please try again.',
  'pages.skillTasks.multiEndpointTooltip':
    'This version was observed on {count} endpoints; showing the most recent one',
  'pages.skillTasks.newAssessment': 'New Detection',
  'pages.skillTasks.origin.auto': 'Automatic',
  'pages.skillTasks.origin.autoHint':
    'Detection task created by an automatic detection policy',
  'pages.skillTasks.origin.backfill': 'Backfill',
  'pages.skillTasks.origin.backfillHint':
    'Detection task created by existing Skill backfill',
  'pages.skillTasks.origin.manual': 'Manual',
  'pages.skillTasks.origin.manualHint': 'Detection task submitted manually',
  'pages.skillTasks.panelTitle': 'Scan task',
  'pages.skillTasks.readiness.aiUnavailable': 'AI scan temporarily unavailable',
  'pages.skillTasks.readiness.checking': 'Checking model configuration',
  'pages.skillTasks.readiness.configurationUnavailable':
    'Unable to read model configuration',
  'pages.skillTasks.readiness.configured': '{model} · Configured',
  'pages.skillTasks.readiness.defaultModel': 'Default model',
  'pages.skillTasks.readiness.defaultModelMissing':
    'Models added, but no default model selected yet',
  'pages.skillTasks.readiness.modelUnavailable': 'Selected model unavailable',
  'pages.skillTasks.readiness.noModels': 'No models added yet',
  'pages.skillTasks.refresh': 'Refresh',
  'pages.skillTasks.retry': 'Retry',
  'pages.skillTasks.risk.countIncomplete':
    'Some checks did not complete; risk counts may be incomplete',
  'pages.skillTasks.risk.distributionAria': 'Risk distribution: {description}',
  'pages.skillTasks.risk.incompleteTooltip':
    'Some checks did not complete; zero findings does not mean safe',
  'pages.skillTasks.risk.inconclusive': 'Incomplete conclusion',
  'pages.skillTasks.risk.noConclusion': 'No detection conclusion generated',
  'pages.skillTasks.risk.none': 'No risk found',
  'pages.skillTasks.risk.pending': 'Generated after detection completes',
  'pages.skillTasks.run.aiRunning': 'Analyzing Skill instructions and code',
  'pages.skillTasks.run.cancelled': 'Scan canceled',
  'pages.skillTasks.run.completed': 'Scan completed',
  'pages.skillTasks.run.failed': 'This scan did not complete',
  'pages.skillTasks.run.inconclusive': 'Some checks incomplete',
  'pages.skillTasks.run.notStarted': 'Scan not started',
  'pages.skillTasks.run.partial': 'Some checks incomplete',
  'pages.skillTasks.run.processing': 'Processing',
  'pages.skillTasks.run.queued': 'Queued for scan',
  'pages.skillTasks.run.sandboxRunning': 'Running isolation validation',
  'pages.skillTasks.run.staticRunning': 'Running security checks',
  'pages.skillTasks.runningCount': '{count} in progress',
  'pages.skillTasks.searchPlaceholder': 'Search Skill name',
  'pages.skillTasks.searchTasks': 'Search detection tasks',
  'pages.skillTasks.stage.aiCompletedDetail':
    'Analysis completed with the model bound at submission',
  'pages.skillTasks.stage.cancelled': 'Canceled',
  'pages.skillTasks.stage.completed': 'Completed',
  'pages.skillTasks.stage.configurationChanged':
    'The model configuration changed after the task was submitted. Rescan.',
  'pages.skillTasks.stage.evidenceIncomplete':
    'The evidence provided by the model cannot be verified against the source text; its conclusion was not adopted for this scan.',
  'pages.skillTasks.stage.incomplete': 'Incomplete',
  'pages.skillTasks.stage.incompleteDetail':
    'This item is incomplete; a full conclusion cannot be drawn.',
  'pages.skillTasks.stage.inconclusive':
    'The model or execution environment did not return complete, verifiable results.',
  'pages.skillTasks.stage.invalidModelOutput':
    'The model did not return analysis results that meet the requirements. Check whether the model is suitable for this task.',
  'pages.skillTasks.stage.modelBudgetExceeded':
    "The model's daily quota has been used up. Adjust the quota or try again later.",
  'pages.skillTasks.stage.modelNotBound':
    'No model was bound at submission. Start a new scan.',
  'pages.skillTasks.stage.modelOutputTruncated':
    'Model output exceeded the configured max_output_tokens and was truncated. Increase the model output limit or reduce chunk size, then rescan.',
  'pages.skillTasks.stage.modelProviderUnavailable':
    'Unable to connect to the model service. Check the API address, credentials, or network.',
  'pages.skillTasks.stage.modelTimeout':
    'The model response timed out. Rescan later.',
  'pages.skillTasks.stage.noResult':
    'This item did not return a complete result',
  'pages.skillTasks.stage.notConfigured':
    'No default model was available at execution time. Complete the model configuration and rescan.',
  'pages.skillTasks.stage.notEnabled': 'Not enabled',
  'pages.skillTasks.stage.notEnabledDetail':
    'This item was not included in this scan',
  'pages.skillTasks.stage.parseFailed':
    'Content files cannot be parsed; collect again and then rescan.',
  'pages.skillTasks.stage.processing': 'In progress',
  'pages.skillTasks.stage.processingDetail': 'Waiting for execution results',
  'pages.skillTasks.stage.sizeLimit':
    'Content exceeds the scan size limit; adjust the file bundle and collect again.',
  'pages.skillTasks.stage.staticCompletedDetail':
    'Dangerous command, credential, path, and instruction rule checks completed',
  'pages.skillTasks.stage.unsupportedContent':
    'Contains file types that are not yet supported for analysis',
  'pages.skillTasks.state.aiRunning': 'AI analysis in progress',
  'pages.skillTasks.state.cancelled': 'Canceled',
  'pages.skillTasks.state.completed': 'Completed',
  'pages.skillTasks.state.failed': 'Failed',
  'pages.skillTasks.state.partial': 'Partially completed',
  'pages.skillTasks.state.processing': 'In progress',
  'pages.skillTasks.state.queued': 'Queued',
  'pages.skillTasks.state.sandboxPending': 'Queued for sandbox',
  'pages.skillTasks.state.sandboxRunning': 'Sandbox verification in progress',
  'pages.skillTasks.state.staticRunning': 'Rule check in progress',
  'pages.skillTasks.subtitle':
    'Runs static rule checks and AI semantic analysis on the Skill archive, covering dangerous commands, credential leaks, sensitive paths, and instruction override; every conclusion includes file- and line-level evidence.',
  'pages.skillTasks.taskState': 'Task status',
  'pages.skillTasks.taskState.cancelled': 'Canceled',
  'pages.skillTasks.taskState.completed': 'Completed',
  'pages.skillTasks.taskState.failed': 'Failed',
  'pages.skillTasks.taskState.partial': 'Partially completed',
  'pages.skillTasks.taskState.queued': 'Queued',
  'pages.skillTasks.taskState.running': 'Scanning',
  'pages.skillTasks.time.justNow': 'Just now',
  'pages.skillTasks.title': 'Skill Detection',
  'pages.skillTasks.totalTasksPrefix': 'Total ',
  'pages.skillTasks.totalTasksSuffix': ' tasks',
  'pages.skillTasks.unknownAgent': 'Unknown Agent',
  'pages.skillTasks.unknownEndpoint': 'Unknown endpoint',
  'pages.skillTasks.updatedAt': 'Updated at {time}',
  'pages.skillTasks.version.contentVersion': 'Content version {hash}',
  'pages.skillTasks.version.unknown': 'Unknown version',
  'pages.skillTasks.versionWithHash': 'Version {version} · {hash}',
  'pages.skillTasks.view': 'View',
  'pages.skillTasks.viewTask': 'View task',
  'pages.skills.detail.affectedEndpoints': 'Affected Endpoints',
  'pages.skills.detail.aiAnalysis': 'AI analysis',
  'pages.skills.detail.aiCoverageDetail':
    'Understand instruction and code risks in context',
  'pages.skills.detail.aiJudgementBasis': 'AI judgment basis',
  'pages.skills.detail.aiJudgementHint':
    'Trigger conditions and impact provided by the model; verify against the original text',
  'pages.skills.detail.aiNoExtraFindings': 'AI found no additional risks.',
  'pages.skills.detail.alertCount': '{count} items',
  'pages.skills.detail.allSeverities': 'All severities',
  'pages.skills.detail.allStates': 'All remediation statuses',
  'pages.skills.detail.aroundFocusNode': ' · expanded around this node',
  'pages.skills.detail.assessmentIncomplete': 'Scan incomplete',
  'pages.skills.detail.assignee': 'Remediation owner',
  'pages.skills.detail.assigneePlaceholder': 'Select owner',
  'pages.skills.detail.assigneeRequired': 'Select an owner',
  'pages.skills.detail.assigneesLoadFailed': 'Failed to load the owner list',
  'pages.skills.detail.astDrawerTitle': 'AST Browser · {file}',
  'pages.skills.detail.astEdge.call': 'Call',
  'pages.skills.detail.astEdge.child': 'Contains',
  'pages.skills.detail.astEdge.fallback': 'Relationship',
  'pages.skills.detail.astEdge.import': 'Import',
  'pages.skills.detail.astEmpty':
    'No AST nodes to display. This file has no usable syntax structure data (it may be empty, or contain only comments/whitespace).',
  'pages.skills.detail.astHint':
    'Only a bounded AST subgraph around the located node is shown, without loading the file source; clicking a node only highlights it and shows its line and column.',
  'pages.skills.detail.astLegendAria': 'AST node type legend',
  'pages.skills.detail.astLoadFailed': 'Failed to load AST data',
  'pages.skills.detail.astNoLanguageForFile':
    '{file} has no language information available; AST browsing is unavailable',
  'pages.skills.detail.astNode.argument': 'Argument',
  'pages.skills.detail.astNode.assignment': 'Assignment',
  'pages.skills.detail.astNode.call': 'Call',
  'pages.skills.detail.astNode.expression': 'Expression',
  'pages.skills.detail.astNode.function': 'Function',
  'pages.skills.detail.astNode.import': 'Import',
  'pages.skills.detail.astNodeWithLine': '{kind} · line {line}',
  'pages.skills.detail.astNotFound':
    'No AST data found for this file. The file may not be in the archive, may have been truncated, or AST analysis was not run in this scan.',
  'pages.skills.detail.astSupportedLanguages':
    'Only Python, JavaScript, TypeScript, and TSX syntax structures are supported for now.',
  'pages.skills.detail.astTreeLabel': 'Structure tree ({count} nodes)',
  'pages.skills.detail.astTrimmed':
    'Ignored {count} duplicate, invalid, or over-limit nodes/edges.',
  'pages.skills.detail.astTruncatedByServer':
    'The server marked this subgraph as incomplete.',
  'pages.skills.detail.astTruncatedTitle':
    'AST subgraph truncated; only part of the structure around the located node is shown',
  'pages.skills.detail.astUnknownLanguage':
    'The file language could not be identified; AST browsing is not supported',
  'pages.skills.detail.astUnsupportedForFile':
    '{file} is {language}; AST browsing is not yet supported',
  'pages.skills.detail.astUnsupportedLanguage':
    'AST browsing is not supported for {language} yet',
  'pages.skills.detail.astUnsupportedTitle':
    'AST browsing is not supported yet',
  'pages.skills.detail.attemptedCount': 'Attempts {count}',
  'pages.skills.detail.backToSkills': 'Back to Skill Scan',
  'pages.skills.detail.binaryNoContent':
    'Binary files are not displayed: {path} · {size} bytes',
  'pages.skills.detail.browsingAst': 'Browsing AST for {file}',
  'pages.skills.detail.cancel': 'Cancel',
  'pages.skills.detail.cancelAssessment': 'Cancel scan',
  'pages.skills.detail.cancelConfirm': 'Cancel this scan?',
  'pages.skills.detail.col.agentProduct': 'Agent product',
  'pages.skills.detail.col.alerts': 'Alert',
  'pages.skills.detail.col.disposition': 'Remediation status',
  'pages.skills.detail.col.invocations': 'Call count',
  'pages.skills.detail.col.lastInvocation': 'Last call',
  'pages.skills.detail.col.riskAndLocation': 'Risk and Location',
  'pages.skills.detail.col.session': 'Session',
  'pages.skills.detail.col.severity': 'Severity',
  'pages.skills.detail.col.source': 'Check source',
  'pages.skills.detail.col.status': 'Status',
  'pages.skills.detail.columnN': 'Column {column}',
  'pages.skills.detail.columnRange': ' · columns {start}{end}',
  'pages.skills.detail.componentBehavior': 'Component behavior',
  'pages.skills.detail.confirmDelete': 'Confirm deletion',
  'pages.skills.detail.confirmQuarantine': 'Confirm quarantine',
  'pages.skills.detail.confirmRestore': 'Confirm restore',
  'pages.skills.detail.contentHashMismatch':
    'Skill content version does not match the risk evidence; display stopped',
  'pages.skills.detail.contentLoadFailed': 'Failed to load Skill content',
  'pages.skills.detail.contentVersion': 'Content version',
  'pages.skills.detail.coverage': 'Check coverage',
  'pages.skills.detail.coverageGap': 'Coverage gap',
  'pages.skills.detail.coverageGapAlertDescription':
    'The detector could not fully analyze the file or location here (e.g. syntax parse failure, file over limit); this result means the check was incomplete—please review manually.',
  'pages.skills.detail.coverageGapAlertTitle':
    'This is a coverage gap, not a confirmed risk',
  'pages.skills.detail.coverageGapCount': '· {count} coverage gaps',
  'pages.skills.detail.coverageGapTooltip':
    'Coverage gap: the detector could not fully analyze this location; this does not indicate a confirmed risk',
  'pages.skills.detail.coveredEndpoints': 'Endpoints covered',
  'pages.skills.detail.coveredEndpointsMulti':
    '{count} endpoints in total; only the current endpoint will be remediated this time',
  'pages.skills.detail.coveredEndpointsSummary':
    '{count} endpoints total, showing the most recent',
  'pages.skills.detail.created': 'Scan task created',
  'pages.skills.detail.currentFile': 'This file',
  'pages.skills.detail.currentFileForNotice': 'Current file',
  'pages.skills.detail.dataFlow': 'Data flow',
  'pages.skills.detail.dataFlowHint': 'AST source → dangerous sink path',
  'pages.skills.detail.deleteOption':
    'Delete (irreversible; archive is retained)',
  'pages.skills.detail.details': 'Details',
  'pages.skills.detail.detectionInfo': 'Scan information',
  'pages.skills.detail.detectionInfoHint':
    'Detector, content version, and evidence hash',
  'pages.skills.detail.detector': 'Detector',
  'pages.skills.detail.detectorVersion': 'Detector version',
  'pages.skills.detail.dispose': 'Disposition',
  'pages.skills.detail.dispositionLeadPrefix':
    'The remediation request will be sent to ',
  'pages.skills.detail.dispositionLeadSuffix':
    ', where the endpoint Agent re-verifies the Skill path and content hash before executing; a successful submission does not mean it has taken effect on the endpoint.',
  'pages.skills.detail.dispositionMethod': 'Remediation method',
  'pages.skills.detail.dispositionReason': 'Remediation reason',
  'pages.skills.detail.dispositionReasonPlaceholder':
    'e.g. Prompt injection and credential access detected; quarantine first, then review',
  'pages.skills.detail.dispositionStatus': 'Remediation status',
  'pages.skills.detail.dispositionSubmitFailed':
    'Failed to submit remediation request; please retry',
  'pages.skills.detail.dispositionSubmitted':
    'Remediation request submitted ({id}); awaiting endpoint confirmation of execution',
  'pages.skills.detail.dispositionTitle': 'Remediate Skill',
  'pages.skills.detail.edges': 'Edge',
  'pages.skills.detail.emptyDescription':
    'Rule checks identify dangerous commands and sensitive information, while AI analysis further interprets instruction intent and code behavior.',
  'pages.skills.detail.emptyFiltered': 'No risks match the filters',
  'pages.skills.detail.emptyIncomplete': 'The completed scan found no risks',
  'pages.skills.detail.emptyInvocations':
    'No runtime calls to confirm on this page.',
  'pages.skills.detail.emptyNoRisk': 'No risks found in this scan',
  'pages.skills.detail.emptyNoRun':
    'Risks and evidence will appear here after the scan completes',
  'pages.skills.detail.emptyTitle':
    "Understand this Skill's security risks first",
  'pages.skills.detail.endpoint': 'Endpoint',
  'pages.skills.detail.endpointHint':
    'Skill versions, paths, and last observed times on endpoints come from the Agent asset snapshot; click an endpoint to view other Skills, MCP servers, and runtime risks on the same machine.',
  'pages.skills.detail.endpointStatus.offline': 'Offline',
  'pages.skills.detail.endpointStatus.online': 'Online',
  'pages.skills.detail.endpointStatus.registered': 'Registered',
  'pages.skills.detail.endpointTotal': '{total} endpoints',
  'pages.skills.detail.endpointsLoadFailed':
    'Failed to load affected endpoints',
  'pages.skills.detail.evidenceHash': 'Evidence hash',
  'pages.skills.detail.evidenceHighlight': 'Evidence highlight',
  'pages.skills.detail.evidenceHighlightHint':
    'All risk lines in the same file will be marked',
  'pages.skills.detail.exampleContext': 'Example context',
  'pages.skills.detail.exampleContextAlertDescription':
    "{hint}This hit's severity was lowered one level by rule, but it will not be ignored automatically.",
  'pages.skills.detail.exampleContextAlertTitle':
    '{context}, manual confirmation required',
  'pages.skills.detail.exampleContextValue':
    '{context} (severity lowered one level)',
  'pages.skills.detail.exampleNeedsReview': 'Example / Needs review',
  'pages.skills.detail.executionError':
    'An error occurred during execution. Rescan or contact your administrator.',
  'pages.skills.detail.failedCount': 'Failed {count}',
  'pages.skills.detail.fileContentLoadFailed':
    'Unable to read Skill file content',
  'pages.skills.detail.fileNotInPreview':
    'This file is not in the content preview',
  'pages.skills.detail.fileNotInPreviewDescription':
    'The file may be binary, may have been truncated, or the current account may lack permission to read Skill content.',
  'pages.skills.detail.fileRiskCount': '{count} risks in this file',
  'pages.skills.detail.filterBySeverity': 'Filter by severity',
  'pages.skills.detail.filterByState': 'Remediation status filter',
  'pages.skills.detail.findingDetailTitle': 'Risk details',
  'pages.skills.detail.findingOpened': 'Risk details opened',
  'pages.skills.detail.findingsTitle': 'Risk Findings',
  'pages.skills.detail.fitView': 'Overview',
  'pages.skills.detail.focus': 'Focus',
  'pages.skills.detail.hashMismatch': 'Content version mismatch',
  'pages.skills.detail.highestSeverity': ' · highest {level}',
  'pages.skills.detail.impact': 'Potential impact',
  'pages.skills.detail.invocationsLoadFailed':
    'Failed to load runtime call records',
  'pages.skills.detail.invocationsNote':
    'Only calls made while this Skill was observed on an endpoint are counted; endpoints that were not observed or have been removed are not matched, and appearing in the same session does not mean the call succeeded.',
  'pages.skills.detail.judgementChain': 'Judgment chain',
  'pages.skills.detail.judgementChainHint':
    'Evidence → Judgment basis → Conclusion, synthesized from the matched fields',
  'pages.skills.detail.lastObserved': 'Last observed',
  'pages.skills.detail.lineFindingCount': '{count} items',
  'pages.skills.detail.lineN': 'Line {line}',
  'pages.skills.detail.lineNumber': ' · line {line}',
  'pages.skills.detail.loadedCount': 'Loaded {count}',
  'pages.skills.detail.loading': 'Loading…',
  'pages.skills.detail.loadingShort': 'Loading',
  'pages.skills.detail.locateLine': 'Locate line {line}',
  'pages.skills.detail.locatedAtLine': 'Located line {line}',
  'pages.skills.detail.locationUnknown': 'Location unknown',
  'pages.skills.detail.matchedExcerpt': 'Matched snippet',
  'pages.skills.detail.metric.high': 'Critical / High',
  'pages.skills.detail.metric.low': 'Low / Info',
  'pages.skills.detail.metric.medium': 'Medium',
  'pages.skills.detail.metric.total': 'Total risks',
  'pages.skills.detail.modelAnalysisDone': 'Model analysis completed',
  'pages.skills.detail.modelChunks': ' · {chunks} chunks / {calls} calls',
  'pages.skills.detail.modelName': 'Model {model}',
  'pages.skills.detail.modelTokens': ' · tokens {input}/{output}',
  'pages.skills.detail.narrowAst':
    'The current width is narrow, so the view was downgraded to a structure tree.',
  'pages.skills.detail.narrowDegraded':
    'The current width is narrow, so the chain view was downgraded to a list.',
  'pages.skills.detail.narrowStructure':
    'The current width is too narrow; fell back to a node and edge list.',
  'pages.skills.detail.noInvocations':
    'No confirmed runtime calls found; this does not mean it is unused.',
  'pages.skills.detail.noNodes': 'No nodes to display.',
  'pages.skills.detail.noObservations':
    'No endpoint observations found for this asset. This does not mean it is safe: observations may have expired, the asset may come from another collection path, or the current account may only see some endpoints.',
  'pages.skills.detail.noPropagation':
    'No propagation relationships to display.',
  'pages.skills.detail.noReferences':
    'No references or risk associations to display.',
  'pages.skills.detail.noTrigger':
    'The model did not provide a judgment rationale',
  'pages.skills.detail.nodeEdgeCount': '{nodes} nodes · {edges} edges',
  'pages.skills.detail.nodeHint.astUnsupported':
    'AST is not yet supported for {language}',
  'pages.skills.detail.nodeHint.browseAst': 'Click to browse AST',
  'pages.skills.detail.nodeHint.noLanguage':
    'No language information available',
  'pages.skills.detail.nodeHint.openFinding': 'Click to open risk details',
  'pages.skills.detail.nodeOutsideEvidence':
    'The node is at {location}; the current evidence view only shows {file} and did not switch files',
  'pages.skills.detail.nodeSelected': 'Selected {kind} node {label}',
  'pages.skills.detail.nodes': 'Node',
  'pages.skills.detail.oneEndpoint': '1 endpoint',
  'pages.skills.detail.os': 'System',
  'pages.skills.detail.otherEndpointsDescription':
    'This version was observed on {count} endpoints. Confirm the path on each endpoint and remediate them separately.',
  'pages.skills.detail.otherEndpointsTitle':
    'The same Skill version on other endpoints will not be remediated automatically',
  'pages.skills.detail.pathMissing': 'Path not reported',
  'pages.skills.detail.pendingAssessment': 'Pending scan',
  'pages.skills.detail.previewTruncated': ' · preview truncated',
  'pages.skills.detail.productMissing': 'Not reported by product',
  'pages.skills.detail.quarantineAction': 'Quarantine action',
  'pages.skills.detail.quarantineOption':
    'Quarantine (renames SKILL.md; recoverable)',
  'pages.skills.detail.reasonMin': 'At least 4 characters',
  'pages.skills.detail.reasonRequired': 'Enter a remediation reason',
  'pages.skills.detail.recommendation': 'Remediation suggestions',
  'pages.skills.detail.redacted': 'Redacted',
  'pages.skills.detail.redactedHint':
    'The original requires authorization to preview; secret values are not shown on this page.',
  'pages.skills.detail.refresh': 'Refresh',
  'pages.skills.detail.rejectedEvidence':
    'Some model evidence failed source-text verification; {count} entries were discarded.',
  'pages.skills.detail.rejectedEvidenceDetail':
    'The citation provided by the model failed verification against the source text and was discarded; other valid results were kept.',
  'pages.skills.detail.rejectedEvidenceTag':
    'Some model evidence discarded ({count} entries)',
  'pages.skills.detail.renderRange':
    'The file is large; only lines {from}–{to} are shown ({total} lines total).',
  'pages.skills.detail.rescan': 'Rescan',
  'pages.skills.detail.restore': 'Restore',
  'pages.skills.detail.restoreLeadMiddle': ' copy of ',
  'pages.skills.detail.restoreLeadPrefix': 'Will restore the ',
  'pages.skills.detail.restoreLeadSuffix':
    ' and include it in findings again on the next scan; files such as scripts were not modified during quarantine.',
  'pages.skills.detail.restoreReason': 'Restore reason',
  'pages.skills.detail.restoreReasonPlaceholder':
    'e.g., Manual review confirmed this Skill can be restored for use',
  'pages.skills.detail.restoreReasonRequired': 'Enter a restore reason',
  'pages.skills.detail.restoreSubmitFailed':
    'Failed to submit the restore request. Try again.',
  'pages.skills.detail.restoreSubmitted':
    'Restore request submitted ({id}); awaiting endpoint confirmation of the execution result',
  'pages.skills.detail.restoreTitle': 'Restore Skill',
  'pages.skills.detail.retry': 'Retry',
  'pages.skills.detail.root': 'Root',
  'pages.skills.detail.ruleId': 'Rule ID',
  'pages.skills.detail.ruleJudgementBasis': 'Rule judgment basis',
  'pages.skills.detail.ruleJudgementHint':
    'Based on pattern matching; a match does not mean malicious',
  'pages.skills.detail.runtimeInvocations': 'Runtime call records',
  'pages.skills.detail.searchFindings': 'Search risks',
  'pages.skills.detail.searchFindingsPlaceholder': 'Search risks or file paths',
  'pages.skills.detail.selectedNode': 'Selected {kind} · {location}',
  'pages.skills.detail.session.active': 'In progress',
  'pages.skills.detail.session.ended': 'Ended',
  'pages.skills.detail.session.resumed': 'Restored',
  'pages.skills.detail.session.unknown': 'Unknown',
  'pages.skills.detail.sessionTotal': '{total} sessions',
  'pages.skills.detail.skillPath': 'Skill path',
  'pages.skills.detail.sourceAndDevice': 'Source and device',
  'pages.skills.detail.sourceEndpointUnknown': 'Source endpoint unknown',
  'pages.skills.detail.stageIncomplete': '{detector} incomplete',
  'pages.skills.detail.startFirstAssessment': 'Start the first scan',
  'pages.skills.detail.staticCoverageDetail':
    'Dangerous command, sensitive data, and instruction rules',
  'pages.skills.detail.status': 'Status',
  'pages.skills.detail.status.active':
    'The scan continues in the background; leaving this page will not interrupt it.',
  'pages.skills.detail.status.findings':
    'This scan found {count} risks that need attention; prioritize high-severity issues.',
  'pages.skills.detail.status.incomplete':
    'Review the results of each check, or start a new scan.',
  'pages.skills.detail.status.none': 'No risks found in this scan.',
  'pages.skills.detail.step.analysis': 'Security analysis',
  'pages.skills.detail.step.queued': 'Queued',
  'pages.skills.detail.step.report': 'Generate report',
  'pages.skills.detail.structureEdge.fallback': 'Relationship',
  'pages.skills.detail.structureEdge.finding': 'Risk associations',
  'pages.skills.detail.structureEdge.reference': 'References',
  'pages.skills.detail.structureEdgeLegendAria':
    'Structure graph edge type legend',
  'pages.skills.detail.structureEmpty':
    'No structure data to display. The server returned an empty structure graph; reports and findings are unaffected.',
  'pages.skills.detail.structureHashMismatchDescription':
    'The structure graph was generated from a different content version and may not correspond to the current findings; re-run the scan and view again.',
  'pages.skills.detail.structureHashMismatchTitle':
    'Structure data does not match the current task content version',
  'pages.skills.detail.structureHint':
    'Click a risk node to jump to the finding; click a script/file node to browse its AST where supported; legend colors and edge styles correspond to node types and association types.',
  'pages.skills.detail.structureListLabel':
    'Node and edge list ({nodes} nodes · {edges} edges)',
  'pages.skills.detail.structureLoadFailed':
    'Failed to load the structure graph',
  'pages.skills.detail.structureNode.file': 'File',
  'pages.skills.detail.structureNode.finding': 'Risk',
  'pages.skills.detail.structureNode.script': 'Script',
  'pages.skills.detail.structureNodeLegendAria':
    'Structure graph node type legend',
  'pages.skills.detail.structureNotFound':
    'No structure data to display. This task has not generated reference structure yet; reports and findings are unaffected.',
  'pages.skills.detail.structureTitle': 'Structure graph',
  'pages.skills.detail.structureTrimmed':
    'Ignored {count} duplicate, invalid, or over-limit nodes/edges.',
  'pages.skills.detail.structureTruncatedByServer':
    'The server marked the structure graph as incomplete.',
  'pages.skills.detail.structureTruncatedTitle':
    'The structure graph is truncated; only some nodes and edges are shown',
  'pages.skills.detail.tab.dispositions': 'Disposition history',
  'pages.skills.detail.tab.findings': 'Findings · {count}',
  'pages.skills.detail.tab.report': 'Scan report',
  'pages.skills.detail.tab.structure': 'Structure',
  'pages.skills.detail.taskTitle': 'Scan task',
  'pages.skills.detail.topRisks': 'Top risks',
  'pages.skills.detail.traceEdge.assign': 'Assignment',
  'pages.skills.detail.traceEdge.call': 'Call',
  'pages.skills.detail.traceEdge.concludes': 'Derives',
  'pages.skills.detail.traceEdge.flow': 'Flow',
  'pages.skills.detail.traceEdge.import': 'Import',
  'pages.skills.detail.traceEdge.return': 'Return',
  'pages.skills.detail.traceEdge.supports': 'Supports',
  'pages.skills.detail.traceEmptyHint':
    'No chain to display: this finding has no usable evidence or AST path',
  'pages.skills.detail.traceLegendAria': 'Chain node type legend',
  'pages.skills.detail.traceListLabel':
    'Node and edge list ({nodes} nodes · {edges} edges)',
  'pages.skills.detail.traceLoadFailed': 'Failed to load data flow',
  'pages.skills.detail.traceNode.assignment': 'Assignment',
  'pages.skills.detail.traceNode.call': 'Call',
  'pages.skills.detail.traceNode.conclusion': 'Conclusion',
  'pages.skills.detail.traceNode.evidence': 'Evidence',
  'pages.skills.detail.traceNode.function': 'Function',
  'pages.skills.detail.traceNode.import': 'Import',
  'pages.skills.detail.traceNode.reasoning': 'Judgment basis',
  'pages.skills.detail.traceNode.sink': 'Dangerous sink',
  'pages.skills.detail.traceNode.source': 'Source',
  'pages.skills.detail.traceNodeAria': '{kind} {label}, {file}{line}',
  'pages.skills.detail.traceNodeEdgeCount': '{nodes} nodes · {edges} edges',
  'pages.skills.detail.traceTrimmed':
    'Ignored {count} duplicate, invalid, or over-limit nodes/edges.',
  'pages.skills.detail.traceTruncatedServer':
    'The server marked this path as truncated; the graph may be incomplete.',
  'pages.skills.detail.traceTruncatedTitle':
    'Chain truncated; only part of the path is shown',
  'pages.skills.detail.triageAcceptedRisk': 'Accept risk',
  'pages.skills.detail.triageComment': 'Disposition notes',
  'pages.skills.detail.triageCommentMax': 'Up to 1000 characters',
  'pages.skills.detail.triageCommentPlaceholder':
    'Describe the rationale or remediation requirements',
  'pages.skills.detail.triageCommentRequired':
    'Enter a reason for the disposition',
  'pages.skills.detail.triageFalsePositive': 'Mark as false positive',
  'pages.skills.detail.triageMethod': 'Disposition',
  'pages.skills.detail.triageMethodPlaceholder': 'Select disposition',
  'pages.skills.detail.triageMethodRequired': 'Select a disposition',
  'pages.skills.detail.triageRemediation': 'Assign fix',
  'pages.skills.detail.triageResolved': 'Mark as fixed',
  'pages.skills.detail.triageSaveFailed':
    'Failed to save the disposition. Please try again.',
  'pages.skills.detail.triageSubmit': 'Confirm disposition',
  'pages.skills.detail.triageTitle': 'Handle risk',
  'pages.skills.detail.trigger': 'Trigger conditions',
  'pages.skills.detail.truncated': 'Truncated',
  'pages.skills.detail.unknown': 'Unknown',
  'pages.skills.detail.unknownEndpoint': 'Unknown endpoint',
  'pages.skills.detail.unknownFile': 'Unknown file',
  'pages.skills.detail.unknownLanguage': 'Unknown language',
  'pages.skills.detail.view': 'View',
  'pages.skills.detail.viewAllAiFindings': 'View all {count} AI conclusions',
  'pages.skills.detail.viewAllFindings': 'View all {count} items',
  'pages.skills.detail.viewDehidden': 'Remove hidden characters',
  'pages.skills.detail.viewEndpoint': 'View endpoints',
  'pages.skills.detail.viewNewTask': 'View new task',
  'pages.skills.detail.viewNormalizedHint':
    'Normalized view; column numbers follow the original lines',
  'pages.skills.detail.viewRaw': 'Original',
  'pages.skills.detail.viewRawHint': 'Highlight by original line/column',
};
