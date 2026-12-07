import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, ChevronRight, Plus, Sparkles, Trash2, X } from 'lucide-react'
import ScriptAssistModal from '../ScriptAssistModal'
import { agentsApi, scriptsApi } from '../../services/api'
import type { Agent, Script } from '../../types'
import ContextExpressionPicker, { type MappingField, type PrecedingStep } from '../ContextExpressionPicker'
import { useFieldId } from './useFieldId'
import { buildInputPayload, findInputRowValue, formatStringListValue, formatStructuredEditorValue, makeID, makeInputRow, parseValue, textValue, toStepID, upsertInputRow, type ActivityFlowNode, type ActivityNodeData, type ContextReference, type InputRow } from '../../pages/workflowDesignerModel'

function ScriptActivityFields({
  node,
  payload,
  setField,
  onUpdate,
}: Readonly<{
  node: ActivityFlowNode
  payload: unknown
  setField: (key: string, value: string, options?: { removeWhenBlank?: boolean }) => void
  onUpdate: (updater: (data: ActivityNodeData) => ActivityNodeData) => void
}>) {
  const fieldId = useFieldId()
  const [savedMode, setSavedMode] = useState(() => Boolean(findInputRowValue(node.data.inputRows, 'scriptId')))
  const [showAssist, setShowAssist] = useState(false)

  const scriptsQuery = useQuery({
    queryKey: ['scripts'],
    queryFn: scriptsApi.list,
  })

  const scripts: Script[] = scriptsQuery.data?.scripts ?? []
  const selectedScript = scripts.find((s) => s.id === findInputRowValue(node.data.inputRows, 'scriptId'))

  const switchToSaved = () => {
    setSavedMode(true)
    onUpdate((data) => ({
      ...data,
      inputRows: data.inputRows.filter((r) => r.key !== 'source'),
    }))
  }

  const switchToInline = () => {
    setSavedMode(false)
    onUpdate((data) => ({
      ...data,
      inputRows: data.inputRows.filter((r) => r.key !== 'scriptId'),
    }))
  }

  const selectScript = (script: Script) => {
    onUpdate((data) => {
      let rows = data.inputRows.filter((r) => r.key !== 'script' && r.key !== 'scriptId')
      rows = upsertInputRow(rows, 'scriptId', script.id)
      if (script.language) rows = upsertInputRow(rows, 'language', script.language)
      if (script.timeoutMs) rows = upsertInputRow(rows, 'timeoutMs', String(script.timeoutMs))
      if (script.exports?.length) rows = upsertInputRow(rows, 'exports', JSON.stringify(script.exports))
      return { ...data, inputRows: rows }
    })
  }

  return (
    <div className="space-y-3">
      {/* Mode toggle */}
      <div className="flex items-center gap-1 rounded-lg border border-gray-200 p-1 dark:border-slate-700">
        <button
          type="button"
          onClick={switchToInline}
          className={`flex-1 rounded-md px-3 py-1.5 text-xs font-semibold transition-colors ${!savedMode ? 'bg-primary-600 text-white' : 'text-gray-600 hover:bg-gray-100 dark:text-slate-300 dark:hover:bg-slate-800'}`}
        >
          Inline
        </button>
        <button
          type="button"
          onClick={switchToSaved}
          className={`flex-1 rounded-md px-3 py-1.5 text-xs font-semibold transition-colors ${savedMode ? 'bg-primary-600 text-white' : 'text-gray-600 hover:bg-gray-100 dark:text-slate-300 dark:hover:bg-slate-800'}`}
        >
          Saved script
        </button>
      </div>

      {savedMode ? (
        <>
          <div>
            <label htmlFor={fieldId('script')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Script</label>
            <select
              id={fieldId('script')}
              value={findInputRowValue(node.data.inputRows, 'scriptId')}
              onChange={(event) => {
                const s = scripts.find((sc) => sc.id === event.target.value)
                if (s) selectScript(s)
              }}
              className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value="">— choose a saved script —</option>
              {scripts.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name} ({s.language})
                </option>
              ))}
            </select>
          </div>
          {selectedScript ? (
            <div>
              <label htmlFor={fieldId('source-preview-read-only-edit-on-scripts')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">
                Source preview (read-only — edit on Scripts page)
              </label>
              <textarea
                id={fieldId('source-preview-read-only-edit-on-scripts')}
                readOnly
                rows={10}
                value={selectedScript.source}
                className="w-full rounded-lg border border-gray-200 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-400 outline-none dark:border-slate-700"
              />
            </div>
          ) : null}
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div>
              <label htmlFor={fieldId('timeout-ms-override')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Timeout ms override</label>
              <input
                id={fieldId('timeout-ms-override')}
                type="number"
                min={1}
                value={findInputRowValue(node.data.inputRows, 'timeoutMs')}
                onChange={(event) => setField('timeoutMs', event.target.value, { removeWhenBlank: true })}
                placeholder="from saved script"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <div>
              <label htmlFor={fieldId('exports-override')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Exports override</label>
              <input
                id={fieldId('exports-override')}
                value={formatStringListValue((payload as Record<string, unknown>).exports)}
                onChange={(event) =>
                  setField(
                    'exports',
                    JSON.stringify(
                      event.target.value
                        .split(',')
                        .map((item) => item.trim())
                        .filter(Boolean),
                    ),
                    { removeWhenBlank: true },
                  )
                }
                placeholder="from saved script"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
          </div>
        </>
      ) : (
        <>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div>
              <label htmlFor={fieldId('language')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Language</label>
              <input
                id={fieldId('language')}
                value={findInputRowValue(node.data.inputRows, 'language') || 'starlark'}
                onChange={(event) => setField('language', event.target.value || 'starlark')}
                placeholder="starlark"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <div>
              <label htmlFor={fieldId('timeout-ms')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Timeout ms</label>
              <input
                id={fieldId('timeout-ms')}
                type="number"
                min={1}
                value={findInputRowValue(node.data.inputRows, 'timeoutMs')}
                onChange={(event) => setField('timeoutMs', event.target.value, { removeWhenBlank: true })}
                placeholder="100"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
          </div>
          <div>
            <label htmlFor={fieldId('exports')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Exports</label>
            <input
              id={fieldId('exports')}
              value={formatStringListValue((payload as Record<string, unknown>).exports)}
              onChange={(event) =>
                setField(
                  'exports',
                  JSON.stringify(
                    event.target.value
                      .split(',')
                      .map((item) => item.trim())
                      .filter(Boolean),
                  ),
                  { removeWhenBlank: true },
                )
              }
              placeholder="result, extra_value"
              className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div>
            <div className="mb-1.5 flex items-center justify-between gap-2">
              <span className="text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Script</span>
              <button
                type="button"
                onClick={() => setShowAssist(true)}
                className="inline-flex items-center gap-1 rounded-md border border-violet-200 px-2 py-0.5 text-[10px] font-semibold text-violet-700 transition-colors hover:bg-violet-50 dark:border-violet-800/50 dark:text-violet-400 dark:hover:bg-violet-950/20"
              >
                <Sparkles className="h-3 w-3" />
                AI Assist
              </button>
            </div>
            <textarea
              rows={10}
              value={textValue((payload as Record<string, unknown>).script)}
              onChange={(event) => setField('script', event.target.value)}
              placeholder={'result = {"message": strings.upper(input["name"])}'}
              className="w-full rounded-lg border border-gray-200 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 outline-none transition-colors focus:border-primary-500 dark:border-slate-700"
            />
          </div>
          <div className="rounded-lg border border-dashed border-gray-300 p-3 text-[11px] text-gray-500 dark:border-slate-700 dark:text-slate-400">
            Use the builtins <span className="font-mono">json</span>, <span className="font-mono">strings</span>, <span className="font-mono">collections</span>, <span className="font-mono">workflow</span>, and <span className="font-mono">asserts</span>. Workflow context is available in <span className="font-mono">ctx</span>.
          </div>
          {showAssist && (
            <ScriptAssistModal
              currentScript={textValue((payload as Record<string, unknown>).script)}
              onApply={(script) => { setField('script', script); setShowAssist(false) }}
              onClose={() => setShowAssist(false)}
            />
          )}
        </>
      )}
      <div>
        <label htmlFor={fieldId('data-json')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Data JSON</label>
        <textarea
          id={fieldId('data-json')}
          rows={4}
          value={formatStructuredEditorValue((payload as Record<string, unknown>).data)}
          onChange={(event) => setField('data', event.target.value, { removeWhenBlank: true })}
          placeholder='{"name":"orchestra"}'
          className="w-full rounded-lg border border-gray-200 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 outline-none transition-colors focus:border-primary-500 dark:border-slate-700"
        />
      </div>
    </div>
  )
}

function AgentActivityFields({
  node,
  payload,
  setField,
  onUpdate,
}: Readonly<{
  node: ActivityFlowNode
  payload: unknown
  setField: (key: string, value: string, options?: { removeWhenBlank?: boolean }) => void
  onUpdate: (updater: (data: ActivityNodeData) => ActivityNodeData) => void
}>) {
  const fieldId = useFieldId()
  const agentsQuery = useQuery({
    queryKey: ['agents'],
    queryFn: agentsApi.list,
  })

  const agents: Agent[] = agentsQuery.data?.agents ?? []
  const selectedAgentId = findInputRowValue(node.data.inputRows, 'agentId')
  const selectedAgent = agents.find((a) => a.id === selectedAgentId)

  const selectAgent = (agent: Agent) => {
    onUpdate((data) => {
      const rows = upsertInputRow(data.inputRows, 'agentId', agent.id)
      return { ...data, inputRows: rows }
    })
  }

  return (
    <div className="space-y-3">
      <div>
        <label htmlFor={fieldId('agent')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Agent</label>
        <select
          id={fieldId('agent')}
          value={selectedAgentId}
          onChange={(event) => {
            const a = agents.find((ag) => ag.id === event.target.value)
            if (a) selectAgent(a)
          }}
          className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
        >
          <option value="">— choose a saved agent —</option>
          {agents.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name} ({a.model})
            </option>
          ))}
        </select>
      </div>
      {selectedAgent ? (
        <div className="rounded-lg border border-gray-200 bg-gray-50 p-3 text-[11px] dark:border-slate-700 dark:bg-slate-900">
          <p className="font-semibold text-gray-700 dark:text-slate-300">{selectedAgent.model}</p>
          {selectedAgent.systemPrompt ? (
            <p className="mt-1 line-clamp-3 text-gray-500 dark:text-slate-400">{selectedAgent.systemPrompt}</p>
          ) : null}
        </div>
      ) : null}
      <div>
        <label htmlFor={fieldId('prompt')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Prompt</label>
        <textarea
          id={fieldId('prompt')}
          rows={4}
          value={textValue((payload as Record<string, unknown>).prompt)}
          onChange={(event) => setField('prompt', event.target.value)}
          placeholder="Summarize the following: {{.data.text}}"
          className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
        />
        <p className="mt-1 text-[11px] text-gray-400 dark:text-slate-500">Go template — mapped activity input is available as <span className="font-mono">.</span></p>
      </div>
      <div>
        <label htmlFor={fieldId('messages-conversation-history-json')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Messages (conversation history JSON)</label>
        <textarea
          id={fieldId('messages-conversation-history-json')}
          rows={4}
          value={formatStructuredEditorValue((payload as Record<string, unknown>).messages)}
          onChange={(event) => setField('messages', event.target.value, { removeWhenBlank: true })}
          placeholder='[{"role":"assistant","content":"Hello!"}]'
          className="w-full rounded-lg border border-gray-200 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 outline-none transition-colors focus:border-primary-500 dark:border-slate-700"
        />
        <p className="mt-1 text-[11px] text-gray-400 dark:text-slate-500">Optional prior turns injected before the prompt. Leave blank for single-turn.</p>
      </div>
      <div>
        <label htmlFor={fieldId('data-json')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Data JSON</label>
        <textarea
          id={fieldId('data-json')}
          rows={3}
          value={formatStructuredEditorValue((payload as Record<string, unknown>).data)}
          onChange={(event) => setField('data', event.target.value, { removeWhenBlank: true })}
          placeholder='{"key":"value"}'
          className="w-full rounded-lg border border-gray-200 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 outline-none transition-colors focus:border-primary-500 dark:border-slate-700"
        />
      </div>
    </div>
  )
}

type BranchCase = { id: string; label: string; path: string; operator: string; value: string; target: string }

function BranchActivityFields({
  node,
  inputFields,
  stepNames,
  precedingSteps,
  onUpdate,
}: Readonly<{
  node: ActivityFlowNode
  inputFields: MappingField[]
  stepNames: string[]
  precedingSteps: PrecedingStep[]
  onUpdate: (updater: (data: ActivityNodeData) => ActivityNodeData) => void
}>) {
  const fieldId = useFieldId()
  const raw = buildInputPayload(node.data.inputRows)
  const rawCases = Array.isArray((raw as Record<string, unknown>).cases) ? ((raw as Record<string, unknown>).cases as Record<string, unknown>[]) : []
  const [cases, setCases] = useState<BranchCase[]>(() =>
    rawCases.map((c) => ({
      id: makeID('case'),
      label: textValue(c.label),
      path: textValue(c.path),
      operator: textValue(c.operator, 'eq'),
      value: textValue(c.value),
      target: textValue(c.target),
    })),
  )

  const syncToNode = (next: BranchCase[]) => {
    setCases(next)
    const serialised = next.map((c) => ({
      label: c.label,
      path: c.path,
      operator: c.operator,
      value: parseValue(c.value),
      target: c.target,
    }))
    onUpdate((data) => ({ ...data, inputRows: [makeInputRow('cases', JSON.stringify(serialised))] }))
  }

  const addCase = () => syncToNode([...cases, { id: makeID('case'), label: '', path: '', operator: 'eq', value: '', target: '' }])
  const removeCase = (id: string) => syncToNode(cases.filter((c) => c.id !== id))
  const updateCase = (id: string, patch: Partial<BranchCase>) => syncToNode(cases.map((c) => (c.id === id ? { ...c, ...patch } : c)))

  return (
    <div className="space-y-3">
      {cases.length === 0 && (
        <p className="text-xs text-gray-500 dark:text-slate-400">No cases yet. Add one to define branching conditions.</p>
      )}
      {cases.map((c) => (
        <div key={c.id} className="rounded-lg border border-gray-200 p-3 dark:border-slate-700 space-y-2">
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label htmlFor={fieldId(`${c.id}-label`)} className="mb-1 block text-[10px] font-semibold uppercase tracking-wide text-gray-400 dark:text-slate-500">Label</label>
              <input
                id={fieldId(`${c.id}-label`)}
                value={c.label}
                onChange={(e) => updateCase(c.id, { label: e.target.value })}
                placeholder="approved"
                className="w-full rounded border border-gray-200 bg-white px-2 py-1.5 text-sm text-gray-900 outline-none focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <div>
              <label htmlFor={fieldId(`${c.id}-target-step`)} className="mb-1 block text-[10px] font-semibold uppercase tracking-wide text-gray-400 dark:text-slate-500">Target step</label>
              <select
                id={fieldId(`${c.id}-target-step`)}
                value={c.target}
                onChange={(e) => updateCase(c.id, { target: e.target.value })}
                className="w-full rounded border border-gray-200 bg-white px-2 py-1.5 text-sm text-gray-900 outline-none focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                <option value="">— pick step —</option>
                {stepNames.map((s) => <option key={s} value={s}>{s}</option>)}
              </select>
            </div>
          </div>
          <div className="grid grid-cols-[minmax(0,1fr)_120px_minmax(0,0.8fr)_auto] gap-2 items-end">
            <div>
              <label htmlFor={fieldId(`${c.id}-path`)} className="mb-1 block text-[10px] font-semibold uppercase tracking-wide text-gray-400 dark:text-slate-500">Path</label>
              <div className="flex gap-1">
                <input
                  id={fieldId(`${c.id}-path`)}
                  value={c.path}
                  onChange={(e) => updateCase(c.id, { path: e.target.value })}
                  placeholder="steps.prev.status"
                  className="min-w-0 flex-1 rounded border border-gray-200 bg-white px-2 py-1.5 text-sm text-gray-900 outline-none focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <ContextExpressionPicker
                  inputFields={inputFields}
                  precedingSteps={precedingSteps}
                  onSelect={(expr) => updateCase(c.id, { path: expr.replace(/^\{\{|\}\}$/g, '') })}
                />
              </div>
            </div>
            <div>
              <label htmlFor={fieldId(`${c.id}-operator`)} className="mb-1 block text-[10px] font-semibold uppercase tracking-wide text-gray-400 dark:text-slate-500">Operator</label>
              <select
                id={fieldId(`${c.id}-operator`)}
                value={c.operator}
                onChange={(e) => updateCase(c.id, { operator: e.target.value })}
                className="w-full rounded border border-gray-200 bg-white px-2 py-1.5 text-sm text-gray-900 outline-none focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                {['eq', 'neq', 'exists', 'not_exists', 'truthy', 'falsy'].map((op) => <option key={op} value={op}>{op}</option>)}
              </select>
            </div>
            <div>
              <label htmlFor={fieldId(`${c.id}-value`)} className="mb-1 block text-[10px] font-semibold uppercase tracking-wide text-gray-400 dark:text-slate-500">Value</label>
              <input
                id={fieldId(`${c.id}-value`)}
                value={c.value}
                onChange={(e) => updateCase(c.id, { value: e.target.value })}
                placeholder="200"
                className="w-full rounded border border-gray-200 bg-white px-2 py-1.5 text-sm text-gray-900 outline-none focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <button
              type="button"
              onClick={() => removeCase(c.id)}
              className="rounded border border-gray-200 px-2 py-1.5 text-[11px] text-gray-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-red-950/20 dark:hover:text-red-400"
            >
              Remove
            </button>
          </div>
        </div>
      ))}
      <button
        type="button"
        onClick={addCase}
        className="flex items-center gap-1.5 rounded-lg border border-dashed border-gray-300 px-3 py-2 text-xs font-semibold text-gray-600 transition-colors hover:border-primary-400 hover:text-primary-700 dark:border-slate-700 dark:text-slate-300 dark:hover:border-primary-600 dark:hover:text-primary-300"
      >
        <Plus className="h-3.5 w-3.5" />
        Add case
      </button>
    </div>
  )
}

export default function ActivityPropertiesModal({
  node,
  contextReferences,
  inputFields,
  precedingSteps,
  stepNames,
  onClose,
  onDelete,
  onUpdate,
}: Readonly<{
  node: ActivityFlowNode
  contextReferences: ContextReference[]
  inputFields: MappingField[]
  precedingSteps: PrecedingStep[]
  stepNames: string[]
  onClose: () => void
  onDelete: () => void
  onUpdate: (updater: (data: ActivityNodeData) => ActivityNodeData) => void
}>) {
  const fieldId = useFieldId()
  const updateInputRow = (rowId: string, patch: Partial<InputRow>) =>
    onUpdate((data) => ({
      ...data,
      inputRows: data.inputRows.map((inputRow) => (inputRow.id === rowId ? { ...inputRow, ...patch } : inputRow)),
    }))
  const removeInputRow = (rowId: string) =>
    onUpdate((data) => ({
      ...data,
      inputRows: data.inputRows.length === 1 ? [makeInputRow()] : data.inputRows.filter((inputRow) => inputRow.id !== rowId),
    }))
  const payload = buildInputPayload(node.data.inputRows)
  const [copiedTemplate, setCopiedTemplate] = useState<string | null>(null)
  const [isContextExpanded, setIsContextExpanded] = useState(false)

  const setField = (key: string, value: string, options?: { removeWhenBlank?: boolean }) => {
    onUpdate((data) => ({
      ...data,
      inputRows: upsertInputRow(data.inputRows, key, value, options),
    }))
  }

  const copyTemplate = async (template: string) => {
    try {
      await navigator.clipboard.writeText(template)
      setCopiedTemplate(template)
    } catch {
      setCopiedTemplate(null)
    }
  }

  const renderGenericRows = () => (
    <div>
      <div className="mb-2 flex items-center justify-between gap-2">
        <span className="block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Input fields</span>
        <button
          type="button"
          onClick={() =>
            onUpdate((data) => ({
              ...data,
              inputRows: [...data.inputRows, makeInputRow()],
            }))
          }
          className="rounded-lg border border-gray-200 px-2 py-1 text-[10px] font-semibold text-gray-700 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
        >
          Add field
        </button>
      </div>
      <div className="space-y-2">
        {node.data.inputRows.map((row) => (
          <div key={row.id} className="grid grid-cols-[0.9fr_1fr_auto_auto] gap-2">
            <input
              value={row.key}
              onChange={(event) => updateInputRow(row.id, { key: event.target.value })}
              placeholder="field"
              className="rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
            <input
              value={row.value}
              onChange={(event) => updateInputRow(row.id, { value: event.target.value })}
              placeholder="value"
              className="rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
            <ContextExpressionPicker
              inputFields={inputFields}
              precedingSteps={precedingSteps}
              onSelect={(expr) => updateInputRow(row.id, { value: expr })}
            />
            <button
              type="button"
              onClick={() => removeInputRow(row.id)}
              className="rounded-lg border border-gray-200 px-2 py-2 text-[10px] font-semibold uppercase tracking-wide text-gray-700 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              Remove
            </button>
          </div>
        ))}
      </div>
      <p className="mt-2 text-[11px] text-gray-500 dark:text-slate-400">
        Values are auto-typed when possible. Use JSON for nested objects and arrays.
      </p>
    </div>
  )

  const renderActivityFields = () => {
    switch (node.data.activityName) {
      case 'log':
        return (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div className="md:col-span-2">
              <label htmlFor={fieldId('message')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Message</label>
              <input
                id={fieldId('message')}
                value={findInputRowValue(node.data.inputRows, 'message')}
                onChange={(event) => setField('message', event.target.value)}
                placeholder="Workflow started"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <div>
              <label htmlFor={fieldId('level')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Level</label>
              <select
                id={fieldId('level')}
                value={findInputRowValue(node.data.inputRows, 'level') || 'info'}
                onChange={(event) => setField('level', event.target.value)}
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              >
                <option value="debug">debug</option>
                <option value="info">info</option>
                <option value="warn">warn</option>
                <option value="error">error</option>
              </select>
            </div>
          </div>
        )
      case 'noop':
        return (
          <div>
            <label htmlFor={fieldId('note')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Note</label>
            <input
              id={fieldId('note')}
              value={findInputRowValue(node.data.inputRows, 'note')}
              onChange={(event) => setField('note', event.target.value, { removeWhenBlank: true })}
              placeholder="Optional note"
              className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        )
      case 'fail':
        return (
          <div>
            <label htmlFor={fieldId('failure-message')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Failure message</label>
            <input
              id={fieldId('failure-message')}
              value={findInputRowValue(node.data.inputRows, 'message')}
              onChange={(event) => setField('message', event.target.value)}
              placeholder="Something failed"
              className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
        )
      case 'delay':
        return (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div>
              <label htmlFor={fieldId('duration-seconds')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Duration seconds</label>
              <input
                id={fieldId('duration-seconds')}
                type="number"
                min={0}
                value={findInputRowValue(node.data.inputRows, 'durationSeconds')}
                onChange={(event) => setField('durationSeconds', event.target.value, { removeWhenBlank: true })}
                placeholder="30"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <div>
              <label htmlFor={fieldId('wait-until')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Wait until</label>
              <input
                id={fieldId('wait-until')}
                value={findInputRowValue(node.data.inputRows, 'until')}
                onChange={(event) => setField('until', event.target.value, { removeWhenBlank: true })}
                placeholder="2026-05-22T12:00:00Z"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
            </div>
            <p className="md:col-span-2 text-[11px] text-gray-500 dark:text-slate-400">
              Set either a relative duration or an absolute timestamp. Leave the unused field empty.
            </p>
          </div>
        )
      case 'http-request':
        return (
          <div className="space-y-3">
            <div className="grid grid-cols-1 gap-3 md:grid-cols-[140px_minmax(0,1fr)]">
              <div>
                <label htmlFor={fieldId('method')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Method</label>
                <select
                  id={fieldId('method')}
                  value={findInputRowValue(node.data.inputRows, 'method') || 'GET'}
                  onChange={(event) => setField('method', event.target.value)}
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                >
                  {['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((method) => (
                    <option key={method} value={method}>
                      {method}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label htmlFor={fieldId('url')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">URL</label>
                <input
                  id={fieldId('url')}
                  value={findInputRowValue(node.data.inputRows, 'url')}
                  onChange={(event) => setField('url', event.target.value)}
                  placeholder="https://api.example.com/resource"
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
            </div>
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div>
                <label htmlFor={fieldId('timeout-seconds')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Timeout seconds</label>
                <input
                  id={fieldId('timeout-seconds')}
                  type="number"
                  min={0}
                  value={findInputRowValue(node.data.inputRows, 'timeoutSeconds')}
                  onChange={(event) => setField('timeoutSeconds', event.target.value, { removeWhenBlank: true })}
                  placeholder="30"
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
              <div>
                <label htmlFor={fieldId('expected-status')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Expected status</label>
                <input
                  id={fieldId('expected-status')}
                  type="number"
                  min={100}
                  max={599}
                  value={findInputRowValue(node.data.inputRows, 'expectedStatus')}
                  onChange={(event) => setField('expectedStatus', event.target.value, { removeWhenBlank: true })}
                  placeholder="200"
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
            </div>
            <div>
              <label htmlFor={fieldId('headers-json')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Headers JSON</label>
              <textarea
                id={fieldId('headers-json')}
                rows={5}
                value={formatStructuredEditorValue((payload as Record<string, unknown>).headers)}
                onChange={(event) => setField('headers', event.target.value, { removeWhenBlank: true })}
                placeholder='{"Authorization":"Bearer ..."}'
                className="w-full rounded-lg border border-gray-200 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 outline-none transition-colors focus:border-primary-500 dark:border-slate-700"
              />
            </div>
            <div>
              <label htmlFor={fieldId('body')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Body</label>
              <textarea
                id={fieldId('body')}
                rows={6}
                value={formatStructuredEditorValue((payload as Record<string, unknown>).body)}
                onChange={(event) => setField('body', event.target.value, { removeWhenBlank: true })}
                placeholder='{"hello":"world"}'
                className="w-full rounded-lg border border-gray-200 bg-slate-950 px-3 py-2 font-mono text-sm text-slate-100 outline-none transition-colors focus:border-primary-500 dark:border-slate-700"
              />
            </div>
          </div>
        )
      case 'script':
        return <ScriptActivityFields node={node} payload={payload} setField={setField} onUpdate={onUpdate} />
      case 'agent':
        return <AgentActivityFields node={node} payload={payload} setField={setField} onUpdate={onUpdate} />
      case 'branch':
        return <BranchActivityFields node={node} inputFields={inputFields} stepNames={stepNames} precedingSteps={precedingSteps} onUpdate={onUpdate} />
      default:
        return renderGenericRows()
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-sm">
      <div className="flex max-h-[90vh] w-full max-w-3xl flex-col overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-start justify-between gap-4 border-b border-gray-200 px-5 py-4 dark:border-slate-800">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-lg font-semibold text-gray-900 dark:text-slate-100">Edit activity properties</h2>
              <span className="rounded-full bg-slate-100 px-2.5 py-1 text-[10px] font-semibold uppercase tracking-wide text-slate-700 dark:bg-slate-800 dark:text-slate-200">
                {node.data.activityName}
              </span>
            </div>
            <p className="mt-1 text-sm text-gray-500 dark:text-slate-400">{node.data.description}</p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg border border-gray-200 p-2 text-gray-500 transition-colors hover:bg-gray-50 hover:text-gray-900 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
            aria-label="Close activity editor"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4">
          <div className="space-y-5">
            <div>
              <label htmlFor={fieldId('step-name')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Step name</label>
              <input
                id={fieldId('step-name')}
                value={node.data.label}
                onChange={(event) => onUpdate((data) => ({ ...data, label: toStepID(event.target.value) }))}
                placeholder="step-name"
                className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
              />
              <p className="mt-1 text-xs text-gray-500 dark:text-slate-400">Use lowercase letters, numbers, underscore, or hyphen.</p>
            </div>

            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              <div>
                <label htmlFor={fieldId('max-attempts')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Max attempts</label>
                <input
                  id={fieldId('max-attempts')}
                  type="number"
                  min={1}
                  value={node.data.maxAttempts}
                  onChange={(event) => onUpdate((data) => ({ ...data, maxAttempts: Number(event.target.value) || 1 }))}
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
              <div>
                <label htmlFor={fieldId('backoff-seconds')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Backoff seconds</label>
                <input
                  id={fieldId('backoff-seconds')}
                  type="number"
                  min={0}
                  value={node.data.backoffSeconds}
                  onChange={(event) => onUpdate((data) => ({ ...data, backoffSeconds: Number(event.target.value) || 0 }))}
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
              </div>
              <div>
                <label htmlFor={`retry-multiplier-${node.id}`} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Backoff multiplier</label>
                <input
                  id={`retry-multiplier-${node.id}`}
                  type="number"
                  min={1}
                  max={10}
                  step={0.5}
                  value={node.data.backoffMultiplier || 1}
                  onChange={(event) => onUpdate((data) => ({ ...data, backoffMultiplier: Number(event.target.value) || 1 }))}
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <p className="mt-1 text-xs text-gray-500 dark:text-slate-400">1 keeps every wait the same; 2 doubles it each retry.</p>
              </div>
              <div>
                <label htmlFor={`retry-max-backoff-${node.id}`} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Max backoff seconds</label>
                <input
                  id={`retry-max-backoff-${node.id}`}
                  type="number"
                  min={0}
                  value={node.data.maxBackoffSeconds}
                  onChange={(event) => onUpdate((data) => ({ ...data, maxBackoffSeconds: Number(event.target.value) || 0 }))}
                  className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <p className="mt-1 text-xs text-gray-500 dark:text-slate-400">0 means no limit (waits are always capped at 24 hours).</p>
              </div>
              <label className="flex items-center gap-2 text-sm text-gray-700 md:col-span-2 dark:text-slate-300">
                <input
                  type="checkbox"
                  checked={node.data.jitter}
                  onChange={(event) => onUpdate((data) => ({ ...data, jitter: event.target.checked }))}
                  className="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-slate-600"
                />
                <span>Add jitter (spread each wait between 50% and 100%)</span>
              </label>
            </div>

            <div>
            <div>
              <div className="mb-3">
                <h3 className="text-sm font-semibold text-gray-900 dark:text-slate-100">Activity-specific properties</h3>
                <p className="mt-1 text-xs text-gray-500 dark:text-slate-400">This editor is tailored to the selected activity so workflow authors rarely need raw JSON.</p>
              </div>
              {renderActivityFields()}
            </div>
            </div>

            {node.data.activityName !== 'http-request' && node.data.activityName !== 'delay' && node.data.activityName !== 'log' && node.data.activityName !== 'noop' && node.data.activityName !== 'fail' ? null : (
            <div className="rounded-lg border border-dashed border-gray-300 p-3 text-[11px] text-gray-500 dark:border-slate-700 dark:text-slate-400">
              Double-click the node again any time to reopen this editor.
            </div>
            )}

            <div className="rounded-xl border border-primary-200 bg-primary-50/70 dark:border-primary-900/40 dark:bg-primary-950/20">
            <button
              type="button"
              onClick={() => setIsContextExpanded((current) => !current)}
              className="flex w-full items-start justify-between gap-3 px-3 py-3 text-left"
            >
              <div>
                <h3 className="text-sm font-semibold text-gray-900 dark:text-slate-100">Mapping values</h3>
                <p className="mt-1 text-xs text-gray-600 dark:text-slate-300">
                  Copy a template to map start input, earlier step output, or workflow signals into this node input.
                </p>
              </div>
              <div className="mt-0.5 flex items-center gap-2">
                {copiedTemplate ? (
                  <span className="rounded-full bg-white px-2 py-1 text-[10px] font-semibold uppercase tracking-wide text-primary-700 shadow-sm dark:bg-slate-900 dark:text-primary-200">
                    Copied
                  </span>
                ) : null}
                {isContextExpanded ? <ChevronDown className="h-4 w-4 text-primary-700 dark:text-primary-200" /> : <ChevronRight className="h-4 w-4 text-primary-700 dark:text-primary-200" />}
              </div>
            </button>
            {isContextExpanded ? (
              <div className="border-t border-primary-200 px-3 pb-3 pt-3 dark:border-primary-900/40">
                <div className="space-y-2">
                  {contextReferences.map((reference) => (
                    <div key={`${reference.label}-${reference.template}`} className="rounded-lg border border-primary-100 bg-white/80 p-2.5 dark:border-primary-900/30 dark:bg-slate-900/70">
                      <div className="flex items-start justify-between gap-3">
                        <div className="min-w-0">
                          <div className="text-xs font-semibold text-gray-900 dark:text-slate-100">{reference.label}</div>
                          <div className="mt-1 rounded-md bg-slate-950 px-2 py-1 font-mono text-[11px] text-slate-100">
                            {reference.template}
                          </div>
                          <p className="mt-1 text-[11px] text-gray-500 dark:text-slate-400">{reference.description}</p>
                        </div>
                        <button
                          type="button"
                          onClick={() => void copyTemplate(reference.template)}
                          className="shrink-0 rounded-lg border border-primary-200 px-2.5 py-1.5 text-[10px] font-semibold uppercase tracking-wide text-primary-700 transition-colors hover:bg-primary-100 dark:border-primary-900/40 dark:text-primary-200 dark:hover:bg-primary-900/30"
                        >
                          Copy
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
                <p className="mt-3 text-[11px] text-gray-500 dark:text-slate-400">
                  Step names are stable ids, so copied templates can be referenced directly. Add dot paths after the copied root to reach nested fields.
                </p>
              </div>
            ) : null}
            </div>
          </div>
        </div>

        <div className="flex items-center justify-between gap-3 border-t border-gray-200 px-5 py-4 dark:border-slate-800">
          <button
            type="button"
            onClick={onDelete}
            className="inline-flex items-center gap-2 rounded-lg border border-red-200 px-3 py-2 text-sm font-semibold text-red-700 transition-colors hover:bg-red-50 dark:border-red-900/40 dark:text-red-300 dark:hover:bg-red-950/20"
          >
            <Trash2 className="h-4 w-4" />
            Delete step
          </button>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white transition-colors hover:bg-primary-700"
          >
            Done
          </button>
        </div>
      </div>
    </div>
  )
}
