import { useState } from 'react'
import { ChevronRight, FolderOpen, Monitor, TriangleAlert } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useFetch } from '@/hooks/use-fetch'
import { api, type SourceInfo } from '@/lib/api'
import { cn } from '@/lib/utils'

// The directories the browser reads, and what startup discovery found (WSL, the Windows profile).
export function SourcesButton() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button variant="ghost" size="sm" onClick={() => setOpen(true)} title="Claude directories being read">
        <FolderOpen /> Sources
      </Button>
      {open && <SourcesDialog open={open} onOpenChange={setOpen} />}
    </>
  )
}

const KIND_LABEL: Record<SourceInfo['kind'], string> = {
  configured: 'config.yml',
  discovered: 'discovered',
  team: 'team folder',
  upload: 'upload',
}

function KindBadge({ s }: { s: SourceInfo }) {
  return (
    <span className="flex flex-wrap gap-1">
      <Badge variant={s.kind === 'discovered' ? 'secondary' : 'outline'} className="font-normal">
        {KIND_LABEL[s.kind]}
      </Badge>
      {s.origin === 'windows' && (
        <Badge variant="outline" className="font-normal">
          <Monitor /> Windows
        </Badge>
      )}
    </span>
  )
}

function SourcesDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const res = useFetch(() => api.sources(), [])
  const [showLog, setShowLog] = useState(false)
  const d = res.data?.discovery
  const sources = res.data?.sources ?? []
  const total = sources.reduce((n, s) => n + s.sessions + s.archived, 0)

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>Sources</DialogTitle>
          <DialogDescription>
            The Claude directories this browser reads: those in config.yml or passed with -claude-dir, the ones discovered at startup
            {d?.wsl ? ' (including your Windows profile’s, since this runs under WSL)' : ''}, team folders and uploads.
            {d && !d.ran && ' Discovery is off (-no-discover or discover: false).'}
          </DialogDescription>
        </DialogHeader>

        {res.error && <p className="text-sm text-destructive">{res.error.message}</p>}
        {res.data && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>From</TableHead>
                <TableHead>Path</TableHead>
                <TableHead className="text-right">Sessions</TableHead>
                <TableHead className="text-right">Archived</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sources.map((s) => (
                <TableRow key={s.name}>
                  <TableCell className="font-medium">{s.name}</TableCell>
                  <TableCell>
                    <KindBadge s={s} />
                  </TableCell>
                  <TableCell className="max-w-[28rem] font-mono text-xs break-all whitespace-normal">
                    {s.path ?? <span className="text-muted-foreground">temporary upload folder</span>}
                    {!s.exists && (
                      <span className="ml-2 inline-flex items-center gap-1 font-sans text-destructive">
                        <TriangleAlert className="size-3" /> not found
                      </span>
                    )}
                  </TableCell>
                  <TableCell className={cn('text-right tabular-nums', s.sessions + s.archived === 0 && 'text-muted-foreground')}>
                    {s.sessions}
                  </TableCell>
                  <TableCell className="text-right text-muted-foreground tabular-nums">{s.archived}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {res.data && (
          <p className="text-xs text-muted-foreground">
            {sources.length} source{sources.length === 1 ? '' : 's'}, {total} session{total === 1 ? '' : 's'}. Run <code>csb sources</code> for
            the same list in a terminal.
          </p>
        )}

        {d && d.log.length > 0 && (
          <div className="flex flex-col gap-2">
            <button
              type="button"
              className="flex items-center gap-1 self-start text-xs font-medium text-muted-foreground uppercase hover:text-foreground"
              onClick={() => setShowLog(!showLog)}
            >
              <ChevronRight className={cn('size-3.5 transition-transform', showLog && 'rotate-90')} />
              Discovery log
            </button>
            {showLog && (
              <pre className="max-h-64 overflow-auto rounded-md border bg-muted/40 p-2 font-mono text-xs whitespace-pre-wrap">
                {d.log.join('\n')}
              </pre>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
