export type Usage = {
  input: number
  output: number
  cacheRead: number
  cacheWrite5m: number
  cacheWrite1h: number
  thinking: number
  webSearches: number
  messages: number
}

export type Summary = {
  // A unique reference for URLs and API calls: the bare session id, or "<source>:<id>" for
  // uploaded sessions and ids shared by several sources. sessionId is the bare id.
  id: string
  sessionId: string
  source: string
  project: string
  cwd: string
  title: string
  firstPrompt: string
  start: string
  end: string
  activeSeconds: number
  version: string
  gitBranch: string
  entrypoint: string
  models: string[]
  usage: Usage
  cost: number
  unpricedModel?: boolean
  userPrompts: number
  toolCalls: number
  toolErrors: number
  interrupts: number
  rejections: number
  compactions: number
  subagents: number
  skills: string[]
  tags: string[]
  note?: string
  archived?: boolean
  uploaded?: boolean
  suggestion?: Suggestion
}

export type Suggestion = {
  tags: string[]
  newTag?: string
  rationale: string
  model: string
  at: string
  cost: number
  error?: string
  status: 'pending' | 'accepted' | 'dismissed' | 'error'
}

export type ClassifierStatus = {
  enabled: boolean
  auto: boolean
  model: string
  disabled?: string
  queued: number
  running: number
  done: number
  failed: number
  cost: number
  lastError?: string
}

export type PriceRow = {
  match: string
  label: string
  from?: string
  input: number
  output: number
  cacheWrite5m: number
  cacheWrite1h: number
  cacheRead: number
  longAbove?: number
  longInput?: number
  longOutput?: number
  fastMultiplier?: number
  geoMultipliers?: Record<string, number>
  note?: string
}

export type PricingCheck = {
  checkedAt: string
  changes: { kind: 'changed' | 'new'; match: string; label: string; old?: PriceRow; new: PriceRow }[]
  error?: string
}

export type PricingInfo = {
  table: { path: string; models: PriceRow[]; webSearchPer1k: { from?: string; price: number }[] }
  seen: { model: string; label: string; priced: boolean }[]
  check?: PricingCheck
  pageUrl: string
}

export type ToolResult = { text: string; chars: number; isError: boolean; kind?: string; truncated?: boolean }

export type ToolCallFull = {
  toolId: string
  name: string
  input: unknown
  result?: { text: string; chars: number; isError: boolean; truncated?: boolean } | null
}

export type SessionEvent = {
  uuid: string
  t: string
  actor: string
  kind: string
  text?: string
  truncated?: boolean
  tool?: string
  toolId?: string
  summary?: string
  input?: unknown
  inputTruncated?: boolean
  result?: ToolResult
  model?: string
  usage?: Usage
  agentLink?: string
  // Computed server-side from the uncut input: file_path/notebook_path/path values, and for Bash the path-like words of the command.
  paths?: string[]
  cmdPaths?: string[]
}

export type AgentInfo = {
  id: string
  parentId?: string
  type: string
  description: string
  prompt?: string
  models: string[] | null
  background: boolean
  start: string
  end: string
  toolCalls: number
  toolErrors: number
  usage: Usage
  cost: number
  toolUseId?: string
}

export type ToolStat = {
  name: string
  group: string
  calls: number
  errors: number
  rejected: number
  inputTokensEst: number
  resultTokensEst: number
  subagentCost?: number
  subagentTokens?: number
  byActor: Record<string, number>
}

export type SkillUse = {
  name: string
  kind: 'skill' | 'command'
  count: number
  uses: { t: string; actor: string; args?: string; uuid: string }[]
}

export type MemoryReload = { t: string; actor: string; uuid: string }

export type MemoryAccess = {
  t: string
  op: 'loaded' | 'read' | 'write' | 'edit' | string
  actor: string
  uuid: string
  toolId?: string
  content?: string
  truncated?: boolean
  // Later loads with content identical to this one, folded into this row.
  reloads?: MemoryReload[]
}

export type MemoryUse = {
  path: string
  kind: string
  ops: Record<string, number>
  tokensEst: number
  first: string
  accesses?: MemoryAccess[]
}

export type Insight = {
  kind: string
  severity: 'info' | 'warn' | 'bad'
  title: string
  detail: string
  count: number
  events?: string[]
}

export type SessionDetail = {
  summary: Summary
  main: AgentInfo
  events: SessionEvent[]
  agents: AgentInfo[]
  tools: ToolStat[]
  skills: SkillUse[]
  memories: MemoryUse[]
  insights: Insight[]
  models: { model: string; usage: Usage; cost: number; rates: string[] }[]
  suggestion?: Suggestion
}

export type UsageRow = { bucket: string; group: string; cost: number; usage: Usage; sessions: number }
export type UsageResult = { buckets: string[]; rows: UsageRow[] }

export type SearchQuery = {
  q: string
  engine?: 'auto' | 'rg' | 'go'
  case?: 'smart' | 'insensitive' | 'sensitive'
  scope?: 'both' | 'input' | 'output'
  literal?: boolean
}

export type SearchHit = {
  field: 'input' | 'output'
  line: number
  text: string
  // Byte offsets into the UTF-8 encoding of text.
  ranges: [number, number][]
}

export type SearchCall = { toolId: string; hits: SearchHit[]; more?: number }

export type SearchResult = {
  engine: 'rg' | 'go'
  calls: SearchCall[]
  totalCalls: number
  truncated: boolean
}

export type Meta = {
  tags: string[]
  sources: string[]
  modelLabels: Record<string, string>
  classifier: ClassifierStatus
  pricingCheck?: PricingCheck
  uploads: UploadsMeta
}

export type SourceInfo = {
  name: string
  kind: 'configured' | 'discovered' | 'team' | 'upload'
  origin?: 'linux' | 'windows'
  path?: string
  exists: boolean
  sessions: number
  archived: number
}

export type Discovery = { ran: boolean; wsl: boolean; log: string[] }

export type SourcesResult = { sources: SourceInfo[]; discovery: Discovery }

export type UploadsMeta = { enabled: boolean; maxUpload?: number; maxUnpacked?: number; ttlSeconds?: number; count?: number }

export type Upload = {
  id: string
  name: string
  file: string
  format: string
  created: string
  expires: string
  files: number
  bytes: number
  skipped: number
  sources: string[]
  sessions: Summary[]
}

export type RedactionRule = {
  find: string
  replace: string
  regex?: boolean
  ignoreCase?: boolean
  wholeWord?: boolean
  scope?: 'all' | 'prompts'
}

export type PromptEdit = { uuid: string; text: string; remove?: boolean }

// What to redact from an export. The empty object redacts nothing.
export type RedactionSpec = {
  strict?: boolean
  prompts?: boolean
  responses?: boolean
  thinking?: boolean
  toolInput?: boolean
  toolOutput?: boolean
  context?: boolean
  titles?: boolean
  notes?: boolean
  rules?: RedactionRule[]
  promptEdits?: PromptEdit[]
}

export type ExportFormat = 'zip' | 'tar' | 'tgz'

export type ExportRequest = {
  format: ExportFormat
  name?: string
  redaction: RedactionSpec
  sessions: { id: string; redaction?: RedactionSpec; promptEdits?: PromptEdit[] }[]
}

export type ExportTicket = { url: string; filename: string; sessions: number; skipped: { id: string; title?: string; reason: string }[] }

export type Prompt = { uuid: string; t: string; text: string; images?: number }

export type RedactionPreview = {
  stats: { ruleMatches: number[]; promptEdits: number; linesChanged: number; linesDropped: number }
  prompts: Prompt[]
}

async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, init)
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error ?? `${res.status} ${res.statusText}`)
  }
  return res.json()
}

const json = (method: string, body: unknown): RequestInit => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

export type Range = { from: Date; to: Date }

const rangeParams = (r: Range) => `from=${encodeURIComponent(r.from.toISOString())}&to=${encodeURIComponent(r.to.toISOString())}`

export const api = {
  meta: () => req<Meta>('/api/meta'),
  sources: () => req<SourcesResult>('/api/sources'),
  sessions: (r: Range) => req<Summary[]>(`/api/sessions?${rangeParams(r)}`),
  session: (id: string) => req<SessionDetail>(`/api/sessions/${enc(id)}`),
  toolCall: (id: string, toolId: string) => req<ToolCallFull>(`/api/sessions/${enc(id)}/tools/${encodeURIComponent(toolId)}`),
  searchTools: (id: string, q: SearchQuery, signal?: AbortSignal) => {
    const p = new URLSearchParams({ q: q.q })
    if (q.engine) p.set('engine', q.engine)
    if (q.case) p.set('case', q.case)
    if (q.scope) p.set('scope', q.scope)
    if (q.literal !== undefined) p.set('literal', q.literal ? '1' : '0')
    return req<SearchResult>(`/api/sessions/${enc(id)}/search?${p}`, { signal })
  },
  usage: (r: Range, group: string) =>
    req<UsageResult>(`/api/usage?${rangeParams(r)}&group=${group}&tz=${encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone)}`),
  setEnrichment: (id: string, tags: string[], note = '') =>
    req<{ tags: string[]; note: string; suggestion?: Suggestion }>(`/api/sessions/${enc(id)}/enrichment`, json('PUT', { tags, note })),
  resolveSuggestion: (id: string, action: 'accept' | 'dismiss') =>
    req<{ tags: string[]; note: string; suggestion?: Suggestion }>(`/api/sessions/${enc(id)}/suggestion/${action}`, { method: 'POST' }),
  classify: (body: { ids?: string[]; from?: string; to?: string }) =>
    req<{ queued: number; status: ClassifierStatus }>('/api/classify', json('POST', body)),
  classifyStatus: () => req<ClassifierStatus>('/api/classify'),
  pricing: () => req<PricingInfo>('/api/pricing'),
  checkPricing: () => req<PricingCheck>('/api/pricing/check', { method: 'POST' }),
  addTag: (tag: string) => req<string[]>('/api/tags', json('POST', { tag })),
  deleteTag: (tag: string) => req<string[]>(`/api/tags/${encodeURIComponent(tag)}`, { method: 'DELETE' }),
  prompts: (id: string) => req<Prompt[]>(`/api/sessions/${enc(id)}/prompts`),
  previewRedaction: (id: string, spec: RedactionSpec) => req<RedactionPreview>(`/api/sessions/${enc(id)}/redaction-preview`, json('POST', spec)),
  createExport: (body: ExportRequest) => req<ExportTicket>('/api/exports', json('POST', body)),
  uploads: () => req<Upload[]>('/api/uploads'),
  deleteUpload: (id: string) => fetch(`/api/uploads/${enc(id)}`, { method: 'DELETE' }).then((r) => {
    if (!r.ok && r.status !== 404) throw new Error(`${r.status} ${r.statusText}`)
  }),
  upload,
}

// Session refs can hold ':' (uploads); keep each one a single path segment.
const enc = (id: string) => encodeURIComponent(id)

// upload sends the file as the raw request body (XHR, for progress events).
function upload(file: File, onProgress?: (fraction: number) => void, signal?: AbortSignal) {
  return new Promise<Upload>((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', '/api/uploads')
    xhr.setRequestHeader('X-Filename', file.name)
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress?.(e.loaded / e.total)
    xhr.onload = () => {
      let body: { error?: string } = {}
      try {
        body = JSON.parse(xhr.responseText)
      } catch {
        /* not JSON */
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(body as Upload)
      else reject(new Error(body.error ?? `${xhr.status} ${xhr.statusText}`))
    }
    xhr.onerror = () => reject(new Error('upload failed (network error)'))
    xhr.onabort = () => reject(new DOMException('aborted', 'AbortError'))
    signal?.addEventListener('abort', () => xhr.abort())
    xhr.send(file)
  })
}

// download starts a prepared export; the browser streams it straight to disk.
export function download(ticket: ExportTicket) {
  const a = document.createElement('a')
  a.href = ticket.url
  a.download = ticket.filename
  document.body.appendChild(a)
  a.click()
  a.remove()
}

export const totalTokens = (u: Usage) => u.input + u.output + u.cacheRead + u.cacheWrite5m + u.cacheWrite1h
export const promptTokens = (u: Usage) => u.input + u.cacheRead + u.cacheWrite5m + u.cacheWrite1h
