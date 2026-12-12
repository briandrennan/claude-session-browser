import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router'
import { ArrowDown, ArrowUp, Download, Filter, Search, SlidersHorizontal } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ExportAllDialog } from '@/components/export-dialog'
import type { ExportPageState } from '@/lib/export'
import { SuggestionReview } from '@/components/suggestion'
import { TagEditor } from '@/components/tag-editor'
import type { Summary } from '@/lib/api'
import { dateTime, duration, modelLabel, sessionHref, usd } from '@/lib/format'

type SortKey = 'start' | 'title' | 'project' | 'activeSeconds' | 'userPrompts' | 'toolCalls' | 'cost' | 'friction'

const friction = (s: Summary) => s.toolErrors + s.rejections + s.interrupts

type Props = {
  sessions: Summary[]
  vocabulary: string[]
  labels: Record<string, string>
  onUpdate: (id: string, patch: Partial<Summary>) => void
  onVocabulary: (tags: string[]) => void
}

export function SessionTable({ sessions, vocabulary, labels, onUpdate, onVocabulary }: Props) {
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: 'start', desc: true })
  const [filters, setFilters] = useState<{ project: Set<string>; model: Set<string>; tag: Set<string>; source: Set<string> }>({
    project: new Set(),
    model: new Set(),
    tag: new Set(),
    source: new Set(),
  })
  const [limit, setLimit] = useState(50)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [exporting, setExporting] = useState(false)

  const options = useMemo(
    () => ({
      project: [...new Set(sessions.map((s) => s.project))].sort(),
      model: [...new Set(sessions.flatMap((s) => s.models))].sort(),
      tag: [...new Set([...vocabulary, ...sessions.flatMap((s) => s.tags)])].sort(),
      source: [...new Set(sessions.map((s) => s.source))].sort(),
    }),
    [sessions, vocabulary],
  )

  const rows = useMemo(() => {
    const needle = q.trim().toLowerCase()
    const out = sessions.filter(
      (s) =>
        (!needle || `${s.title} ${s.firstPrompt} ${s.project} ${s.id}`.toLowerCase().includes(needle)) &&
        (!filters.project.size || filters.project.has(s.project)) &&
        (!filters.source.size || filters.source.has(s.source)) &&
        (!filters.model.size || s.models.some((m) => filters.model.has(m))) &&
        (!filters.tag.size || s.tags.some((t) => filters.tag.has(t))),
    )
    const val = (s: Summary): number | string =>
      sort.key === 'friction' ? friction(s) : sort.key === 'start' ? s.start : (s[sort.key] as number | string)
    out.sort((a, b) => {
      const x = val(a)
      const y = val(b)
      const c = typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y))
      return sort.desc ? -c : c
    })
    return out
  }, [sessions, q, filters, sort])

  const toggleFilter = (k: keyof typeof filters, v: string) =>
    setFilters((f) => {
      const next = new Set(f[k])
      next.has(v) ? next.delete(v) : next.add(v)
      return { ...f, [k]: next }
    })
  const activeFilters = Object.values(filters).reduce((a, s) => a + s.size, 0)

  // Export acts on the ticked rows, or on every row the filters show.
  const picked = sessions.filter((s) => selected.has(s.id))
  const target = picked.length ? picked : rows
  const allTicked = rows.length > 0 && rows.every((s) => selected.has(s.id))
  const tick = (id: string) =>
    setSelected((cur) => {
      const next = new Set(cur)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  const Head = ({ k, children, className }: { k: SortKey; children: React.ReactNode; className?: string }) => (
    <TableHead className={className}>
      <button
        className="inline-flex items-center gap-1 hover:text-foreground"
        onClick={() => setSort((s) => ({ key: k, desc: s.key === k ? !s.desc : true }))}
      >
        {children}
        {sort.key === k && (sort.desc ? <ArrowDown className="size-3" /> : <ArrowUp className="size-3" />)}
      </button>
    </TableHead>
  )

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative w-full max-w-sm">
          <Search className="absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input placeholder="Search titles, prompts, projects…" value={q} onChange={(e) => setQ(e.target.value)} className="pl-8" />
        </div>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="outline" size="sm">
              <Filter /> Filters {activeFilters > 0 && <Badge className="ml-1 h-4 px-1.5">{activeFilters}</Badge>}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="max-h-96 w-64 overflow-y-auto">
            {(['project', 'model', 'tag', 'source'] as const).map((k, i) =>
              options[k].length > (k === 'source' ? 1 : 0) ? (
                <div key={k}>
                  {i > 0 && <DropdownMenuSeparator />}
                  <DropdownMenuLabel className="capitalize">{k}</DropdownMenuLabel>
                  {options[k].map((v) => (
                    <DropdownMenuCheckboxItem
                      key={v}
                      checked={filters[k].has(v)}
                      onCheckedChange={() => toggleFilter(k, v)}
                      onSelect={(e) => e.preventDefault()}
                    >
                      {k === 'model' ? modelLabel(v, labels) : v}
                    </DropdownMenuCheckboxItem>
                  ))}
                </div>
              ) : null,
            )}
          </DropdownMenuContent>
        </DropdownMenu>
        {activeFilters > 0 && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => setFilters({ project: new Set(), model: new Set(), tag: new Set(), source: new Set() })}
          >
            Clear
          </Button>
        )}
        <span className="ml-auto text-xs text-muted-foreground">
          {picked.length > 0 && (
            <>
              {picked.length} selected ·{' '}
              <button className="underline" onClick={() => setSelected(new Set())}>
                clear
              </button>{' '}
              ·{' '}
            </>
          )}
          {rows.length} of {sessions.length} sessions
        </span>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="outline" size="sm" disabled={!target.length}>
              <Download /> Export
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuLabel className="font-normal text-muted-foreground">
              {picked.length ? `${picked.length} selected` : `All ${rows.length} shown`}
            </DropdownMenuLabel>
            <DropdownMenuItem onSelect={() => setExporting(true)}>
              <Download /> Export all with one redaction…
            </DropdownMenuItem>
            <DropdownMenuItem
              onSelect={() => navigate('/export', { state: { sessions: target.filter((s) => !s.archived) } satisfies ExportPageState })}
            >
              <SlidersHorizontal /> Redact per session…
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        {exporting && <ExportAllDialog open={exporting} onOpenChange={setExporting} sessions={target} />}
      </div>
      <div className="overflow-x-auto rounded-lg border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-8">
                <Checkbox
                  aria-label="Select all shown sessions"
                  checked={allTicked}
                  onCheckedChange={() => setSelected(allTicked ? new Set() : new Set(rows.map((s) => s.id)))}
                />
              </TableHead>
              <Head k="start">Date</Head>
              <Head k="title">Session</Head>
              <Head k="project">Project</Head>
              <TableHead>Models</TableHead>
              <TableHead>Purpose</TableHead>
              <Head k="activeSeconds" className="text-right">Active</Head>
              <Head k="userPrompts" className="text-right">Prompts</Head>
              <Head k="toolCalls" className="text-right">Tools</Head>
              <Head k="friction" className="text-right">Friction</Head>
              <Head k="cost" className="text-right">Cost</Head>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.slice(0, limit).map((s) => (
              <TableRow key={s.id} className="cursor-pointer" onClick={() => navigate(sessionHref(s.id, s.title))}>
                <TableCell onClick={(e) => e.stopPropagation()}>
                  <Checkbox aria-label="Select session" checked={selected.has(s.id)} onCheckedChange={() => tick(s.id)} />
                </TableCell>
                <TableCell className="font-mono text-xs whitespace-nowrap text-muted-foreground">{dateTime(s.start)}</TableCell>
                <TableCell className="max-w-[22rem]">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate font-medium">{s.title}</span>
                    {s.archived && (
                      <Badge variant="outline" className="shrink-0 font-normal text-muted-foreground" title="Transcript deleted by Claude Code; rebuilt from prompt history">
                        archived
                      </Badge>
                    )}
                    {s.uploaded && (
                      <Badge variant="outline" className="shrink-0 font-normal text-muted-foreground" title={`Uploaded (${s.source}); temporary`}>
                        uploaded
                      </Badge>
                    )}
                  </div>
                  {s.firstPrompt && s.firstPrompt !== s.title && (
                    <div className="truncate text-xs text-muted-foreground">{s.firstPrompt}</div>
                  )}
                </TableCell>
                <TableCell className="whitespace-nowrap">
                  {s.project}
                  {options.source.length > 1 && <div className="text-xs text-muted-foreground">{s.source}</div>}
                </TableCell>
                <TableCell>
                  <div className="flex flex-wrap gap-1">
                    {s.models.map((m) => (
                      <Badge key={m} variant="outline" className="font-normal">
                        {modelLabel(m, labels)}
                      </Badge>
                    ))}
                  </div>
                </TableCell>
                <TableCell>
                  <div className="flex flex-col gap-1">
                    <TagEditor
                      compact
                      sessionId={s.id}
                      tags={s.tags}
                      vocabulary={vocabulary}
                      onChange={(t) => onUpdate(s.id, { tags: t })}
                      onVocabulary={onVocabulary}
                    />
                    <SuggestionReview
                      compact
                      sessionId={s.id}
                      suggestion={s.suggestion}
                      onResolved={(tags, suggestion) => {
                        onUpdate(s.id, { tags, suggestion })
                        const added = tags.filter((t) => !vocabulary.includes(t))
                        if (added.length) onVocabulary([...vocabulary, ...added])
                      }}
                    />
                  </div>
                </TableCell>
                <TableCell className="text-right font-mono text-xs tabular-nums">{duration(s.activeSeconds)}</TableCell>
                <TableCell className="text-right font-mono text-xs tabular-nums">{s.userPrompts}</TableCell>
                <TableCell className="text-right font-mono text-xs tabular-nums">
                  {s.toolCalls}
                  {s.subagents > 0 && <span className="text-muted-foreground"> +{s.subagents}a</span>}
                </TableCell>
                <TableCell className="text-right font-mono text-xs tabular-nums">
                  {friction(s) > 0 ? <span className="text-[var(--critical)]">{friction(s)}</span> : <span className="text-muted-foreground">0</span>}
                </TableCell>
                <TableCell className="text-right font-mono text-xs font-medium tabular-nums">
                  {s.archived ? <span className="text-muted-foreground">–</span> : usd(s.cost)}
                </TableCell>
              </TableRow>
            ))}
            {!rows.length && (
              <TableRow>
                <TableCell colSpan={11} className="h-24 text-center text-muted-foreground">
                  No sessions match.
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </div>
      {rows.length > limit && (
        <Button variant="outline" size="sm" className="self-center" onClick={() => setLimit((l) => l + 100)}>
          Show more ({rows.length - limit} remaining)
        </Button>
      )}
    </div>
  )
}
