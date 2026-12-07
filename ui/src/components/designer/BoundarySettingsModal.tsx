import { Braces, Plus, Trash2, X } from 'lucide-react'
import type { JSONSchemaDocument } from '../../types'
import { makeInputRow, outputRowsFromSchema, schemaPropertyNames, type InputRow, type BoundaryNodeKind } from '../../pages/workflowDesignerModel'

export default function BoundarySettingsModal({
  kind,
  schemas,
  startSchemaId,
  endSchemaId,
  endOutputRows,
  onStartSchemaChange,
  onEndSchemaChange,
  onEndOutputRowsChange,
  onClose,
}: Readonly<{
  kind: BoundaryNodeKind
  schemas: JSONSchemaDocument[]
  startSchemaId: string
  endSchemaId: string
  endOutputRows: InputRow[]
  onStartSchemaChange: (schemaId: string) => void
  onEndSchemaChange: (schemaId: string) => void
  onEndOutputRowsChange: (rows: InputRow[]) => void
  onClose: () => void
}>) {
  const selectedEndSchema = schemas.find((schema) => schema.id === endSchemaId)
  const endSchemaProperties = schemaPropertyNames(selectedEndSchema)
  const isStart = kind === 'start'

  const updateOutputRow = (id: string, patch: Partial<InputRow>) => {
    onEndOutputRowsChange(endOutputRows.map((row) => (row.id === id ? { ...row, ...patch } : row)))
  }

  const applySchemaFields = () => {
    onEndOutputRowsChange(outputRowsFromSchema(selectedEndSchema))
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-sm">
      <div className="flex max-h-[90vh] w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-start justify-between gap-4 border-b border-gray-200 px-5 py-4 dark:border-slate-800">
          <div>
            <div className="flex items-center gap-2">
              <Braces className="h-5 w-5 text-primary-600 dark:text-primary-400" />
              <h2 className="text-lg font-semibold text-gray-900 dark:text-slate-100">{isStart ? 'Start node schema' : 'End node response'}</h2>
            </div>
            <p className="mt-1 text-sm text-gray-500 dark:text-slate-400">
              {isStart ? 'Optionally validate incoming workflow input before a run starts.' : 'Optionally define the final response schema and map output fields.'}
            </p>
          </div>
          <button type="button" onClick={onClose} className="rounded-lg border border-gray-200 p-2 text-gray-500 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-5 py-4">
          <label className="block">
            <span className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">
              {isStart ? 'Start schema' : 'End schema'}
            </span>
            <select
              value={isStart ? startSchemaId : endSchemaId}
              onChange={(event) => {
                if (isStart) {
                  onStartSchemaChange(event.target.value)
                } else {
                  onEndSchemaChange(event.target.value)
                }
              }}
              className="w-full rounded-lg border border-gray-200 bg-white px-3 py-2.5 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            >
              <option value="">No schema</option>
              {schemas.map((schema) => (
                <option key={schema.id} value={schema.id}>{schema.name}</option>
              ))}
            </select>
          </label>

          {!isStart && (
            <div className="rounded-xl border border-gray-200 p-3 dark:border-slate-700">
              <div className="mb-3 flex items-center justify-between gap-3">
                <div>
                  <h3 className="text-sm font-semibold text-gray-900 dark:text-slate-100">Response mapping</h3>
                  <p className="mt-1 text-xs text-gray-500 dark:text-slate-400">Use templates such as {'{{last}}'}, {'{{last.id}}'}, or {'{{steps.stepName.value}}'}.</p>
                </div>
                <button
                  type="button"
                  onClick={applySchemaFields}
                  disabled={!selectedEndSchema}
                  className="rounded-lg border border-gray-200 px-3 py-2 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 disabled:opacity-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
                >
                  Use schema fields
                </button>
              </div>
              <div className="space-y-2">
                {endOutputRows.map((row) => (
                  <div key={row.id} className="grid grid-cols-[minmax(0,0.8fr)_minmax(0,1fr)_auto] gap-2">
                    <input
                      value={row.key}
                      onChange={(event) => updateOutputRow(row.id, { key: event.target.value })}
                      list="end-schema-fields"
                      placeholder="responseField"
                      className="rounded-lg border border-gray-200 bg-white px-3 py-2 text-sm text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    />
                    <input
                      value={row.value}
                      onChange={(event) => updateOutputRow(row.id, { value: event.target.value })}
                      placeholder="{{last.value}}"
                      className="rounded-lg border border-gray-200 bg-white px-3 py-2 font-mono text-xs text-gray-900 outline-none transition-colors focus:border-primary-500 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                    />
                    <button
                      type="button"
                      onClick={() => onEndOutputRowsChange(endOutputRows.filter((item) => item.id !== row.id))}
                      className="rounded-lg border border-gray-200 px-2.5 text-gray-500 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-400 dark:hover:bg-slate-800"
                    >
                      <Trash2 className="h-4 w-4" />
                    </button>
                  </div>
                ))}
                <datalist id="end-schema-fields">
                  {endSchemaProperties.map((property) => <option key={property} value={property} />)}
                </datalist>
              </div>
              <button
                type="button"
                onClick={() => onEndOutputRowsChange([...endOutputRows, makeInputRow()])}
                className="mt-3 inline-flex items-center gap-2 rounded-lg border border-gray-200 px-3 py-2 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
              >
                <Plus className="h-3.5 w-3.5" />
                Add mapping
              </button>
            </div>
          )}
        </div>

        <div className="flex justify-end border-t border-gray-200 px-5 py-4 dark:border-slate-800">
          <button type="button" onClick={onClose} className="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white transition-colors hover:bg-primary-700">Done</button>
        </div>
      </div>
    </div>
  )
}
