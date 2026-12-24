import { useState } from 'react'
import { toast } from 'sonner'
import type { ConnectMode } from '@orbit/api/connectors'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { InfoTip } from '@/components/common/InfoTip'
import { useCreateAgentIntegration } from '@/features/agentIntegrations/api'
import { connectWindow } from './connect'

const MODE_LABELS: Record<ConnectMode, string> = {
  personal: 'Just me: each person connects their own',
  team: 'The whole team: one shared account',
  either: 'Both: their own, else the team’s',
}

/** The name a server's address suggests: "mcp.example.com" → "Example". */
export function nameFromUrl(url: string): string {
  try {
    const parts = new URL(url).hostname.split('.').filter((part) => !['www', 'mcp', 'api'].includes(part))
    const word = parts.length > 1 ? parts[parts.length - 2] : (parts[0] ?? '')
    return word.charAt(0).toUpperCase() + word.slice(1)
  } catch {
    return ''
  }
}

/**
 * Any remote MCP server, by its address: Orbit adds it, and opens its sign-in when it has one. A server without a
 * sign-in is ready at once (Orbit reads its tools at its first use or at Test).
 */
export function CustomConnectorDialog({ workspaceId, onClose }: { workspaceId: string; onClose: () => void }) {
  const create = useCreateAgentIntegration(workspaceId)
  const [url, setUrl] = useState('')
  const [name, setName] = useState('')
  const [mode, setMode] = useState<ConnectMode>('team')
  const suggested = nameFromUrl(url)
  const valid = url.startsWith('https://') && suggested !== ''

  const add = () => {
    const popup = connectWindow()
    create.mutate({ kind: 'mcp', name: name.trim() || suggested, url: url.trim(), connect_mode: mode }, {
      onSuccess: (integration) => {
        toast(`${integration.name} is added.`)
        popup.go(workspaceId, integration.id, mode === 'personal' ? 'personal' : 'team')
        onClose()
      },
      onError: (error) => {
        popup.cancel()
        toast.error(error instanceof Error ? error.message : 'The connector could not be added.')
      },
    })
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogContent className="gap-4 sm:max-w-md">
        <div className="flex flex-col gap-1">
          <DialogTitle className="text-base font-semibold">Add a custom connector</DialogTitle>
          <DialogDescription className="text-xs">Any remote MCP server, by its address. Orbit opens its sign-in when it has one.</DialogDescription>
        </div>
        <Field>
          <FieldLabel htmlFor="custom-url">Server URL <InfoTip text="The server's Streamable HTTP address, for example https://mcp.example.com/mcp. HTTPS only; local and private addresses are refused." /></FieldLabel>
          <Input id="custom-url" autoFocus placeholder="https://mcp.example.com/mcp" value={url} onChange={(event) => setUrl(event.target.value)} />
        </Field>
        <Field>
          <FieldLabel htmlFor="custom-name">Name</FieldLabel>
          <Input id="custom-name" placeholder={suggested || 'From the address'} value={name} onChange={(event) => setName(event.target.value)} />
        </Field>
        <Field>
          <FieldLabel>Who connects</FieldLabel>
          <Select value={mode} onValueChange={(value) => setMode(value as ConnectMode)}>
            <SelectTrigger aria-label="Who connects"><SelectValue>{MODE_LABELS[mode]}</SelectValue></SelectTrigger>
            <SelectContent>
              {(Object.keys(MODE_LABELS) as ConnectMode[]).map((value) => <SelectItem key={value} value={value}>{MODE_LABELS[value]}</SelectItem>)}
            </SelectContent>
          </Select>
        </Field>
        <p className="text-xs text-muted-foreground">An API key, an HTTP API or Shopify: use Add connector in the Advanced card of Settings → Connectors.</p>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button disabled={!valid || create.isPending} onClick={add}>Add and connect</Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
