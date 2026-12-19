import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { CalendarIcon } from 'lucide-react'
import type { DateRange } from 'react-day-picker'
import { Button } from '@/components/ui/button'
import { Calendar } from '@/components/ui/calendar'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Skeleton } from '@/components/ui/skeleton'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Section, Stat } from '@/components/section'
import { SessionTable } from '@/components/session-table'
import { UPLOADS_CHANGED } from '@/components/upload-dialog'
import { ClassifyButton } from '@/components/suggestion'
import { formatMetric, UsageChart, type Metric } from '@/components/usage-chart'
import { useFetch } from '@/hooks/use-fetch'
import { api, promptTokens, totalTokens, type ClassifierStatus, type Summary, type UsageResult } from '@/lib/api'
import { duration, modelLabel, sessionHref, tokens, usd } from '@/lib/format'
import { bestInk, mix, parseColor } from '@/lib/color'
import { PRESETS, presetRange, type Preset } from '@/lib/range'
import type { Grouping } from '@/lib/series'
import { useThemeContext } from '@/theme/provider'

const GROUPS: { value: Grouping; label: string }[] = [
  { value: 'project', label: 'Project' },
  { value: 'model', label: 'Model' },
  { value: 'project_model', label: 'Project × Model' },
  { value: 'source', label: 'Person' },
]
const METRICS: { value: Metric; label: string }[] = [
  { value: 'cost', label: 'API cost' },
  { value: 'tokens', label: 'All tokens' },
  { value: 'output', label: 'Output tokens' },
  { value: 'sessions', label: 'Sessions' },
]

function useDashboardParams() {
  const [params, setParams] = useSearchParams()
  const preset = (params.get('range') ?? '7D') as Preset
  const group = (params.get('group') ?? 'project') as Grouping
  const metric = (params.get('metric') ?? 'cost') as Metric
  const from = params.get('from')
  const to = params.get('to')
  // Recompute "now" only when the preset or custom bounds change.
  const range = useMemo(
    () =>
      preset === 'custom' && from && to
        ? { from: new Date(`${from}T00:00:00`), to: new Date(`${to}T23:59:59`) }
        : presetRange(preset === 'custom' ? '7D' : preset),
    [preset, from, to],
  )
  const set = (patch: Record<string, string | null>) =>
    setParams((p) => {
      for (const [k, v] of Object.entries(patch)) v === null ? p.delete(k) : p.set(k, v)
      return p
    })
  return { preset, group, metric, range, set }
}

const ymd = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`

export function DashboardPage() {
  const { preset, group, metric, range, set } = useDashboardParams()
  const meta = useFetch(() => api.meta(), [])
  // The grouping travels with its data: useFetch keeps the previous result while the next one
  // loads, and charting old rows under the new grouping flashes a wrong chart and drops
  // Distinct slot assignments.
  const usage = useFetch(() => api.usage(range, group).then((data) => ({ group, data })), [range, group])
  const shownGroup = usage.data?.group ?? group
  const matrix = useFetch(() => api.usage(range, 'project_model'), [range])
  const sessions = useFetch(() => api.sessions(range), [range])
  const reloadSessions = sessions.reload
  useEffect(() => {
    window.addEventListener(UPLOADS_CHANGED, reloadSessions)
    return () => window.removeEventListener(UPLOADS_CHANGED, reloadSessions)
  }, [reloadSessions])
  // Uploaded sessions are someone else's: listed in the table, left out of your own stats.
  const own = useMemo(() => sessions.data?.filter((s) => !s.uploaded), [sessions.data])
  const [vocab, setVocab] = useState<string[]>()
  const vocabulary = vocab ?? meta.data?.tags ?? []
  const labels = meta.data?.modelLabels ?? {}

  const groupLabel = useCallback(
    (g: string) => {
      if (shownGroup === 'model') return modelLabel(g, labels)
      if (shownGroup === 'project_model') {
        const [p, m] = g.split(' · ')
        return `${p} · ${modelLabel(m ?? '', labels)}`
      }
      return g
    },
    [shownGroup, labels],
  )

  const archivedCount = own?.filter((s) => s.archived).length ?? 0

  const updateSession = (id: string, patch: Partial<Summary>) =>
    sessions.setData((list) => list?.map((s) => (s.id === id ? { ...s, ...patch } : s)))

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="mr-auto text-2xl font-semibold tracking-tight">Usage</h1>
        <Pick value={preset} options={PRESETS.map((p) => ({ value: p, label: p }))} onPick={(v) => v !== 'custom' && set({ range: v, from: null, to: null })} />
        <CustomRange
          active={preset === 'custom'}
          range={range}
          onChange={(r) => r.from && r.to && set({ range: 'custom', from: ymd(r.from), to: ymd(r.to) })}
        />
        <Pick value={group} options={GROUPS.filter((g) => g.value !== 'source' || (meta.data?.sources.length ?? 0) > 1)} onPick={(v) => set({ group: v })} />
      </div>

      <KpiRow usage={usage.data?.data} sessions={own} />

      <Card>
        <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle>{METRICS.find((m) => m.value === metric)?.label} over time</CardTitle>
            <CardDescription>
              By {GROUPS.find((g) => g.value === shownGroup)?.label.toLowerCase()} · list price at time of use, subagents included
            </CardDescription>
          </div>
          <Pick value={metric} options={METRICS} onPick={(v) => set({ metric: v })} itemClass="px-2.5 text-xs" />
        </CardHeader>
        <CardContent>
          {metric !== 'sessions' && archivedCount > 0 && (
            <p className="mb-3 text-xs text-muted-foreground">
              {archivedCount} archived {archivedCount === 1 ? 'session has' : 'sessions have'} no usage data left (Claude Code deleted the
              transcripts), so {archivedCount === 1 ? 'it is' : 'they are'} not in this chart.{' '}
              <button className="underline hover:text-foreground" onClick={() => set({ metric: 'sessions' })}>
                Show sessions
              </button>
            </p>
          )}
          {usage.data ? (
            <UsageChart
              data={usage.data.data}
              metric={metric}
              hourly={usage.data.data.buckets[0]?.length > 10}
              grouping={usage.data.group}
              label={groupLabel}
            />
          ) : (
            <Skeleton className="h-[300px] w-full" />
          )}
        </CardContent>
      </Card>

      <div className="grid gap-6 lg:grid-cols-5">
        <Section
          title="Project × model"
          description="API-equivalent cost; darker cells cost more. Shows how the model mix differs per project."
          className="lg:col-span-3"
        >
          {matrix.data ? <Matrix data={matrix.data} labels={labels} /> : <Skeleton className="h-40" />}
        </Section>
        <Section title="Friction signals" description="Where time and tokens were likely wasted in this range" className="lg:col-span-2">
          {own ? <Friction sessions={own} /> : <Skeleton className="h-40" />}
        </Section>
      </div>

      <TagBreakdown
        sessions={own ?? []}
        classifier={meta.data?.classifier}
        onClassify={() => api.classify({ from: range.from.toISOString(), to: range.to.toISOString() })}
        onDone={sessions.reload}
      />

      <Section title="Sessions" description="Sessions active in the selected range. Click a row to open its transcript.">
        {sessions.data ? (
          <SessionTable sessions={sessions.data} vocabulary={vocabulary} labels={labels} onUpdate={updateSession} onVocabulary={setVocab} />
        ) : (
          <Skeleton className="h-64" />
        )}
      </Section>
      {(usage.error || sessions.error) && <p className="text-sm text-destructive">{(usage.error ?? sessions.error)?.message}</p>}
    </div>
  )
}

function Pick<T extends string>({ value, options, onPick, itemClass = 'px-3' }: { value: T; options: readonly { value: T; label: string }[]; onPick: (v: T) => void; itemClass?: string }) {
  return (
    <ToggleGroup type="single" variant="outline" size="sm" value={value} onValueChange={(v) => v && onPick(v as T)}>
      {options.map((o) => (
        <ToggleGroupItem key={o.value} value={o.value} className={itemClass}>
          {o.label}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

function CustomRange({ active, range, onChange }: { active: boolean; range: { from: Date; to: Date }; onChange: (r: DateRange) => void }) {
  const [draft, setDraft] = useState<DateRange | undefined>()
  return (
    <Popover onOpenChange={(o) => o && setDraft({ from: range.from, to: range.to })}>
      <PopoverTrigger asChild>
        <Button variant={active ? 'secondary' : 'outline'} size="sm">
          <CalendarIcon />
          {active ? `${range.from.toLocaleDateString()} – ${range.to.toLocaleDateString()}` : 'Custom'}
        </Button>
      </PopoverTrigger>
      <PopoverContent className="w-auto p-0" align="end">
        <Calendar
          mode="range"
          numberOfMonths={2}
          selected={draft}
          defaultMonth={range.from}
          disabled={{ after: new Date() }}
          onSelect={(r) => {
            setDraft(r)
            if (r?.from && r?.to && r.from.getTime() !== r.to.getTime()) onChange(r)
          }}
        />
      </PopoverContent>
    </Popover>
  )
}

const sum = <T,>(xs: T[], f: (x: T) => number) => xs.reduce((a, x) => a + f(x), 0)

function KpiRow({ usage, sessions }: { usage?: UsageResult; sessions?: Summary[] }) {
  if (!usage || !sessions) {
    return (
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        {Array.from({ length: 6 }, (_, i) => (
          <Skeleton key={i} className="h-[92px]" />
        ))}
      </div>
    )
  }
  const cost = sum(usage.rows, (r) => r.cost)
  const all = sum(usage.rows, (r) => totalTokens(r.usage))
  const output = sum(usage.rows, (r) => r.usage.output)
  const prompt = sum(usage.rows, (r) => promptTokens(r.usage))
  const cacheRead = sum(usage.rows, (r) => r.usage.cacheRead)
  const active = sum(sessions, (s) => s.activeSeconds)
  const agents = sum(sessions, (s) => s.subagents)
  const priced = sessions.filter((s) => !s.archived).length
  const archived = sessions.length - priced
  return (
    <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
      <Stat big label="API-equivalent cost" value={usd(cost)} sub={priced ? `${usd(cost / priced)} / session` : undefined} />
      <Stat big label="Sessions" value={`${sessions.length}`} sub={archived ? `${archived} archived · ${agents} subagents` : `${agents} subagents launched`} />
      <Stat big label="Active time" value={duration(active)} sub="gaps capped at 5 min" />
      <Stat big label="Tokens processed" value={tokens(all)} sub={`${tokens(output)} output`} />
      <Stat big label="Cache hit rate" value={prompt ? `${Math.round((cacheRead / prompt) * 100)}%` : '–'} sub="cache reads / prompt tokens" />
      <Stat big label="Cost per active hour" value={active ? usd(cost / (active / 3600)) : '–'} />
    </div>
  )
}

function Matrix({ data, labels }: { data: UsageResult; labels: Record<string, string> }) {
  const { projects, models, cells, max } = useMemo(() => {
    const cells = new Map<string, number>()
    const pTot = new Map<string, number>()
    const mTot = new Map<string, number>()
    for (const r of data.rows) {
      const [p, m] = r.group.split(' · ')
      cells.set(r.group, (cells.get(r.group) ?? 0) + r.cost)
      pTot.set(p, (pTot.get(p) ?? 0) + r.cost)
      mTot.set(m, (mTot.get(m) ?? 0) + r.cost)
    }
    const sort = (m: Map<string, number>) => [...m.entries()].filter(([, v]) => v > 0).sort((a, b) => b[1] - a[1]).map(([k]) => k)
    return { projects: sort(pTot).slice(0, 12), models: sort(mTot), cells, max: Math.max(0, ...cells.values()) }
  }, [data])
  const ink = useCellInk()
  if (!projects.length) return <p className="text-sm text-muted-foreground">No usage in this range.</p>
  return (
    <div className="overflow-x-auto">
      <table className="w-full border-separate border-spacing-0.5 text-sm">
        <thead>
          <tr>
            <th />
            {models.map((m) => (
              <th key={m} className="px-2 pb-1 text-left text-xs font-medium whitespace-nowrap text-muted-foreground">
                {modelLabel(m, labels)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {projects.map((p) => (
            <tr key={p}>
              <td className="max-w-48 truncate pr-3 text-xs font-medium">{p}</td>
              {models.map((m) => {
                const v = cells.get(`${p} · ${m}`) ?? 0
                const t = max ? v / max : 0
                const pct = Math.round(12 + t * 88)
                return (
                  <td
                    key={m}
                    title={`${p} · ${modelLabel(m, labels)}: ${usd(v)}`}
                    className="h-9 min-w-20 rounded-sm px-2 text-right font-mono text-xs tabular-nums"
                    style={{
                      background: v ? `color-mix(in oklab, var(--sequential) ${pct}%, var(--card))` : 'var(--muted)',
                      color: v ? ink(pct) : undefined,
                    }}
                  >
                    {v ? usd(v) : ''}
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

// Text color for a heatmap cell: recompute the CSS mix (`color-mix(in oklab, sequential N%,
// card)`) for the shown theme and take whichever of the theme's two inks — foreground, or the
// card color as the inverse — has the higher WCAG contrast on it (black/white if neither
// reaches 4.5:1). A fixed "white past 50%" fails pastel ramps: Catppuccin Mocha's sequential
// is light, so white on it measured 2.1:1, as did base light at 56%.
function useCellInk() {
  const { ui } = useThemeContext().shown
  return useMemo(() => {
    const seq = parseColor(ui.sequential)
    const card = parseColor(ui.card)
    const inks = [ui.foreground, ui.card].map(parseColor).filter((c): c is string => !!c)
    // One ink per whole percent the cells can use.
    const table = seq && card && inks.length ? Array.from({ length: 101 }, (_, p) => bestInk(mix(card, seq, p / 100), inks)) : []
    return (pct: number) => table[pct]
  }, [ui.sequential, ui.card, ui.foreground])
}

function Friction({ sessions }: { sessions: Summary[] }) {
  const items = [
    { label: 'Failed tool calls', value: sum(sessions, (s) => s.toolErrors), of: sum(sessions, (s) => s.toolCalls) },
    { label: 'Rejected tool calls', value: sum(sessions, (s) => s.rejections) },
    { label: 'User interruptions', value: sum(sessions, (s) => s.interrupts) },
    { label: 'Context compactions', value: sum(sessions, (s) => s.compactions) },
  ]
  const worst = [...sessions]
    .map((s) => ({ s, score: s.toolErrors + s.rejections * 2 + s.interrupts * 3 + s.compactions * 2 }))
    .filter((x) => x.score > 0)
    .sort((a, b) => b.score - a.score)
    .slice(0, 5)
  return (
    <div className="flex flex-col gap-4">
      <dl className="grid grid-cols-2 gap-3">
        {items.map((i) => (
          <div key={i.label} className="rounded-lg border p-3">
            <dt className="text-xs text-muted-foreground">{i.label}</dt>
            <dd className="font-mono text-xl font-semibold tabular-nums">
              {i.value}
              {i.of ? <span className="ml-1 text-xs font-normal text-muted-foreground">/ {i.of}</span> : null}
            </dd>
          </div>
        ))}
      </dl>
      <div>
        <div className="mb-2 text-xs font-medium text-muted-foreground">Highest-friction sessions</div>
        {worst.length ? (
          <ul className="flex flex-col gap-1 text-sm">
            {worst.map(({ s }) => (
              <li key={s.id} className="flex items-center gap-2">
                <Link to={sessionHref(s.id, s.title)} className="truncate hover:underline">
                  {s.title}
                </Link>
                <span className="ml-auto shrink-0 font-mono text-xs text-muted-foreground">
                  {s.toolErrors}e · {s.rejections}r · {s.interrupts}i
                </span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-muted-foreground">No friction recorded. 🎉</p>
        )}
      </div>
    </div>
  )
}

type TagBreakdownProps = {
  sessions: Summary[]
  classifier?: ClassifierStatus
  onClassify: () => Promise<{ status: ClassifierStatus }>
  onDone: () => void
}

function TagBreakdown({ sessions, classifier, onClassify, onDone }: TagBreakdownProps) {
  const unclassified = sessions.filter(
    (s) => !s.tags.length && s.userPrompts > 0 && !s.archived && (!s.suggestion || s.suggestion.status === 'error'),
  ).length
  const pending = sessions.filter((s) => s.suggestion?.status === 'pending').length
  const rows = useMemo(() => {
    const m = new Map<string, { n: number; cost: number; active: number }>()
    for (const s of sessions) {
      for (const t of s.tags.length ? s.tags : ['(unclassified)']) {
        const r = m.get(t) ?? { n: 0, cost: 0, active: 0 }
        r.n++
        r.cost += s.cost
        r.active += s.activeSeconds
        m.set(t, r)
      }
    }
    return [...m.entries()].sort((a, b) => b[1].cost - a[1].cost)
  }, [sessions])
  const max = Math.max(0, ...rows.map(([, r]) => r.cost))
  if (!rows.length) return null
  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
        <div>
          <CardTitle>By purpose</CardTitle>
          <CardDescription>
            Session cost by classification tag (a session with several tags counts toward each)
            {pending > 0 && ` · ${pending} suggestion${pending > 1 ? 's' : ''} awaiting review in the table below`}
          </CardDescription>
        </div>
        <ClassifyButton
          label={`Suggest tags for ${unclassified} unclassified`}
          disabled={unclassified === 0}
          status={classifier}
          request={onClassify}
          onDone={onDone}
        />
      </CardHeader>
      <CardContent className="flex flex-col gap-2">
        {rows.map(([tag, r]) => (
          <div key={tag} className="grid grid-cols-[10rem_1fr_auto] items-center gap-3 text-sm">
            <span className={tag === '(unclassified)' ? 'text-muted-foreground italic' : ''}>{tag}</span>
            <div className="h-2 rounded-full bg-muted">
              <div className="h-2 rounded-full bg-[var(--sequential)]" style={{ width: `${max ? (r.cost / max) * 100 : 0}%` }} />
            </div>
            <span className="font-mono text-xs tabular-nums text-muted-foreground">
              {formatMetric(r.cost, 'cost')} · {r.n} sessions · {duration(r.active)}
            </span>
          </div>
        ))}
      </CardContent>
    </Card>
  )
}

