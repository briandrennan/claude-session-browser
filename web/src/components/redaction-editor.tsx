import { useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import type { RedactionRule, RedactionSpec } from '@/lib/api'
import { CATEGORIES, CONTENT } from '@/lib/export'
import { cn } from '@/lib/utils'

type Props = {
  value: RedactionSpec
  onChange: (v: RedactionSpec) => void
  // Match counts per rule, from a server preview, shown next to each rule.
  matches?: number[]
  compact?: boolean
}

export function RedactionEditor({ value, onChange, matches, compact }: Props) {
  const set = (patch: Partial<RedactionSpec>) => onChange({ ...value, ...patch })
  const rules = value.rules ?? []
  const setRule = (i: number, patch: Partial<RedactionRule>) => set({ rules: rules.map((r, j) => (j === i ? { ...r, ...patch } : r)) })
  const preset = value.strict ? 'strict' : CONTENT.some((k) => value[k]) ? 'custom' : 'full'

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-medium text-muted-foreground uppercase">Content</span>
          {(
            [
              ['full', 'Full transcript', { strict: false, ...Object.fromEntries(CONTENT.map((k) => [k, false])) }],
              ['strict', 'Metrics only', { strict: true }],
            ] as const
          ).map(([k, label, patch]) => (
            <Button key={k} size="xs" variant={preset === k ? 'secondary' : 'ghost'} aria-pressed={preset === k} onClick={() => set(patch)}>
              {label}
            </Button>
          ))}
          {preset === 'custom' && <span className="text-xs text-muted-foreground">Custom: the boxes ticked below</span>}
        </div>
        {value.strict && (
          <p className="text-xs text-muted-foreground">
            Keeps usage, models, tool names, skills, subagent types and file paths; drops all text and any field it does not know (same as{' '}
            <code className="font-mono">csb export -redact</code>).
          </p>
        )}
        <div className={cn('grid gap-x-6 gap-y-2', compact ? 'sm:grid-cols-2' : 'sm:grid-cols-2 lg:grid-cols-4')}>
          {CATEGORIES.map((c) => {
            const forced = value.strict && CONTENT.includes(c.key)
            return (
              <label key={c.key} className="flex items-start gap-2 text-sm" title={c.detail}>
                <Checkbox
                  className="mt-0.5"
                  checked={forced || !!value[c.key]}
                  disabled={forced}
                  onCheckedChange={(v) => set({ [c.key]: v === true })}
                />
                <span className="flex flex-col">
                  <span>Redact {c.label.toLowerCase()}</span>
                  {!compact && <span className="text-xs text-muted-foreground">{c.detail}</span>}
                </span>
              </label>
            )
          })}
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <span className="text-xs font-medium text-muted-foreground uppercase">Find &amp; replace</span>
          <span className="text-xs text-muted-foreground">
            "Prompts" rules touch only what was typed; "All text" rules also cover responses, tool calls, paths and the working directory.
          </span>
        </div>
        {rules.map((r, i) => (
          <div key={i} className="flex flex-wrap items-center gap-1.5">
            <Input
              className="h-8 w-48 font-mono text-xs"
              placeholder={r.regex ? 'regex (RE2)' : 'find'}
              value={r.find}
              onChange={(e) => setRule(i, { find: e.target.value })}
            />
            <span className="text-muted-foreground">→</span>
            <Input
              className="h-8 w-40 font-mono text-xs"
              placeholder="replace with"
              value={r.replace}
              onChange={(e) => setRule(i, { replace: e.target.value })}
            />
            <Flag on={!!r.ignoreCase} onClick={() => setRule(i, { ignoreCase: !r.ignoreCase })} title="Ignore case">
              Aa
            </Flag>
            <Flag on={!!r.wholeWord} onClick={() => setRule(i, { wholeWord: !r.wholeWord })} title="Whole words only">
              \b
            </Flag>
            <Flag on={!!r.regex} onClick={() => setRule(i, { regex: !r.regex })} title="Regular expression (Go RE2 syntax; $1 in the replacement)">
              .*
            </Flag>
            <select
              className="h-8 rounded-md border bg-transparent px-2 text-xs"
              value={r.scope ?? 'all'}
              onChange={(e) => setRule(i, { scope: e.target.value as RedactionRule['scope'] })}
            >
              <option value="prompts">Prompts</option>
              <option value="all">All text</option>
            </select>
            {matches && matches[i] !== undefined && (
              <span className="text-xs text-muted-foreground tabular-nums">{matches[i]} matches</span>
            )}
            <Button size="icon-sm" variant="ghost" title="Remove rule" onClick={() => set({ rules: rules.filter((_, j) => j !== i) })}>
              <Trash2 />
            </Button>
          </div>
        ))}
        <div className="flex flex-wrap items-center gap-2">
          <Button size="xs" variant="outline" onClick={() => set({ rules: [...rules, { find: '', replace: '', ignoreCase: true, scope: 'all' }] })}>
            <Plus /> Add rule
          </Button>
          <WordList onAdd={(added) => set({ rules: [...rules, ...added] })} />
        </div>
      </div>
    </div>
  )
}

function Flag({ on, onClick, title, children }: { on: boolean; onClick: () => void; title: string; children: React.ReactNode }) {
  return (
    <Button size="xs" variant={on ? 'secondary' : 'ghost'} className="w-8 font-mono" title={title} aria-pressed={on} onClick={onClick}>
      {children}
    </Button>
  )
}

// WordList turns a pasted list of words (foul language, names…) into whole-word,
// case-insensitive rules.
function WordList({ onAdd }: { onAdd: (rules: RedactionRule[]) => void }) {
  const [words, setWords] = useState('')
  const [replace, setReplace] = useState('****')
  const [scope, setScope] = useState<'prompts' | 'all'>('all')
  const list = [...new Set(words.split(/[\n,]+/).map((w) => w.trim()).filter(Boolean))]
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <Input className="h-8 w-56 text-xs" placeholder="Word list: damn, heck, …" value={words} onChange={(e) => setWords(e.target.value)} />
      <Input className="h-8 w-20 font-mono text-xs" value={replace} onChange={(e) => setReplace(e.target.value)} title="Replacement" />
      <select className="h-8 rounded-md border bg-transparent px-2 text-xs" value={scope} onChange={(e) => setScope(e.target.value as 'prompts' | 'all')}>
        <option value="prompts">Prompts</option>
        <option value="all">All text</option>
      </select>
      <Button
        size="xs"
        variant="outline"
        disabled={!list.length}
        onClick={() => {
          onAdd(list.map((w) => ({ find: w, replace, ignoreCase: true, wholeWord: true, scope })))
          setWords('')
        }}
      >
        Add {list.length || ''} word{list.length === 1 ? '' : 's'}
      </Button>
    </div>
  )
}
