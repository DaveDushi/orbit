import { useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Check, Copy } from 'reicon-react'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { InfoTip } from '@/components/common/InfoTip'
import { Tip } from '@/components/common/Tip'

/** Copies `value` and reports "Copied" for a moment; a refused clipboard shows an error toast. */
function useCopy(value: string, what: string) {
  const [copied, setCopied] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => { if (timer.current) clearTimeout(timer.current) }, [])

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value)
    } catch {
      setCopied(false)
      toast.error(`Could not copy the ${what}. Select and copy it manually.`)
      return
    }
    setCopied(true)
    toast(`${what.charAt(0).toUpperCase()}${what.slice(1)} copied`)
    if (timer.current) clearTimeout(timer.current)
    timer.current = setTimeout(() => setCopied(false), 1600)
  }
  return { copied, copy }
}

/** A read-only ID (workspace ID, user ID) with a one-click Copy button, for setting up external agents. */
export function CopyIdField({ id, label, value, help }: { id: string; label: string; value: string; help?: string }) {
  const { copied, copy } = useCopy(value, label.toLowerCase())
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}{help ? <> <InfoTip text={help} /></> : null}</FieldLabel>
      <div className="flex gap-2">
        <Input id={id} value={value} readOnly className="font-mono text-xs" onFocus={(event) => event.currentTarget.select()} />
        <Button type="button" variant="outline" onClick={() => void copy()} aria-label={`Copy ${label.toLowerCase()}`}>
          {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
          {copied ? 'Copied' : 'Copy'}
        </Button>
      </div>
    </Field>
  )
}

/** A compact icon button that copies a member's user ID; the tooltip shows the ID itself. */
export function CopyUserIdButton({ userId, name }: { userId: string; name: string }) {
  const { copied, copy } = useCopy(userId, 'user ID')
  return (
    <Tip label={copied ? 'Copied' : <>Copy user ID <span className="font-mono">{userId}</span></>}>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        className="text-muted-foreground data-[state=copied]:text-primary"
        data-state={copied ? 'copied' : 'idle'}
        aria-label={copied ? `User ID of ${name} copied` : `Copy user ID of ${name}`}
        onClick={() => void copy()}
      >
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      </Button>
    </Tip>
  )
}
