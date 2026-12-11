// Signature HTML in settings: a source field with placeholder buttons, and a preview drawn as mail apps draw it
// (on white, the signature's own colours and logo).
import { useRef } from 'react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { cleanSignatureHtml } from '@/features/mail/compose/signatureHtml'

const SIGNATURE_PLACEHOLDERS = ['{name}', '{title}', '{email}', '{phone}', '{company}'] as const

/** A signature as the recipient sees it. */
export function SignaturePreview({ html, label, className }: { html: string; label: string; className?: string }) {
  if (!html.trim()) return <p className={cn('m-0 rounded-md border border-dashed p-3 text-sm text-muted-foreground', className)}>No signature</p>
  return (
    <div
      role="img"
      aria-label={label}
      className={cn('overflow-x-auto rounded-md border bg-white p-3 text-sm text-black [&_a]:text-[#1a0dab] [&_a]:underline [&_img]:inline-block [&_img]:max-w-full [&_p]:m-0', className)}
      dangerouslySetInnerHTML={{ __html: cleanSignatureHtml(html) }}
    />
  )
}

/** The HTML source of a signature; with `placeholders`, buttons put a placeholder at the cursor. */
export function SignatureHtmlField({ id, value, onChange, placeholders, label }: {
  id: string
  value: string
  onChange: (value: string) => void
  placeholders?: boolean
  label: string
}) {
  const field = useRef<HTMLTextAreaElement>(null)
  function insert(text: string) {
    const element = field.current
    const start = element?.selectionStart ?? value.length
    const end = element?.selectionEnd ?? value.length
    onChange(value.slice(0, start) + text + value.slice(end))
    requestAnimationFrame(() => {
      element?.focus()
      element?.setSelectionRange(start + text.length, start + text.length)
    })
  }
  return (
    <div className="grid gap-2">
      <Textarea
        ref={field}
        id={id}
        aria-label={label}
        className="min-h-40 font-mono text-xs"
        spellCheck={false}
        placeholder={'<p style="color:#00796b"><b>{name}</b><br>{title}</p>'}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
      {placeholders ? (
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="Insert a placeholder">
          {SIGNATURE_PLACEHOLDERS.map((placeholder) => (
            <Button key={placeholder} type="button" variant="outline" size="sm" className="font-mono text-xs" onClick={() => insert(placeholder)}>
              {placeholder}
            </Button>
          ))}
        </div>
      ) : null}
    </div>
  )
}
