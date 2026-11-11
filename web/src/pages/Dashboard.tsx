
import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '../deps'
import { apiFetch } from '@ploykit/client'
import type { components } from '@ploykit/client'
import { useApi, useWorkspace, useWsScope, useWsFrame, useUsagePreview, useUsage } from '@ploykit/hooks'
import {
  useConfirm, DataTable, PageHeader, PageEmpty, PageError, PageLoading, toast, apiErrorMessage,
  Input, Button, Card, CardHeader, CardTitle, CardContent,
  Field, FieldError, Spinner, Alert, AlertTitle, AlertDescription, dimLabel, type Column,
} from '@ploykit/ui'
import { Pencil, Trash2, TriangleAlert } from 'lucide-react'

import { wsClient } from '../ws'


type Task = components['schemas']['Task']
type UsageItem = components['schemas']['UsageItem']

const usageColumns: Column<UsageItem>[] = [
  { key: 'key', header: 'Item', render: (it) => dimLabel(it.key) },
  { key: 'used', header: 'Used', render: (it) => <span className="text-foreground">{it.used}{it.granted > 0 ? ` (+${it.granted})` : ''}</span> },
  {
    key: 'limit',
    header: 'Limit',
    render: (it) => <span className="text-muted-foreground">{it.limit < 0 ? 'Unlimited' : it.limit === 0 ? '—' : it.limit}</span>,
  },
]

export function Dashboard() {
  const api = useApi()
  const { current } = useWorkspace()
  const wsId = current?.id
  const qc = useQueryClient()
  const confirm = useConfirm()
  const [title, setTitle] = useState('')
  const [titleError, setTitleError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editTitle, setEditTitle] = useState('')
  
  const idemKeyRef = useRef<string | null>(null)

  
  
  const { usage, loading: usageLoading, error: usageError, refetch: refetchUsage } = useUsage()

  
  
  const tasksQ = useQuery({
    queryKey: ['tasks', wsId],
    enabled: !!wsId,
    queryFn: () => api.get<Task[]>('/api/tasks'),
  })
  const tasks = tasksQ.data ?? []
  const invalidateTasks = () => qc.invalidateQueries({ queryKey: ['tasks', wsId] })

  
  const { preview } = useUsagePreview()

  
  useEffect(() => {
    wsClient.connect()
    return () => wsClient.close()
  }, [])
  useWsScope('workspace', wsId, wsClient)
  useWsFrame('task.created', () => {
    qc.invalidateQueries({ queryKey: ['tasks', wsId] })
    qc.invalidateQueries({ queryKey: ['usage', wsId] })
  }, wsClient)

  

  const addTask = async (e: React.FormEvent) => {
    e.preventDefault()
    
    if (!title.trim()) {
      setTitleError('Please enter a task title')
      return
    }
    setTitleError(null)
    setCreating(true)
    try {
      await apiFetch('/api/tasks', {
        method: 'POST',
        body: { title },
        headers: { 'Idempotency-Key': (idemKeyRef.current ??= crypto.randomUUID()) },
      })
      setTitle('')
      idemKeyRef.current = null 
      await invalidateTasks()
      
      qc.invalidateQueries({ queryKey: ['usage', wsId] })
    } catch (err: unknown) {
      
      toast.error(apiErrorMessage(err, 'Could not create the task'))
    } finally {
      setCreating(false)
    }
  }

  

  const updateTask = useMutation({
    mutationFn: (v: { id: string; title?: string; done?: boolean }) =>
      api.patch<Task>(`/api/tasks/${v.id}`, { title: v.title, done: v.done }),
    onSuccess: invalidateTasks,
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not update the task')),
  })

  const deleteTask = useMutation({
    mutationFn: (id: string) => api.delete(`/api/tasks/${id}`),
    onSuccess: async () => {
      toast.success('Task deleted')
      await invalidateTasks()
      qc.invalidateQueries({ queryKey: ['usage', wsId] })
    },
    onError: (err) => toast.error(apiErrorMessage(err, 'Could not delete the task')),
  })

  const startEdit = (t: Task) => {
    setEditingId(t.id)
    setEditTitle(t.title)
  }

  const commitEdit = () => {
    const t = tasks.find((x) => x.id === editingId)
    setEditingId(null)
    if (!t) return
    const next = editTitle.trim()
    if (!next) {
      toast.error('Please enter a task title')
      return
    }
    if (next === t.title) return
    updateTask.mutate({ id: t.id, title: next })
  }

  const onRemove = async (t: Task) => {
    if (!(await confirm({
      title: 'Delete task',
      description: `Delete "${t.title}"? This cannot be undone.`,
      confirmText: 'Delete', danger: true,
    }))) return
    deleteTask.mutate(t.id)
  }

  return (
    <div className="space-y-6">
      <PageHeader title="Overview" />
      <Card>
        <CardHeader>
          <CardTitle>Tasks</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4">
          <form onSubmit={addTask} className="space-y-1">
            <Field data-invalid={!!titleError}>
              <div className="flex gap-2">
                <Input
                  value={title}
                  onChange={(e) => {
                    setTitle(e.target.value)
                    if (titleError) setTitleError(null)
                  }}
                  placeholder="New task title…"
                  aria-invalid={titleError ? true : undefined}
                  aria-describedby={titleError ? 'new-task-title-error' : undefined}
                />
                <Button type="submit" disabled={creating}>
                  {creating ? (
                    <>
                      <Spinner />
                      Adding…
                    </>
                  ) : 'Add'}
                </Button>
              </div>
              <FieldError id="new-task-title-error">{titleError}</FieldError>
            </Field>
          </form>

          {!wsId ? (
            <PageEmpty label="Create and select a workspace first" />
          ) : tasksQ.isPending ? (
            <PageLoading />
          ) : tasksQ.isError ? (
            <PageError
              message={apiErrorMessage(tasksQ.error, 'Could not load the task list')}
              onRetry={() => void tasksQ.refetch()}
            />
          ) : tasks.length === 0 ? (
            <PageEmpty label="No tasks yet" />
          ) : (
            <ul className="space-y-2">
              {tasks.map((t) => (
                <li key={t.id} className="flex items-center gap-3 rounded-lg border border-border p-3">
                  <button
                    onClick={() => updateTask.mutate({ id: t.id, done: !t.done })}
                    disabled={updateTask.isPending}
                    aria-pressed={t.done}
                    aria-label={t.done ? `Mark ${t.title} as not done` : `Mark ${t.title} as done`}
                    className={`flex h-5 w-5 shrink-0 items-center justify-center rounded border text-xs transition-colors ${
                      t.done
                        ? 'border-primary bg-primary text-primary-foreground'
                        : 'border-input hover:border-primary/60'
                    }`}
                  >
                    {t.done ? '✓' : ''}
                  </button>
                  {editingId === t.id ? (
                    <Input
                      autoFocus
                      value={editTitle}
                      onChange={(e) => setEditTitle(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') commitEdit()
                        if (e.key === 'Escape') setEditingId(null)
                      }}
                      onBlur={commitEdit}
                      aria-label="Edit task title"
                      className="flex-1"
                    />
                  ) : (
                    <span
                      className={`flex-1 truncate ${t.done ? 'text-muted-foreground line-through' : 'text-foreground'}`}
                    >
                      {t.title}
                    </span>
                  )}
                  {editingId !== t.id && (
                    <div className="flex shrink-0 gap-1">
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={`Edit ${t.title}`}
                        disabled={updateTask.isPending}
                        onClick={() => startEdit(t)}
                      >
                        <Pencil size={14} />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={`Delete ${t.title}`}
                        disabled={deleteTask.isPending}
                        onClick={() => onRemove(t)}
                      >
                        <Trash2 size={14} className="text-destructive" />
                      </Button>
                    </div>
                  )}
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Usage</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          {usageError ? (
            <PageError
              message={apiErrorMessage(usageError, 'Could not load usage')}
              onRetry={() => void refetchUsage()}
            />
          ) : usageLoading ? (
            <PageLoading label="Loading usage…" />
          ) : usage && usage.items.length > 0 ? (
            <>
              <p className="text-sm text-muted-foreground">
                Plan <span className="font-medium text-foreground">{usage.plan_code}</span>
                {' · '}Billing period {usage.period}
              </p>
              <DataTable
                columns={usageColumns}
                rows={usage.items}
                rowKey={(it) => it.key}
                loading={usageLoading}
              />
              {preview && preview.items.length > 0 && preview.projected_total_cents > 0 && (
                <Alert className="border-amber-500/40 bg-amber-50 text-amber-800">
                  <TriangleAlert aria-hidden="true" />
                  <AlertTitle>Estimated charges</AlertTitle>
                  <AlertDescription>
                    Projected overage{' '}
                    <span className="font-medium">
                      ${(preview.projected_total_cents / 100).toFixed(2)}
                    </span>{' '}
                    ({preview.items.filter((it) => it.projected_overage_cents > 0).map((it) => dimLabel(it.dim)).join(', ')})
                  </AlertDescription>
                </Alert>
              )}
            </>
          ) : (
            <PageEmpty label="No usage dimensions" />
          )}
        </CardContent>
      </Card>
    </div>
  )
}
