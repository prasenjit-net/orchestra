import type { Edge, Node } from '@xyflow/react'
import { describe, expect, it } from 'vitest'
import type { JSONSchemaDocument, WorkflowActivity } from '../types'
import {
  activityDisplayName,
  buildInputPayload,
  collectContextReferences,
  endNodeID,
  formatCategory,
  formatStringListValue,
  formatStructuredEditorValue,
  getPrecedingSteps,
  makeInputRow,
  makeStepName,
  optionalBackoffFields,
  outputRowsFromSchema,
  parseValue,
  rowsFromInput,
  schemaMappingFields,
  schemaPropertyNames,
  startNodeID,
  toStepID,
  upsertInputRow,
  validateStepName,
  type ActivityNodeData,
  type InputRow,
} from './workflowDesignerModel'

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
