import { useState } from 'react'
export { cn } from "cn"

export function toggled<T>(s: Set<T>, k: T) {
  const n = new Set(s)
  if (!n.delete(k)) n.add(k)
  return n
}

export function useToggleSet() {
  const [set, setSet] = useState<Set<string>>(new Set())
  return [set, (k: string) => setSet((s) => toggled(s, k))] as const
}
