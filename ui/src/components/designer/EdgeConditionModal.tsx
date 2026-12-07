import { useState } from 'react'
import { X } from 'lucide-react'
import type { WorkflowTransitionCondition } from '../../types'
import ContextExpressionPicker, { type MappingField, type PrecedingStep } from '../ContextExpressionPicker'
import { parseValue, textValue, type EdgeConditionData } from '../../pages/workflowDesignerModel'
import { useFieldId } from './useFieldId'

const CONDITION_OPERATORS = ['eq', 'neq', 'exists', 'not_exists', 'truthy', 'falsy'] as const

export default function EdgeConditionModal({
  edgeId,
  initialData,
  inputFields,
  precedingSteps,
  onSave,
  onClose,
}: Readonly<{
  edgeId: string
  initialData: EdgeConditionData
  inputFields: MappingField[]
  precedingSteps: PrecedingStep[]
  onSave: (edgeId: string, data: EdgeConditionData) => void
  onClose: () => void
}>) {
  const fieldId = useFieldId()
  const [label, setLabel] = useState(initialData.label ?? '')
  const [hasCondition, setHasCondition] = useState(Boolean(initialData.condition))
  const [path, setPath] = useState(initialData.condition?.path ?? '')
  const [operator, setOperator] = useState(initialData.condition?.operator ?? 'eq')
  const [value, setValue] = useState(textValue(initialData.condition?.value))

  const save = () => {
    const data: EdgeConditionData = {
      label: label.trim() || undefined,
      condition: hasCondition && path.trim() ? { path: path.trim(), operator, value: parseValue(value) as WorkflowTransitionCondition['value'] } : undefined,
    }
    onSave(edgeId, data)
    onClose()
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-sm">
      <div className="w-full max-w-md overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center justify-between border-b border-gray-200 px-5 py-4 dark:border-slate-800">
          <h2 className="text-base font-semibold text-gray-900 dark:text-slate-100">Transition settings</h2>
          <button type="button" onClick={onClose} className="rounded-lg border border-gray-200 p-2 text-gray-500 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800">
            <X className="h-4 w-4" />
          </button>
        </div>
        <div className="space-y-4 px-5 py-4">
          <div>
            <label htmlFor={fieldId('label-optional')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Label (optional)</label>
            <input
              id={fieldId('label-optional')}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder="e.g. approved, status 200"
              className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>
          <div className="flex items-center gap-3">
            <span className="text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Condition</span>
            <div className="flex items-center gap-1 rounded-lg border border-gray-200 p-0.5 dark:border-slate-700">
              <button type="button" onClick={() => setHasCondition(false)}
                className={`rounded-md px-3 py-1 text-xs font-semibold transition-colors ${!hasCondition ? 'bg-primary-600 text-white' : 'text-gray-600 hover:bg-gray-100 dark:text-slate-300 dark:hover:bg-slate-800'}`}>
                Always
              </button>
              <button type="button" onClick={() => setHasCondition(true)}
                className={`rounded-md px-3 py-1 text-xs font-semibold transition-colors ${hasCondition ? 'bg-primary-600 text-white' : 'text-gray-600 hover:bg-gray-100 dark:text-slate-300 dark:hover:bg-slate-800'}`}>
                When
              </button>
            </div>
          </div>
          {hasCondition && (
            <div className="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-slate-700">
              <div>
                <label htmlFor={fieldId('path')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Path</label>
                <div className="flex gap-1">
                  <input
                    id={fieldId('path')}
                    value={path}
                    onChange={(e) => setPath(e.target.value)}
                    placeholder="steps.fetch.statusCode"
                    className="min-w-0 flex-1 rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                  <ContextExpressionPicker
                    inputFields={inputFields}
                    precedingSteps={precedingSteps}
                    onSelect={(expr) => setPath(expr.replace(/^\{\{|\}\}$/g, ''))}
                  />
                </div>
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label htmlFor={fieldId('operator')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Operator</label>
                  <select
                    id={fieldId('operator')}
                    value={operator}
                    onChange={(e) => setOperator(e.target.value)}
                    className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  >
                    {CONDITION_OPERATORS.map((op) => <option key={op} value={op}>{op}</option>)}
                  </select>
                </div>
                <div>
                  <label htmlFor={fieldId('value')} className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Value</label>
                  <input
                    id={fieldId('value')}
                    value={value}
                    onChange={(e) => setValue(e.target.value)}
                    placeholder="200"
                    className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                  />
                </div>
              </div>
            </div>
          )}
        </div>
        <div className="flex justify-end gap-3 border-t border-gray-200 px-5 py-4 dark:border-slate-800">
          <button type="button" onClick={onClose} className="rounded-lg border border-gray-200 px-4 py-2 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800">Cancel</button>
          <button type="button" onClick={save} className="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white transition-colors hover:bg-primary-700">Save</button>
        </div>
      </div>
    </div>
  )
}
