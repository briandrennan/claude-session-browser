import { useState } from 'react'
import { api, download, type ExportRequest, type ExportTicket, type RedactionSpec, type Summary } from '@/lib/api'

export type Category = Exclude<keyof RedactionSpec, 'strict' | 'rules' | 'promptEdits'>

export const CATEGORIES: { key: Category; label: string; detail: string }[] = [
  { key: 'prompts', label: 'Prompts', detail: 'What the person typed, pasted images, slash-command arguments' },
  { key: 'responses', label: 'Responses', detail: "Claude's replies and the briefs it writes for subagents" },
  { key: 'thinking', label: 'Thinking', detail: 'Extended thinking blocks' },
  { key: 'toolInput', label: 'Tool input', detail: 'Commands and arguments (keeps file paths, skills, agent types)' },
  { key: 'toolOutput', label: 'Tool output', detail: 'Tool results and command output' },
  { key: 'context', label: 'Injected context', detail: 'Memory files, system reminders, attachments, hook output, compaction summaries' },
  { key: 'titles', label: 'Titles', detail: 'Session titles and summaries' },
  { key: 'notes', label: 'Tags & notes', detail: "This browser's tags and notes (left out of the export)" },
]

export const CONTENT: Category[] = ['prompts', 'responses', 'thinking', 'toolInput', 'toolOutput', 'context']

export function summarize(spec: RedactionSpec | undefined) {
  if (!spec) return 'Full transcript'
  const parts: string[] = []
  if (spec.strict) parts.push('metrics only')
  else {
    const on = CATEGORIES.filter((c) => c.key !== 'titles' && c.key !== 'notes' && spec[c.key]).map((c) => c.label.toLowerCase())
    if (on.length) parts.push(`no ${on.join(', ')}`)
  }
  if (spec.titles) parts.push('no titles')
  if (spec.notes) parts.push('no tags/notes')
  if (spec.rules?.length) parts.push(`${spec.rules.length} rule${spec.rules.length > 1 ? 's' : ''}`)
  return parts.length ? parts.join(' · ') : 'Full transcript'
}

export const FORMATS: { value: ExportRequest['format']; label: string }[] = [
  { value: 'zip', label: '.zip' },
  { value: 'tgz', label: '.tar.gz' },
  { value: 'tar', label: '.tar' },
]

// cleanSpec drops rules with an empty find (half-typed rows) before sending.
export function cleanSpec(spec: RedactionSpec): RedactionSpec {
  return { ...spec, rules: (spec.rules ?? []).filter((r) => r.find !== '') }
}

// runExport validates an export on the server, then starts the download.
async function runExport(req: ExportRequest): Promise<ExportTicket> {
  const ticket = await api.createExport({
    ...req,
    redaction: cleanSpec(req.redaction),
    sessions: req.sessions.map((s) => ({ ...s, redaction: s.redaction && cleanSpec(s.redaction) })),
  })
  download(ticket)
  return ticket
}

function exportSummary(t: ExportTicket) {
  const skipped = t.skipped.length ? ` ${t.skipped.length} skipped (${t.skipped.map((s) => s.reason.split(':')[0]).join(', ')}).` : ''
  return `Downloading ${t.filename}: ${t.sessions} session${t.sessions === 1 ? '' : 's'}.${skipped}`
}

// Runs an export and keeps its outcome as a one-line message.
export function useExporter() {
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>()
  const run = async (req: ExportRequest) => {
    setBusy(true)
    setMsg(undefined)
    try {
      setMsg({ ok: true, text: exportSummary(await runExport(req)) })
    } catch (e) {
      setMsg({ ok: false, text: (e as Error).message })
    } finally {
      setBusy(false)
    }
  }
  return { busy, msg, run }
}

export type ExportPageState = { sessions: Summary[]; redaction?: RedactionSpec }
