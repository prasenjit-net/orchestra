import type { Edge, Node } from '@xyflow/react'
import { describe, expect, it } from 'vitest'
import type { JSONSchemaDocument, WorkflowActivity, WorkflowDefinitionDocument, WorkflowStepTransition } from '../types'
import {
  activityDisplayName,
  buildGraphFromDefinition,
  buildInputPayload,
  classifyWorkflowChange,
  collectContextReferences,
  compileDocument,
  endNodeID,
  formatCategory,
  formatStringListValue,
  formatStructuredEditorValue,
  getPrecedingSteps,
  initialGraph,
  makeInputRow,
  makeStepName,
  optionalBackoffFields,
  outputRowsFromSchema,
  parseValue,
  rowsFromInput,
  schemaMappingFields,
  schemaPropertyNames,
  startNodeID,
  textValue,
  toStepID,
  upsertInputRow,
  validateStepName,
  type ActivityNodeData,
  type InputRow,
} from './workflowDesignerModel'

const linearDefinition: WorkflowDefinitionDocument = {
  name: 'Linear workflow',
  description: 'Two sequential activities',
  startSchemaId: 'request',
  endSchemaId: 'result',
  endOutput: { value: '{{steps.finish.output}}' },
  steps: [
    {
      name: 'prepare',
      activity: 'script',
      input: { items: ['one', 'two'], limit: 4, dryRun: false, request: '{{input.request}}' },
      retry: { maxAttempts: 3, backoffSeconds: 5 },
      layout: { x: 260, y: 100 },
    },
    {
      name: 'finish',
      activity: 'noop',
      input: {},
      retry: { maxAttempts: 1, backoffSeconds: 0 },
      layout: { x: 540, y: 220 },
    },
  ],
}

function withFirstTransitions(transitions: WorkflowStepTransition[]): WorkflowDefinitionDocument {
  const [first, ...remaining] = linearDefinition.steps
  return { ...linearDefinition, steps: [{ ...first, transitions }, ...remaining] }
}

function loadDefinition(definition: WorkflowDefinitionDocument) {
  const graph = buildGraphFromDefinition(definition, new Map())
  return {
    ...graph,
    compile: (edges = graph.edges) => compileDocument(definition.name, definition.description, graph.nodes, edges, {
      startSchemaId: definition.startSchemaId,
      endSchemaId: definition.endSchemaId,
      endOutputRows: rowsFromInput(definition.endOutput),
    }),
  }
}

describe('workflow designer graph compilation', () => {
  it('round-trips implicit sequencing, step settings, and schema bindings', () => {
    const { edges, compile } = loadDefinition(linearDefinition)

    expect(edges).toEqual([
      expect.objectContaining({ source: startNodeID, target: 'step-1' }),
      expect.objectContaining({ source: 'step-1', target: 'step-2', data: { implicit: true } }),
      expect.objectContaining({ source: 'step-2', target: endNodeID, data: { implicit: true } }),
    ])
    expect(compile()).toEqual(linearDefinition)
  })

  it('preserves conditional branch order, an explicit End target, and an empty transition list', () => {
    const firstTransitions = [
      { to: 'finish', label: 'Ready', condition: { path: 'input.ready', operator: 'eq', value: true } },
      { to: '__end__', label: 'Skip' },
    ]
    const definition = withFirstTransitions(firstTransitions)
    definition.steps[1] = { ...definition.steps[1], transitions: [] }
    const { edges, compile } = loadDefinition(definition)

    expect(edges.filter((edge) => edge.source === 'step-1').map((edge) => edge.target))
      .toEqual(['step-2', endNodeID])
    expect(edges.some((edge) => edge.source === 'step-2')).toBe(false)
    expect(compile()).toEqual(definition)
  })

  it('rejects activities disconnected from Start', () => {
    const { edges, compile } = loadDefinition(linearDefinition)

    expect(() => compile(edges.filter((edge) => edge.target !== 'step-2')))
      .toThrow('All activity nodes must be reachable from Start.')
  })

  it.each([
    { case: 'no default', conditions: [{ path: 'input.ready', operator: 'eq', value: true }, { path: 'input.ready', operator: 'eq', value: false }] },
    { case: 'two defaults', conditions: [undefined, undefined] },
  ])('rejects a branch with $case', ({ conditions }) => {
    const definition = withFirstTransitions([
      { to: 'finish', condition: conditions[0] },
      { to: '__end__', condition: conditions[1] },
    ])

    expect(() => loadDefinition(definition).compile()).toThrow('needs exactly one default edge without a condition')
  })
})


describe('workflow designer change classification and validation', () => {
  it('treats an unchanged round trip as no change', () => {
    const { compile } = loadDefinition(linearDefinition)
    expect(classifyWorkflowChange(linearDefinition, compile())).toBe('none')
  })

  it('classifies layout-only moves separately from definition edits', () => {
    const { nodes, edges } = loadDefinition(linearDefinition)
    const compileWith = (changed: Node[]) => compileDocument(linearDefinition.name, linearDefinition.description, changed, edges, {
      startSchemaId: linearDefinition.startSchemaId,
      endSchemaId: linearDefinition.endSchemaId,
      endOutputRows: rowsFromInput(linearDefinition.endOutput),
    })
    const moved = nodes.map((node) => (node.id === 'step-2' ? { ...node, position: { x: 999, y: 10 } } : node))
    expect(classifyWorkflowChange(linearDefinition, compileWith(moved))).toBe('layout')
    const moreAttempts = nodes.map((node) =>
      node.id === 'step-2' ? { ...node, data: { ...(node.data as ActivityNodeData), maxAttempts: 5 } } : node,
    )
    expect(classifyWorkflowChange(linearDefinition, compileWith(moreAttempts))).toBe('definition')
    expect(classifyWorkflowChange(undefined, compileWith(nodes))).toBe('definition')
  })

  it('round-trips the optional retry backoff fields', () => {
    const definition: WorkflowDefinitionDocument = {
      ...linearDefinition,
      steps: [
        { ...linearDefinition.steps[0], retry: { maxAttempts: 4, backoffSeconds: 2, backoffMultiplier: 3, maxBackoffSeconds: 60, jitter: true } },
        linearDefinition.steps[1],
      ],
    }
    const compiled = loadDefinition(definition).compile()
    expect(compiled.steps[0].retry).toEqual(definition.steps[0].retry)
    expect(classifyWorkflowChange(definition, compiled)).toBe('none')
  })

  it('connects start straight to end for an empty definition', () => {
    const { edges } = buildGraphFromDefinition({ name: 'Empty', description: '', steps: [] }, new Map())
    expect(edges.map((edge) => [edge.source, edge.target])).toEqual([[startNodeID, endNodeID]])
  })

  it('requires a name and at least one activity', () => {
    const { nodes, edges } = loadDefinition(linearDefinition)
    expect(() => compileDocument('  ', '', nodes, edges, { endOutputRows: [] })).toThrow('Workflow name is required.')
    const empty = initialGraph()
    expect(() => compileDocument('Empty', '', empty.nodes, empty.edges, { endOutputRows: [] })).toThrow('Add at least one activity node')
  })

  it('requires exactly one default edge when a step branches', () => {
    const branching = withFirstTransitions([
      { to: 'finish', label: 'ok', condition: { path: 'steps.prepare.ok', operator: 'truthy' } },
      { to: '__end__', label: 'otherwise' },
    ])
    const { edges, compile } = loadDefinition(branching)
    const allConditional = edges.map((edge) =>
      edge.source === 'step-1' ? { ...edge, data: { ...edge.data, condition: { path: 'x', operator: 'truthy' } } } : edge,
    )
    expect(() => compile(allConditional)).toThrow('needs exactly one default edge')
  })
})

function schemaDocument(schema: Record<string, unknown>): JSONSchemaDocument {
  return { id: 'schema-1', name: 'Schema', description: '', schema, createdAt: '', updatedAt: '' }
}

function rowsAsPairs(rows: InputRow[]) {
  return rows.map((row) => [row.key, row.value])
}

function activityNode(id: string, label: string, activityName = 'noop', inputRows: InputRow[] = []): Node<ActivityNodeData, 'activity'> {
  return {
    id,
    type: 'activity',
    position: { x: 0, y: 0 },
    data: {
      label,
      activityName,
      description: '',
      inputRows,
      maxAttempts: 1,
      backoffSeconds: 0,
      backoffMultiplier: 1,
      maxBackoffSeconds: 0,
      jitter: false,
    },
  }
}

function boundary(id: string): Node {
  return { id, type: 'boundary', position: { x: 0, y: 0 }, data: { label: id } }
}

function edge(source: string, target: string): Edge {
  return { id: `${source}->${target}`, source, target }
}

describe('step names', () => {
  it('normalizes free text into a step id', () => {
    expect(toStepID('  Send Email!  ')).toBe('send-email')
    expect(toStepID('a__b--c')).toBe('a__b-c')
    expect(toStepID('---')).toBe('')
  })

  it('makes unique, valid step names from a seed', () => {
    const name = makeStepName('HTTP Request')
    expect(name).toMatch(/^http-request-[0-9a-f]{4}$/)
    expect(() => validateStepName(name)).not.toThrow()
    expect(makeStepName('***')).toMatch(/^step-[0-9a-f]{4}$/)
  })

  it('rejects empty names and names with invalid characters', () => {
    expect(() => validateStepName('')).toThrow('Each step needs a name.')
    expect(() => validateStepName('Has Spaces')).toThrow(/lowercase letters/)
    expect(() => validateStepName('ok_name-1')).not.toThrow()
  })
})

describe('display helpers', () => {
  it('formats categories and activity names', () => {
    expect(formatCategory('')).toBe('General')
    expect(formatCategory('human_in-loop')).toBe('Human In Loop')
    expect(activityDisplayName({ name: 'http-request', displayName: '  ' })).toBe('Http Request')
    expect(activityDisplayName({ name: 'http-request', displayName: 'HTTP request' })).toBe('HTTP request')
  })

  it('formats structured and list values for editors', () => {
    expect(formatStructuredEditorValue(undefined)).toBe('')
    expect(formatStructuredEditorValue('raw')).toBe('raw')
    expect(formatStructuredEditorValue({ a: 1 })).toBe('{\n  "a": 1\n}')
    expect(formatStringListValue(['a', 2])).toBe('a, 2')
    expect(formatStringListValue('not a list')).toBe('')
  })
})

describe('input rows and payloads', () => {
  it('parses scalar, JSON and template values', () => {
    expect(parseValue('  ')).toBe('')
    expect(parseValue('true')).toBe(true)
    expect(parseValue('false')).toBe(false)
    expect(parseValue('null')).toBeNull()
    expect(parseValue('-12.5')).toBe(-12.5)
    expect(parseValue('{"a":[1,2]}')).toEqual({ a: [1, 2] })
    expect(parseValue('"quoted"')).toBe('quoted')
    expect(parseValue('{not json')).toBe('{not json')
    expect(parseValue('{{steps.fetch.body}}')).toBe('{{steps.fetch.body}}')
    expect(parseValue('12px')).toBe('12px')
  })

  it('builds a payload from rows, skipping blank keys', () => {
    const rows = [makeInputRow('url', 'https://example.com'), makeInputRow(' timeout ', '10'), makeInputRow('', 'ignored')]
    expect(buildInputPayload(rows)).toEqual({ url: 'https://example.com', timeout: 10 })
  })

  it('turns step input back into rows, falling back to the example input', () => {
    expect(rowsAsPairs(rowsFromInput({ count: 3, tags: ['a'] }))).toEqual([['count', '3'], ['tags', '["a"]']])
    expect(rowsAsPairs(rowsFromInput(undefined, { url: '' }))).toEqual([['url', '']])
    expect(rowsAsPairs(rowsFromInput('plain'))).toEqual([['value', 'plain']])
    expect(rowsAsPairs(rowsFromInput(undefined))).toEqual([['', '']])
  })

  it('round-trips rows through a payload', () => {
    const input = { url: 'https://example.com', retries: 2, enabled: false, headers: { a: 'b' } }
    expect(buildInputPayload(rowsFromInput(input))).toEqual(input)
  })

  it('upserts and removes rows by key', () => {
    const rows = [makeInputRow('a', '1')]
    const updated = upsertInputRow(rows, 'a', '2')
    expect(rowsAsPairs(updated)).toEqual([['a', '2']])
    expect(updated[0].id).toBe(rows[0].id)
    expect(rowsAsPairs(upsertInputRow(rows, 'b', '3'))).toEqual([['a', '1'], ['b', '3']])
    expect(upsertInputRow(rows, 'a', '  ', { removeWhenBlank: true })).toEqual([])
  })
})

describe('schema helpers', () => {
  const schema = schemaDocument({
    type: 'object',
    required: ['name'],
    properties: {
      name: { type: 'string' },
      address: { type: 'object', properties: { city: { type: ['string', 'null'] } } },
    },
  })

  it('lists top-level properties and maps them to output rows', () => {
    expect(schemaPropertyNames(schema)).toEqual(['name', 'address'])
    expect(rowsAsPairs(outputRowsFromSchema(schema))).toEqual([['name', '{{last.name}}'], ['address', '{{last.address}}']])
    expect(rowsAsPairs(outputRowsFromSchema(undefined))).toEqual([['result', '{{last}}']])
  })

  it('produces nested mapping fields with types and required flags', () => {
    expect(schemaMappingFields(schema)).toEqual([
      { path: 'input.name', type: 'string', required: true },
      { path: 'input.address', type: 'object', required: false },
      { path: 'input.address.city', type: 'string|null', required: false },
    ])
    expect(schemaMappingFields(undefined)).toEqual([])
  })
})

describe('graph helpers', () => {
  // start -> fetch -> transform -> notify -> end
  const fetch = activityNode('n1', 'fetch', 'http-request', [makeInputRow('url', 'x'), makeInputRow('url', 'dup')])
  const transform = activityNode('n2', 'transform', 'transform', [makeInputRow('mapping', '{}')])
  const notify = activityNode('n3', 'notify', 'slack')
  const nodes: Node[] = [boundary(startNodeID), fetch, transform, notify, boundary(endNodeID)]
  const edges = [edge(startNodeID, 'n1'), edge('n1', 'n2'), edge('n2', 'n3'), edge('n3', endNodeID)]

  it('offers start input fields and earlier steps as context references', () => {
    const references = collectContextReferences(nodes, edges, 'n3', [{ path: 'input.name', type: 'string', required: true }])
    expect(references.map((reference) => reference.template)).toEqual([
      '{{input.name}}',
      '{{steps.fetch.url}}',
      '{{steps.transform.mapping}}',
    ])
  })

  it('does not offer steps that run after the current one', () => {
    const references = collectContextReferences(nodes, edges, 'n1', [])
    expect(references).toEqual([])
  })

  it('lists preceding steps with their example output', () => {
    const activities = new Map<string, WorkflowActivity>([
      ['http-request', { name: 'http-request', description: '', category: 'integration', exampleOutput: { statusCode: 200 } }],
    ])
    expect(getPrecedingSteps('n3', nodes, edges, activities)).toEqual([
      { name: 'fetch', activityName: 'http-request', exampleOutput: { statusCode: 200 } },
      { name: 'transform', activityName: 'transform', exampleOutput: undefined },
    ])
    expect(getPrecedingSteps('n1', nodes, edges, activities)).toEqual([])
  })
})

describe('optionalBackoffFields', () => {
  it('omits default values so existing documents do not change', () => {
    expect(optionalBackoffFields(undefined)).toEqual({ backoffMultiplier: undefined, maxBackoffSeconds: undefined, jitter: undefined })
    expect(JSON.stringify(optionalBackoffFields({ backoffMultiplier: 1, maxBackoffSeconds: 0, jitter: false }))).toBe('{}')
  })

  it('keeps values that change behavior', () => {
    expect(optionalBackoffFields({ backoffMultiplier: 2.5, maxBackoffSeconds: 90.7, jitter: true })).toEqual({
      backoffMultiplier: 2.5,
      maxBackoffSeconds: 90,
      jitter: true,
    })
  })
})

describe('textValue', () => {
  it('renders unknown input values as editable text', () => {
    expect(textValue('plain')).toBe('plain')
    expect(textValue(42)).toBe('42')
    expect(textValue(false)).toBe('false')
    expect(textValue({ a: 1 })).toBe('{"a":1}')
    expect(textValue(['x'])).toBe('["x"]')
  })

  it('uses the fallback only for missing values', () => {
    expect(textValue(undefined)).toBe('')
    expect(textValue(null, 'eq')).toBe('eq')
    expect(textValue('', 'eq')).toBe('')
    expect(textValue(0, 'eq')).toBe('0')
  })
})
