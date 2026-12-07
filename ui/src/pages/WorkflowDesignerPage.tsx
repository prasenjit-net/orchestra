import { type MouseEvent as ReactMouseEvent, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { addEdge, Background, type Connection, Controls, type Edge, MarkerType, MiniMap, type NodeChange, ReactFlow, ReactFlowProvider, useEdgesState, useNodesState, useReactFlow } from '@xyflow/react'
import { AlertCircle, ArrowLeft, CheckCircle2, ChevronRight, Globe, History, Play, Save, Send } from 'lucide-react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import PublishVersionModal from '../components/PublishVersionModal'
import StartWorkflowModal from '../components/StartWorkflowModal'
import { jsonSchemasApi, workflowApi } from '../services/api'
import type { WorkflowActivity, WorkflowDefinitionDocument } from '../types'
import { activityDisplayName, buildGraphFromDefinition, collectContextReferences, compileDocument, createActivityNode, endNodeID, formatCategory, getPrecedingSteps, initialGraph, makeBaseEdge, makeInputRow, outputRowsFromSchema, rowsFromInput, schemaMappingFields, startNodeID, type ActivityFlowNode, type ActivityNodeData, type CanvasContextMenuState, type EdgeConditionData, type FlowNode, type InputRow, type BoundaryNodeKind , classifyWorkflowChange, type WorkflowChangeKind } from './workflowDesignerModel'
import ActivityPropertiesModal from '../components/designer/ActivityPropertiesModal'
import BoundarySettingsModal from '../components/designer/BoundarySettingsModal'
import { ActivityNode, ConditionalEdge } from '../components/designer/canvasElements'
import EdgeConditionModal from '../components/designer/EdgeConditionModal'

function WorkflowDesignerCanvas() {
  const { definitionId } = useParams<{ definitionId: string }>()
  const [searchParams] = useSearchParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const reactFlowWrapper = useRef<HTMLDivElement | null>(null)
  const contextMenuRef = useRef<HTMLDivElement | null>(null)
  const { screenToFlowPosition } = useReactFlow()

  const [workflowName, setWorkflowName] = useState('')
  const [workflowDescription, setWorkflowDescription] = useState('')
  const [startSchemaId, setStartSchemaId] = useState('')
  const [endSchemaId, setEndSchemaId] = useState('')
  const [endOutputRows, setEndOutputRows] = useState<InputRow[]>(() => [makeInputRow()])
  const [notice, setNotice] = useState<string | null>(null)
  const [pageError, setPageError] = useState<string | null>(null)
  const [publishTarget, setPublishTarget] = useState<number | null>(null)
  const [startRunOpen, setStartRunOpen] = useState(false)
  const [startRunError, setStartRunError] = useState<string | null>(null)
  const [editingNodeID, setEditingNodeID] = useState<string | null>(null)
  const [editingBoundary, setEditingBoundary] = useState<BoundaryNodeKind | null>(null)
  const [isDesktop, setIsDesktop] = useState(() => (typeof window === 'undefined' ? true : window.innerWidth >= 1024))
  const [contextMenu, setContextMenu] = useState<CanvasContextMenuState | null>(null)
  const [editingEdgeID, setEditingEdgeID] = useState<string | null>(null)

  const activitiesQuery = useQuery({
    queryKey: ['workflow-activities'],
    queryFn: workflowApi.listActivities,
  })

  const schemasQuery = useQuery({
    queryKey: ['json-schemas'],
    queryFn: jsonSchemasApi.list,
  })

  const requestedVersionValue = Number(searchParams.get('version'))
  const requestedVersion = Number.isInteger(requestedVersionValue) && requestedVersionValue > 0 ? requestedVersionValue : null

  const definitionQuery = useQuery({
    queryKey: ['workflow-definition', definitionId, requestedVersion ?? 'active'],
    queryFn: () => requestedVersion
      ? workflowApi.getDefinitionVersion(definitionId as string, requestedVersion)
      : workflowApi.getDefinition(definitionId as string),
    enabled: Boolean(definitionId),
  })

  const activities = useMemo(() => activitiesQuery.data?.activities ?? [], [activitiesQuery.data?.activities])
  const schemas = useMemo(() => schemasQuery.data?.schemas ?? [], [schemasQuery.data?.schemas])
  const selectedStartSchema = useMemo(() => schemas.find((schema) => schema.id === startSchemaId), [schemas, startSchemaId])
  const inputFields = useMemo(() => schemaMappingFields(selectedStartSchema), [selectedStartSchema])
  const activitiesByName = useMemo(() => new Map(activities.map((activity) => [activity.name, activity])), [activities])
  const activityCategories = useMemo(() => [...new Set(activities.map((activity) => activity.category))], [activities])
  const nodeTypes = useMemo(() => ({ activity: ActivityNode }), [])
  const edgeTypes = useMemo(() => ({ conditional: ConditionalEdge }), [])

  const initialState = useMemo(() => initialGraph(), [])
  const [nodes, setNodes, onNodesChange] = useNodesState(initialState.nodes)
  const [edges, setEdges, onEdgesChange] = useEdgesState(initialState.edges)

  const handleNodesChange = useCallback(
    (changes: NodeChange<FlowNode>[]) => {
      onNodesChange(changes)
    },
    [onNodesChange],
  )

  useEffect(() => {
    if (typeof window === 'undefined') {
      return
    }

    const media = window.matchMedia('(min-width: 1024px)')
    const updateDesktop = () => setIsDesktop(media.matches)
    updateDesktop()

    media.addEventListener('change', updateDesktop)
    return () => media.removeEventListener('change', updateDesktop)
  }, [])

  useEffect(() => {
    if (!definitionId) {
      const nextState = initialGraph()
      setNodes(nextState.nodes)
      setEdges(nextState.edges)
      setWorkflowName('')
      setWorkflowDescription('')
      setStartSchemaId('')
      setEndSchemaId('')
      setEndOutputRows([makeInputRow()])
      return
    }

    if (!definitionQuery.data) {
      return
    }

    const nextState = buildGraphFromDefinition(definitionQuery.data.document, activitiesByName)
    setNodes(nextState.nodes)
    setEdges(nextState.edges)
    setWorkflowName(definitionQuery.data.document.name)
    setWorkflowDescription(definitionQuery.data.document.description)
    setStartSchemaId(definitionQuery.data.document.startSchemaId ?? '')
    setEndSchemaId(definitionQuery.data.document.endSchemaId ?? '')
    setEndOutputRows(rowsFromInput(definitionQuery.data.document.endOutput ?? {}))
  }, [definitionId, definitionQuery.data, activitiesByName, setEdges, setNodes])

  const selectedNode = nodes.find((node) => node.selected && node.type === 'activity') as ActivityFlowNode | undefined
  const editingNode = nodes.find((node) => node.id === editingNodeID && node.type === 'activity') as ActivityFlowNode | undefined
  const contextReferences = useMemo(
    () => (editingNode ? collectContextReferences(nodes, edges, editingNode.id, inputFields) : []),
    [editingNode, inputFields, nodes, edges],
  )
  const precedingSteps = useMemo(
    () => (editingNode ? getPrecedingSteps(editingNode.id, nodes, edges, activitiesByName) : []),
    [editingNode, nodes, edges, activitiesByName],
  )
  const allStepNames = useMemo(
    () => (nodes.filter((n) => n.type === 'activity') as ActivityFlowNode[]).map((n) => n.data.label.trim()).filter(Boolean),
    [nodes],
  )
  const editingEdge = useMemo(
    () => (editingEdgeID ? (edges.find((e) => e.id === editingEdgeID) ?? null) : null),
    [editingEdgeID, edges],
  )
  const editingEdgePrecedingSteps = useMemo(() => {
    if (!editingEdge) return []
    return getPrecedingSteps(editingEdge.source, nodes, edges, activitiesByName)
  }, [editingEdge, nodes, edges, activitiesByName])

  useEffect(() => {
    if (editingNodeID && !editingNode) {
      setEditingNodeID(null)
    }
  }, [editingNode, editingNodeID])

  useEffect(() => {
    if (!contextMenu) {
      return
    }

    const handlePointerDown = (event: MouseEvent) => {
      if (contextMenuRef.current?.contains(event.target as Element)) {
        return
      }
      setContextMenu(null)
    }

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setContextMenu(null)
      }
    }

    window.addEventListener('pointerdown', handlePointerDown)
    window.addEventListener('keydown', handleKeyDown)
    return () => {
      window.removeEventListener('pointerdown', handlePointerDown)
      window.removeEventListener('keydown', handleKeyDown)
    }
  }, [contextMenu])

  const updateNodeData = useCallback(
    (nodeID: string, updater: (data: ActivityNodeData) => ActivityNodeData) => {
      setNodes((currentNodes) =>
        currentNodes.map((node) => {
          if (node.id !== nodeID || node.type !== 'activity') {
            return node
          }
          return { ...node,           data: updater((node as ActivityFlowNode).data) }
        }),
      )
    },
    [setNodes],
  )

  const insertNodeIntoTerminalPath = useCallback(
    (newNode: FlowNode) => {
      const terminalEdge = edges.find((edge) => edge.target === endNodeID)
      if (!terminalEdge) {
        setNodes((currentNodes) => [...currentNodes, newNode])
        return
      }

      setNodes((currentNodes) => [...currentNodes, newNode])
      setEdges((currentEdges) => [
        ...currentEdges.filter((edge) => edge.id !== terminalEdge.id),
        makeBaseEdge(terminalEdge.source, newNode.id),
        makeBaseEdge(newNode.id, endNodeID, { implicit: true }),
      ])
    },
    [edges, setEdges, setNodes],
  )

  const addActivityToCanvas = useCallback(
    (activity: WorkflowActivity, position: { x: number; y: number }) => {
      insertNodeIntoTerminalPath(createActivityNode(activity, position))
      setContextMenu(null)
    },
    [insertNodeIntoTerminalPath],
  )

  const onConnect = useCallback(
    (connection: Connection) => {
      if (!connection.source || !connection.target) {
        return
      }
      if (connection.source === endNodeID || connection.target === startNodeID || connection.source === connection.target) {
        setPageError('Cannot draw edges from End, to Start, or to the same node.')
        return
      }
      setEdges((currentEdges) =>
        addEdge({
          ...connection,
          type: 'conditional',
          markerEnd: { type: MarkerType.ArrowClosed },
          data: {},
        },
        // Only prevent exact duplicate edges (same source AND target)
        currentEdges.filter((edge) => !(edge.source === connection.source && edge.target === connection.target)),
        ),
      )
      setPageError(null)
    },
    [setEdges],
  )

  const onEdgeDoubleClick = useCallback(
    (_: ReactMouseEvent, edge: Edge) => {
      setEditingEdgeID(edge.id)
    },
    [],
  )

  const updateEndSchema = useCallback((schemaId: string) => {
    setEndSchemaId(schemaId)
    if (!schemaId) {
      return
    }
    const schema = schemas.find((item) => item.id === schemaId)
    if (schema && endOutputRows.length <= 1 && !endOutputRows.some((row) => row.key.trim() || row.value.trim())) {
      setEndOutputRows(outputRowsFromSchema(schema))
    }
  }, [endOutputRows, schemas])

  const saveEdgeCondition = useCallback(
    (edgeId: string, data: EdgeConditionData) => {
      setEdges((currentEdges) =>
        currentEdges.map((e) => (e.id === edgeId ? { ...e, data: { ...(e.data as EdgeConditionData | undefined), ...data } } : e)),
      )
    },
    [setEdges],
  )

  const onPaneContextMenu = useCallback(
    (event: ReactMouseEvent | MouseEvent) => {
      event.preventDefault()
      if (!reactFlowWrapper.current) {
        return
      }

      const bounds = reactFlowWrapper.current.getBoundingClientRect()
      const menuWidth = 256
      const menuHeight = 320
      const x = Math.min(Math.max(event.clientX - bounds.left, 8), Math.max(bounds.width - menuWidth - 8, 8))
      const y = Math.min(Math.max(event.clientY - bounds.top, 8), Math.max(bounds.height - menuHeight - 8, 8))

      setContextMenu({
        x,
        y,
        flowPosition: screenToFlowPosition({
          x: event.clientX - bounds.left,
          y: event.clientY - bounds.top,
        }),
        category: null,
      })
      setPageError(null)
    },
    [screenToFlowPosition],
  )

  const removeNodeByID = useCallback(
    (nodeID: string) => {
      const hasTargetNode = nodes.some((node) => node.id === nodeID && node.type === 'activity')
      if (!hasTargetNode) {
        return
      }

      const incomingEdge = edges.find((edge) => edge.target === nodeID)
      const outgoingEdge = edges.find((edge) => edge.source === nodeID)

      setNodes((currentNodes) => currentNodes.filter((node) => node.id !== nodeID))
      setEdges((currentEdges) => {
        const withoutSelected = currentEdges.filter((edge) => edge.source !== nodeID && edge.target !== nodeID)
        if (incomingEdge && outgoingEdge) {
          return [...withoutSelected, makeBaseEdge(incomingEdge.source, outgoingEdge.target)]
        }
        return withoutSelected
      })
      setEditingNodeID((current) => (current === nodeID ? null : current))
    },
    [edges, nodes, setEdges, setNodes],
  )

  const createDefinitionMutation = useMutation({
    mutationFn: workflowApi.createDefinition,
    onSuccess: (definition) => {
      setPageError(null)
      setNotice(`Created ${definition.name} v${definition.activeVersion}.`)
      void queryClient.invalidateQueries({ queryKey: ['workflow-definitions'] })
      navigate(`/workflows/${definition.id}/designer`)
    },
    onError: (error: Error) => {
      setNotice(null)
      setPageError(error.message)
    },
  })

  const createDefinitionVersionMutation = useMutation({
    mutationFn: ({ targetDefinitionId, payload, basedOnVersion }: { targetDefinitionId: string; payload: WorkflowDefinitionDocument; basedOnVersion: number }) =>
      workflowApi.createDefinitionVersion(targetDefinitionId, payload, basedOnVersion),
    onSuccess: (definition) => {
      setPageError(null)
      setNotice(`Saved draft version v${definition.latestVersion}.`)
      void Promise.all([
        queryClient.invalidateQueries({ queryKey: ['workflow-definitions'] }),
        queryClient.invalidateQueries({ queryKey: ['workflow-definition', definition.id] }),
      ])
      navigate(`/workflows/${definition.id}/designer?version=${definition.latestVersion}`, { replace: true })
    },
    onError: (error: Error) => {
      setNotice(null)
      setPageError(error.message)
    },
  })

  const updateDefinitionVersionLayoutMutation = useMutation({
    mutationFn: ({ targetDefinitionId, version, payload }: { targetDefinitionId: string; version: number; payload: WorkflowDefinitionDocument }) =>
      workflowApi.updateDefinitionVersionLayout(targetDefinitionId, version, payload),
    onSuccess: (definition, variables) => {
      setPageError(null)
      setNotice(`Saved layout for v${variables.version}.`)
      void Promise.all([
        queryClient.invalidateQueries({ queryKey: ['workflow-definitions'] }),
        queryClient.invalidateQueries({ queryKey: ['workflow-definition', definition.id] }),
        queryClient.invalidateQueries({ queryKey: ['workflow-definition', definition.id, variables.version] }),
      ])
    },
    onError: (error: Error) => {
      setNotice(null)
      setPageError(error.message)
    },
  })

  const publishDefinitionMutation = useMutation({
    mutationFn: ({ targetDefinitionId, version, activate }: { targetDefinitionId: string; version: number; activate: boolean }) =>
      workflowApi.publishDefinitionVersion(targetDefinitionId, version, activate),
    onSuccess: (definition, variables) => {
      setPublishTarget(null)
      setPageError(null)
      setNotice(variables.activate
        ? `Published and activated v${variables.version}.`
        : `Published v${variables.version}. Active version remains v${definition.activeVersion}.`)
      void Promise.all([
        queryClient.invalidateQueries({ queryKey: ['workflow-definitions'] }),
        queryClient.invalidateQueries({ queryKey: ['workflow-definition', definition.id] }),
      ])
    },
    onError: (error: Error) => {
      setNotice(null)
      setPageError(error.message)
    },
  })

  const activateDefinitionMutation = useMutation({
    mutationFn: ({ targetDefinitionId, version }: { targetDefinitionId: string; version: number }) =>
      workflowApi.activateDefinitionVersion(targetDefinitionId, version),
    onSuccess: (definition) => {
      setPageError(null)
      setNotice(`Activated v${definition.activeVersion} for new workflow runs.`)
      void Promise.all([
        queryClient.invalidateQueries({ queryKey: ['workflow-definitions'] }),
        queryClient.invalidateQueries({ queryKey: ['workflow-definition', definition.id] }),
      ])
    },
    onError: (error: Error) => {
      setNotice(null)
      setPageError(error.message)
    },
  })

  const startWorkflowMutation = useMutation({
    mutationFn: ({ input, callbackUrl, version }: { input: Record<string, unknown>; callbackUrl: string; version: number }) =>
      workflowApi.startWorkflow(definitionId as string, {
        input: Object.keys(input).length > 0 ? input : undefined,
        callbackUrl: callbackUrl || undefined,
        version,
      }),
    onSuccess: (instance) => {
      setStartRunOpen(false)
      setStartRunError(null)
      void queryClient.invalidateQueries({ queryKey: ['workflows'] })
      void queryClient.invalidateQueries({ queryKey: ['workflow-tasks'] })
      navigate(`/runs/${instance.id}`)
    },
    onError: (error: Error) => setStartRunError(error.message),
  })

  const saveDocument = useCallback(() => {
    try {
      const payload = compileDocument(workflowName, workflowDescription, nodes, edges, {
        startSchemaId,
        endSchemaId,
        endOutputRows,
      })
      setPageError(null)
      if (definitionId) {
        const basedOnVersion = requestedVersion ?? definitionQuery.data?.activeVersion
        if (!basedOnVersion) {
          throw new Error('Select a source workflow version before saving.')
        }
        const changeKind = classifyWorkflowChange(definitionQuery.data?.document, payload)
        if (changeKind === 'none') {
          setNotice('No workflow changes to save.')
          return
        }
        if (changeKind === 'layout') {
          updateDefinitionVersionLayoutMutation.mutate({ targetDefinitionId: definitionId, version: basedOnVersion, payload })
          return
        }
        createDefinitionVersionMutation.mutate({ targetDefinitionId: definitionId, payload, basedOnVersion })
        return
      }
      createDefinitionMutation.mutate(payload)
    } catch (error) {
      setNotice(null)
      setPageError(error instanceof Error ? error.message : 'Unable to build workflow definition.')
    }
  }, [createDefinitionMutation, createDefinitionVersionMutation, definitionId, definitionQuery.data?.activeVersion, definitionQuery.data?.document, edges, endOutputRows, endSchemaId, nodes, requestedVersion, startSchemaId, updateDefinitionVersionLayoutMutation, workflowDescription, workflowName])

  if (activitiesQuery.isLoading || schemasQuery.isLoading || (definitionId && definitionQuery.isLoading)) {
    return <div className="p-8 text-sm text-gray-500 dark:text-slate-400">Loading designer…</div>
  }

  if (activitiesQuery.error || schemasQuery.error || definitionQuery.error) {
    return <div className="p-8 text-sm text-red-600 dark:text-red-300">Unable to load workflow designer.</div>
  }

  const loadedDefinition = definitionQuery.data
  const viewedVersion = requestedVersion ?? loadedDefinition?.activeVersion ?? null
  const viewedVersionMeta = loadedDefinition?.versions.find((version) => version.version === viewedVersion)
  let activationTitle = 'Activate this version for new workflow runs'
  if (viewedVersionMeta?.status === 'draft') activationTitle = 'Publish this version before activating it'
  else if (viewedVersion === loadedDefinition?.activeVersion) activationTitle = 'This version is already active'

  let activationLabel = viewedVersion ? `Activate v${viewedVersion}` : 'Activate'
  if (activateDefinitionMutation.isPending) activationLabel = 'Activating...'
  const currentChangeKind = (() => {
    if (!definitionId) {
      return 'definition' as WorkflowChangeKind
    }
    try {
      const payload = compileDocument(workflowName, workflowDescription, nodes, edges, {
        startSchemaId,
        endSchemaId,
        endOutputRows,
      })
      return classifyWorkflowChange(loadedDefinition?.document, payload)
    } catch {
      return 'definition' as WorkflowChangeKind
    }
  })()
  const isSavingDefinition = createDefinitionMutation.isPending || createDefinitionVersionMutation.isPending || updateDefinitionVersionLayoutMutation.isPending
  let saveButtonLabel = definitionId ? 'Save as new version' : 'Create workflow'
  if (definitionId && currentChangeKind === 'layout') saveButtonLabel = 'Save layout'
  else if (definitionId && currentChangeKind === 'none') saveButtonLabel = 'No changes'

  if (!isDesktop) {
    return (
      <div className="flex h-full min-h-0 items-center justify-center bg-gray-50 p-6 dark:bg-slate-950">
        <div className="max-w-lg rounded-2xl border border-gray-200 bg-white p-6 text-center shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div className="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-primary-50 text-primary-600 dark:bg-primary-900/30 dark:text-primary-300">
            <Globe className="h-6 w-6" />
          </div>
          <h1 className="mt-4 text-xl font-semibold text-gray-900 dark:text-slate-100">Workflow designer is desktop only</h1>
          <p className="mt-2 text-sm text-gray-500 dark:text-slate-400">
            Open this page from a desktop or laptop browser to use the full canvas editor, drag activities, and manage node layout.
          </p>
          <div className="mt-5">
            <Link
              to="/workflows"
              className="inline-flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white transition-colors hover:bg-primary-700"
            >
              <ArrowLeft className="h-4 w-4" />
              Back to workflows
            </Link>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden bg-gray-50 dark:bg-slate-950">
      <div className="shrink-0 border-b border-gray-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-col gap-3 xl:flex-row xl:items-center xl:justify-between">
          <div className="space-y-2">
            <Link to="/workflows" className="inline-flex items-center gap-2 text-xs font-medium text-gray-500 transition-colors hover:text-gray-900 dark:text-slate-400 dark:hover:text-slate-100">
              <ArrowLeft className="h-4 w-4" />
              Back to workflows
            </Link>
            <div>
              <h1 className="text-xl font-bold text-gray-900 dark:text-slate-100">{definitionId ? 'Workflow designer' : 'New workflow designer'}</h1>
              <p className="mt-1 text-xs text-gray-500 dark:text-slate-400">
                Right-click the canvas to add activities. Double-click a node to edit its properties.
              </p>
            </div>
          </div>
          <div className="flex flex-wrap gap-2">
            {definitionId ? (
              <Link
                to={`/workflows/${definitionId}/versions`}
                className="inline-flex items-center gap-2 rounded-lg border border-gray-200 px-3 py-2 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
              >
                <History className="h-4 w-4" />
                Versions
              </Link>
            ) : null}
            <Link
              to="/operations"
              className="rounded-lg border border-gray-200 px-3 py-2 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              Operations console
            </Link>
            <button
              type="button"
              onClick={saveDocument}
              disabled={isSavingDefinition}
              className="inline-flex items-center gap-2 rounded-lg bg-primary-600 px-3 py-2 text-xs font-semibold text-white transition-colors hover:bg-primary-700 disabled:cursor-not-allowed disabled:opacity-60"
            >
              <Save className="h-4 w-4" />
              {saveButtonLabel}
            </button>
            {definitionId && viewedVersionMeta?.status === 'draft' && viewedVersion ? (
              <button
                type="button"
                onClick={() => setPublishTarget(viewedVersion)}
                disabled={publishDefinitionMutation.isPending}
                className="inline-flex items-center gap-2 rounded-lg border border-emerald-200 px-3 py-2 text-xs font-semibold text-emerald-700 transition-colors hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-60 dark:border-emerald-900/40 dark:text-emerald-300 dark:hover:bg-emerald-950/20"
              >
                <Send className="h-4 w-4" />
                Publish v{viewedVersion}
              </button>
            ) : null}
            {definitionId ? (
              <button
                type="button"
                onClick={() => { setStartRunError(null); setStartRunOpen(true) }}
                disabled={!viewedVersion || viewedVersionMeta?.status !== 'published'}
                title={viewedVersionMeta?.status === 'draft' ? 'Publish this version before starting a run' : 'Start a run with this version'}
                className="inline-flex items-center gap-2 rounded-lg border border-gray-200 px-3 py-2 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
              >
                <Play className="h-4 w-4" />
                {viewedVersion ? `Start v${viewedVersion}` : 'Start run'}
              </button>
            ) : null}
            {definitionId ? (
              <button
                type="button"
                onClick={() => {
                  if (viewedVersion) {
                    activateDefinitionMutation.mutate({ targetDefinitionId: definitionId, version: viewedVersion })
                  }
                }}
                disabled={activateDefinitionMutation.isPending || !viewedVersion || viewedVersionMeta?.status !== 'published' || viewedVersion === loadedDefinition?.activeVersion}
                title={activationTitle}
                className="inline-flex items-center gap-2 rounded-lg border border-emerald-200 px-3 py-2 text-xs font-semibold text-emerald-700 transition-colors hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-emerald-900/40 dark:text-emerald-300 dark:hover:bg-emerald-950/20"
              >
                <Play className="h-4 w-4" />
                {activationLabel}
              </button>
            ) : null}
          </div>
        </div>
        {notice ? (
          <div className="mt-3 rounded-lg border border-emerald-200 bg-emerald-50 px-3 py-2 text-xs text-emerald-700 dark:border-emerald-900/40 dark:bg-emerald-950/30 dark:text-emerald-300">
            <div className="flex items-center gap-2">
              <CheckCircle2 className="h-4 w-4" />
              {notice}
            </div>
          </div>
        ) : null}
        {pageError ? (
          <div className="mt-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-900/40 dark:bg-red-950/30 dark:text-red-300">
            <div className="flex items-center gap-2">
              <AlertCircle className="h-4 w-4" />
              {pageError}
            </div>
          </div>
        ) : null}
      </div>

      <div className="shrink-0 border-b border-gray-200 bg-white px-4 py-2 dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center gap-3">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <label className="shrink-0 text-[11px] font-semibold uppercase tracking-wide text-gray-400 dark:text-slate-500">Name</label>
            <input
              value={workflowName}
              onChange={(event) => setWorkflowName(event.target.value)}
              placeholder="Workflow name"
              className="min-w-0 flex-1 rounded-md border border-gray-200 bg-gray-50 px-2.5 py-1.5 text-sm font-medium text-gray-900 outline-none transition-colors focus:border-primary-500 focus:bg-white dark:border-slate-700 dark:bg-slate-800 dark:text-slate-100 dark:focus:bg-slate-900"
            />
          </div>
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <label className="shrink-0 text-[11px] font-semibold uppercase tracking-wide text-gray-400 dark:text-slate-500">Description</label>
            <input
              value={workflowDescription}
              onChange={(event) => setWorkflowDescription(event.target.value)}
              placeholder="Short description"
              className="min-w-0 flex-1 rounded-md border border-gray-200 bg-gray-50 px-2.5 py-1.5 text-sm text-gray-700 outline-none transition-colors focus:border-primary-500 focus:bg-white dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300 dark:focus:bg-slate-900"
            />
          </div>
          {loadedDefinition ? (
            <div className="flex shrink-0 items-center gap-1.5 text-[11px] text-gray-500 dark:text-slate-400">
              <label htmlFor="designer-version" className="font-semibold uppercase text-gray-400 dark:text-slate-500">Version</label>
              <select
                id="designer-version"
                value={viewedVersion ?? ''}
                onChange={(event) => navigate(`/workflows/${loadedDefinition.id}/designer?version=${event.target.value}`)}
                className="rounded-md border border-gray-200 bg-white px-2 py-1 text-xs font-semibold text-gray-700 outline-none focus:border-primary-500 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
              >
                {loadedDefinition.versions.map((version) => (
                  <option key={version.version} value={version.version}>v{version.version} · {version.status}</option>
                ))}
              </select>
              <span className="rounded-full bg-gray-100 px-2 py-0.5 font-semibold dark:bg-slate-800">v{loadedDefinition.activeVersion} active</span>
              {loadedDefinition.latestVersion !== loadedDefinition.activeVersion ? (
                <span className="rounded-full bg-gray-100 px-2 py-0.5 dark:bg-slate-800">v{loadedDefinition.latestVersion} latest</span>
              ) : null}
              {loadedDefinition.draftCount > 0 ? (
                <span className="rounded-full bg-amber-100 px-2 py-0.5 font-semibold text-amber-700 dark:bg-amber-900/40 dark:text-amber-300">{loadedDefinition.draftCount} {loadedDefinition.draftCount === 1 ? 'draft' : 'drafts'}</span>
              ) : null}
            </div>
          ) : null}
          {selectedNode ? (
            <button
              type="button"
              onClick={() => setEditingNodeID(selectedNode.id)}
              className="shrink-0 rounded-md border border-primary-300 px-2.5 py-1.5 text-[11px] font-semibold text-primary-700 transition-colors hover:bg-primary-50 dark:border-primary-800 dark:text-primary-300 dark:hover:bg-primary-950/30"
            >
              Edit selected step
            </button>
          ) : null}
        </div>
      </div>

      <div className="min-h-0 flex-1">
        <div ref={reactFlowWrapper} className="relative h-full overflow-hidden bg-gray-100 dark:bg-slate-950">
          <ReactFlow
            nodes={nodes}
            edges={edges}
            onNodesChange={handleNodesChange}
            onEdgesChange={onEdgesChange}
            onNodeDoubleClick={(_, node) => {
              if (node.type === 'activity') {
                setEditingNodeID(node.id)
              } else if (node.id === startNodeID) {
                setEditingBoundary('start')
              } else if (node.id === endNodeID) {
                setEditingBoundary('end')
              }
            }}
            onPaneClick={() => setContextMenu(null)}
            onPaneContextMenu={onPaneContextMenu}
            onConnect={onConnect}
            onEdgeDoubleClick={onEdgeDoubleClick}
            fitView
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
            defaultEdgeOptions={{ type: 'conditional', markerEnd: { type: MarkerType.ArrowClosed }, data: {} }}
            className="bg-gray-100 dark:bg-slate-950"
          >
            <Background gap={18} size={1} color="#cbd5e1" />
            <MiniMap pannable zoomable className="!bg-white dark:!bg-slate-900" />
            <Controls showInteractive={false} />
          </ReactFlow>
          {contextMenu ? (
            <div
              ref={contextMenuRef}
              style={{ left: contextMenu.x, top: contextMenu.y }}
              className="absolute z-20 w-64 rounded-xl border border-gray-200 bg-white p-2 shadow-2xl dark:border-slate-700 dark:bg-slate-900"
            >
              {contextMenu.category ? (
                <>
                  <button
                    type="button"
                    onClick={() => setContextMenu((current) => (current ? { ...current, category: null } : null))}
                    className="mb-2 flex w-full items-center justify-between rounded-lg px-2.5 py-2 text-left text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 dark:text-slate-200 dark:hover:bg-slate-800"
                  >
                    <span>{formatCategory(contextMenu.category)}</span>
                    <ArrowLeft className="h-3.5 w-3.5" />
                  </button>
                  <div className="space-y-1">
                    {activities
                      .filter((activity) => activity.category === contextMenu.category)
                      .map((activity) => (
                        <button
                          key={activity.name}
                          type="button"
                          onClick={() => addActivityToCanvas(activity, contextMenu.flowPosition)}
                          className="block w-full rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-gray-50 dark:hover:bg-slate-800"
                        >
                          <div className="text-xs font-semibold text-gray-900 dark:text-slate-100">{activityDisplayName(activity)}</div>
                          <div className="mt-1 text-[11px] text-gray-500 dark:text-slate-400">{activity.description}</div>
                        </button>
                      ))}
                  </div>
                </>
              ) : (
                <>
                  <div className="px-2.5 py-2">
                    <div className="text-xs font-semibold text-gray-900 dark:text-slate-100">Add activity</div>
                    <div className="mt-1 text-[11px] text-gray-500 dark:text-slate-400">Choose a category first, then pick an activity to insert at this point.</div>
                  </div>
                  <div className="space-y-1">
                    {activityCategories.map((category) => (
                      <button
                        key={category}
                        type="button"
                        onClick={() => setContextMenu((current) => (current ? { ...current, category } : null))}
                        className="flex w-full items-center justify-between rounded-lg px-2.5 py-2 text-left text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 dark:text-slate-200 dark:hover:bg-slate-800"
                      >
                        <span>{formatCategory(category)}</span>
                        <ChevronRight className="h-3.5 w-3.5" />
                      </button>
                    ))}
                  </div>
                </>
              )}
            </div>
          ) : null}
        </div>
      </div>

      {publishTarget !== null && loadedDefinition && definitionId ? (
        <PublishVersionModal
          version={publishTarget}
          activeVersion={loadedDefinition.activeVersion}
          isPending={publishDefinitionMutation.isPending}
          error={publishDefinitionMutation.error instanceof Error ? publishDefinitionMutation.error.message : null}
          onClose={() => setPublishTarget(null)}
          onPublish={(activate) => publishDefinitionMutation.mutate({ targetDefinitionId: definitionId, version: publishTarget, activate })}
        />
      ) : null}
      {startRunOpen && loadedDefinition && viewedVersion ? (
        <StartWorkflowModal
          definitionName={loadedDefinition.document.name}
          activeVersion={loadedDefinition.activeVersion}
          initialVersion={viewedVersion}
          publishedVersions={loadedDefinition.versions.filter((version) => version.status === 'published').map((version) => version.version)}
          isPending={startWorkflowMutation.isPending}
          error={startRunError}
          onClose={() => { setStartRunOpen(false); setStartRunError(null) }}
          onStart={(input, callbackUrl, version) => startWorkflowMutation.mutate({ input, callbackUrl, version })}
        />
      ) : null}
      {editingNode ? (
        <ActivityPropertiesModal
          node={editingNode}
          contextReferences={contextReferences}
          inputFields={inputFields}
          precedingSteps={precedingSteps}
          stepNames={allStepNames}
          onClose={() => setEditingNodeID(null)}
          onDelete={() => removeNodeByID(editingNode.id)}
          onUpdate={(updater) => updateNodeData(editingNode.id, updater)}
        />
      ) : null}
      {editingBoundary ? (
        <BoundarySettingsModal
          kind={editingBoundary}
          schemas={schemas}
          startSchemaId={startSchemaId}
          endSchemaId={endSchemaId}
          endOutputRows={endOutputRows}
          onStartSchemaChange={setStartSchemaId}
          onEndSchemaChange={updateEndSchema}
          onEndOutputRowsChange={setEndOutputRows}
          onClose={() => setEditingBoundary(null)}
        />
      ) : null}
      {editingEdge ? (
        <EdgeConditionModal
          edgeId={editingEdge.id}
          initialData={(editingEdge.data as EdgeConditionData | undefined) ?? {}}
          inputFields={inputFields}
          precedingSteps={editingEdgePrecedingSteps}
          onSave={saveEdgeCondition}
          onClose={() => setEditingEdgeID(null)}
        />
      ) : null}
    </div>
  )
}

export default function WorkflowDesignerPage() {
  return (
    <ReactFlowProvider>
      <WorkflowDesignerCanvas />
    </ReactFlowProvider>
  )
}
