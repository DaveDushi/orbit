import { activityBody, activityOf } from '@orbit/api/agentActivity'
import { approvalQuestion, approvalText } from '@orbit/api/agentApprovals'
import { isEgressCard } from '@orbit/api/agentSandbox'
import { huddleNotesIdOf } from '@orbit/api/huddleNotes'
import { signInCard } from '@orbit/api/agentSignIn'
import { getDriveDownload } from '@orbit/api/generated/sdk.gen'
import { extractPullRefs, githubConnectCard } from '@orbit/api/github'
import { receiptView, type Receipts } from '@orbit/api/readReceipts'
import { File, Paths } from 'expo-file-system'
import { Component, createContext, type ReactNode, use, useMemo, useRef, useState } from 'react'
import { Animated, FlatList, Image, PanResponder, Platform, Pressable, Share, useWindowDimensions, View } from 'react-native'
import { Modal } from '../../ui/Modal'
import { useSafeAreaInsets } from 'react-native-safe-area-context'

import { agentCardOf } from '../../data/agent-card'
import { authorName, fileNote, fileToOpen, hasReaction, isImage, mentionsYou } from '../../data/chat'
import type { ChatFileRecord } from '../../data/chat-api'
import { messageLink } from '../../data/forward'
import { relativeAgo, timeOfDay } from '../../data/format'
import type { MessageRecord } from '../../data/orbit'
import { showError, useServerImage } from '../../hooks/chat'
import { useIsGuest, useOrbit } from '../../orbit-context'
import { cssColors, useTheme } from '../../theme'
import { Avatar, Icon, IconButton, Spinner, Text } from '../../ui'
import { useOpenProfile } from '../ProfileSheet'
import { ProfilePicture } from '../settings/ProfilePicture'
import { AgentActivity } from './AgentActivity'
import { AgentBrowserPreview } from './AgentBrowserPreview'
import { AgentCard } from './AgentCard'
import { ApprovalCard } from './ApprovalCard'
import { EgressCard } from './EgressCard'
import { NotesActions } from './HuddleNotes'
import { SignInCard } from './SignInCard'
import { GithubConnectCard } from './GithubConnectCard'
import { LinkCards } from './LinkCards'
import { McpAppCard } from './McpAppCard'
import { MarkdownBlocks } from './Markdown'
import { BotAvatar, BotBadge } from './BotAvatar'
import { GithubPullCard } from '../pulls/GithubPullCard'
import { Emoji } from './EmojiPicker'
import { VoiceNoteCard } from './VoiceNote'
import { ZoomableImage } from './ZoomableImage'
import { ReceiptMark } from './ReceiptMark'
import { expoAudio } from '../../hooks/voice-note'

/** What a message row needs from the screen: names, the shown text of a body, and what a tap does. */
export interface MessageHandlers {
  nameOf: (userId: string) => string
  /** The author's picture (a person's or a bot's), or `null` for the initials. */
  pictureOf: (userId: string) => string | null
  /** A stored body as plain text: mentions as names, without the markdown (quotes, previews). */
  text: (body: string) => string
  /** A stored body as Markdown, with its mentions and task identifiers marked (`decodeMentions`, `markTaskIds`). */
  linked: (body: string) => string
  onLongPress: (message: MessageRecord) => void
  onReact: (message: MessageRecord, emoji: string) => void
  /** A swipe to the left quotes the message in the composer. Absent when you cannot write here. */
  onSwipeReply?: (message: MessageRecord) => void
  onAddReaction: (message: MessageRecord) => void
  /** Absent in a thread: its replies have no thread of their own. */
  onOpenThread?: (message: MessageRecord) => void
  /** A tap on a reply's quote: shows the quoted message. */
  onOpenQuoted?: (message: MessageRecord) => void
  /** You blocked this person: their messages start collapsed. */
  isBlocked: (userId: string) => boolean
  /** Read receipts of a DM or group DM, and the one message that shows the mark (the user's latest; `null`: a pending row). */
  receipts?: { data: Receipts; messageId: string | null }
}

/**
 * One message at phone size, like the web: a 30px avatar, name and time when it starts a group, the text, files,
 * reactions and the thread summary. A long press opens the action sheet.
 */
export function MessageItem(props: { message: MessageRecord; groupStart: boolean; highlighted?: boolean; handlers: MessageHandlers }) {
  return (
    <MessageBoundary message={props.message}>
      <MessageRow {...props} />
    </MessageBoundary>
  )
}

/**
 * A message that cannot render (a card with data it does not expect) shows one muted line, like the web's
 * `MessageRowBoundary`: the rest of the conversation stays. A new message object tries again.
 */
class MessageBoundary extends Component<{ message: MessageRecord; children: ReactNode }, { failed: boolean; message: MessageRecord }> {
  state = { failed: false, message: this.props.message }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  static getDerivedStateFromProps(props: { message: MessageRecord }, state: { message: MessageRecord }) {
    return props.message === state.message ? null : { failed: false, message: props.message }
  }

  componentDidCatch(error: unknown) {
    console.warn('A message could not be shown', error)
  }

  render() {
    if (!this.state.failed) return this.props.children
    return (
      <View className="px-4 py-1">
        <Text className="text-[12px] italic text-muted-foreground">This message could not be shown.</Text>
      </View>
    )
  }
}

function MessageRow({ message, groupStart, highlighted = false, handlers }: { message: MessageRecord; groupStart: boolean; highlighted?: boolean; handlers: MessageHandlers }) {
  const { colors } = useTheme()
  // a guest has no pull request viewer: no GitHub cards
  const guest = useIsGuest()
  const { user, session } = useOrbit()
  const openProfile = useOpenProfile()
  // An integration's message shows the integration, not the member who set it up (its `author_id`).
  const author = authorName(message, handlers.nameOf)
  const [revealed, setRevealed] = useState(false)

  if (message.kind !== 'message') {
    const what = message.kind === 'join' ? 'joined' : message.kind === 'leave' ? 'left' : 'pinned a message'
    return (
      <Text className="text-[12px] leading-[16px] px-3 py-1 text-muted-foreground">
        {author} {what} · {timeOfDay(message.created_at)}
      </Text>
    )
  }

  if (!revealed && !message.bot && handlers.isBlocked(message.author_id)) {
    return (
      <Pressable
        accessibilityRole="button"
        accessibilityLabel="Message from a person you blocked"
        accessibilityHint="Shows the message"
        onPress={() => setRevealed(true)}
        onLongPress={() => handlers.onLongPress(message)}
        delayLongPress={350}
        className={`flex-row items-center gap-2 px-3 py-1 active:bg-muted ${groupStart ? 'mt-2' : 'mt-0'}`}
      >
        <View className="w-7.5 items-center">
          <Icon name="eyeSlash" size={16} color={colors.mutedForeground} />
        </View>
        <Text className="flex-1 text-[13px] leading-[20px] text-muted-foreground">Message from a person you blocked</Text>
        <Text className="font-noto-medium text-[12px] leading-[16px] text-muted-foreground">Show</Text>
      </Pressable>
    )
  }

  const card = message.deleted ? null : agentCardOf(message.blocks)
  const activity = message.deleted ? null : activityOf(message.blocks)
  const question = approvalQuestion(message.nonce, message.body)
  // A working run's placeholder gives way to its live line, and a question's reply instructions to its card's buttons.
  const body = message.deleted ? 'Message deleted.' : handlers.linked(question ? approvalText(message.body).text : activityBody(message.body, activity))
  const signIn = signInCard(message.nonce, message.body)
  const github = githubConnectCard(message.nonce, message.body)
  const notesId = huddleNotesIdOf(message.body)
  const receipt = handlers.receipts && handlers.receipts.messageId === message.id ? receiptView(message, handlers.receipts.data) : null
  const { onSwipeReply } = handlers
  const row = (
    <Pressable
      onLongPress={() => handlers.onLongPress(message)}
      delayLongPress={350}
      accessibilityHint="Long press for actions"
      className={`${highlighted ? 'bg-primary/12' : mentionsYou(message, user.id) ? 'bg-primary/8' : ''} ${groupStart ? 'mt-2' : 'mt-0'}`}
    >
      {message.reply_to_id && !message.deleted ? (
        <Quote
          quote={message.reply_to ? { author: authorName(message.reply_to, handlers.nameOf), body: message.reply_to.sticker && !message.reply_to.body ? 'Sticker' : handlers.text(message.reply_to.body) } : null}
          onPress={handlers.onOpenQuoted ? () => handlers.onOpenQuoted?.(message) : undefined}
        />
      ) : null}
      <View className={`flex-row gap-2 px-3 pb-0.5 ${groupStart ? 'pt-1' : 'pt-0.5'}`}>
        <View className="w-7.5 pt-0.5">
          {groupStart ? (
            message.bot ? (
              <BotAvatar bot={message.bot} size={30} />
            ) : (
              <Pressable accessibilityRole="button" accessibilityLabel={`Profile of ${author}`} onPress={() => openProfile(message.author_id, author)}>
                <ProfilePicture id={message.author_id} name={author} url={handlers.pictureOf(message.author_id)} size={30} />
              </Pressable>
            )
          ) : null}
        </View>
        <View className="flex-1 min-w-0">
          {groupStart ? (
            <View className="flex-row items-baseline gap-2">
              <Text numberOfLines={1} onPress={message.bot ? undefined : () => openProfile(message.author_id, author)} className="font-noto-medium text-[14px] leading-[20px] shrink">
                {author}
              </Text>
              {message.bot ? <BotBadge /> : null}
              <Text className="text-[12px] leading-[16px] text-muted-foreground">{timeOfDay(message.created_at)}</Text>
              {message.pinned ? <Icon name="pinTack" size={12} color={colors.mutedForeground} /> : null}
            </View>
          ) : null}
          {message.moved ? (
            <Text className="text-[12px] leading-[16px] text-muted-foreground">Moved here by {handlers.nameOf(message.moved.by)}</Text>
          ) : null}
          {message.forwarded ? (
            <View className="flex-row items-center gap-1">
              <Icon name="forward" size={12} color={colors.mutedForeground} />
              <Text className="text-[12px] leading-[16px] text-muted-foreground">Forwarded from {authorName(message.forwarded, handlers.nameOf)}</Text>
            </View>
          ) : null}
          {message.deleted ? (
            <Text className="text-[14px] leading-[21px] text-muted-foreground">{body}</Text>
          ) : (
            <MarkdownBlocks text={body} className="text-[14px] leading-[21px] text-foreground/85" suffix={message.edited_at ? <Text className="text-[11px] text-muted-foreground"> (edited)</Text> : null} />
          )}
          {card === 'invalid' ? (
            // A card this app's catalog does not fit: the text above stands alone.
            <Text className="text-[12px] leading-[16px] italic text-muted-foreground">The card could not be shown.</Text>
          ) : card ? (
            <AgentCard card={card} messageId={message.id} />
          ) : null}
          {message.deleted
            ? null
            : message.blocks?.map((block) => (block.type === 'mcp_app' ? <McpAppCard key={block.view_id} viewId={block.view_id} title={block.title} link={messageLink(session.server, message)} /> : null))}
          {!message.deleted && isEgressCard(message.nonce) ? <EgressCard conversationId={message.conversation_id} messageId={message.id} /> : null}
          {!message.deleted && question ? <ApprovalCard message={message} question={question} /> : null}
          {!message.deleted && signIn ? <SignInCard message={message} card={signIn} /> : null}
          {!message.deleted && github ? <GithubConnectCard card={github} /> : null}
          {!message.deleted && notesId ? <NotesActions notesId={notesId} version={message.edited_at} /> : null}
          {message.deleted || guest ? null : extractPullRefs(message.body).map((ref) => <GithubPullCard key={`${ref.owner}/${ref.repo}#${ref.number}`} pullRef={ref} />)}
          {message.sticker ? <Sticker url={message.sticker.url} name={message.sticker.name} /> : message.sticker_id && !message.deleted ? <Text className="text-[12px] text-muted-foreground">Sticker was deleted</Text> : null}
          {!message.deleted && message.attachments.length > 0 ? <Attachments files={message.attachments} hasText={body !== ''} /> : null}
          {!message.deleted && !card ? <LinkCards body={message.body} /> : null}
          {activity ? <AgentBrowserPreview conversationId={message.conversation_id} threadRootId={message.thread_root_id} activity={activity} /> : null}
          {activity ? <AgentActivity activity={activity} messageId={message.id} /> : null}
          {!message.deleted && message.reactions.length > 0 ? (
            <View className="flex-row flex-wrap gap-1 mt-1">
              {message.reactions.map((reaction) => {
                const own = hasReaction(message, reaction.emoji, user.id)
                return (
                  <Pressable
                    key={reaction.emoji}
                    accessibilityRole="button"
                    accessibilityState={{ selected: own }}
                    accessibilityLabel={`${reaction.emoji} ${reaction.user_ids.length}, ${reaction.user_ids.map(handlers.nameOf).join(', ')} reacted`}
                    onPress={() => handlers.onReact(message, reaction.emoji)}
                    onLongPress={() => handlers.onLongPress(message)}
                    className={`h-6.5 min-w-11 flex-row items-center justify-center gap-1 px-2 rounded-full border ${own ? 'border-primary/40 bg-primary/10' : 'border-border bg-muted/50'} active:scale-97`}
                  >
                    <Emoji value={reaction.emoji} size={16} />
                    <Text className={`font-noto-medium text-[12px] leading-[16px] ${own ? 'text-foreground' : 'text-muted-foreground'}`}>{reaction.user_ids.length}</Text>
                  </Pressable>
                )
              })}
              <Pressable
                accessibilityRole="button"
                accessibilityLabel="Add reaction"
                onPress={() => handlers.onAddReaction(message)}
                className="h-6.5 w-8.5 items-center justify-center rounded-full border border-border active:bg-muted"
              >
                <Icon name="smile" size={14} color={colors.mutedForeground} />
              </Pressable>
            </View>
          ) : null}
          {message.reply_count > 0 && handlers.onOpenThread ? <ReplySummary message={message} handlers={handlers} /> : null}
        </View>
        {receipt ? <ReceiptMark view={receipt} nameOf={handlers.nameOf} /> : null}
      </View>
    </Pressable>
  )
  return onSwipeReply && !message.deleted ? <SwipeToReply onReply={() => onSwipeReply(message)}>{row}</SwipeToReply> : row
}

/**
 * The web `MessageQuote`: a bent guide from the avatar column to the quoted author and the start of their text. A tap
 * shows the quoted message; when it was deleted (`quote` is `null`) the line says so and does nothing.
 */
function Quote({ quote, onPress }: { quote: { author: string; body: string } | null; onPress?: () => void }) {
  return (
    <View className="flex-row items-center gap-2 px-3 pt-1">
      <View className="w-7.5 items-end self-end">
        <View className="w-[19px] h-2.5 -mr-1 rounded-tl-sm border-t-2 border-l-2 border-border" />
      </View>
      {quote ? (
        <Pressable accessibilityRole="button" accessibilityHint="Shows the original message" disabled={!onPress} onPress={onPress} hitSlop={{ top: 6, bottom: 6 }} className="flex-1 min-w-0 rounded-sm active:opacity-60">
          <Text numberOfLines={1} className="text-[12px] leading-[20px] text-muted-foreground">
            <Text className="font-noto-medium text-[12px] text-foreground/90">{quote.author} </Text>
            {quote.body}
          </Text>
        </Pressable>
      ) : (
        <Text numberOfLines={1} className="text-[12px] flex-1 leading-[20px] italic text-muted-foreground">
          Original message was deleted
        </Text>
      )}
    </View>
  )
}

/** How far a row must slide to reply: past it the reply icon is fully shown. */
const REPLY_AT = 56

/**
 * Slide a message to the left to reply, as in Telegram: a reply icon fades in at the right edge, and letting go past
 * `REPLY_AT` replies. A swipe to the right stays free for the iOS back gesture; a vertical drag scrolls the list.
 */
function SwipeToReply({ onReply, children }: { onReply: () => void; children: ReactNode }) {
  const { colors } = useTheme()
  const offset = useRef(new Animated.Value(0)).current
  const reply = useRef(onReply)
  reply.current = onReply
  const responder = useMemo(() => {
    const settle = () => Animated.spring(offset, { toValue: 0, useNativeDriver: true, bounciness: 0 }).start()
    return PanResponder.create({
      onMoveShouldSetPanResponder: (_, gesture) => gesture.dx < -12 && Math.abs(gesture.dx) > Math.abs(gesture.dy) * 2,
      onPanResponderTerminationRequest: () => false,
      onPanResponderMove: (_, gesture) => offset.setValue(Math.min(0, Math.max(-REPLY_AT * 1.4, gesture.dx))),
      onPanResponderRelease: (_, gesture) => {
        if (gesture.dx <= -REPLY_AT) reply.current()
        settle()
      },
      onPanResponderTerminate: settle,
    })
  }, [offset])
  return (
    <View {...responder.panHandlers}>
      <Animated.View
        pointerEvents="none"
        className="absolute right-3 top-0 bottom-0 justify-center"
        style={{ opacity: offset.interpolate({ inputRange: [-REPLY_AT, -16], outputRange: [1, 0], extrapolate: 'clamp' }) }}
      >
        <Icon name="reply" size={20} color={colors.mutedForeground} />
      </Animated.View>
      <Animated.View style={{ transform: [{ translateX: offset }] }}>{children}</Animated.View>
    </View>
  )
}

/** "2 replies · last reply 5m ago" with the last reply's preview, behind a 2px guide line. Opens the thread. */
function ReplySummary({ message, handlers }: { message: MessageRecord; handlers: MessageHandlers }) {
  const reply = message.last_reply
  const replies = `${message.reply_count} ${message.reply_count === 1 ? 'reply' : 'replies'}`
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`Open thread, ${replies}`}
      onPress={() => handlers.onOpenThread?.(message)}
      className="mt-1.5 -ml-1 py-1 pl-1 pr-2 rounded-md active:bg-muted"
    >
      <View className="border-l-2 border-border pl-2.5 gap-1">
        {reply ? (
          <View className="flex-row items-center gap-1.5 min-w-0">
            {reply.bot_name ? <BotAvatar bot={{ name: reply.bot_name, icon_url: null }} size={16} /> : <Avatar id={reply.author_id} name={authorName(reply, handlers.nameOf)} size={16} />}
            <Text numberOfLines={1} className="font-noto-medium text-[12px] leading-[16px] shrink-0 text-foreground/90">
              {authorName(reply, handlers.nameOf)}
            </Text>
            <Text numberOfLines={1} className="text-[13px] leading-[17px] shrink text-muted-foreground">
              {reply.sticker ? 'Sticker' : handlers.text(reply.body)}
            </Text>
          </View>
        ) : null}
        <View className="flex-row items-center gap-1.5">
          <Text className="font-noto-medium text-[12px] leading-[16px] text-foreground/90">{replies}</Text>
          {message.last_reply_at ? <Text className="text-[12px] leading-[16px] text-muted-foreground">last reply {relativeAgo(message.last_reply_at)}</Text> : null}
        </View>
      </View>
    </Pressable>
  )
}

function Sticker({ url, name }: { url: string; name: string }) {
  const image = useServerImage()
  return <Image accessibilityLabel={`Sticker ${name}`} source={image(url)} className="size-30 mt-1" resizeMode="contain" />
}

/** The web `Attachments` at phone size: images in a grid (one alone up to 300px high), other files as cards. */
export function Attachments({ files, hasText }: { files: readonly ChatFileRecord[]; hasText: boolean }) {
  const image = useServerImage()
  const { width: screen } = useWindowDimensions()
  const [viewing, setViewing] = useState<ChatFileRecord | null>(null)
  // Inside a message list, an image opens in the list's viewer, which swipes through all of the conversation's images.
  const openInGallery = use(ImageGalleryContext)
  // a voice note plays in its card; without expo-audio (an older build) it is a file that opens in the system player
  const voices = expoAudio ? files.filter((file) => file.voice) : []
  const images = files.filter((file) => isImage(file) && !file.deleted)
  const others = files.filter((file) => (!isImage(file) || file.deleted) && !voices.includes(file))
  const maxWidth = Math.min(screen - 12 - 30 - 8 - 12, 512)
  const single = images.length === 1 ? images[0] : undefined
  const singleSize = single?.width && single.height ? fit(single.width, single.height, maxWidth, 300) : { width: maxWidth, height: 200 }
  const columns = images.length === 3 ? 3 : 2
  const cell = (maxWidth - (columns - 1) * 4) / columns

  return (
    <View className={`gap-2 ${hasText ? 'mt-2' : 'mt-1'}`}>
      {images.length > 0 ? (
        <View className="flex-row flex-wrap gap-1" style={{ maxWidth }}>
          {images.slice(0, 4).map((file, index) => (
            <Pressable key={file.id} accessibilityRole="imagebutton" accessibilityLabel={`Open image ${file.file_name}`} onPress={() => (openInGallery ?? setViewing)(file)}>
              <Image
                source={image(file.url)}
                className="rounded-md bg-muted" style={single ? singleSize : { width: cell, height: cell }}
                resizeMode={single ? 'contain' : 'cover'}
              />
              {index === 3 && images.length > 4 ? (
                <View className="absolute inset-0 rounded-md items-center justify-center bg-black/60">
                  <Text className="font-noto-semibold text-[18px] text-white">+{images.length - 4}</Text>
                </View>
              ) : null}
            </Pressable>
          ))}
        </View>
      ) : null}
      {voices.map((file) => (
        <VoiceNoteCard key={file.id} file={file} />
      ))}
      {others.map((file) => (
        <FileCard key={file.id} file={file} />
      ))}
      <ImageViewer file={viewing} images={images} onClose={() => setViewing(null)} />
    </View>
  )
}

const fit = (width: number, height: number, maxWidth: number, maxHeight: number) => {
  const scale = Math.min(1, maxWidth / width, maxHeight / height)
  return { width: Math.round(width * scale), height: Math.round(height * scale) }
}

/**
 * Downloads a chat file with the session's token into the cache and hands it to the system preview (Quick Look on
 * iOS, the app for its type on Android), where it can be saved or shared.
 */
function useOpenFile() {
  const { client, workspaceId } = useOrbit()
  const image = useServerImage()
  const [opening, setOpening] = useState<string | null>(null)
  const open = async (file: ChatFileRecord) => {
    const target = fileToOpen(file)
    // A file in Drive downloads from a presigned bucket URL, without the session's token.
    const source = async (): Promise<{ uri: string; headers: Record<string, string> }> =>
      target.kind === 'drive'
        ? { uri: (await getDriveDownload({ client, path: { workspace_id: workspaceId, node_id: target.nodeId }, throwOnError: true })).data.url, headers: {} }
        : image(target.url)
    if (Platform.OS === 'web') return void window.open((await source()).uri, '_blank')
    setOpening(file.id)
    try {
      const name = target.kind === 'url' && target.url !== file.url ? file.file_name.replace(/\.[^.]*$/, '.mp4') : file.file_name
      const cached = new File(Paths.cache, `chat-${file.id}-${name.replace(/[/\\]/g, '_')}`)
      const from = cached.exists ? null : await source()
      const local = from ? await File.downloadFileAsync(from.uri, cached, { headers: from.headers, idempotent: true }) : cached
      if (await local.canPreview()) await local.preview()
      else await Share.share({ url: local.uri, title: file.file_name })
    } catch (error) {
      showError(`Could not open ${file.file_name}`, error)
    } finally {
      setOpening(null)
    }
  }
  return { open, opening }
}

function FileCard({ file }: { file: ChatFileRecord }) {
  const { colors } = useTheme()
  const { open, opening } = useOpenFile()
  if (file.deleted) {
    return (
      <View accessibilityLabel={`Deleted file ${file.file_name}`} className="max-w-112 flex-row items-center gap-3 p-3 rounded-lg border border-dashed border-border">
        <Icon name="attach" size={28} color={colors.mutedForeground} />
        <View className="flex-1 min-w-0">
          <Text className="font-noto-medium text-[14px] leading-[20px] text-muted-foreground">Deleted file</Text>
          <Text numberOfLines={1} className="text-[12px] leading-[16px] text-muted-foreground">{file.file_name} · an admin deleted it</Text>
        </View>
      </View>
    )
  }
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`Open ${file.file_name}, ${fileNote(file)}`}
      onPress={() => void open(file)}
      className="max-w-112 flex-row items-center gap-3 p-3 rounded-lg border border-border bg-background active:bg-muted"
    >
      <Icon name="attach" size={28} color={colors.mutedForeground} />
      <View className="flex-1 min-w-0">
        <Text numberOfLines={1} className="font-noto-medium text-[14px] leading-[20px]">
          {file.file_name}
        </Text>
        <Text className="text-[12px] leading-[16px] text-muted-foreground">{fileNote(file)}</Text>
      </View>
      {opening === file.id ? <Spinner /> : <Icon name="download" size={20} color={colors.mutedForeground} />}
    </Pressable>
  )
}

const ImageGalleryContext = createContext<((file: ChatFileRecord) => void) | null>(null)

/**
 * The images of a message list in one viewer, as on the web: an image that `Attachments` opens inside it swipes
 * through all of `images` (the loaded messages' images, oldest first).
 */
export function ImageGallery({ images, children }: { images: readonly ChatFileRecord[]; children: ReactNode }) {
  const [viewing, setViewing] = useState<ChatFileRecord | null>(null)
  return (
    <ImageGalleryContext value={setViewing}>
      {children}
      <ImageViewer file={viewing} images={images} onClose={() => setViewing(null)} />
    </ImageGalleryContext>
  )
}

/** Images over the whole screen: pinch or double tap to zoom; at 100% a swipe to the side goes to the previous or next one; the bar has Close and Open (save or share). */
function ImageViewer({ file, images, onClose }: { file: ChatFileRecord | null; images: readonly ChatFileRecord[]; onClose: () => void }) {
  // Read outside the Modal: a SafeAreaView inside a full-screen iOS Modal measures no insets, and the bar sat under the status bar.
  const insets = useSafeAreaInsets()
  return (
    <Modal visible={file !== null} animationType="fade" onRequestClose={onClose}>
      <View className="flex-1 bg-black" style={{ paddingTop: insets.top, paddingBottom: insets.bottom, paddingLeft: insets.left, paddingRight: insets.right }}>
        {file ? <ImagePager key={file.id} file={file} images={images.some((image) => image.id === file.id) ? images : [file]} onClose={onClose} /> : null}
      </View>
    </Modal>
  )
}

function ImagePager({ file, images, onClose }: { file: ChatFileRecord; images: readonly ChatFileRecord[]; onClose: () => void }) {
  const image = useServerImage()
  const { open, opening } = useOpenFile()
  const list = useRef<FlatList<ChatFileRecord>>(null)
  const [index, setIndex] = useState(() => Math.max(0, images.findIndex((candidate) => candidate.id === file.id)))
  const [size, setSize] = useState({ width: 0, height: 0 })
  // A zoomed image pans with one finger: the list swipes to the next image only at 100%.
  const [zoomed, setZoomed] = useState(false)
  const shown = images[Math.min(index, images.length - 1)] ?? file
  const go = (next: number) => {
    if (next < 0 || next >= images.length) return
    setIndex(next)
    setZoomed(false)
    list.current?.scrollToIndex({ index: next, animated: true })
  }
  return (
    <>
      <View className="h-12 flex-row items-center gap-2 px-2">
        <IconButton icon="x" label="Close" size={36} iconSize={22} color={cssColors.white} onPress={onClose} />
        <View className="flex-1 min-w-0">
          <Text numberOfLines={1} className="font-noto-medium text-[14px] text-white">
            {shown.file_name}
          </Text>
          {images.length > 1 ? <Text className="text-[12px] text-white/60">{index + 1} / {images.length}</Text> : null}
        </View>
        {opening ? <Spinner color={cssColors.white} /> : <IconButton icon="download" label="Open or save" size={36} iconSize={22} color={cssColors.white} onPress={() => void open(shown)} />}
      </View>
      <View className="flex-1" onLayout={(event) => setSize({ width: event.nativeEvent.layout.width, height: event.nativeEvent.layout.height })}>
        {size.width > 0 ? (
          <FlatList
            // a new width (the phone turned) starts the list again at the image on show
            key={size.width}
            ref={list}
            data={images}
            keyExtractor={(item) => item.id}
            horizontal
            pagingEnabled
            scrollEnabled={!zoomed}
            showsHorizontalScrollIndicator={false}
            initialScrollIndex={index}
            getItemLayout={(_, at) => ({ length: size.width, offset: size.width * at, index: at })}
            onMomentumScrollEnd={(event) => setIndex(Math.round(event.nativeEvent.contentOffset.x / size.width))}
            accessibilityRole="adjustable"
            accessibilityLabel={shown.file_name}
            accessibilityValue={{ text: `${index + 1} of ${images.length}` }}
            accessibilityActions={[{ name: 'increment' }, { name: 'decrement' }]}
            onAccessibilityAction={(event) => go(index + (event.nativeEvent.actionName === 'increment' ? 1 : -1))}
            renderItem={({ item }) => <ZoomableImage source={image(item.url)} size={size} onZoomed={setZoomed} />}
          />
        ) : null}
      </View>
    </>
  )
}
