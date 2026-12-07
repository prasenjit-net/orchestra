import type { JSONSchemaDocument } from '../types'

export type SchemaNodeType = 'object' | 'array' | 'string' | 'number' | 'integer' | 'boolean' | 'null'

export interface SchemaNode {
  id: string
  name: string
  type: SchemaNodeType
  title: string
  description: string
  required: boolean
  format: string
  enumValues: string
  defaultValue: string
  constValue: string
  refEnabled: boolean
  ref: string
  refSchemaId: string
  refOnly: boolean
  schemaId: string
  comment: string
  examples: string
  extraKeywords: string
  pattern: string
  minimum: string
  maximum: string
  exclusiveMinimum: string
  exclusiveMaximum: string
  multipleOf: string
  minLength: string
  maxLength: string
  minItems: string
  maxItems: string
  minProperties: string
  maxProperties: string
  deprecated: boolean
  readOnly: boolean
  writeOnly: boolean
  uniqueItems: boolean
  additionalProperties: boolean
  children: SchemaNode[]
  item?: SchemaNode
}

export interface VisibleNode {
  node: SchemaNode
  depth: number
  path: string[]
  parentType?: SchemaNodeType
}

export const schemaTypes: SchemaNodeType[] = ['object', 'array', 'string', 'number', 'integer', 'boolean', 'null']
const numberFormats = new Set([
  'minimum',
  'maximum',
  'exclusiveMinimum',
  'exclusiveMaximum',
  'multipleOf',
  'minLength',
  'maxLength',
  'minItems',
  'maxItems',
  'minProperties',
  'maxProperties',
])
const knownSchemaKeywords = new Set([
  '$schema',
  '$id',
  '$comment',
  '$ref',
  'type',
  'title',
  'description',
  'format',
  'enum',
  'default',
  'const',
  'examples',
  'pattern',
  'minimum',
  'maximum',
  'exclusiveMinimum',
  'exclusiveMaximum',
  'multipleOf',
  'minLength',
  'maxLength',
  'minItems',
  'maxItems',
  'minProperties',
  'maxProperties',
  'uniqueItems',
  'additionalProperties',
  'deprecated',
  'readOnly',
  'writeOnly',
  'properties',
  'required',
  'items',
])

function makeId() {
  return `node-${crypto.randomUUID()}`
}

export function defaultNode(name: string, type: SchemaNodeType, required = false): SchemaNode {
  return {
    id: makeId(),
    name,
    type,
    title: '',
    description: '',
    required,
    format: '',
    enumValues: '',
    defaultValue: '',
    constValue: '',
    refEnabled: false,
    ref: '',
    refSchemaId: '',
    refOnly: false,
    schemaId: '',
    comment: '',
    examples: '',
    extraKeywords: '',
    pattern: '',
    minimum: '',
    maximum: '',
    exclusiveMinimum: '',
    exclusiveMaximum: '',
    multipleOf: '',
    minLength: '',
    maxLength: '',
    minItems: '',
    maxItems: '',
    minProperties: '',
    maxProperties: '',
    deprecated: false,
    readOnly: false,
    writeOnly: false,
    uniqueItems: false,
    additionalProperties: true,
    children: [],
    item: type === 'array' ? defaultNode('items', 'string') : undefined,
  }
}

export function emptyRoot() {
  const root = defaultNode('root', 'object')
  root.title = 'Root schema'
  return root
}

export function asRecord(value: unknown): Record<string, unknown> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined
  return value as Record<string, unknown>
}

function detectType(schema: Record<string, unknown>): SchemaNodeType {
  const type = schema.type
  if (typeof type === 'string' && schemaTypes.includes(type as SchemaNodeType)) {
    return type as SchemaNodeType
  }
  if (asRecord(schema.properties)) return 'object'
  if (schema.items) return 'array'
  return 'object'
}

function stringifyLoose(value: unknown) {
  if (value === undefined) return ''
  if (typeof value === 'string') return value
  return JSON.stringify(value)
}

function enumToText(value: unknown) {
  if (!Array.isArray(value)) return ''
  return value.map((item) => stringifyLoose(item)).join(', ')
}

function extraKeywordsFromSchema(schema: Record<string, unknown>) {
  const extra = Object.fromEntries(Object.entries(schema).filter(([key]) => !knownSchemaKeywords.has(key)))
  return Object.keys(extra).length ? JSON.stringify(extra, null, 2) : ''
}

function schemaString(schema: Record<string, unknown>, key: string) {
  const value = schema[key]
  return typeof value === 'string' ? value : ''
}

function applyTextMetadata(node: SchemaNode, schema: Record<string, unknown>) {
  node.title = schemaString(schema, 'title')
  node.description = schemaString(schema, 'description')
  node.format = schemaString(schema, 'format')
  node.schemaId = schemaString(schema, '$id')
  node.comment = schemaString(schema, '$comment')
  node.pattern = schemaString(schema, 'pattern')
}

function applyReferenceMetadata(node: SchemaNode, schema: Record<string, unknown>) {
  node.ref = schemaString(schema, '$ref')
  node.refEnabled = Boolean(node.ref)
  node.refOnly = Boolean(node.ref) && Object.keys(schema).every((key) => ['$ref', 'title', 'description', '$comment'].includes(key))
}

function applyNumericMetadata(node: SchemaNode, schema: Record<string, unknown>) {
  for (const key of numberFormats) {
    const value = schema[key]
    if (typeof value === 'number') {
      node[key as keyof Pick<SchemaNode, 'minimum' | 'maximum' | 'exclusiveMinimum' | 'exclusiveMaximum' | 'multipleOf' | 'minLength' | 'maxLength' | 'minItems' | 'maxItems' | 'minProperties' | 'maxProperties'>] = String(value)
    }
  }
}

function applyNodeStructure(node: SchemaNode, schema: Record<string, unknown>) {
  if (node.type === 'object') {
    const properties = asRecord(schema.properties) ?? {}
    const requiredFields = Array.isArray(schema.required) ? schema.required.filter((item): item is string => typeof item === 'string') : []
    node.children = Object.entries(properties)
      .map(([propertyName, propertySchema]) => fromSchema(asRecord(propertySchema) ?? {}, propertyName, requiredFields.includes(propertyName)))
  }
  if (node.type === 'array') {
    node.item = fromSchema(asRecord(schema.items) ?? { type: 'string' }, 'items')
  }
}

export function fromSchema(schema: Record<string, unknown>, name = 'root', required = false): SchemaNode {
  const type = detectType(schema)
  const node = defaultNode(name, type, required)
  applyTextMetadata(node, schema)
  applyReferenceMetadata(node, schema)
  applyNumericMetadata(node, schema)
  node.enumValues = enumToText(schema.enum)
  node.defaultValue = stringifyLoose(schema.default)
  node.constValue = stringifyLoose(schema.const)
  node.examples = Array.isArray(schema.examples) ? JSON.stringify(schema.examples, null, 2) : ''
  node.extraKeywords = extraKeywordsFromSchema(schema)
  node.deprecated = schema.deprecated === true
  node.readOnly = schema.readOnly === true
  node.writeOnly = schema.writeOnly === true
  node.uniqueItems = schema.uniqueItems === true
  node.additionalProperties = schema.additionalProperties !== false

  applyNodeStructure(node, schema)
  return node
}

function parseLoose(text: string): unknown {
  const trimmed = text.trim()
  if (!trimmed) return undefined
  try {
    return JSON.parse(trimmed)
  } catch {
    return trimmed
  }
}

function enumFromText(text: string) {
  return text
    .split(',')
    .map((part) => part.trim())
    .filter(Boolean)
    .map(parseLoose)
}

function parseObject(text: string): Record<string, unknown> | undefined {
  const trimmed = text.trim()
  if (!trimmed) return undefined
  try {
    const parsed = JSON.parse(trimmed)
    return asRecord(parsed)
  } catch {
    return undefined
  }
}

function parseArray(text: string): unknown[] | undefined {
  const trimmed = text.trim()
  if (!trimmed) return undefined
  try {
    const parsed = JSON.parse(trimmed)
    return Array.isArray(parsed) ? parsed : undefined
  } catch {
    return undefined
  }
}

function addNumeric(schema: Record<string, unknown>, key: keyof SchemaNode, value: string) {
  if (!value.trim()) return
  const parsed = Number(value)
  if (Number.isFinite(parsed)) {
    schema[key as string] = parsed
  }
}

export function schemaReferenceValue(schema: JSONSchemaDocument) {
  const schemaId = schema.schema.$id
  return typeof schemaId === 'string' && schemaId.trim() ? schemaId.trim() : `orchestra://json-schemas/${schema.id}`
}

export function findSchemaByRef(schemas: JSONSchemaDocument[], ref: string) {
  const trimmed = ref.trim()
  if (!trimmed) return undefined
  return schemas.find((schema) => schemaReferenceValue(schema) === trimmed || `orchestra://json-schemas/${schema.id}` === trimmed)
}

function addOptionalText(schema: Record<string, unknown>, key: string, value: string) {
  if (value.trim()) schema[key] = value.trim()
}

function addCommonKeywords(schema: Record<string, unknown>, node: SchemaNode, isRoot: boolean) {
  if (isRoot) schema.$schema = 'https://json-schema.org/draft/2020-12/schema'
  schema.type = node.type
  if (node.refEnabled) addOptionalText(schema, '$ref', node.ref)
  if (isRoot) addOptionalText(schema, '$id', node.schemaId)
  addOptionalText(schema, '$comment', node.comment)
  addOptionalText(schema, 'title', node.title)
  addOptionalText(schema, 'description', node.description)
  addOptionalText(schema, 'format', node.format)
  if (node.enumValues.trim()) schema.enum = enumFromText(node.enumValues)
  const examples = parseArray(node.examples)
  if (examples) schema.examples = examples
  const defaultValue = parseLoose(node.defaultValue)
  if (defaultValue !== undefined) schema.default = defaultValue
  const constValue = parseLoose(node.constValue)
  if (constValue !== undefined) schema.const = constValue
  if (node.deprecated) schema.deprecated = true
  if (node.readOnly) schema.readOnly = true
  if (node.writeOnly) schema.writeOnly = true
}

function addObjectKeywords(schema: Record<string, unknown>, node: SchemaNode) {
  const properties: Record<string, unknown> = {}
  const required = node.children.filter((child) => child.required).map((child) => child.name.trim()).filter(Boolean)
  for (const child of node.children) {
    const key = child.name.trim()
    if (key) properties[key] = toSchema(child)
  }
  schema.properties = properties
  if (required.length > 0) schema.required = required
  schema.additionalProperties = node.additionalProperties
  addNumeric(schema, 'minProperties', node.minProperties)
  addNumeric(schema, 'maxProperties', node.maxProperties)
}

function addArrayKeywords(schema: Record<string, unknown>, node: SchemaNode) {
  schema.items = toSchema(node.item ?? defaultNode('items', 'string'))
  addNumeric(schema, 'minItems', node.minItems)
  addNumeric(schema, 'maxItems', node.maxItems)
  if (node.uniqueItems) schema.uniqueItems = true
}

function addStringKeywords(schema: Record<string, unknown>, node: SchemaNode) {
  addOptionalText(schema, 'pattern', node.pattern)
  addNumeric(schema, 'minLength', node.minLength)
  addNumeric(schema, 'maxLength', node.maxLength)
}

function addNumberKeywords(schema: Record<string, unknown>, node: SchemaNode) {
  addNumeric(schema, 'minimum', node.minimum)
  addNumeric(schema, 'maximum', node.maximum)
  addNumeric(schema, 'exclusiveMinimum', node.exclusiveMinimum)
  addNumeric(schema, 'exclusiveMaximum', node.exclusiveMaximum)
  addNumeric(schema, 'multipleOf', node.multipleOf)
}

export function toSchema(node: SchemaNode, isRoot = false): Record<string, unknown> {
  const schema: Record<string, unknown> = parseObject(node.extraKeywords) ?? {}
  if (node.refEnabled && node.ref.trim() && node.refOnly) {
    const refSchema: Record<string, unknown> = { $ref: node.ref.trim() }
    if (node.title.trim()) refSchema.title = node.title.trim()
    if (node.description.trim()) refSchema.description = node.description.trim()
    if (node.comment.trim()) refSchema.$comment = node.comment.trim()
    return refSchema
  }
  addCommonKeywords(schema, node, isRoot)
  if (node.type === 'object') addObjectKeywords(schema, node)
  if (node.type === 'array') addArrayKeywords(schema, node)
  if (node.type === 'string') addStringKeywords(schema, node)
  if (node.type === 'number' || node.type === 'integer') addNumberKeywords(schema, node)

  return schema
}

export function updateNode(root: SchemaNode, id: string, updater: (node: SchemaNode) => SchemaNode): SchemaNode {
  if (root.id === id) return updater(root)
  const nextChildren = root.children.map((child) => updateNode(child, id, updater))
  const nextItem = root.item ? updateNode(root.item, id, updater) : undefined
  return { ...root, children: nextChildren, item: nextItem }
}

export function findNode(root: SchemaNode, id: string): SchemaNode | undefined {
  if (root.id === id) return root
  for (const child of root.children) {
    const found = findNode(child, id)
    if (found) return found
  }
  return root.item ? findNode(root.item, id) : undefined
}

export function removeNode(root: SchemaNode, id: string): SchemaNode {
  let item = root.item
  if (item?.id === id) item = undefined
  else if (item) item = removeNode(item, id)
  return {
    ...root,
    children: root.children.filter((child) => child.id !== id).map((child) => removeNode(child, id)),
    item,
  }
}

function cloneNodeWithNewIds(node: SchemaNode): SchemaNode {
  return {
    ...node,
    id: makeId(),
    children: node.children.map(cloneNodeWithNewIds),
    item: node.item ? cloneNodeWithNewIds(node.item) : undefined,
  }
}

function nextCopyName(baseName: string, siblings: SchemaNode[]) {
  const names = new Set(siblings.map((node) => node.name))
  let name = `${baseName}Copy`
  let index = 2
  while (names.has(name)) {
    name = `${baseName}Copy${index}`
    index += 1
  }
  return name
}

export function duplicateNode(root: SchemaNode, id: string): { root: SchemaNode; duplicatedId?: string } {
  const childIndex = root.children.findIndex((child) => child.id === id)
  if (childIndex >= 0) {
    const duplicate = cloneNodeWithNewIds(root.children[childIndex])
    duplicate.name = nextCopyName(duplicate.name, root.children)
    const children = [...root.children]
    children.splice(childIndex + 1, 0, duplicate)
    return { root: { ...root, children }, duplicatedId: duplicate.id }
  }

  let duplicatedId: string | undefined
  const children = root.children.map((child) => {
    const result = duplicateNode(child, id)
    if (result.duplicatedId) duplicatedId = result.duplicatedId
    return result.root
  })
  let item = root.item
  if (item) {
    const result = duplicateNode(item, id)
    if (result.duplicatedId) duplicatedId = result.duplicatedId
    item = result.root
  }
  return { root: { ...root, children, item }, duplicatedId }
}

function nodeMatchesSearch(node: SchemaNode, search: string) {
  const term = search.trim().toLowerCase()
  if (!term) return true
  return [node.name, node.title, node.description, node.type].some((value) => value.toLowerCase().includes(term))
}

function subtreeMatchesSearch(node: SchemaNode, search: string): boolean {
  return nodeMatchesSearch(node, search) || node.children.some((child) => subtreeMatchesSearch(child, search)) || (!!node.item && subtreeMatchesSearch(node.item, search))
}

export function collectVisible(root: SchemaNode, expanded: Set<string>, depth = 0, path: string[] = [], parentType?: SchemaNodeType, search = ''): VisibleNode[] {
  if (search.trim() && !subtreeMatchesSearch(root, search)) return []
  const rows: VisibleNode[] = [{ node: root, depth, path, parentType }]
  if (!expanded.has(root.id) && !search.trim()) return rows
  for (const child of root.children) {
    rows.push(...collectVisible(child, expanded, depth + 1, [...path, child.name], root.type, search))
  }
  if (root.item) {
    rows.push(...collectVisible(root.item, expanded, depth + 1, [...path, 'items'], root.type, search))
  }
  return rows
}

export function countNodes(root: SchemaNode): number {
  return 1 + root.children.reduce((total, child) => total + countNodes(child), 0) + (root.item ? countNodes(root.item) : 0)
}

export function nextFieldName(node: SchemaNode) {
  const names = new Set(node.children.map((child) => child.name))
  let index = node.children.length + 1
  while (names.has(`field${index}`)) index += 1
  return `field${index}`
}

export function referenceSelectLabel(isLoading: boolean, schemaCount: number) {
  if (isLoading) return 'Loading schemas...'
  if (schemaCount > 0) return 'Manual reference'
  return 'No other schemas available'
}

export function schemaIssueSummary(issueCount: number) {
  if (issueCount === 0) return 'Schema checks passed'
  const suffix = issueCount === 1 ? '' : 's'
  return `${issueCount} schema issue${suffix}`
}

export function getReferenceWarnings(node: SchemaNode, schemas: JSONSchemaDocument[], currentSchemaId?: string) {
  if (!node.refEnabled) return []
  const warnings: string[] = []
  if (!node.ref.trim()) {
    warnings.push('Choose an existing schema or enter a manual reference.')
  }
  if (currentSchemaId && node.ref.includes(currentSchemaId)) {
    warnings.push('This node appears to reference the schema currently being edited.')
  }
  const matched = findSchemaByRef(schemas, node.ref)
  if (matched && !(typeof matched.schema.$id === 'string' && matched.schema.$id.trim())) {
    warnings.push('Selected schema has no $id, so Orchestra is using a local URI fallback.')
  }
  return warnings
}

function validatePattern(node: SchemaNode, path: string, issues: string[]) {
  if (node.pattern.trim()) {
    try {
      new RegExp(node.pattern)
    } catch {
      issues.push(`${path}: pattern is not a valid regular expression`)
    }
  }
}

function validateRanges(node: SchemaNode, path: string, issues: string[]) {
  const pairs: Array<[string, string, string]> = [
    ['minimum', node.minimum, node.maximum],
    ['exclusiveMinimum', node.exclusiveMinimum, node.exclusiveMaximum],
    ['minLength', node.minLength, node.maxLength],
    ['minItems', node.minItems, node.maxItems],
    ['minProperties', node.minProperties, node.maxProperties],
  ]
  for (const [label, min, max] of pairs) {
    if (min.trim() && max.trim() && Number(min) > Number(max)) {
      issues.push(`${path}: ${label} exceeds the matching maximum`)
    }
  }
}

function validateNumericKeywords(node: SchemaNode, path: string, issues: string[]) {
  for (const [key, value] of Object.entries({
    minimum: node.minimum,
    maximum: node.maximum,
    exclusiveMinimum: node.exclusiveMinimum,
    exclusiveMaximum: node.exclusiveMaximum,
    multipleOf: node.multipleOf,
    minLength: node.minLength,
    maxLength: node.maxLength,
    minItems: node.minItems,
    maxItems: node.maxItems,
    minProperties: node.minProperties,
    maxProperties: node.maxProperties,
  })) {
    if (value.trim() && !Number.isFinite(Number(value))) {
      issues.push(`${path}: ${key} must be numeric`)
    }
  }
  if (node.multipleOf.trim() && Number(node.multipleOf) <= 0) {
    issues.push(`${path}: multipleOf must be greater than zero`)
  }
}

function validateStructuredKeywords(node: SchemaNode, path: string, issues: string[]) {
  if (node.refEnabled && !node.ref.trim()) {
    issues.push(`${path}: $ref is enabled but empty`)
  }
  if (node.examples.trim() && !parseArray(node.examples)) {
    issues.push(`${path}: examples must be a JSON array`)
  }
  if (node.extraKeywords.trim() && !parseObject(node.extraKeywords)) {
    issues.push(`${path}: extra keywords must be a JSON object`)
  }
  if (node.enumValues.trim() && enumFromText(node.enumValues).length === 0) {
    issues.push(`${path}: enum needs at least one value`)
  }
}

export function validateNode(node: SchemaNode, path = 'root', issues: string[] = []) {
  validatePattern(node, path, issues)
  validateRanges(node, path, issues)
  validateNumericKeywords(node, path, issues)
  validateStructuredKeywords(node, path, issues)
  for (const child of node.children) {
    validateNode(child, `${path}.${child.name || '<unnamed>'}`, issues)
  }
  if (node.item) {
    validateNode(node.item, `${path}[]`, issues)
  }
  return issues
}
