import { describe, expect, it } from 'vitest'
import type { WorkflowDefinitionDocument, WorkflowStepTransition } from '../types'
import {
  buildGraphFromDefinition,
  compileDocument,
  endNodeID,
  rowsFromInput,
  startNodeID,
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
