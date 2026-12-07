export interface ClusterNode {
  id: string
  role: 'controller' | 'worker' | 'all'
  address: string
  capabilities: string[]
  maxConcurrent: number
  version: string
  hostname: string
  lastSeenAt: string
  registeredAt: string
  status: 'online' | 'offline'
}

export interface NodeHealthResult {
  id: string
  address: string
  ok: boolean
  status?: number
  latencyMs: number
  error?: string
  checkedAt: string
}

export interface HealthResponse {
  status: string
  service: string
  env: string
  time: string
  version: {
    version: string
    commit: string
    buildDate: string
  }
  documents: string[]
}

export interface ExampleResponse {
  title: string
  summary: string
  features: string[]
  quickstart: string[]
  repository: string
  frontendDir: string
}

export interface MetaResponse {
  name: string
  description: string
  environment: string
  url: string
  uiProxy: string
  version: {
    version: string
    commit: string
    buildDate: string
  }
  configEditable: boolean
}

export interface WorkflowActivity {
  name: string
  displayName?: string
  description: string
  category: string
  status?: string
  tags?: string[]
  exampleInput?: unknown
  exampleOutput?: Record<string, unknown>
}

export interface WorkflowActivitiesResponse {
  activities: WorkflowActivity[]
}

export interface RetryPolicy {
  maxAttempts: number
  backoffSeconds: number
  /** Retry n waits backoffSeconds * backoffMultiplier^(n-1); omit or 1 for a fixed wait. */
  backoffMultiplier?: number
  /** Upper bound on the wait; omit for the built-in 24-hour cap. */
  maxBackoffSeconds?: number
  /** Randomize each wait between 50% and 100% of its computed value. */
  jitter?: boolean
}

export interface WorkflowStepLayout {
  x: number
  y: number
}

export interface WorkflowTransitionCondition {
  path: string
  operator: string
  value?: unknown
}

export interface WorkflowStepTransition {
  to: string
  label?: string
  condition?: WorkflowTransitionCondition
}

export interface WorkflowStepDefinition {
  name: string
  activity: string
  input?: unknown
  retry?: RetryPolicy
  layout?: WorkflowStepLayout
  transitions?: WorkflowStepTransition[]
}

export interface WorkflowDefinitionDocument {
  name: string
  description: string
  startSchemaId?: string
  endSchemaId?: string
  endOutput?: unknown
  steps: WorkflowStepDefinition[]
}

export interface WorkflowDefinitionSummary {
  id: string
  name: string
  description: string
  status: string
  activeVersion: number
  latestVersion: number
  latestDraftVersion?: number
  draftCount: number
  createdAt: string
  updatedAt: string
}

export interface WorkflowDefinitionVersionSummary {
  version: number
  status: string
  basedOnVersion?: number
  createdAt: string
  updatedAt: string
  publishedAt?: string
}

export interface WorkflowDefinitionDetails extends WorkflowDefinitionSummary {
  document: WorkflowDefinitionDocument
  versions: WorkflowDefinitionVersionSummary[]
}

export interface WorkflowDefinitionsResponse {
  definitions: WorkflowDefinitionSummary[]
}

export interface WorkflowInstance {
  id: string
  definitionId: string
  definitionVersion: number
  status: string
  currentStepIndex: number
  currentStepName: string
  currentActivity: string
  lastEventSequence: number
  lastError?: string
  lastOutput?: unknown
  context?: Record<string, unknown>
  pendingSignals: number
  nextRunAt?: string
  callbackUrl?: string
  callbackStatus?: string
  triggerSource?: string
  createdAt: string
  updatedAt: string
}

export interface WorkflowsResponse {
  workflows: WorkflowInstance[]
  total: number
  limit: number
  offset: number
  activityCounts?: Record<string, number>
}

export interface WorkflowEvent {
  workflowId?: string
  sequence: number
  eventType: string
  payload: unknown
  createdAt: string
}

export interface WorkflowHistoryResponse {
  events: WorkflowEvent[]
  total: number
  limit: number
  offset: number
}

export interface WorkflowOperationsResponse {
  events: WorkflowEvent[]
  total: number
  limit: number
  offset: number
}

export interface WorkflowTask {
  id: number
  workflowId: string
  stepIndex: number
  stepName: string
  activityName: string
  status: string
  attempts: number
  maxAttempts: number
  runAt: string
  lastError?: string
  leaseOwner?: string
  leaseExpiresAt?: string
  executedBy?: string
  createdAt: string
  updatedAt: string
}

export interface WorkflowTasksResponse {
  tasks: WorkflowTask[]
  total: number
  limit: number
  offset: number
  counts: Record<string, number>
}

export type WorkflowTaskAction = 'retry' | 'requeue' | 'pause' | 'resume' | 'cancel'


export interface WorkflowLiveEvent {
  type: string
  entity: string
  entityId?: string
  timestamp: string
  payload?: unknown
}

export type WorkflowLiveStatus = 'connecting' | 'connected' | 'reconnecting' | 'disconnected'

export interface Script {
  id: string
  name: string
  description: string
  language: string
  source: string
  timeoutMs?: number
  exports?: string[]
  createdAt: string
  updatedAt: string
}

export interface CreateScriptInput {
  name: string
  description: string
  language: string
  source: string
  timeoutMs?: number
  exports?: string[]
}

export interface ScriptsResponse {
  scripts: Script[]
}

export interface JSONSchemaDocument {
  id: string
  name: string
  description: string
  schema: Record<string, unknown>
  createdAt: string
  updatedAt: string
}

export interface CreateJSONSchemaInput {
  name: string
  description: string
  schema: Record<string, unknown>
}

export interface JSONSchemasResponse {
  schemas: JSONSchemaDocument[]
}

export type AIProvider = 'openai' | 'claude' | 'copilot'

export interface AIModelInfo {
  id: string
  displayName: string
}

export interface AIModelCatalog {
  provider: AIProvider
  models: AIModelInfo[]
}

export interface Agent {
  id: string
  name: string
  description: string
  provider: AIProvider
  model: string
  systemPrompt: string
  maxTokens?: number
  temperature?: number
  mcpServerIds?: string[]
  createdAt: string
  updatedAt: string
}

export interface CreateAgentInput {
  name: string
  description: string
  provider: AIProvider
  model: string
  systemPrompt: string
  maxTokens?: number
  temperature?: number
}

export interface AgentsResponse {
  agents: Agent[]
}

export interface MCPTool {
  name: string
  description?: string
  inputSchema: Record<string, unknown>
}

export interface MCPServer {
  id: string
  name: string
  description: string
  group: string
  url: string
  headers?: Record<string, string>
  enabled: boolean
  tools?: MCPTool[]
  exploredAt?: string
  createdAt: string
  updatedAt: string
}

export interface CreateMCPServerInput {
  name: string
  description: string
  group: string
  url: string
  headers?: Record<string, string>
  enabled: boolean
}

export interface MCPServersResponse {
  servers: MCPServer[]
}

// ─── Import / Export ──────────────────────────────────────────────────────────

export interface DefinitionExport {
  id: string
  name: string
  description: string
  document: WorkflowDefinitionDocument
}

export interface ImportBundle {
  version: number
  exportedAt: string
  bundleType: 'workflow' | 'agent' | 'script' | 'connector' | 'json-schema'
  definition?: DefinitionExport
  scripts?: Script[]
  agents?: Agent[]
  connectors?: MCPServer[]
  jsonSchemas?: JSONSchemaDocument[]
}

export interface ImportItem {
  type: 'definition' | 'script' | 'agent' | 'connector' | 'json-schema'
  id: string
  name: string
}

export interface ImportAnalysis {
  ready: ImportItem[]      // don't exist — always imported
  conflicts: ImportItem[]  // already exist — user may skip or override
}

// Authentication and authorization

export type UserRole = 'admin' | 'developer' | 'observer'
export type UserStatus = 'active' | 'disabled'
export type EntitlementEffect = 'allow' | 'deny'

export interface Entitlement {
  permission: string
  effect: EntitlementEffect
  createdBy?: string
  createdAt?: string
}

export interface AuthUser {
  id: string
  username: string
  displayName: string
  role: UserRole
  status: UserStatus
  mustChangePassword: boolean
  lockedUntil?: string
  lastLoginAt?: string
  createdAt: string
  updatedAt: string
  entitlements?: Entitlement[]
}

export interface AuthSession {
  id: string
  userId?: string
  createdAt?: string
  lastSeenAt?: string
  idleExpiresAt: string
  absoluteExpiresAt: string
  revokedAt?: string
  sourceIp?: string
}

export interface SessionResponse {
  user: AuthUser
  permissions: string[]
  csrfToken: string
  session: AuthSession
}

export interface UsersResponse {
  users: AuthUser[]
  total: number
  limit: number
  offset: number
}

export interface APIKeyGrant {
  workflowDefinitionId: string
  action: 'start' | 'signal' | 'status.read' | 'result.read'
  instanceScope: 'own' | 'definition'
  allowPinnedVersions: boolean
  allowCallbackUrl: boolean
  signalNames?: string[]
}

export interface APIKeyRecord {
  id: string
  name: string
  description: string
  keyPrefix: string
  createdByUserId: string
  status: string
  expiresAt?: string
  lastUsedAt?: string
  lastUsedIp?: string
  createdAt: string
  updatedAt: string
  grants: APIKeyGrant[]
}

export interface APIKeySecret {
  apiKey: APIKeyRecord
  secret: string
}

export interface APIKeysResponse {
  apiKeys: APIKeyRecord[]
  total: number
}

export interface AuditEvent {
  id: number
  occurredAt: string
  requestId?: string
  actorType: string
  actorId?: string
  action: string
  resourceType?: string
  resourceId?: string
  outcome: string
  sourceIp?: string
  metadata?: unknown
}

export interface AuditEventsResponse {
  events: AuditEvent[]
  total: number
}
