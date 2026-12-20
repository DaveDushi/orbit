import { router } from 'expo-router'
import * as WebBrowser from 'expo-web-browser'
import { Fragment, type ReactNode, useMemo } from 'react'
import { ScrollView, View } from 'react-native'

import { linkTarget } from '../../data/app-links'
import { inlineSpans, type MarkdownBlock, markdownBlocks, type MarkdownTable as Table, type Span } from '../../data/markdown'
import { unmarkMentions } from '../../data/chat'
import { columnWidths } from '../../data/table-columns'
import { unmarkTaskIds } from '../../data/task-links'
import { useWriteTo } from '../../hooks/mail'
import { useOrbit } from '../../orbit-context'
import { useTheme } from '../../theme'
import { Text } from '../../ui'
import { NativeText, useTextScale } from '../../ui/scaled'
import { SideScroll } from './SideScroll'
import { TaskLinkedText } from './TaskLink'

/** A marked text without its marks: task identifiers and mentions. */
const unmark = (text: string) => unmarkMentions(unmarkTaskIds(text))

/** Styled runs inside a `Text`: bold, italic, underline, strike, inline code and links, as on the web. */
export function Spans({ spans }: { spans: readonly Span[] }) {
  return spans.map((span, index) => {
    // A link or code is one piece: no task link inside it (`markTaskIds` marks none there).
    const content = span.href || span.code ? unmark(span.text) : <TaskLinkedText text={span.text} />
    const classes = [
      span.bold && 'font-noto-bold',
      span.italic && 'italic',
      span.underline && 'underline',
      span.strike && 'line-through',
      span.code && 'font-mono text-[12px] bg-muted text-foreground',
      span.href && 'text-primary',
    ]
      .filter(Boolean)
      .join(' ')
    if (!classes) return <Fragment key={index}>{content}</Fragment>
    if (span.email) return <EmailText key={index} address={span.email} className={classes} />
    if (span.href) return <LinkText key={index} href={span.href} className={classes}>{content}</LinkText>
    return (
      <NativeText key={index} className={classes}>
        {content}
      </NativeText>
    )
  })
}

/**
 * A link: one to this server (`/mail/t/<id>`, or its full address) opens its app screen, or that web page in the in-app
 * browser when the app has no screen for it; another http(s) link opens in the in-app browser. Another scheme is text.
 */
function LinkText({ href, className, children }: { href: string; className: string; children: ReactNode }) {
  const { session } = useOrbit()
  const target = linkTarget(href, session.server)
  if (!target) return <NativeText className={className.replace('text-primary', '')}>{children}</NativeText>
  const open = () => {
    if (target.kind === 'app') router.push(target.route as never)
    else void WebBrowser.openBrowserAsync(target.url).catch(() => undefined)
  }
  return (
    <NativeText className={className} accessibilityRole="link" onPress={open}>
      {children}
    </NativeText>
  )
}

/** A bare email address: a tap writes to it in Orbit Mail, or opens the phone's mail app. */
function EmailText({ address, className }: { address: string; className: string }) {
  const writeTo = useWriteTo()
  return (
    <NativeText className={className} accessibilityRole="link" onPress={() => void writeTo(address)}>
      {address}
    </NativeText>
  )
}

const plainText = (cell: string) => unmark(inlineSpans(cell).map((span) => span.text).join(''))

/**
 * A Markdown table of a message, as on the web: it scrolls sideways (a fade shows more columns), each column as wide
 * as its content needs (headers, numbers and codes on one line, longer text 96–220px and wrapped at words).
 */
function MarkdownTable({ table }: { table: Table }) {
  const { colors } = useTheme()
  return (
    <SideScroll fade={colors.background} className="my-1.5">
      {(available) => <MarkdownTableRows table={table} available={available} />}
    </SideScroll>
  )
}

function MarkdownTableRows({ table, available }: { table: Table; available: number }) {
  const scale = useTextScale()
  const widths = useMemo(
    () => columnWidths(table.header.map(plainText), table.rows.map((row) => row.map(plainText)), { header: 13, cell: 13, padding: 20 }, scale, available),
    [table, scale, available],
  )
  const cell = (text: string, index: number, head: boolean) => (
    <Text key={index} style={{ width: widths[index], textAlign: table.right[index] ? 'right' : 'left' }} className={`px-2.5 py-1.5 text-[13px] leading-[18px] ${head ? 'font-noto-semibold' : ''}`}>
      <Spans spans={inlineSpans(text)} />
    </Text>
  )
  return (
    <>
      <View className="flex-row border-b border-border">{table.header.map((head, index) => cell(head, index, true))}</View>
      {table.rows.map((row, rowIndex) => (
        <View key={rowIndex} className="flex-row border-b border-border/50">
          {row.map((text, index) => cell(text, index, false))}
        </View>
      ))}
    </>
  )
}

const HEADING = ['text-[24px] leading-[32px]', 'text-[20px] leading-[28px]', 'text-[18px] leading-[24px]']

function Block({ block, className, suffix }: { block: MarkdownBlock; className: string; suffix: ReactNode }) {
  switch (block.kind) {
    case 'text':
      return (
        <Text className={className}>
          <Spans spans={block.spans} />
          {suffix}
        </Text>
      )
    case 'heading':
      return (
        <Text accessibilityRole="header" className={`mt-1 font-noto-bold text-foreground ${HEADING[block.level - 1] ?? 'text-[16px] leading-[24px]'}`}>
          <Spans spans={block.spans} />
        </Text>
      )
    case 'subtext':
      return (
        <Text className="text-[12px] leading-[16px] text-muted-foreground">
          <Spans spans={block.spans} />
        </Text>
      )
    case 'list':
      return (
        <View className="my-0.5">
          {block.items.map((item, index) => (
            <View key={index} className="flex-row" style={{ paddingLeft: 4 + item.depth * 16 }}>
              <Text className={`${className} min-w-4 pr-1.5`}>{item.marker}</Text>
              <Text className={`${className} flex-1`}>
                <Spans spans={item.spans} />
              </Text>
            </View>
          ))}
        </View>
      )
    case 'quote':
      return (
        <View className="my-0.5 border-l-4 border-muted-foreground/40 pl-3">
          <Text className={className}>
            <Spans spans={block.spans} />
          </Text>
        </View>
      )
    case 'code':
      return (
        <ScrollView horizontal className="my-1 rounded-lg border border-border bg-muted/20" contentContainerClassName="min-w-full">
          <Text className="p-3 font-mono text-[13px] leading-[20px] text-foreground/85">{unmark(block.text)}</Text>
        </ScrollView>
      )
    case 'rule':
      return <View className="my-3 h-px bg-border" />
    case 'gap':
      return <View className="h-2.5" />
    case 'table':
      return <MarkdownTable table={block} />
  }
}

/**
 * A message's Markdown at phone size, as the web's `renderMarkdownBlocks` shows it. `className` styles the body text;
 * `suffix` (the "(edited)" note) ends the last paragraph, or follows the last block.
 */
export function MarkdownBlocks({ text, className, suffix }: { text: string; className: string; suffix?: ReactNode }) {
  const blocks = useMemo(() => markdownBlocks(text), [text])
  const last = blocks[blocks.length - 1]
  return (
    <>
      {blocks.map((block, index) => (
        <Block key={index} block={block} className={className} suffix={index === blocks.length - 1 ? suffix : null} />
      ))}
      {suffix && last?.kind !== 'text' ? <Text className={className}>{suffix}</Text> : null}
    </>
  )
}
