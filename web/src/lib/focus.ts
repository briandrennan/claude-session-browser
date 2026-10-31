import type { UsageRow } from '@/lib/api'

// What was clicked on a dashboard chart, kept in the URL so Back from a session returns to it.
// Groups are explicit because "Other" folds a set that depends on the metric and theme.
export type ChartFocus = { bucket?: string; groups?: string[] }
export type MatrixFocus = { project?: string; model?: string }
export type Focus = ({ from: 'chart' } & ChartFocus) | ({ from: 'matrix' } & MatrixFocus)

export function parseFocus(raw: string | null): Focus | null {
  if (!raw) return null
  try {
    const f = JSON.parse(raw)
    return f?.from === 'chart' || f?.from === 'matrix' ? f : null
  } catch {
    return null
  }
}

export function focusRows(rows: UsageRow[], f: Focus): UsageRow[] {
  if (f.from === 'chart') {
    return rows.filter((r) => (!f.bucket || r.bucket === f.bucket) && (!f.groups || f.groups.includes(r.group)))
  }
  // The grid only draws priced usage; rows are "project · model".
  return rows.filter((r) => {
    const [p, m] = r.group.split(' · ')
    return r.cost > 0 && (!f.project || p === f.project) && (!f.model || m === f.model)
  })
}

// Distinct sessions across rows: rows of one session repeat per bucket and model.
export function rowSessions(rows: UsageRow[]) {
  const ids = new Set(rows.flatMap((r) => r.sessionIds))
  const archived = new Set(rows.flatMap((r) => r.archivedIds ?? []))
  return { ids, archived: archived.size }
}
