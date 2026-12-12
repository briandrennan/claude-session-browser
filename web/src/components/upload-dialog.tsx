import { useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { Clock, FileArchive, Trash2, Upload as UploadIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { useFetch } from '@/hooks/use-fetch'
import { api, type Upload } from '@/lib/api'
import { bytes, dateTime, sessionHref } from '@/lib/format'
import { cn } from '@/lib/utils'

// Pages that list sessions listen for this to pick up uploads and deletions.
export const UPLOADS_CHANGED = 'csb:uploads-changed'
const changed = () => window.dispatchEvent(new Event(UPLOADS_CHANGED))

const ACCEPT = '.zip,.tar,.tgz,.gz,.jsonl,application/zip,application/gzip,application/x-tar'

function until(iso: string) {
  const mins = Math.max(0, Math.round((new Date(iso).getTime() - Date.now()) / 60000))
  return mins >= 120 ? `${Math.round(mins / 60)}h` : `${mins}m`
}

export function UploadButton() {
  const [open, setOpen] = useState(false)
  const meta = useFetch(() => api.meta(), [])
  if (meta.data && !meta.data.uploads.enabled) return null
  return (
    <>
      <Button variant="ghost" size="sm" onClick={() => setOpen(true)} title="Upload sessions to analyse">
        <UploadIcon /> Upload
      </Button>
      {open && <UploadDialog open={open} onOpenChange={setOpen} />}
    </>
  )
}

function UploadDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const navigate = useNavigate()
  const meta = useFetch(() => api.meta(), [])
  const list = useFetch(() => api.uploads(), [])
  const input = useRef<HTMLInputElement>(null)
  const [drag, setDrag] = useState(false)
  const [progress, setProgress] = useState<number>()
  const [error, setError] = useState<string>()
  const [last, setLast] = useState<Upload>()
  const um = meta.data?.uploads

  const send = async (file: File) => {
    setError(undefined)
    setLast(undefined)
    if (um?.maxUpload && file.size > um.maxUpload) {
      setError(`${file.name} is ${bytes(file.size)}; the limit is ${bytes(um.maxUpload)}.`)
      return
    }
    setProgress(0)
    try {
      const u = await api.upload(file, setProgress)
      changed()
      list.reload()
      if (u.sessions.length === 1) {
        onOpenChange(false)
        navigate(sessionHref(u.sessions[0].id, u.sessions[0].title))
        return
      }
      setLast(u)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setProgress(undefined)
    }
  }

  const remove = async (id: string) => {
    try {
      await api.deleteUpload(id)
    } catch (e) {
      setError((e as Error).message)
    }
    changed()
    list.reload()
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Upload sessions</DialogTitle>
          <DialogDescription>
            A .zip, .tar or .tar.gz of Claude Code transcripts (a ~/.claude or projects folder, a project folder, or an export from this
            browser), or a single .jsonl. Uploads are temporary
            {um?.ttlSeconds ? `: they are deleted after ${Math.round(um.ttlSeconds / 3600)}h` : ''} or when the server stops, and never
            count toward your usage charts.
            {um?.maxUpload ? ` Up to ${bytes(um.maxUpload)} (${bytes(um.maxUnpacked ?? 0)} unpacked).` : ''}
          </DialogDescription>
        </DialogHeader>

        <button
          type="button"
          className={cn(
            'flex h-36 flex-col items-center justify-center gap-2 rounded-lg border-2 border-dashed text-sm text-muted-foreground transition-colors',
            drag && 'border-[var(--brand)] bg-muted/50',
            progress !== undefined && 'pointer-events-none',
          )}
          onClick={() => input.current?.click()}
          onDragOver={(e) => {
            e.preventDefault()
            setDrag(true)
          }}
          onDragLeave={() => setDrag(false)}
          onDrop={(e) => {
            e.preventDefault()
            setDrag(false)
            const f = e.dataTransfer.files[0]
            if (f) send(f)
          }}
        >
          {progress === undefined ? (
            <>
              <FileArchive className="size-6" />
              Drop an archive here, or click to choose one
            </>
          ) : (
            <div className="flex w-2/3 flex-col items-center gap-2">
              <span>{progress < 1 ? `Uploading… ${Math.round(progress * 100)}%` : 'Unpacking and indexing…'}</span>
              <div className="h-1.5 w-full overflow-hidden rounded bg-muted">
                <div className="h-full bg-[var(--brand)] transition-all" style={{ width: `${Math.round(progress * 100)}%` }} />
              </div>
            </div>
          )}
        </button>
        <input
          ref={input}
          type="file"
          accept={ACCEPT}
          className="hidden"
          onChange={(e) => {
            const f = e.target.files?.[0]
            e.target.value = ''
            if (f) send(f)
          }}
        />
        {error && <p className="text-sm text-destructive">{error}</p>}
        {last && (
          <p className="text-sm">
            Uploaded <b>{last.name}</b>: {last.sessions.length} session{last.sessions.length === 1 ? '' : 's'}
            {last.skipped > 0 && <span className="text-muted-foreground"> ({last.skipped} other files ignored)</span>}.
          </p>
        )}

        {list.data && list.data.length > 0 && (
          <div className="flex flex-col gap-2">
            <h3 className="text-xs font-medium text-muted-foreground uppercase">Current uploads</h3>
            {list.data.map((u) => (
              <div key={u.id} className={cn('flex flex-col gap-1.5 rounded-md border p-2', last?.id === u.id && 'border-[var(--brand)]')}>
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <span className="font-medium">{u.name}</span>
                  <span className="text-xs text-muted-foreground">
                    {u.file} · {bytes(u.bytes)} · {u.sessions.length} session{u.sessions.length === 1 ? '' : 's'} · {dateTime(u.created)}
                  </span>
                  <Badge variant="outline" className="font-normal" title={`Deleted at ${dateTime(u.expires)}`}>
                    <Clock /> {until(u.expires)} left
                  </Badge>
                  <Button size="icon-sm" variant="ghost" className="ml-auto" title="Delete upload" onClick={() => remove(u.id)}>
                    <Trash2 />
                  </Button>
                </div>
                <div className="flex max-h-40 flex-col overflow-y-auto">
                  {u.sessions.map((s) => (
                    <Link
                      key={s.id}
                      to={sessionHref(s.id, s.title)}
                      onClick={() => onOpenChange(false)}
                      className="flex items-baseline gap-2 truncate rounded px-1 py-0.5 text-sm hover:bg-muted"
                    >
                      <span className="shrink-0 font-mono text-xs text-muted-foreground">{dateTime(s.start)}</span>
                      <span className="truncate">{s.title}</span>
                      <span className="ml-auto shrink-0 text-xs text-muted-foreground">{s.project}</span>
                    </Link>
                  ))}
                  {!u.sessions.length && <span className="text-xs text-muted-foreground">No sessions with activity found.</span>}
                </div>
              </div>
            ))}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
