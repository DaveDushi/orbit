// The BlockNote schema of Orbit's page and task documents. Web and mobile build their editors from
// `createEditorSchemas`: the block configs here decide the ProseMirror schema both bind to the same Y.Doc, and the
// server's converter reads it (`apps/server/src/collab/blocknote-schema.json`). Hosts only choose how blocks look.
import {
  BlockNoteSchema,
  defaultBlockSpecs,
  defaultInlineContentSpecs,
  defaultStyleSpecs,
  type BlockNoteEditor,
  type createImageBlockConfig,
  type StyleSchemaFromSpecs,
} from '@blocknote/core'
import {
  createReactBlockSpec,
  createReactInlineContentSpec,
  ImageBlock,
  ImageToExternalHTML,
  type ReactCustomBlockImplementation,
  type ReactCustomBlockRenderProps,
  type ReactInlineContentImplementation,
} from '@blocknote/react'
import { createElement } from 'react'
import { codeBlockSpec, type CodeBlockOptions } from './codeHighlight'
import { isolateEvents } from './isolation'
import { proxiedImageUrl } from './outsideUrl'

/** Media blocks without page-file support: video and audio stay out (images and files upload as page files). */
export const REMOVED_BLOCK_TYPES = ['video', 'audio'] as const

/** Blocks whose `props.url` points at an uploaded page file (or an external http(s) URL). */
export const FILE_BLOCK_TYPES = ['image', 'file'] as const
type RemovedBlockType = (typeof REMOVED_BLOCK_TYPES)[number]

/** Emoji of a new callout (and of imported Notion callouts whose icon is not an emoji). */
export const CALLOUT_DEFAULT_EMOJI = '💡'
/** Background of a new callout; any BlockNote color name, `default` = no fill, just a border. */
export const CALLOUT_DEFAULT_BACKGROUND = 'gray'

const baseBlockSpecs = Object.fromEntries(
  Object.entries(defaultBlockSpecs).filter(([type]) => !(REMOVED_BLOCK_TYPES as readonly string[]).includes(type)),
) as Omit<typeof defaultBlockSpecs, RemovedBlockType>

/**
 * BlockNote's image block, with an outside image loading through Orbit's image proxy, so its server does not see the
 * reader. The URL is changed before BlockNote sees it: a `resolveFileUrl` would show the outside URL while it
 * resolves. The stored URL stays as it is. Same props as BlockNote's block; only the view changes.
 */
function ProxiedImageBlock(props: ReactCustomBlockRenderProps<typeof createImageBlockConfig>) {
  const url = proxiedImageUrl(props.block.props.url, window.location.origin)
  if (url === props.block.props.url) return createElement(ImageBlock, props)
  return createElement(ImageBlock, { ...props, block: { ...props.block, props: { ...props.block.props, url } } })
}

const imageBlock = baseBlockSpecs.image
const proxiedImage = createReactBlockSpec(imageBlock.config, {
  meta: imageBlock.implementation.meta,
  parse: imageBlock.implementation.parse,
  render: ProxiedImageBlock,
  toExternalHTML: ImageToExternalHTML,
  runsBefore: ['file'],
})()

/** A link to another page, rendered as a card. `pageId` is the target page id; the block has no inline content. */
const pageBlockConfig = {
  type: 'page',
  propSchema: {
    pageId: { default: '' },
  },
  content: 'none',
} as const

/**
 * A file of Orbit Drive, shown from Drive on every read (a reference, never a copy): `workspaceId` is the Drive's
 * workspace, `nodeId` the file. Page documents only; the server checks the reader's Drive access each time.
 */
export const DRIVE_FILE_BLOCK_TYPE = 'driveFile'
const driveFileBlockConfig = {
  type: DRIVE_FILE_BLOCK_TYPE,
  propSchema: {
    workspaceId: { default: '' },
    nodeId: { default: '' },
  },
  content: 'none',
} as const

/**
 * A database shown inside the page: its rows, views and toolbar. `databaseId` is the database page. `linkId` empty
 * shows the database's own views (an inline database); otherwise it is a `database_links` id whose views belong to
 * this block only (a linked view). The host draws its UI inside an `ISOLATED_ATTR` root.
 */
const databaseBlockConfig = {
  type: 'database',
  propSchema: {
    databaseId: { default: '' },
    linkId: { default: '' },
  },
  content: 'none',
} as const

/**
 * A Notion-style callout: an emoji next to rich text, in a rounded colored box; nested blocks sit inside the box.
 * `backgroundColor`/`textColor` are BlockNote color names.
 */
const calloutBlockConfig = {
  type: 'callout',
  propSchema: {
    emoji: { default: CALLOUT_DEFAULT_EMOJI },
    backgroundColor: { default: CALLOUT_DEFAULT_BACKGROUND },
    textColor: { default: 'default' },
  },
  content: 'inline',
} as const

/** An @mention of a member ({ userId, name }); the server notifies newly mentioned members. */
const mentionConfig = {
  type: 'mention',
  propSchema: {
    userId: { default: '' },
    name: { default: '' },
  },
  content: 'none',
} as const

/** A formula inside a sentence. `latex` is the source; the host draws it. */
const mathConfig = {
  type: 'math',
  propSchema: {
    latex: { default: '' },
  },
  content: 'none',
} as const

type FileBlockConfig = (typeof baseBlockSpecs)['file']['config']
type FileImplementation = ReactCustomBlockImplementation<FileBlockConfig>
type PageBlockImplementation = ReactCustomBlockImplementation<typeof pageBlockConfig>
type DriveFileImplementation = ReactCustomBlockImplementation<typeof driveFileBlockConfig>
type DatabaseBlockImplementation = ReactCustomBlockImplementation<typeof databaseBlockConfig>
type CalloutImplementation = ReactCustomBlockImplementation<typeof calloutBlockConfig>
type MentionImplementation = ReactInlineContentImplementation<typeof mentionConfig, StyleSchemaFromSpecs<typeof defaultStyleSpecs>>
type MathImplementation = ReactInlineContentImplementation<typeof mathConfig, StyleSchemaFromSpecs<typeof defaultStyleSpecs>>

/** How a host draws the custom blocks. Views never change the schema, so every host edits the same documents. */
export interface EditorViews {
  page: { render: PageBlockImplementation['render']; toExternalHTML?: PageBlockImplementation['toExternalHTML'] }
  driveFile: { render: DriveFileImplementation['render']; toExternalHTML?: DriveFileImplementation['toExternalHTML'] }
  database: { render: DatabaseBlockImplementation['render']; toExternalHTML?: DatabaseBlockImplementation['toExternalHTML'] }
  callout: { render: CalloutImplementation['render']; toExternalHTML?: CalloutImplementation['toExternalHTML'] }
  mention: { render: MentionImplementation['render'] }
  math: { render: MathImplementation['render'] }
  /** The file block's view (same props as BlockNote's, so stored documents stay as they are). Default: BlockNote's. */
  file?: { render: FileImplementation['render'] }
  codeBlock: CodeBlockOptions
}

export function createEditorSchemas(views: EditorViews) {
  const codeBlock = codeBlockSpec(views.codeBlock)
  const callout = createReactBlockSpec(calloutBlockConfig, views.callout)
  const mention = createReactInlineContentSpec(mentionConfig, views.mention)
  const math = createReactInlineContentSpec(mathConfig, views.math)
  const fileBlock = baseBlockSpecs.file
  const file = views.file
    ? createReactBlockSpec(fileBlock.config, {
        meta: fileBlock.implementation.meta,
        parse: fileBlock.implementation.parse,
        render: views.file.render,
        // Copy and export: a link with its caption, as BlockNote writes it.
        toExternalHTML: ({ block }) => {
          const { url, name, caption } = block.props
          if (!url) return createElement('p', null, 'Add file')
          const link = createElement('a', { href: url }, name || url)
          return caption ? createElement('figure', null, link, createElement('figcaption', null, caption)) : link
        },
      })()
    : fileBlock

  const pageEditorSchema = BlockNoteSchema.create({
    blockSpecs: {
      ...baseBlockSpecs,
      image: proxiedImage,
      file,
      codeBlock,
      page: createReactBlockSpec(pageBlockConfig, views.page)(),
      driveFile: createReactBlockSpec(driveFileBlockConfig, views.driveFile)(),
      database: isolateEvents(createReactBlockSpec(databaseBlockConfig, views.database)()),
      callout: callout(),
    },
    inlineContentSpecs: { ...defaultInlineContentSpecs, mention, math },
  })

  /**
   * Task descriptions and comments: the page editor's blocks without `page` (a link to a docs page is a plain link
   * there), `driveFile` and `database`. The server's converter shares the page schema; its task sanitizer drops them.
   */
  const taskEditorSchema = BlockNoteSchema.create({
    blockSpecs: {
      ...baseBlockSpecs,
      image: proxiedImage,
      file,
      codeBlock,
      callout: callout(),
    },
    inlineContentSpecs: { ...defaultInlineContentSpecs, mention, math },
  })

  return { pageEditorSchema, taskEditorSchema }
}

type EditorSchemas = ReturnType<typeof createEditorSchemas>
export type PageEditorSchema = EditorSchemas['pageEditorSchema']
export type TaskEditorSchema = EditorSchemas['taskEditorSchema']
export type PageEditorInstance = BlockNoteEditor<
  PageEditorSchema['blockSchema'],
  PageEditorSchema['inlineContentSchema'],
  PageEditorSchema['styleSchema']
>
