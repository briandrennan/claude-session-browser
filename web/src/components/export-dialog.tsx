import { useState } from 'react'
import { useNavigate } from 'react-router'
import { Download, SlidersHorizontal } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { RedactionEditor } from '@/components/redaction-editor'
import type { ExportFormat, RedactionSpec, Summary } from '@/lib/api'
import { FORMATS, useExporter, type ExportPageState } from '@/lib/export'

export function FormatPicker({ value, onChange }: { value: ExportFormat; onChange: (f: ExportFormat) => void }) {
  return (
    <div className="flex items-center gap-1">
      {FORMATS.map((f) => (
        <Button key={f.value} size="xs" variant={value === f.value ? 'secondary' : 'ghost'} className="font-mono" onClick={() => onChange(f.value)}>
          {f.label}
        </Button>
      ))}
    </div>
  )
}

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  sessions: Summary[]
}

export function ExportAllDialog({ open, onOpenChange, sessions }: Props) {
  const navigate = useNavigate()
  const [format, setFormat] = useState<ExportFormat>('zip')
  const [name, setName] = useState('')
  const [spec, setSpec] = useState<RedactionSpec>({})
  const { busy, msg, run } = useExporter()
  const exportable = sessions.filter((s) => !s.archived)
  const archived = sessions.length - exportable.length

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>Export {exportable.length} session{exportable.length === 1 ? '' : 's'}</DialogTitle>
          <DialogDescription>
            One archive with every session's transcript and subagents. Exports are full transcripts unless you redact something below;
            upload the archive here to see the sessions again.
            {archived > 0 && ` ${archived} archived session${archived > 1 ? 's have' : ' has'} no transcript and will be skipped.`}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap items-center gap-3">
          <FormatPicker value={format} onChange={setFormat} />
          <Input className="h-8 w-72 text-xs" placeholder="Archive name (optional)" value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <RedactionEditor value={spec} onChange={setSpec} compact />
        {msg && <p className={msg.ok ? 'text-sm text-muted-foreground' : 'text-sm text-destructive'}>{msg.text}</p>}
        <DialogFooter className="sm:justify-between">
          <Button
            variant="ghost"
            onClick={() => {
              onOpenChange(false)
              navigate('/export', { state: { sessions: exportable, redaction: spec } satisfies ExportPageState })
            }}
          >
            <SlidersHorizontal /> Redact per session…
          </Button>
          <Button disabled={busy || !exportable.length} onClick={() => run({ format, name, redaction: spec, sessions: exportable.map((s) => ({ id: s.id })) })}>
            <Download /> {busy ? 'Preparing…' : `Export ${exportable.length}`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
