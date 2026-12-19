import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { cn } from '@/lib/utils'

type SectionProps = {
  title: React.ReactNode
  description?: React.ReactNode
  className?: string
  contentClassName?: string
  children: React.ReactNode
}

export function Section({ title, description, className, contentClassName, children }: SectionProps) {
  return (
    <Card className={className}>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {description && <CardDescription>{description}</CardDescription>}
      </CardHeader>
      <CardContent className={contentClassName}>{children}</CardContent>
    </Card>
  )
}

// Column labels, each optionally with a class: ['Model', ['Cost', 'text-right']].
export function HeadRow({ cols }: { cols: (string | [string, string])[] }) {
  return (
    <TableHeader>
      <TableRow>
        {cols.map((c) => {
          const [label, className] = typeof c === 'string' ? [c] : c
          return (
            <TableHead key={label} className={className}>
              {label}
            </TableHead>
          )
        })}
      </TableRow>
    </TableHeader>
  )
}

// big: the dashboard's KPI size. Otherwise a long sub truncates, with the full text on hover.
export function Stat({ label, value, sub, big }: { label: string; value: string; sub?: string; big?: boolean }) {
  return (
    <Card className="gap-1 py-4">
      <CardContent className="px-4">
        <div className="text-xs font-medium text-muted-foreground">{label}</div>
        <div className={cn('mt-1 font-mono font-semibold tabular-nums', big ? 'text-2xl tracking-tight' : 'text-xl')}>{value}</div>
        {sub && (
          <div className={cn('mt-0.5 text-xs text-muted-foreground', !big && 'truncate')} title={big ? undefined : sub}>
            {sub}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
