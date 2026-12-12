import { useMemo, useState } from 'react'
import { Eye, RotateCcw, Search, Trash2, Undo2 } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { useFetch } from '@/hooks/use-fetch'
import { api, type PromptEdit, type RedactionPreview, type RedactionSpec } from '@/lib/api'
import { cleanSpec } from '@/lib/export'
import { time } from '@/lib/format'

type Props = {
  sessionId: string
  // The redaction the session will be exported with (for the preview).
  spec: RedactionSpec
  edits: PromptEdit[]
  onEdits: (edits: PromptEdit[]) => void
  onPreview?: (p: RedactionPreview) => void
}

// PromptEditor lists the prompts a person typed in a session and lets them rewrite or remove
// any of them for the export (to drop foul language, names, or anything off-topic). Verbatim
// copies of an edited prompt elsewhere in the transcript are replaced too.
export function PromptEditor({ sessionId, spec, edits, onEdits, onPreview }: Props) {
  const prompts = useFetch(() => api.prompts(sessionId), [sessionId])
  const [q, setQ] = useState('')
  const [onlyEdited, setOnlyEdited] = useState(false)
  const [preview, setPreview] = useState<RedactionPreview>()
  const [previewError, setPreviewError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const byUUID = useMemo(() => new Map(edits.map((e) => [e.uuid, e])), [edits])

  const put = (e: PromptEdit | null, uuid: string) => {
    const rest = edits.filter((x) => x.uuid !== uuid)
    onEdits(e ? [...rest, e] : rest)
    setPreview(undefined)
  }

  const runPreview = async () => {
    setBusy(true)
    setPreviewError(undefined)
    try {
      const p = await api.previewRedaction(sessionId, { ...cleanSpec(spec), promptEdits: edits })
      setPreview(p)
      onPreview?.(p)
    } catch (e) {
      setPreviewError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  if (prompts.error) return <p className="text-sm text-destructive">{prompts.error.message}</p>
  if (!prompts.data) return <Skeleton className="h-24" />
  const needle = q.trim().toLowerCase()
  const shown = prompts.data.filter((p) => (!needle || p.text.toLowerCase().includes(needle)) && (!onlyEdited || byUUID.has(p.uuid)))
  const after = new Map(preview?.prompts.map((p) => [p.uuid, p.text]))

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative w-64">
          <Search className="absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input className="h-8 pl-8 text-xs" placeholder="Find in prompts…" value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
        <Button size="xs" variant={onlyEdited ? 'secondary' : 'ghost'} onClick={() => setOnlyEdited((v) => !v)}>
          Edited only ({edits.length})
        </Button>
        {edits.length > 0 && (
          <Button size="xs" variant="ghost" onClick={() => (onEdits([]), setPreview(undefined))}>
            <RotateCcw /> Reset all
          </Button>
        )}
        <Button size="xs" variant="outline" className="ml-auto" disabled={busy} onClick={runPreview}>
          <Eye /> {busy ? 'Previewing…' : 'Preview as exported'}
        </Button>
      </div>
      {previewError && <p className="text-xs text-destructive">{previewError}</p>}
      {preview && (
        <p className="text-xs text-muted-foreground">
          Preview: {preview.stats.linesChanged} lines rewritten, {preview.stats.linesDropped} dropped
          {preview.stats.ruleMatches.length > 0 && <>, rule matches: {preview.stats.ruleMatches.join(' / ')}</>}. Prompts below show
          the exported text.
        </p>
      )}
      {!prompts.data.length && <p className="text-sm text-muted-foreground">No typed prompts in this session.</p>}
      <div className="flex max-h-[32rem] flex-col gap-2 overflow-y-auto pr-1">
        {shown.map((p) => {
          const e = byUUID.get(p.uuid)
          const exported = after.get(p.uuid)
          return (
            <div key={p.uuid} className="flex flex-col gap-1.5 rounded-md border p-2">
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <span className="font-mono">#{prompts.data!.indexOf(p) + 1}</span>
                <span className="font-mono">{time(p.t)}</span>
                {p.images ? <span>{p.images} image{p.images > 1 ? 's' : ''}</span> : null}
                {e && <Badge variant="outline">{e.remove ? 'removed' : 'edited'}</Badge>}
                <span className="ml-auto flex gap-1">
                  {e ? (
                    <Button size="xs" variant="ghost" onClick={() => put(null, p.uuid)}>
                      <Undo2 /> Restore
                    </Button>
                  ) : null}
                  {!e?.remove && (
                    <Button size="xs" variant="ghost" onClick={() => put({ uuid: p.uuid, text: '', remove: true }, p.uuid)}>
                      <Trash2 /> Remove
                    </Button>
                  )}
                </span>
              </div>
              {e?.remove ? (
                <p className="text-xs text-muted-foreground italic">Replaced with “[prompt removed]”.</p>
              ) : (
                <Textarea
                  className="min-h-16 font-mono text-xs"
                  rows={Math.min(10, (e?.text ?? p.text).split('\n').length + 1)}
                  value={e?.text ?? p.text}
                  onChange={(ev) => put(ev.target.value === p.text ? null : { uuid: p.uuid, text: ev.target.value }, p.uuid)}
                />
              )}
              {exported !== undefined && exported !== (e?.remove ? '[prompt removed]' : (e?.text ?? p.text)) && (
                <pre className="rounded bg-muted p-2 text-xs whitespace-pre-wrap">{exported}</pre>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}
