export default {
  'service.requestFailed': 'Request failed',
  'service.identity.invalidResponse': 'Invalid current user response',
  'service.identity.missingIdentity':
    'Current user response is missing identity information',
  'service.identity.changePasswordFailed':
    'Failed to change password ({status})',
  'service.sessionMemory.invalidResponse':
    'Invalid session memory response format',
  'service.sessionMemory.invalidVersionResponse':
    'Invalid summary version response format',
  'service.sessionMemory.invalidRebuildResponse':
    'Invalid summary rebuild response format',
  'service.judgment.trigger.policyDecision': 'Policy hit',
  'service.judgment.trigger.sessionEvent': 'Session event',
  'service.judgment.trigger.userPrompt': 'User input',
  'service.judgment.trigger.sampling': 'Sampling',
  'service.judgment.trigger.interval': 'Periodic',
  'service.judgment.trigger.sessionEnd': 'Session end',
  'service.judgment.trigger.sessionTimeout': 'Session timeout',
  'service.judgment.trigger.unreported': 'Not reported',
  'service.judgment.origin.syncFallback': 'Synchronous fallback',
  'service.judgment.origin.alertJudgment': 'Alert judgment',
  'service.rollout.issue.artifactMissing':
    'Missing artifact for the target version',
  'service.rollout.issue.belowMinSourceVersion':
    'Current version is below the minimum source version for upgrades',
  'service.rollout.issue.alreadyOnVersion':
    'Endpoint is already on the target version',
  'service.rollout.issue.conflictingRollout':
    'Endpoint is already part of another in-progress rollout',
  'service.rollout.issue.releaseIndexInvalid': 'Invalid release index',
  'service.rollout.issue.rollbackVersionMissing':
    'Missing artifact for the rollback version',
  'utils.severity.critical': 'Critical',
  'utils.severity.high': 'High',
  'utils.severity.medium': 'Medium',
  'utils.severity.low': 'Low',
  'hook.paged.loadFailed': 'Failed to load',
  'hook.paged.notLoaded': '{error}. Nothing has loaded successfully yet.',
  'hook.paged.refreshFailed':
    '{error}. Refresh failed; still showing results from {time}.',
  'request.failed': 'Request failed',
  'request.withRequestId': '{reason} (request_id: {requestId})',
};
