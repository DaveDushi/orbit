import { router, useNavigation, usePathname } from 'expo-router'
import { type ReactNode, useState } from 'react'
import { Pressable, RefreshControl, ScrollView, Switch, View } from 'react-native'

import { isGuestRole } from '../../data/guest'
import { ACCOUNT_NAV, ADMIN_NAV, allowedNav, type NavFlags, type SettingsNavItem, WORKSPACE_NAV } from '../../data/settings-nav'
import { useAgentStatus } from '../../hooks/agent'
import { useSectionOpen } from '../../hooks/section-open'
import { useAuthOptions } from '../../hooks/account'
import { useCanSuggest, useImprovementsEnabled } from '../../hooks/improvements'
import { useOrbit } from '../../orbit-context'
import { alpha, cssColors, setSchemePreference, useLayout, useTheme } from '../../theme'
import { HelpTip, Icon, IconButton, type IconName, KeyboardView, LabelTip, PaneHeader, PickerSheet, SafeAreaView, Spinner, Text } from '../../ui'
import { MenuButton } from '../Drawer'

export { ACCOUNT_NAV, ADMIN_NAV, allowedNav, WORKSPACE_NAV }
export type { NavFlags, SettingsNavItem }

/**
 * The server's switches the settings links follow: the team agent, Suggest a change and billing. The agent counts as on
 * until the server says it is off, so Agentic shows while that answer loads or after it failed.
 */
export function useNavFlags(): NavFlags {
  return { agent: useAgentStatus().data?.enabled !== false, improvements: useImprovementsEnabled(), suggestions: useCanSuggest(), cloud: useAuthOptions().data?.billing_enabled ?? false }
}

/**
 * The web's `SettingsShell` on a phone: the topbar, the two-column sub-navigation between hairlines, then the cards.
 * A page opened from another screen gets a back button; the area's own pages swap in place. In the new UI the drawer
 * lists the area's pages instead, so the grid is left out.
 */
export function SettingsShell({ title, nav, children, refreshing, onRefresh }: { title: string; nav: readonly SettingsNavItem[]; children: ReactNode; refreshing?: boolean; onRefresh?: () => void }) {
  const { colors, scheme } = useTheme()
  const navigation = useNavigation()
  const pathname = usePathname()
  const newUi = useLayout() === 'new'
  const { workspace } = useOrbit()
  const flags = useNavFlags()
  const guest = isGuestRole(workspace.role)
  const muted = alpha(colors.mutedForeground, 0.7)
  return (
    <SafeAreaView edges={['top', 'left', 'right']} className="flex-1 bg-background">
      <PaneHeader>
        {/* only this stack's history: the tab navigator around it can always go back */}
        {(navigation.getState()?.index ?? 0) > 0 ? <IconButton icon="back" label="Back" color={muted} onPress={() => navigation.goBack()} /> : <MenuButton />}
        <Text numberOfLines={1} className="font-noto-medium text-[13.5px] flex-1">
          {title}
        </Text>
        <View className="flex-row gap-1.5">
          {/* a guest has no Search */}
          {guest ? null : <IconButton icon="search" label="Search" color={muted} onPress={() => router.navigate('/search')} />}
          <IconButton icon={scheme === 'dark' ? 'sun' : 'moon'} label="Toggle theme" iconSize={15} color={muted} onPress={() => setSchemePreference(scheme === 'dark' ? 'light' : 'dark')} />
        </View>
      </PaneHeader>
      <KeyboardView className="flex-1">
        <ScrollView
          contentContainerClassName="px-5 pt-5 pb-8 gap-6"
          keyboardShouldPersistTaps="handled"
          refreshControl={onRefresh ? <RefreshControl refreshing={refreshing ?? false} onRefresh={onRefresh} tintColor={colors.mutedForeground} /> : undefined}
        >
          {newUi || nav.length === 0 ? null : (
            <View accessibilityRole="tablist" accessibilityLabel={title} className="flex-row flex-wrap gap-0.5 py-3 border-t border-b border-border">
              {allowedNav(nav, workspace.permissions, flags, guest).map((item) => {
                const active = pathname === item.href
                return (
                  <Pressable
                    key={item.href}
                    accessibilityRole="tab"
                    accessibilityLabel={item.label}
                    accessibilityState={{ selected: active }}
                    onPress={active ? undefined : () => router.replace(item.href)}
                    className={`w-[49.6%] h-8 flex-row items-center gap-2.5 px-2.5 rounded-lg ${active ? 'bg-sidebar-accent' : 'active:bg-muted'}`}
                  >
                    <Icon name={item.icon} size={18} color={alpha(active ? colors.sidebarAccentForeground : colors.foreground, 0.9)} />
                    <Text numberOfLines={1} className="font-noto-medium text-[13px] flex-1">
                      {item.label}
                    </Text>
                  </Pressable>
                )
              })}
            </View>
          )}
          {children}
        </ScrollView>
      </KeyboardView>
    </SafeAreaView>
  )
}

/** The Admin area: only instance admins see it (the server refuses the others anyway). */
export function AdminShell({ children, refreshing, onRefresh }: { children: ReactNode; refreshing?: boolean; onRefresh?: () => void }) {
  const { user } = useOrbit()
  return (
    <SettingsShell title="Admin" nav={ADMIN_NAV} refreshing={refreshing} onRefresh={onRefresh}>
      {user.installation_admin ? children : <Note>Only the instance admins of this Orbit server see the Admin area.</Note>}
    </SettingsShell>
  )
}

/**
 * The web `SettingsCard`: a title strip (with its actions) on the card surface, the body on a panel below a hairline.
 * A description hides behind the underlined title: a tap on the title shows it in a tooltip, as the web does.
 */
/**
 * The web's `SettingsCard`. With `collapse` a tap on the header opens and closes the body (remembered on the device per
 * `collapse.id`); a closed card shows `collapse.summary` and no actions.
 */
export function SettingsCard({ title, description, actions, flush = false, collapse, children }: { title: string; description?: string; actions?: ReactNode; flush?: boolean; collapse?: { id: string; defaultOpen?: boolean; summary?: string }; children?: ReactNode }) {
  const { colors } = useTheme()
  const [open, setOpen] = useSectionOpen(collapse?.id, collapse?.defaultOpen ?? true)
  const heading = description ? (
    <HelpTip text={description} label={title} className="min-w-0 shrink">
      <Text className="font-noto-medium text-[14px] leading-[20px] text-foreground underline">{title}</Text>
    </HelpTip>
  ) : (
    <Text accessibilityRole="header" className="font-noto-medium text-[14px] leading-[20px] text-foreground">
      {title}
    </Text>
  )
  return (
    <View className="rounded-lg bg-card shadow-[0_0_0_1px_var(--color-border)]">
      <View className={`min-h-12 justify-center gap-2 py-2.5 pr-2 ${collapse ? 'pl-2' : 'pl-4'}`}>
        {collapse ? (
          <View className="flex-row items-center gap-1">
            <Pressable
              accessibilityRole="button"
              accessibilityLabel={`${open ? 'Hide' : 'Show'} ${title}`}
              accessibilityState={{ expanded: open }}
              hitSlop={8}
              onPress={() => setOpen(!open)}
              className="size-7 items-center justify-center rounded-md active:bg-muted"
            >
              <Icon name={open ? 'chevronDown' : 'chevronRight'} size={16} color={colors.mutedForeground} />
            </Pressable>
            {heading}
            {/* the rest of the row opens and closes too, as on the web */}
            <Pressable accessible={false} onPress={() => setOpen(!open)} className="min-h-7 flex-1" />
          </View>
        ) : (
          <View className="flex-row">{heading}</View>
        )}
        {collapse?.summary && !open ? <Text numberOfLines={1} className="pl-9 text-[13px] leading-[18px] text-muted-foreground">{collapse.summary}</Text> : null}
        {actions && open ? <View className="flex-row flex-wrap gap-2">{actions}</View> : null}
      </View>
      {children !== undefined && open ? (
        <View className={`rounded-b-lg overflow-hidden border-t border-border bg-background ${flush ? 'p-0' : 'p-4'}`}>{children}</View>
      ) : null}
    </View>
  )
}

/** One row of a flush card; rows after the first get the hairline above. Only a row with `onPress` is a button. */
export function SettingsRow({ children, first = false, onPress, label }: { children: ReactNode; first?: boolean; onPress?: () => void; label?: string }) {
  const className = `min-h-12 flex-row items-center gap-3 border-border px-4 py-3 ${first ? '' : 'border-t'}`
  if (!onPress) return <View className={className}>{children}</View>
  return (
    <Pressable accessibilityRole="button" accessibilityLabel={label} onPress={onPress} className={`${className} active:bg-muted`}>
      {children}
    </Pressable>
  )
}

/** The square icon tile at the start of a settings row. */
export function RowIcon({ icon }: { icon: IconName }) {
  const { colors } = useTheme()
  return (
    <View className="size-9 rounded-md bg-muted items-center justify-center">
      <Icon name={icon} size={18} color={colors.mutedForeground} />
    </View>
  )
}

/** A row's title and its quiet second line. */
export function RowText({ title, subtitle, badges }: { title: string; subtitle?: string; badges?: ReactNode }) {
  return (
    <View className="flex-1 min-w-0 gap-0.5">
      <View className="flex-row items-center gap-1.5 flex-wrap">
        <Text numberOfLines={1} className="font-noto-medium text-[13px] shrink">
          {title}
        </Text>
        {badges}
      </View>
      {subtitle ? (
        <Text numberOfLines={2} className="text-[12px] text-muted-foreground/85">
          {subtitle}
        </Text>
      ) : null}
    </View>
  )
}

/** A switch row's title and its explanation lines, which may wrap (unlike `RowText`'s two-line subtitle). */
export function OptionText({ title, help, children }: { title: string; /** Help behind an info icon (the web `InfoTip`). */ help?: string; children?: ReactNode }) {
  return (
    <View className="flex-1 min-w-0 gap-0.5">
      {help ? <LabelTip label={title} text={help} className="font-noto-medium text-[13px]" /> : <Text className="font-noto-medium text-[13px]">{title}</Text>}
      {children}
    </View>
  )
}

/** A compact select: the current choice, which opens a picker sheet of the options. */
export function Select<T extends string>({ value, options, onChange, label, disabled = false }: { value: T; options: readonly { value: T; label: string }[]; onChange: (value: T) => void; label: string; disabled?: boolean }) {
  const { colors } = useTheme()
  const [open, setOpen] = useState(false)
  return (
    <>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={label}
        accessibilityState={{ disabled }}
        disabled={disabled}
        onPress={() => setOpen(true)}
        className={`h-8 flex-row items-center justify-between gap-1.5 rounded-lg border border-input pr-2 pl-2.5 dark:bg-input/30 active:bg-input/50 ${disabled ? 'opacity-50' : ''}`}
      >
        <Text numberOfLines={1} className="shrink text-[14px] text-foreground">
          {options.find((option) => option.value === value)?.label}
        </Text>
        <Icon name="chevronDown" size={16} color={colors.mutedForeground} />
      </Pressable>
      <PickerSheet
        visible={open}
        title={label}
        options={options.map((option) => ({ key: option.value, label: option.label, selected: option.value === value }))}
        onSelect={(key) => {
          setOpen(false)
          onChange(key as T)
        }}
        onClose={() => setOpen(false)}
      />
    </>
  )
}

/** One quiet line under an `OptionText` title; `error` for a failure. */
export function OptionHint({ children, error = false }: { children: ReactNode; error?: boolean }) {
  return <Text className={`text-[12px] leading-[17px] ${error ? 'text-destructive' : 'text-muted-foreground'}`}>{children}</Text>
}

/** A form's label above a control that is not an `Input` (a `Segmented`, a switch). */
export function FieldLabel({ children }: { children: ReactNode }) {
  return <Text className="font-noto-medium text-[14px] leading-[19.25px]">{children}</Text>
}

export type BadgeTone = 'primary' | 'secondary' | 'outline' | 'destructive'

/** The web `Badge`: a 20px pill. */
export function Badge({ label, tone = 'primary' }: { label: string; tone?: BadgeTone }) {
  return (
    <View className={`h-5 max-w-full shrink justify-center rounded-full border px-2 ${BADGE[tone].box}`}>
      <Text numberOfLines={1} className={`font-noto-medium text-[12px] leading-[16px] ${BADGE[tone].text}`}>{label}</Text>
    </View>
  )
}

const BADGE: Record<BadgeTone, { box: string; text: string }> = {
  primary: { box: 'border-transparent bg-primary', text: 'text-primary-foreground' },
  secondary: { box: 'border-transparent bg-secondary', text: 'text-secondary-foreground' },
  outline: { box: 'border-border', text: 'text-foreground' },
  destructive: { box: 'border-transparent bg-destructive/10 dark:bg-destructive/20', text: 'text-destructive' },
}

/** The web `Switch` in the theme's colors. */
export function Toggle({ value, label, onChange, disabled }: { value: boolean; label: string; onChange: (value: boolean) => void; disabled?: boolean }) {
  const { colors } = useTheme()
  return (
    <Switch
      accessibilityLabel={label}
      value={value}
      disabled={disabled}
      onValueChange={onChange}
      trackColor={{ false: colors.input, true: colors.primary }}
      thumbColor={cssColors.white}
      ios_backgroundColor={colors.input}
      // React Native's iOS Switch sets alignSelf: 'flex-start', which puts it at the top of a centered row
      style={{ alignSelf: 'center' }}
      // react-native-web paints the on thumb teal unless told otherwise
      {...({ activeThumbColor: cssColors.white } as object)}
    />
  )
}

/** A choice between a few options in one row (the web's small `Select`s). */
export function Segmented<T extends string>({ value, options, onChange, label }: { value: T; options: readonly { value: T; label: string }[]; onChange: (value: T) => void; label: string }) {
  const { colors } = useTheme()
  return (
    <View accessibilityRole="radiogroup" accessibilityLabel={label} className="flex-row p-0.5 gap-0.5 rounded-lg bg-muted">
      {options.map((option) => {
        const selected = option.value === value
        return (
          <Pressable
            key={option.value}
            accessibilityRole="radio"
            accessibilityLabel={option.label}
            accessibilityState={{ selected }}
            onPress={() => onChange(option.value)}
            className={`flex-1 h-7 items-center justify-center rounded-md ${selected ? 'bg-background' : ''}`} style={{ boxShadow: selected ? `0 1px 2px ${alpha(colors.foreground, 0.12)}` : undefined }}
          >
            <Text className={`font-noto-medium text-[13px] ${selected ? 'text-foreground' : 'text-muted-foreground'}`}>{option.label}</Text>
          </Pressable>
        )
      })}
    </View>
  )
}

/** A quiet status or error line inside a card. */
/** A short message. `loading` puts the spinner before it, as the web's `LoadingText`. */
export function Note({ children, error = false, loading = false }: { children: ReactNode; error?: boolean; loading?: boolean }) {
  const text = <Text className={`text-[13px] leading-[19px] ${error ? 'text-destructive' : 'text-muted-foreground'}`}>{children}</Text>
  if (!loading) return text
  return (
    <View accessibilityRole="progressbar" className="flex-row items-center gap-2">
      <Spinner />
      {text}
    </View>
  )
}
