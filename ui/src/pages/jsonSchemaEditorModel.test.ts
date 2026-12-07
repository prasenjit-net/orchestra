import { describe, expect, it } from 'vitest'
import {
  collectVisible,
  countNodes,
  defaultNode,
  duplicateNode,
  emptyRoot,
  findNode,
  fromSchema,
  nextFieldName,
  removeNode,
  toSchema,
  updateNode,
  validateNode,
  type SchemaNode,
} from './jsonSchemaEditorModel'

const customerSchema = {
  type: 'object',
  title: 'Customer',
  required: ['email'],
  additionalProperties: false,
  properties: {
    email: { type: 'string', format: 'email', maxLength: 254 },
    age: { type: 'integer', minimum: 0, maximum: 150 },
    tier: { type: 'string', enum: ['free', 'pro'] },
    tags: { type: 'array', items: { type: 'string' }, uniqueItems: true },
    address: {
      type: 'object',
      properties: { city: { type: 'string' } },
    },
  },
}

function childNamed(node: SchemaNode, name: string) {
  const child = node.children.find((candidate) => candidate.name === name)
  if (!child) throw new Error(`no child named ${name}`)
  return child
}

describe('schema ↔ tree conversion', () => {
  it('reads types, required fields and keywords into the tree', () => {
    const root = fromSchema(customerSchema)
    expect(root.type).toBe('object')
    expect(root.children.map((child) => child.name)).toEqual(['email', 'age', 'tier', 'tags', 'address'])
    expect(childNamed(root, 'email').required).toBe(true)
    expect(childNamed(root, 'age').required).toBe(false)
    expect(childNamed(root, 'age').maximum).toBe('150')
    expect(childNamed(root, 'tags').item?.type).toBe('string')
    expect(childNamed(childNamed(root, 'address'), 'city').type).toBe('string')
  })

  it('round-trips a schema through the tree', () => {
    const roundTripped = toSchema(fromSchema(customerSchema), true)
    expect(roundTripped).toMatchObject(customerSchema)
  })

  it('emits required only for required children', () => {
    const root = emptyRoot()
    root.children = [defaultNode('id', 'string', true), defaultNode('note', 'string')]
    const schema = toSchema(root, true)
    expect(schema.required).toEqual(['id'])
    expect(Object.keys(schema.properties as Record<string, unknown>)).toEqual(['id', 'note'])
  })
})

describe('tree operations', () => {
  it('finds, updates and removes nodes by id', () => {
    const root = fromSchema(customerSchema)
    const age = childNamed(root, 'age')
    expect(findNode(root, age.id)?.name).toBe('age')

    const renamed = updateNode(root, age.id, (node) => ({ ...node, name: 'years' }))
    expect(findNode(renamed, age.id)?.name).toBe('years')
    expect(findNode(root, age.id)?.name).toBe('age') // original tree untouched

    const removed = removeNode(root, age.id)
    expect(findNode(removed, age.id)).toBeUndefined()
    expect(countNodes(removed)).toBe(countNodes(root) - 1)
  })

  it('duplicates a node next to the original with new ids and a copy name', () => {
    const root = fromSchema(customerSchema)
    const address = childNamed(root, 'address')
    const { root: next, duplicatedId } = duplicateNode(root, address.id)
    expect(duplicatedId).toBeDefined()
    const copy = findNode(next, duplicatedId!)!
    expect(copy.name).not.toBe('address')
    expect(copy.name).toMatch(/^address/)
    expect(copy.id).not.toBe(address.id)
    expect(copy.children[0].id).not.toBe(address.children[0].id)
    expect(next.children.map((child) => child.name).indexOf(copy.name)).toBe(next.children.findIndex((child) => child.id === address.id) + 1)
  })

  it('suggests a field name that does not collide', () => {
    const root = emptyRoot()
    const first = nextFieldName(root)
    root.children = [defaultNode(first, 'string')]
    expect(nextFieldName(root)).not.toBe(first)
  })

  it('lists only expanded nodes, and filters by search', () => {
    const root = fromSchema(customerSchema)
    const collapsed = collectVisible(root, new Set())
    expect(collapsed.map((entry) => entry.node.name)).toEqual(['root'])

    const expanded = new Set([root.id, childNamed(root, 'address').id])
    const names = collectVisible(root, expanded).map((entry) => entry.node.name)
    expect(names).toEqual(['root', 'email', 'age', 'tier', 'tags', 'address', 'city'])

    const searched = collectVisible(root, expanded, 0, [], undefined, 'city').map((entry) => entry.node.name)
    expect(searched).toContain('city')
    expect(searched).not.toContain('email')
  })
})

describe('validateNode', () => {
  it('accepts a well-formed tree', () => {
    expect(validateNode(fromSchema(customerSchema))).toEqual([])
  })

  it('reports invalid keywords with their path', () => {
    const root = fromSchema(customerSchema)
    const broken = updateNode(root, childNamed(root, 'age').id, (node) => ({
      ...node,
      minimum: '10',
      maximum: '5',
      multipleOf: '0',
      pattern: '([',
      examples: '{"not":"an array"}',
    }))
    const issues = validateNode(broken)
    expect(issues).toEqual(expect.arrayContaining([
      'root.age: minimum exceeds the matching maximum',
      'root.age: multipleOf must be greater than zero',
      'root.age: pattern is not a valid regular expression',
      'root.age: examples must be a JSON array',
    ]))
  })

  it('flags an enabled but empty $ref and non-numeric limits', () => {
    const node = { ...defaultNode('ref', 'string'), refEnabled: true, ref: ' ', maxLength: 'ten' }
    expect(validateNode(node, 'root.ref')).toEqual([
      'root.ref: maxLength must be numeric',
      'root.ref: $ref is enabled but empty',
    ])
  })
})
