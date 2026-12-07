import { MarkerType, Position, type Edge, type Node } from '@xyflow/react'
import type { MappingField, PrecedingStep } from '../components/ContextExpressionPicker'
import type { JSONSchemaDocument, WorkflowActivity, WorkflowDefinitionDocument, WorkflowStepTransition, WorkflowTransitionCondition } from '../types'

export type InputRow = {
  id: string
  key: string
  value: string
}

export type ActivityNodeData = {
  label: string
  activityName: string
  description: string
  inputRows: InputRow[]
  maxAttempts: number
  backoffSeconds: number
  backoffMultiplier: number
  maxBackoffSeconds: number
  jitter: boolean
}

export type BasicNodeData = {
  label: string
}

export type BoundaryNodeKind = 'start' | 'end'

export type ContextReference = {
  label: string
  template: string
  description: string
}

export type CanvasContextMenuState = {
  x: number
  y: number
  flowPosition: { x: number; y: number }
  category: string | null
}

export type EdgeConditionData = {
  label?: string
  condition?: WorkflowTransitionCondition
  implicit?: boolean
}

export type DesignerNodeData = ActivityNodeData | BasicNodeData

export type FlowNode = Node<DesignerNodeData>
export type ActivityFlowNode = Node<ActivityNodeData, 'activity'>

export const startNodeID = 'workflow-start'
export const endNodeID = 'workflow-end'
export const terminalTransitionTarget = '__end__'

function makeStartNode(): FlowNode {
  return {
    id: startNodeID,
    type: 'input',
    position: { x: 80, y: 220 },
    sourcePosition: Position.Right,
    draggable: true,
    selectable: true,
    data: { label: 'Start' },
    style: {
      width: 120,
      borderRadius: 14,
      border: '1px solid #34d399',
      background: '#ecfdf5',
      color: '#065f46',
      fontWeight: 700,
    },
  }
}

function makeEndNode(): FlowNode {
  return {
    id: endNodeID,
    type: 'output',
    position: { x: 980, y: 220 },
    targetPosition: Position.Left,
    draggable: true,
    selectable: true,
    data: { label: 'End' },
    style: {
      width: 120,
      borderRadius: 14,
      border: '1px solid #cbd5e1',
      background: '#f8fafc',
      color: '#0f172a',
      fontWeight: 700,
    },
  }
}

export function makeBaseEdge(source: string, target: string, data?: EdgeConditionData): Edge {
  return {
    id: `${source}-${target}-${makeID('edge')}`,
    source,
    target,
    type: 'conditional',
    markerEnd: { type: MarkerType.ArrowClosed },
    data: data ?? {},
  }
}

export function createActivityNode(activity: WorkflowActivity, position: { x: number; y: number }, label?: string, input?: unknown): ActivityFlowNode {
  return {
    id: makeID('step'),
    type: 'activity',
    position,
    sourcePosition: Position.Right,
    targetPosition: Position.Left,
    data: {
      label: label ?? makeStepName(activity.name || activityDisplayName(activity)),
      activityName: activity.name,
      description: activity.description,
      inputRows: rowsFromInput(input, activity.exampleInput),
      maxAttempts: 1,
      backoffSeconds: 0,
      backoffMultiplier: 1,
      maxBackoffSeconds: 0,
      jitter: false,
    },
  }
}

export function initialGraph() {
  return {
    nodes: [makeStartNode(), makeEndNode()],
    edges: [makeBaseEdge(startNodeID, endNodeID)],
  }
}

export function buildGraphFromDefinition(definition: WorkflowDefinitionDocument, activitiesByName: Map<string, WorkflowActivity>) {
  const nodes: FlowNode[] = [makeStartNode(), makeEndNode()]
  const edges: Edge[] = []

  // Build nodeId lookup by step name
  const nodeIdByName = new Map<string, string>()
  const stepNodes: { node: ActivityFlowNode; step: WorkflowDefinitionDocument['steps'][number]; index: number }[] = []

  definition.steps.forEach((step, index) => {
    const activity = activitiesByName.get(step.activity) ?? {
      name: step.activity,
      description: 'Custom workflow activity',
      category: 'custom',
    }
    const node = createActivityNode(activity, step.layout ?? { x: 260 + index * 240, y: 220 }, step.name, step.input)
    node.id = `step-${index + 1}`
    node.data.maxAttempts = step.retry?.maxAttempts ?? 1
    node.data.backoffSeconds = step.retry?.backoffSeconds ?? 0
    node.data.backoffMultiplier = step.retry?.backoffMultiplier ?? 1
    node.data.maxBackoffSeconds = step.retry?.maxBackoffSeconds ?? 0
    node.data.jitter = step.retry?.jitter ?? false
    nodes.push(node)
    nodeIdByName.set(step.name, node.id)
    stepNodes.push({ node, step, index })
  })

  // Connect Start → first step
  if (stepNodes.length > 0) {
    edges.push(makeBaseEdge(startNodeID, stepNodes[0].node.id))
  } else {
    edges.push(makeBaseEdge(startNodeID, endNodeID))
  }

  // For each step, wire edges based on transitions
  stepNodes.forEach(({ node, step, index }) => {
    const transitions: WorkflowStepTransition[] | null | undefined = step.transitions
    if (transitions == null) {
      // Linear: go to next step or End
      const nextId = index + 1 < stepNodes.length ? stepNodes[index + 1].node.id : endNodeID
      edges.push(makeBaseEdge(node.id, nextId, { implicit: true }))
    } else if (transitions.length > 0) {
      // Branching: one edge per transition
      for (const t of transitions) {
        const targetId = nodeIdByName.get(t.to) ?? endNodeID
        edges.push(makeBaseEdge(node.id, targetId, {
          label: t.label,
          condition: t.condition as EdgeConditionData['condition'],
        }))
      }
    }
  })

  return { nodes, edges }
}

function indexOutgoingEdges(edges: Edge[]) {
  const outgoingEdges = new Map<string, Edge[]>()
  for (const edge of edges) {
    outgoingEdges.set(edge.source, [...(outgoingEdges.get(edge.source) ?? []), edge])
  }
  return outgoingEdges
}

function discoverOrderedStepIDs(nodeMap: Map<string, Node>, outgoingEdges: Map<string, Edge[]>, firstNodeID: string) {
  const orderedStepIds: string[] = []
  const visited = new Set<string>()
  const bfsQueue: string[] = [firstNodeID]

  while (bfsQueue.length > 0) {
    const currentID = bfsQueue.shift()!
    if (visited.has(currentID) || currentID === endNodeID) continue
    visited.add(currentID)

    const node = nodeMap.get(currentID)
    if (node?.type !== 'activity') continue
    orderedStepIds.push(currentID)

    for (const edge of outgoingEdges.get(currentID) ?? []) {
      if (!visited.has(edge.target)) bfsQueue.push(edge.target)
    }
  }
  return orderedStepIds
}

function buildStepNameMap(orderedStepIds: string[], nodeMap: Map<string, Node>) {
  const stepNameByNodeId = new Map<string, string>()
  const seenStepNames = new Set<string>()
  for (const nodeId of orderedStepIds) {
    const node = nodeMap.get(nodeId) as ActivityFlowNode
    const stepName = node.data.label.trim()
    validateStepName(stepName)
    if (seenStepNames.has(stepName)) {
      throw new Error(`Step name "${stepName}" must be unique.`)
    }
    seenStepNames.add(stepName)
    stepNameByNodeId.set(nodeId, stepName)
  }
  return stepNameByNodeId
}

function edgeToStepTransition(edge: Edge, stepNameByNodeId: Map<string, string>): WorkflowStepTransition {
  const edgeData = edge.data as EdgeConditionData | undefined
  const target = edge.target === endNodeID
    ? terminalTransitionTarget
    : (stepNameByNodeId.get(edge.target) ?? edge.target)
  return {
    to: target,
    label: edgeData?.label,
    condition: edgeData?.condition,
  }
}

function compileSingleActivityTransition(
  edge: Edge,
  index: number,
  orderedStepIds: string[],
  stepNameByNodeId: Map<string, string>,
): WorkflowStepTransition[] | undefined {
  const edgeData = edge.data as EdgeConditionData | undefined
  const nextName = stepNameByNodeId.get(edge.target)
  const nextIndex = orderedStepIds.indexOf(edge.target)
  if (!edgeData?.condition && !edgeData?.label && nextIndex === index + 1 && nextName) {
    return undefined
  }
  return [{
    to: nextName ?? edge.target,
    label: edgeData?.label,
    condition: edgeData?.condition,
  }]
}

function compileMultipleTransitions(
  edges: Edge[],
  stepName: string,
  stepNameByNodeId: Map<string, string>,
): WorkflowStepTransition[] {
  const defaultEdges = edges.filter((edge) => !(edge.data as EdgeConditionData | undefined)?.condition)
  if (defaultEdges.length !== 1) {
    throw new Error(`Step "${stepName}" with multiple outgoing edges needs exactly one default edge without a condition.`)
  }
  return edges.map((edge) => edgeToStepTransition(edge, stepNameByNodeId))
}

function compileStepTransitions(
  nodeId: string,
  index: number,
  stepName: string,
  orderedStepIds: string[],
  outgoingEdges: Map<string, Edge[]>,
  stepNameByNodeId: Map<string, string>,
): WorkflowStepTransition[] | undefined {
  const outs = outgoingEdges.get(nodeId) ?? []
  if (outs.length === 0) {
    return []
  }

  const toActivity = outs.filter((edge) => edge.target !== endNodeID)
  const toEnd = outs.filter((edge) => edge.target === endNodeID)
  if (toActivity.length === 1 && toEnd.length === 0) {
    return compileSingleActivityTransition(toActivity[0], index, orderedStepIds, stepNameByNodeId)
  }
  if (outs.length > 1) {
    return compileMultipleTransitions(outs, stepName, stepNameByNodeId)
  }
  if (toEnd.length === 1) {
    const edgeData = toEnd[0].data as EdgeConditionData | undefined
    const isImplicitEnd = index === orderedStepIds.length - 1 && edgeData?.implicit && !edgeData.condition && !edgeData.label
    return isImplicitEnd ? undefined : [edgeToStepTransition(toEnd[0], stepNameByNodeId)]
  }
  return outs.map((edge) => edgeToStepTransition(edge, stepNameByNodeId))
}

export function compileDocument(
  name: string,
  description: string,
  nodes: Node[],
  edges: Edge[],
  options: { startSchemaId?: string; endSchemaId?: string; endOutputRows: InputRow[] },
): WorkflowDefinitionDocument {
  if (!name.trim()) {
    throw new Error('Workflow name is required.')
  }

  const activityNodes = nodes.filter((node) => node.type === 'activity') as ActivityFlowNode[]
  if (activityNodes.length === 0) {
    throw new Error('Add at least one activity node before saving.')
  }

  const nodeMap = new Map(nodes.map((node) => [node.id, node]))
  const outgoingEdges = indexOutgoingEdges(edges)

  const startTargets = outgoingEdges.get(startNodeID) ?? []
  if (startTargets.length !== 1) {
    throw new Error('The start node must connect to exactly one step.')
  }

  const orderedStepIds = discoverOrderedStepIDs(nodeMap, outgoingEdges, startTargets[0].target)

  if (orderedStepIds.length !== activityNodes.length) {
    throw new Error('All activity nodes must be reachable from Start.')
  }

  const stepNameByNodeId = buildStepNameMap(orderedStepIds, nodeMap)

  const steps = orderedStepIds.map((nodeId, index) => {
    const node = nodeMap.get(nodeId) as ActivityFlowNode
    const nodeData = node.data
    const stepName = nodeData.label.trim()

    const transitions = compileStepTransitions(nodeId, index, stepName, orderedStepIds, outgoingEdges, stepNameByNodeId)

    return {
      name: stepName,
      activity: nodeData.activityName,
      input: buildInputPayload(nodeData.inputRows),
      retry: {
        maxAttempts: Math.max(1, Number(nodeData.maxAttempts) || 1),
        backoffSeconds: Math.max(0, Number(nodeData.backoffSeconds) || 0),
        ...optionalBackoffFields(nodeData),
      },
      layout: {
        x: Math.round(node.position.x),
        y: Math.round(node.position.y),
      },
      transitions,
    }
  })

  const endOutput = buildInputPayload(options.endOutputRows)
  return {
    name: name.trim(),
    description: description.trim(),
    startSchemaId: options.startSchemaId || undefined,
    endSchemaId: options.endSchemaId || undefined,
    endOutput: Object.keys(endOutput).length > 0 ? endOutput : undefined,
    steps,
  }
}

const stepNamePattern = /^[a-z0-9_-]+$/

export function makeID(prefix: string) {
  return `${prefix}-${crypto.randomUUID()}`
}

export function toStepID(value: string) {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '')
}

export function makeStepName(seed: string) {
  return `${toStepID(seed) || 'step'}-${crypto.randomUUID().slice(0, 4)}`
}

export function validateStepName(name: string) {
  if (!name) {
    throw new Error('Each step needs a name.')
  }
  if (!stepNamePattern.test(name)) {
    throw new Error(`Step "${name}" must use only lowercase letters, numbers, "_" or "-".`)
  }
}

export function formatCategory(category: string) {
  if (!category) {
    return 'General'
  }
  return category.replace(/[-_]/g, ' ').replace(/\b\w/g, (letter) => letter.toUpperCase())
}

export function activityDisplayName(activity: Pick<WorkflowActivity, 'name' | 'displayName'>) {
  return activity.displayName?.trim() || formatCategory(activity.name)
}

/**
 * Text for showing an unknown input value in a form field: strings as-is,
 * numbers and booleans via String(), objects and arrays as JSON, and
 * fallback for undefined or null.
 */
export function textValue(value: unknown, fallback = ''): string {
  return value === undefined || value === null ? fallback : stringifyValue(value)
}

function stringifyValue(value: unknown) {
  if (value === undefined || value === null) {
    return ''
  }
  if (typeof value === 'string') {
    return value
  }
  if (typeof value === 'number' || typeof value === 'boolean') {
    return String(value)
  }
  return JSON.stringify(value)
}

export function makeInputRow(key = '', value = ''): InputRow {
  return { id: makeID('input'), key, value }
}

export function rowsFromInput(input: unknown, exampleInput?: unknown): InputRow[] {
  const source = typeof input === 'object' && input && !Array.isArray(input)
    ? (input as Record<string, unknown>)
    : typeof exampleInput === 'object' && exampleInput && !Array.isArray(exampleInput)
      ? (exampleInput as Record<string, unknown>)
      : null

  if (source) {
    const rows = Object.entries(source).map(([key, value]) => makeInputRow(key, stringifyValue(value)))
    if (rows.length > 0) {
      return rows
    }
  }

  if (input !== undefined && input !== null && !source) {
    return [makeInputRow('value', stringifyValue(input))]
  }

  return [makeInputRow()]
}

export function parseValue(raw: string): unknown {
  const trimmed = raw.trim()
  if (!trimmed) {
    return ''
  }

  if (trimmed === 'true') {
    return true
  }
  if (trimmed === 'false') {
    return false
  }
  if (trimmed === 'null') {
    return null
  }
  if (/^-?\d+(\.\d+)?$/.test(trimmed)) {
    return Number(trimmed)
  }
  if (trimmed.startsWith('{') || trimmed.startsWith('[') || trimmed.startsWith('"')) {
    try {
      return JSON.parse(trimmed)
    } catch {
      return raw
    }
  }

  return raw
}

export function buildInputPayload(rows: InputRow[]) {
  const payload: Record<string, unknown> = {}
  for (const row of rows) {
    const key = row.key.trim()
    if (!key) {
      continue
    }
    payload[key] = parseValue(row.value)
  }
  return payload
}

export function outputRowsFromSchema(schema?: JSONSchemaDocument): InputRow[] {
  const properties = schema?.schema.properties
  if (!properties || typeof properties !== 'object' || Array.isArray(properties)) {
    return [makeInputRow('result', '{{last}}')]
  }
  const rows = Object.keys(properties).map((key) => makeInputRow(key, `{{last.${key}}}`))
  return rows.length ? rows : [makeInputRow('result', '{{last}}')]
}

export function schemaPropertyNames(schema?: JSONSchemaDocument) {
  const properties = schema?.schema.properties
  if (!properties || typeof properties !== 'object' || Array.isArray(properties)) {
    return []
  }
  return Object.keys(properties)
}

function schemaTypeLabel(schema: unknown) {
  if (!schema || typeof schema !== 'object' || Array.isArray(schema)) {
    return 'value'
  }
  const rawType = (schema as Record<string, unknown>).type
  if (Array.isArray(rawType)) {
    return rawType.map(String).join('|')
  }
  return typeof rawType === 'string' ? rawType : 'value'
}

export function schemaMappingFields(schema?: JSONSchemaDocument): MappingField[] {
  const collect = (node: unknown, prefix: string): MappingField[] => {
    if (!node || typeof node !== 'object' || Array.isArray(node)) {
      return []
    }
    const objectNode = node as Record<string, unknown>
    const properties = objectNode.properties
    if (!properties || typeof properties !== 'object' || Array.isArray(properties)) {
      return []
    }
    const required = new Set(Array.isArray(objectNode.required) ? objectNode.required.map(String) : [])
    return Object.entries(properties as Record<string, unknown>).flatMap(([key, child]) => {
      const path = `${prefix}.${key}`
      const field: MappingField = {
        path,
        type: schemaTypeLabel(child),
        required: required.has(key),
      }
      return [field, ...collect(child, path)]
    })
  }

  return collect(schema?.schema, 'input')
}

export function findInputRowValue(rows: InputRow[], key: string) {
  return rows.find((row) => row.key === key)?.value ?? ''
}

export function upsertInputRow(rows: InputRow[], key: string, value: string, options?: { removeWhenBlank?: boolean }) {
  if (options?.removeWhenBlank && !value.trim()) {
    return rows.filter((row) => row.key !== key)
  }

  const existingRow = rows.find((row) => row.key === key)
  if (existingRow) {
    return rows.map((row) => (row.id === existingRow.id ? { ...row, value } : row))
  }

  return [...rows, makeInputRow(key, value)]
}

export function formatStructuredEditorValue(value: unknown) {
  if (value === undefined || value === null || value === '') {
    return ''
  }
  if (typeof value === 'string') {
    return value
  }
  return JSON.stringify(value, null, 2)
}

export function formatStringListValue(value: unknown) {
  if (!Array.isArray(value)) {
    return ''
  }
  return value.map((item) => String(item)).join(', ')
}

function orderedPrecedingNodes(nodes: Node[], edges: Edge[], currentNodeID: string): ActivityFlowNode[] {
  const nodeMap = new Map(nodes.map((node) => [node.id, node]))
  const outgoing = new Map<string, string[]>()
  for (const edge of edges) {
    outgoing.set(edge.source, [...(outgoing.get(edge.source) ?? []), edge.target])
  }

  const orderedNodes: ActivityFlowNode[] = []
  const visited = new Set<string>()
  let currentID = startNodeID
  while (!visited.has(currentID) && currentID !== currentNodeID) {
    visited.add(currentID)
    const nextTargets = outgoing.get(currentID) ?? []
    if (nextTargets.length === 0) {
      break
    }
    const nextID = nextTargets[0]
    if (nextID === currentNodeID || nextID === endNodeID) {
      break
    }
    const nextNode = nodeMap.get(nextID)
    if (nextNode?.type === 'activity') {
      orderedNodes.push(nextNode as ActivityFlowNode)
    }
    currentID = nextID
  }
  return orderedNodes
}

function describeInputField(field: MappingField) {
  const details = ['Start input']
  if (field.type) details.push(field.type)
  if (field.required) details.push('required')
  return `${details.join(' · ')}.`
}

export function collectContextReferences(nodes: Node[], edges: Edge[], currentNodeID: string, inputFields: MappingField[]): ContextReference[] {
  const orderedPreviousNodes = orderedPrecedingNodes(nodes, edges, currentNodeID)

  const references: ContextReference[] = inputFields.map((field) => ({
    label: field.path,
    template: `{{${field.path}}}`,
    description: describeInputField(field),
  }))

  for (const previousNode of orderedPreviousNodes) {
    const stepName = previousNode.data.label.trim()
    if (!stepName) {
      continue
    }
    const seenKeys = new Set<string>()
    for (const row of previousNode.data.inputRows) {
      const key = row.key.trim()
      if (!key || seenKeys.has(key)) {
        continue
      }
      seenKeys.add(key)
      references.push({
        label: `${stepName}.${key}`,
        template: `{{steps.${stepName}.${key}}}`,
        description: 'Common field path based on this step configuration. Adjust deeper fields as needed.',
      })
    }
  }

  return references
}

export function getPrecedingSteps(
  nodeId: string,
  nodes: Node[],
  edges: Edge[],
  activitiesByName: Map<string, WorkflowActivity>,
): PrecedingStep[] {
  const nodeMap = new Map(nodes.map((n) => [n.id, n]))

  const incoming = new Map<string, string[]>()
  for (const edge of edges) {
    incoming.set(edge.target, [...(incoming.get(edge.target) ?? []), edge.source])
  }
  const ancestors = new Set<string>()
  const queue = [nodeId]
  while (queue.length > 0) {
    const current = queue.shift()!
    for (const src of incoming.get(current) ?? []) {
      if (!ancestors.has(src)) {
        ancestors.add(src)
        queue.push(src)
      }
    }
  }

  const outgoing = new Map<string, string[]>()
  for (const edge of edges) {
    outgoing.set(edge.source, [...(outgoing.get(edge.source) ?? []), edge.target])
  }
  const result: PrecedingStep[] = []
  const visited = new Set<string>()
  const fwdQueue = [startNodeID]
  while (fwdQueue.length > 0) {
    const current = fwdQueue.shift()!
    if (visited.has(current) || current === nodeId) continue
    visited.add(current)
    const node = nodeMap.get(current)
    if (node?.type === 'activity') {
      const data = (node as ActivityFlowNode).data
      const activity = activitiesByName.get(data.activityName)
      const stepName = data.label.trim()
      if (!stepName) {
        continue
      }
      result.push({
        name: stepName,
        activityName: data.activityName,
        exampleOutput: activity?.exampleOutput,
      })
    }
    for (const target of outgoing.get(current) ?? []) {
      if (ancestors.has(target) || target === nodeId) {
        fwdQueue.push(target)
      }
    }
  }
  return result
}

/**
 * The optional exponential-backoff fields of a step's retry policy, leaving
 * out default values so documents of steps that don't use them stay unchanged.
 */
export function optionalBackoffFields(retry: {
  backoffMultiplier?: number
  maxBackoffSeconds?: number
  jitter?: boolean
} | undefined): { backoffMultiplier?: number; maxBackoffSeconds?: number; jitter?: boolean } {
  const multiplier = Number(retry?.backoffMultiplier) || 0
  const maxBackoff = Math.max(0, Math.floor(Number(retry?.maxBackoffSeconds) || 0))
  return {
    backoffMultiplier: multiplier > 1 ? multiplier : undefined,
    maxBackoffSeconds: maxBackoff > 0 ? maxBackoff : undefined,
    jitter: retry?.jitter ? true : undefined,
  }
}

// ---- Change classification: what kind of save a designer edit needs ----

export type WorkflowChangeKind = 'none' | 'layout' | 'definition'

function sortedValue(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(sortedValue)
  }
  if (!value || typeof value !== 'object') {
    return value
  }
  return Object.fromEntries(
    Object.entries(value)
      .filter(([, entryValue]) => entryValue !== undefined)
      .sort(([left], [right]) => left.localeCompare(right))
      .map(([key, entryValue]) => [key, sortedValue(entryValue)]),
  )
}

function normalizeOptionalObject(value: unknown) {
  if (value == null) {
    return undefined
  }
  if (typeof value === 'object' && !Array.isArray(value) && Object.keys(value).length === 0) {
    return undefined
  }
  return value
}

function normalizeStepTransitions(transitions: WorkflowStepTransition[] | null | undefined) {
  if (transitions == null) {
    return undefined
  }
  return transitions.map((transition) => ({
    to: transition.to,
    label: transition.label || undefined,
    condition: transition.condition
      ? {
          path: transition.condition.path,
          operator: transition.condition.operator,
          value: transition.condition.value,
        }
      : undefined,
  }))
}

export function comparableDocument(document: WorkflowDefinitionDocument, includeLayout: boolean): WorkflowDefinitionDocument {
  return {
    name: document.name,
    description: document.description,
    startSchemaId: document.startSchemaId || undefined,
    endSchemaId: document.endSchemaId || undefined,
    endOutput: normalizeOptionalObject(document.endOutput),
    steps: document.steps.map((step) => ({
      name: step.name,
      activity: step.activity,
      input: normalizeOptionalObject(step.input),
      retry: {
        maxAttempts: step.retry?.maxAttempts ?? 1,
        backoffSeconds: step.retry?.backoffSeconds ?? 0,
        ...optionalBackoffFields(step.retry),
      },
      layout: includeLayout ? step.layout : undefined,
      transitions: normalizeStepTransitions(step.transitions as WorkflowStepTransition[] | null | undefined),
    })),
  }
}

function documentSignature(document: WorkflowDefinitionDocument, includeLayout: boolean) {
  return JSON.stringify(sortedValue(comparableDocument(document, includeLayout)))
}

export function classifyWorkflowChange(currentDocument: WorkflowDefinitionDocument | undefined, nextDocument: WorkflowDefinitionDocument): WorkflowChangeKind {
  if (!currentDocument) {
    return 'definition'
  }
  if (documentSignature(currentDocument, true) === documentSignature(nextDocument, true)) {
    return 'none'
  }
  if (documentSignature(currentDocument, false) === documentSignature(nextDocument, false)) {
    return 'layout'
  }
  return 'definition'
}
