import { type CSSProperties } from 'react'
import { BaseEdge, type Edge, type EdgeProps, EdgeLabelRenderer, getBezierPath, Handle, type NodeProps, Position } from '@xyflow/react'
import { Bot, ClipboardList, Clock3, Code2, FileText, GitBranch, Globe, Grip, Radio, Shuffle, SquareTerminal, TriangleAlert, UserCheck, Users, Webhook } from 'lucide-react'
import { type ActivityFlowNode, type EdgeConditionData } from '../../pages/workflowDesignerModel'

function activityVisual(activityName: string) {
  switch (activityName) {
    // ── Integration ──────────────────────────────────────────────────────
    case 'http-request':
      return {
        width: 240,
        minHeight: 108,
        containerClass: 'rounded-2xl border-sky-300 bg-sky-50 text-sky-900 dark:border-sky-700 dark:bg-sky-950/40 dark:text-sky-100',
        badgeClass: 'bg-sky-100 text-sky-700 dark:bg-sky-900/50 dark:text-sky-200',
        iconClass: 'bg-sky-100 text-sky-700 dark:bg-sky-900/40 dark:text-sky-200',
        icon: Globe,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    case 'webhook':
      return {
        width: 232,
        minHeight: 104,
        containerClass: 'rounded-2xl border-blue-300 bg-blue-50 text-blue-900 dark:border-blue-700 dark:bg-blue-950/40 dark:text-blue-100',
        badgeClass: 'bg-blue-100 text-blue-700 dark:bg-blue-900/50 dark:text-blue-200',
        iconClass: 'bg-blue-100 text-blue-700 dark:bg-blue-900/40 dark:text-blue-200',
        icon: Webhook,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    // ── AI ───────────────────────────────────────────────────────────────
    case 'agent':
      return {
        width: 232,
        minHeight: 108,
        containerClass: 'rounded-2xl border-purple-300 bg-purple-50 text-purple-900 dark:border-purple-700 dark:bg-purple-950/40 dark:text-purple-100',
        badgeClass: 'bg-purple-100 text-purple-700 dark:bg-purple-900/50 dark:text-purple-200',
        iconClass: 'bg-purple-100 text-purple-700 dark:bg-purple-900/40 dark:text-purple-200',
        icon: Bot,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    // ── Compute ───────────────────────────────────────────────────────────
    case 'script':
      return {
        width: 216,
        minHeight: 100,
        containerClass: 'rounded-lg border-emerald-300 bg-emerald-50 text-emerald-900 dark:border-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-100',
        badgeClass: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/50 dark:text-emerald-200',
        iconClass: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-200',
        icon: Code2,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    case 'transform':
      return {
        width: 208,
        minHeight: 96,
        containerClass: 'rounded-xl border-lime-300 bg-lime-50 text-lime-900 dark:border-lime-700 dark:bg-lime-950/40 dark:text-lime-100',
        badgeClass: 'bg-lime-100 text-lime-700 dark:bg-lime-900/50 dark:text-lime-200',
        iconClass: 'bg-lime-100 text-lime-700 dark:bg-lime-900/40 dark:text-lime-200',
        icon: Shuffle,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    // ── Control flow ──────────────────────────────────────────────────────
    case 'branch':
      return {
        width: 196,
        minHeight: 116,
        containerClass: 'border-orange-300 bg-orange-50 text-orange-900 dark:border-orange-700 dark:bg-orange-950/40 dark:text-orange-100',
        badgeClass: 'bg-orange-100 text-orange-700 dark:bg-orange-900/50 dark:text-orange-200',
        iconClass: 'bg-orange-100 text-orange-700 dark:bg-orange-900/40 dark:text-orange-200',
        icon: GitBranch,
        // Hexagon — universally recognised as a decision/routing node
        shapeStyle: { clipPath: 'polygon(14% 0%, 86% 0%, 100% 50%, 86% 100%, 14% 100%, 0% 50%)' } as CSSProperties,
      }
    case 'delay':
      return {
        width: 220,
        minHeight: 92,
        containerClass: 'rounded-full border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-100',
        badgeClass: 'bg-amber-100 text-amber-700 dark:bg-amber-900/50 dark:text-amber-200',
        iconClass: 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-200',
        icon: Clock3,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    case 'fail':
      return {
        width: 196,
        minHeight: 120,
        containerClass: 'border-red-300 bg-red-50 text-red-900 dark:border-red-700 dark:bg-red-950/40 dark:text-red-100',
        badgeClass: 'bg-red-100 text-red-700 dark:bg-red-900/50 dark:text-red-200',
        iconClass: 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-200',
        icon: TriangleAlert,
        // Arrow-right chevron — "dead end, hard stop"
        shapeStyle: { clipPath: 'polygon(0% 0%, 82% 0%, 100% 50%, 82% 100%, 0% 100%)' } as CSSProperties,
      }
    case 'log':
      return {
        width: 208,
        minHeight: 102,
        containerClass: 'rounded-xl border-violet-300 bg-violet-50 text-violet-900 dark:border-violet-700 dark:bg-violet-950/40 dark:text-violet-100',
        badgeClass: 'bg-violet-100 text-violet-700 dark:bg-violet-900/50 dark:text-violet-200',
        iconClass: 'bg-violet-100 text-violet-700 dark:bg-violet-900/40 dark:text-violet-200',
        icon: FileText,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    case 'noop':
      return {
        width: 188,
        minHeight: 88,
        containerClass: 'rounded-lg border-slate-300 bg-white text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100',
        badgeClass: 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-200',
        iconClass: 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-200',
        icon: SquareTerminal,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    // ── Signals / human ───────────────────────────────────────────────────
    case 'wait-signal':
      return {
        width: 216,
        minHeight: 96,
        containerClass: 'rounded-xl border-indigo-300 bg-indigo-50 text-indigo-900 dark:border-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-100',
        badgeClass: 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/50 dark:text-indigo-200',
        iconClass: 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-200',
        icon: Radio,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    case 'approval':
      return {
        width: 216,
        minHeight: 96,
        containerClass: 'rounded-xl border-teal-300 bg-teal-50 text-teal-900 dark:border-teal-700 dark:bg-teal-950/40 dark:text-teal-100',
        badgeClass: 'bg-teal-100 text-teal-700 dark:bg-teal-900/50 dark:text-teal-200',
        iconClass: 'bg-teal-100 text-teal-700 dark:bg-teal-900/40 dark:text-teal-200',
        icon: UserCheck,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    case 'manual-task':
      return {
        width: 216,
        minHeight: 96,
        containerClass: 'rounded-xl border-rose-300 bg-rose-50 text-rose-900 dark:border-rose-700 dark:bg-rose-950/40 dark:text-rose-100',
        badgeClass: 'bg-rose-100 text-rose-700 dark:bg-rose-900/50 dark:text-rose-200',
        iconClass: 'bg-rose-100 text-rose-700 dark:bg-rose-900/40 dark:text-rose-200',
        icon: ClipboardList,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    case 'human-wait':
      return {
        width: 216,
        minHeight: 96,
        containerClass: 'rounded-xl border-cyan-300 bg-cyan-50 text-cyan-900 dark:border-cyan-700 dark:bg-cyan-950/40 dark:text-cyan-100',
        badgeClass: 'bg-cyan-100 text-cyan-700 dark:bg-cyan-900/50 dark:text-cyan-200',
        iconClass: 'bg-cyan-100 text-cyan-700 dark:bg-cyan-900/40 dark:text-cyan-200',
        icon: Users,
        shapeStyle: undefined as CSSProperties | undefined,
      }
    // ── Fallback (custom/unknown activities) ──────────────────────────────
    default:
      return {
        width: 204,
        minHeight: 96,
        containerClass: 'rounded-xl border-primary-300 bg-white text-gray-900 dark:border-primary-700 dark:bg-slate-900 dark:text-slate-100',
        badgeClass: 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-200',
        iconClass: 'bg-primary-50 text-primary-600 dark:bg-primary-900/30 dark:text-primary-300',
        icon: Grip,
        shapeStyle: undefined as CSSProperties | undefined,
      }
  }
}

export function ConditionalEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  data,
  markerEnd,
  selected,
}: EdgeProps<Edge<EdgeConditionData>>) {
  const [edgePath, labelX, labelY] = getBezierPath({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition })
  const hasCondition = Boolean((data as EdgeConditionData | undefined)?.condition)
  const label = (data as EdgeConditionData | undefined)?.label

  return (
    <>
      <BaseEdge
        id={id}
        path={edgePath}
        markerEnd={markerEnd}
        style={{
          strokeDasharray: hasCondition ? '6 3' : undefined,
          stroke: selected ? '#8b5cf6' : undefined,
        }}
      />
      {label && (
        <EdgeLabelRenderer>
          <div
            style={{ transform: `translate(-50%, -50%) translate(${labelX}px,${labelY}px)` }}
            className="pointer-events-none absolute rounded bg-white px-1.5 py-0.5 text-[10px] font-semibold text-primary-700 shadow-sm dark:bg-slate-900 dark:text-primary-300"
          >
            {label}
          </div>
        </EdgeLabelRenderer>
      )}
    </>
  )
}

export function ActivityNode({ data, selected }: NodeProps<ActivityFlowNode>) {
  const visual = activityVisual(data.activityName)
  const Icon = visual.icon

  return (
    <div
      style={{ width: visual.width, minHeight: visual.minHeight, ...visual.shapeStyle }}
      className={`border px-3 py-2.5 shadow-sm ${
        visual.containerClass
      } ${
        selected
          ? 'border-primary-500 ring-2 ring-primary-200 dark:ring-primary-900/40'
          : ''
      }`}
    >
      <Handle type="target" position={Position.Left} className="!h-3 !w-3 !border-2 !border-white !bg-primary-500 dark:!border-slate-900" />
      <div className="flex items-start gap-2.5">
        <div className={`rounded-md p-1.5 ${visual.iconClass}`}>
          <Icon className="h-3.5 w-3.5" />
        </div>
        <div className="min-w-0">
          <div className="truncate text-xs font-semibold text-gray-900 dark:text-slate-100">{data.label || 'Untitled step'}</div>
          <div className={`mt-1 inline-flex rounded-full px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide ${visual.badgeClass}`}>
            {data.activityName}
          </div>
          <p className="mt-1.5 line-clamp-2 text-[11px] text-gray-500 dark:text-slate-400">{data.description}</p>
        </div>
      </div>
      <Handle type="source" position={Position.Right} className="!h-3 !w-3 !border-2 !border-white !bg-primary-500 dark:!border-slate-900" />
    </div>
  )
}
