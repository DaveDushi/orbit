import { FileBlockWrapper, FileNameWithIcon } from '@blocknote/react'
import { lazy, Suspense, useCallback, useEffect, useRef, useState, type ComponentProps } from 'react'
import type { EditorViews } from '@orbit/editor/schema'
import { Spinner } from '@/components/ui/spinner'
import { readBounded } from '@/lib/readBounded'

// pdf.js is large: its chunk and worker load only when a PDF block comes near the screen.
const PdfPages = lazy(() => import('../components/PdfPages'))

/** Text shown in the page. A longer file shows its name only (a click opens it beside the page). */
const TEXT_LIMIT = 200_000
/** A PDF read into memory for the page. A larger PDF shows its name only. */
const PDF_LIMIT = 20_000_000

const VIDEO_EXTENSIONS = new Set(['mp4', 'm4v', 'webm', 'mov', 'ogv'])
const AUDIO_EXTENSIONS = new Set(['mp3', 'wav', 'ogg', 'oga', 'm4a', 'flac', 'opus', 'aac'])
const TEXT_EXTENSIONS = new Set(['txt', 'md', 'markdown', 'csv', 'tsv', 'json', 'log', 'yaml', 'yml', 'xml'])

type PreviewKind = 'video' | 'audio' | 'pdf' | 'text'

function extension(value: string): string {
  const path = value.split(/[?#]/, 1)[0] ?? ''
  const name = path.slice(path.lastIndexOf('/') + 1)
  const dot = name.lastIndexOf('.')
  return dot > 0 ? name.slice(dot + 1).toLowerCase() : ''
}

/**
 * The preview of a file block, from its name. Only Orbit's own files (`/api/…`: a page file or a task attachment):
 * the page policy (CSP) plays no outside media, and text and PDF are read with the session.
 */
function previewKind(name: string, url: string): PreviewKind | null {
  if (!url.startsWith('/api/')) return null
  const type = extension(name)
  if (type === 'pdf') return 'pdf'
  if (VIDEO_EXTENSIONS.has(type)) return 'video'
  if (AUDIO_EXTENSIONS.has(type)) return 'audio'
  if (TEXT_EXTENSIONS.has(type)) return 'text'
  return null
}

type FileRenderProps = Parameters<NonNullable<EditorViews['file']>['render']>[0]

/**
 * The file block: the file name row of BlockNote (a click on it opens a page file beside the page), and under it a
 * player for audio and video, or the start of a PDF or text file. Other files keep only the name row.
 */
export function FileBlockView(props: FileRenderProps) {
  const { name, url } = props.block.props
  const kind = previewKind(name, url)
  return (
    <FileBlockWrapper {...(props as ComponentProps<typeof FileBlockWrapper>)} style={kind ? { width: '100%' } : undefined}>
      {kind ? (
        <div className="flex w-full min-w-0 flex-col gap-2">
          <FileNameWithIcon {...(props as ComponentProps<typeof FileNameWithIcon>)} />
          <Preview kind={kind} name={name} url={url} />
        </div>
      ) : undefined}
    </FileBlockWrapper>
  )
}

function Preview({ kind, name, url }: { kind: PreviewKind; name: string; url: string }) {
  return (
    <div
      data-slot="file-preview"
      data-kind={kind}
      className="w-full min-w-0"
      // The block is one node: a press that reaches ProseMirror selects it, and the control never sees it.
      onMouseDown={(event) => event.stopPropagation()}
      // A player keeps its clicks; a click on a PDF or text preview opens the file beside the page.
      onClick={kind === 'video' || kind === 'audio' ? (event) => event.stopPropagation() : undefined}
    >
      {kind === 'video' ? <video controls preload="metadata" playsInline src={url} aria-label={name} className="max-h-[480px] w-full rounded-md bg-black" /> : null}
      {kind === 'audio' ? <audio controls preload="metadata" src={url} aria-label={name} className="w-full" /> : null}
      {kind === 'pdf' ? <PdfPreview key={url} url={url} /> : null}
      {kind === 'text' ? <TextPreview key={url} url={url} /> : null}
    </div>
  )
}

/** True once the element came within one screen of the visible part of the page (and from then on). */
function useNearScreen() {
  const ref = useRef<HTMLDivElement>(null)
  const [near, setNear] = useState(false)
  useEffect(() => {
    const element = ref.current
    if (!element || near) return
    const observer = new IntersectionObserver(([entry]) => entry?.isIntersecting && setNear(true), { rootMargin: '100% 0px' })
    observer.observe(element)
    return () => observer.disconnect()
  }, [near])
  return { ref, near }
}

function Note({ children }: { children: string }) {
  return <p className="text-sm text-muted-foreground">{children}</p>
}

function PdfPreview({ url }: { url: string }) {
  const { ref, near } = useNearScreen()
  const [failed, setFailed] = useState(false)
  const onError = useCallback(() => setFailed(true), [])
  return (
    <div ref={ref} className="h-[480px] w-full overflow-y-auto rounded-md border border-border bg-muted/30">
      {failed ? (
        <div className="p-3">
          <Note>No preview. Click the file name to open it.</Note>
        </div>
      ) : near ? (
        <Suspense fallback={<Spinner className="m-3 text-muted-foreground" />}>
          <PdfPages url={url} onError={onError} maxBytes={PDF_LIMIT} />
        </Suspense>
      ) : null}
    </div>
  )
}

function TextPreview({ url }: { url: string }) {
  const { ref, near } = useNearScreen()
  const [text, setText] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (!near) return
    const controller = new AbortController()
    void (async () => {
      try {
        const response = await fetch(url, { credentials: 'same-origin', signal: controller.signal })
        if (!response.ok) throw new Error(String(response.status))
        const bytes = await readBounded(response, TEXT_LIMIT)
        if (!bytes) throw new Error('too large')
        if (!controller.signal.aborted) setText(new TextDecoder().decode(bytes))
      } catch {
        if (!controller.signal.aborted) setFailed(true)
      }
    })()
    return () => controller.abort()
  }, [url, near])

  return (
    <div ref={ref}>
      {failed ? (
        <Note>No preview. Click the file name to open it.</Note>
      ) : text === null ? (
        <Spinner className="text-muted-foreground" />
      ) : (
        // Plain text in a <pre>: React escapes it, so nothing in the file runs.
        <pre className="max-h-80 overflow-auto rounded-md border border-border bg-muted/30 p-3 font-mono text-[0.8125rem] leading-5 whitespace-pre-wrap [overflow-wrap:anywhere]">
          {text}
        </pre>
      )}
    </div>
  )
}
