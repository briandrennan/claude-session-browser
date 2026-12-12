import { useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { ArrowLeft, ChevronDown, ChevronRight, Copy, Download } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { FormatPicker } from '@/components/export-dialog'
import { exportSummary, runExport, type ExportPageState } from '@/lib/export'
import { PromptEditor } from '@/components/prompt-editor'
import { RedactionEditor } from '@/components/redaction-editor'
import { summarize } from '@/lib/export'
import type { ExportFormat, PromptEdit, RedactionSpec, Summary } from '@/lib/api'
import { dateTime, sessionHref } from '@/lib/format'

type PerSession = { include: boolean; custom?: RedactionSpec; edits: PromptEdit[]; matches?: number[] }

type State = {
  sessions: Summary[]
  shared: RedactionSpec
  per: Record<string, PerSession>
  format: ExportFormat
  name: string
}

// Prompt edits can be real work, so the page survives a reload.
const STORE = 'csb-export-page'

function initial(from?: ExportPageState): State | undefined {
  if (from?.sessions?.length) {
    return {
      sessions: from.sessions,
      shared: from.redaction ?? {},
      per: Object.fromEntries(from.sessions.map((s) => [s.id, { include: true, edits: [] }])),
      format: 'zip',
      name: '',
    }
  }
  try {
    const saved = sessionStorage.getItem(STORE)
    return saved ? (JSON.parse(saved) as State) : undefined
  } catch {
    return undefined
  }
}

// ExportPage exports several sessions, each with its own redaction (or the shared settings)
// and its own prompt edits.
export function ExportPage() {
  const location = useLocation()
  const [state, setState] = useState<State | undefined>(() => initial(location.state as ExportPageState | undefined))
  const [open, setOpen] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>()

  useEffect(() => {
    document.title = 'Export · Session Browser'
  }, [])
  useEffect(() => {
    if (state) sessionStorage.setItem(STORE, JSON.stringify(state))
  }, [state])

  if (!state) {
    return (
      <div className="flex flex-col gap-3">
        <h1 className="text-2xl font-semibold tracking-tight">Export sessions</h1>
        <p className="text-muted-foreground">
          Nothing selected. Pick sessions in the{' '}
          <Link to="/" className="underline">
            session table
          </Link>{' '}
          (or open one) and choose “Redact per session…”.
        </p>
      </div>
    )
  }

  const patch = (p: Partial<State>) => setState((s) => s && { ...s, ...p })
  const patchOne = (id: string, p: Partial<PerSession>) =>
    setState((s) => s && { ...s, per: { ...s.per, [id]: { ...s.per[id], ...p } } })
  const included = state.sessions.filter((s) => state.per[s.id]?.include)

  const go = async () => {
    setBusy(true)
    setMsg(undefined)
    try {
      const t = await runExport({
        format: state.format,
        name: state.name,
        redaction: state.shared,
        sessions: included.map((s) => ({ id: s.id, redaction: state.per[s.id].custom, promptEdits: state.per[s.id].edits })),
      })
      setMsg({ ok: true, text: exportSummary(t) })
    } catch (e) {
      setMsg({ ok: false, text: (e as Error).message })
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <Link to="/" className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
          <ArrowLeft className="size-4" /> All sessions
        </Link>
        <h1 className="text-2xl font-semibold tracking-tight">Export sessions</h1>
        <p className="text-sm text-muted-foreground">
          Each session uses the shared redaction unless you give it its own. Prompt edits are per session and apply either way.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Shared redaction</CardTitle>
          <CardDescription>Applies to every session set to “Shared”.</CardDescription>
        </CardHeader>
        <CardContent>
          <RedactionEditor value={state.shared} onChange={(shared) => patch({ shared })} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>
            Sessions <span className="text-muted-foreground">({included.length} of {state.sessions.length} included)</span>
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col divide-y">
          {state.sessions.map((s) => {
            const p = state.per[s.id] ?? { include: true, edits: [] }
            const isOpen = open === s.id
            const spec = p.custom ?? state.shared
            return (
              <div key={s.id} className="flex flex-col gap-3 py-3">
                <div className="flex flex-wrap items-center gap-3">
                  <Checkbox checked={p.include} disabled={s.archived} onCheckedChange={(v) => patchOne(s.id, { include: v === true })} />
                  <button className="flex items-center gap-1 text-left" onClick={() => setOpen(isOpen ? undefined : s.id)} aria-expanded={isOpen}>
                    {isOpen ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                    <span className="font-medium">{s.title}</span>
                  </button>
                  <span className="text-xs text-muted-foreground">
                    {s.project} · {dateTime(s.start)} · {s.userPrompts} prompts
                  </span>
                  {s.archived && <Badge variant="outline">archived: no transcript</Badge>}
                  <span className="ml-auto flex items-center gap-2">
                    <span className="text-xs text-muted-foreground">
                      {summarize(spec)}
                      {p.edits.length > 0 && ` · ${p.edits.length} prompt edit${p.edits.length > 1 ? 's' : ''}`}
                    </span>
                    <Button
                      size="xs"
                      variant={p.custom ? 'ghost' : 'secondary'}
                      onClick={() => patchOne(s.id, { custom: undefined })}
                    >
                      Shared
                    </Button>
                    <Button
                      size="xs"
                      variant={p.custom ? 'secondary' : 'ghost'}
                      onClick={() => {
                        patchOne(s.id, { custom: p.custom ?? structuredClone(state.shared) })
                        setOpen(s.id)
                      }}
                    >
                      Custom
                    </Button>
                  </span>
                </div>
                {isOpen && !s.archived && (
                  <div className="flex flex-col gap-4 rounded-lg border bg-muted/30 p-4">
                    <div className="flex items-center gap-2 text-sm">
                      <Link to={sessionHref(s.id, s.title)} className="text-xs underline" target="_blank">
                        Open session
                      </Link>
                    </div>
                    {p.custom ? (
                      <div className="flex flex-col gap-2">
                        <div className="flex items-center gap-2">
                          <span className="text-sm font-medium">This session's redaction</span>
                          <Button size="xs" variant="ghost" onClick={() => patchOne(s.id, { custom: structuredClone(state.shared) })}>
                            <Copy /> Reset to shared
                          </Button>
                        </div>
                        <RedactionEditor value={p.custom} onChange={(custom) => patchOne(s.id, { custom })} matches={p.matches} />
                      </div>
                    ) : (
                      <p className="text-xs text-muted-foreground">Uses the shared redaction. Choose “Custom” to give this session its own.</p>
                    )}
                    <div className="flex flex-col gap-2">
                      <span className="text-sm font-medium">Prompts</span>
                      <PromptEditor
                        sessionId={s.id}
                        spec={spec}
                        edits={p.edits}
                        onEdits={(edits) => patchOne(s.id, { edits })}
                        onPreview={(pv) => patchOne(s.id, { matches: pv.stats.ruleMatches })}
                      />
                    </div>
                  </div>
                )}
              </div>
            )
          })}
        </CardContent>
      </Card>

      <div className="sticky bottom-0 flex flex-wrap items-center gap-3 border-t bg-background/90 py-3 backdrop-blur">
        <FormatPicker value={state.format} onChange={(format) => patch({ format })} />
        <Input className="h-8 w-64 text-xs" placeholder="Archive name (optional)" value={state.name} onChange={(e) => patch({ name: e.target.value })} />
        {msg && <span className={msg.ok ? 'text-sm text-muted-foreground' : 'text-sm text-destructive'}>{msg.text}</span>}
        <Button className="ml-auto" disabled={busy || !included.length} onClick={go}>
          <Download /> {busy ? 'Preparing…' : `Export ${included.length} session${included.length === 1 ? '' : 's'}`}
        </Button>
      </div>
    </div>
  )
}
