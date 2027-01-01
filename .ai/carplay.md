# Siri, message notifications and CarPlay (iPhone)

Step 1 toward CarPlay (approved by David, 2026-12-30): Orbit works with Siri on the iPhone. Apple gives the CarPlay
communication entitlement only to apps that support these SiriKit intents, so this is also the base for CarPlay.

## What the person can do

| Say or see | Intent | Where it runs |
| --- | --- | --- |
| "Hey Siri, send a message to Rachel with Orbit" | `INSendMessageIntent` | Siri extension: finds Rachel, opens the DM, sends |
| "Send a message to design team with Orbit" | `INSendMessageIntent` (channel as recipient or `speakableGroupName`) | Siri extension: sends to the channel |
| Reply to an announced message | `INSendMessageIntent` with `conversationIdentifier` | Siri extension |
| "Read my Orbit messages" (optionally "from Rachel") | `INSearchForMessagesIntent` | Siri extension: newest unread, then marks read |
| Siri marks the read messages | `INSetMessageAttributeIntent` (read, unread) | Siri extension |
| "Call Rachel on Orbit" | `INStartCallIntent` | Siri extension answers `continueInApp`; the app joins the DM's huddle, which rings Rachel (VoIP push + CallKit, as the huddle button) |
| A chat push | Communication Notification | Notification Service Extension: sender name and picture, channel name; Siri can announce it |
| Siri suggests people | Donations | The app donates each sent message and each 1:1 huddle call, and gives Siri the names (`INVocabulary`) |

All intents work while the phone is locked (`IntentsRestrictedWhileLocked` is empty), as they must in the car.

## Parts

- **Server** (`server/internal/siri`): `GET /api/v1/workspaces/{id}/siri/recipients?name=…` (people the caller can
  message and channels the caller is in, best match first: exact, whole words, word starts, part of the name; case,
  accents and punctuation do not count) and `GET …/siri/unread?limit=…` (newest unread main-list messages of
  conversations the caller did not mute; text as the push shows it). Sending, opening the DM and marking read use the
  chat routes (`POST …/chat/dms`, `POST …/chat/conversations/{id}/messages`, `POST …/chat/conversations/{id}/read`,
  `POST …/chat/messages/{id}/unread`), so the chat checks apply. Both new routes are session-authenticated; a
  workspace the caller is not in is 404. No message text goes to the log.
- **Push** (`server/internal/push`): a chat push to an iPhone has `mutable-content: 1` and a `chat` object
  (`sender_id`, `sender_name`, `conversation_id`, `group_name` for a channel, `avatar` path). A browser's push does
  not get it. A build without the extension shows the alert as before.
- **App** (`apps/mobile`):
  - `plugins/with-siri.js`: adds the targets `OrbitIntents` (`com.easytomanage.orbit.intents`) and
    `OrbitNotificationService` (`com.easytomanage.orbit.notification-service`), both in the app group
    `group.com.easytomanage.orbit`; the app's entitlements `com.apple.developer.siri` and
    `com.apple.developer.usernotifications.communication`; `NSSiriUsageDescription`; `NSUserActivityTypes`
    (`INSendMessageIntent`, `INStartCallIntent`); `extra.eas.build.experimental.ios.appExtensions` for EAS signing.
    `ORBIT_SIRI=off` in the build's env leaves all of this out (a build before the portal steps below). The plugin
    also writes `orbit.siri` (`true`/`false`) into `ios/Podfile.properties.json`; the call module's podspec compiles
    `OrbitSiri.swift`'s Intents code (Swift condition `ORBIT_SIRI`, framework `Intents`) only for `true`, so a build
    without Siri compiles no Siri Swift at all (build 37 failed on it, 2026-12-31).
  - `targets/`: the Swift sources (`OrbitIntents/IntentHandler.swift`, `OrbitNotificationService/NotificationService.swift`,
    `shared/OrbitShared.swift`, copied into both targets).
  - `src/siri-accounts.ts`: the app saves its accounts (server, user id, token, Cloudflare Access token, last
    workspace) in the keychain item `orbit.siri.accounts` of the app group's access group, each time the accounts
    change and at start. The extensions read it: Siri acts as the open account in its last workspace; the
    notification extension uses the account of the push's `user_id`, and sends the token only to that account's
    server and only for `/api/v1/users/…` (the avatar).
  - `src/siri.ts`: Siri permission (asked once in the signed-in app), vocabulary, donations; `src/data/siri.ts`: the
    pure rules (tested).
  - `modules/orbit-call/ios/OrbitSiri.swift`: the native side; a `siri_call` event of the call module hands "Call
    Rachel" to `src/callkit.ts`. Without `ORBIT_SIRI` it is a stub that does nothing (JavaScript sees `siri` false).

## Limits (now)

- Siri uses the workspace chosen last in the app. A person in another workspace is not found.
- A voice call rings one person; "call design team" is refused (start a group huddle in the app).
- The caller's side of a Siri call is the app's huddle, not a CallKit outgoing call. CarPlay (step 2) needs the
  outgoing call through CallKit (`CXStartCallAction`) and a CarPlay scene with the communication templates.
- Not tested on a device yet: no Xcode on the VM. The Swift was syntax-checked in `swift:6.1`, the Xcode project was
  checked after `expo prebuild`, the iOS bundle exported.

## What David must do in the Apple Developer portal (account owner)

developer.apple.com → Account → Certificates, IDs & Profiles → Identifiers:

1. **App ID `com.easytomanage.orbit`** (Orbit): tick **SiriKit** and **Communication Notifications**. Keep App
   Groups, Associated Domains, Push Notifications and Time Sensitive Notifications as they are. Save, then Confirm.
2. **New App ID `com.easytomanage.orbit.intents`**: "+" → App IDs → App → Description "Orbit Siri", Bundle ID
   Explicit `com.easytomanage.orbit.intents`. Tick **App Groups** → Continue → Register. Open it again → App Groups
   → Configure → tick `group.com.easytomanage.orbit` → Continue → Save.
3. **New App ID `com.easytomanage.orbit.notification-service`**: the same as step 2, Description "Orbit
   Notifications", Bundle ID `com.easytomanage.orbit.notification-service`, **App Groups** with
   `group.com.easytomanage.orbit`.
4. **CarPlay**: developer.apple.com/carplay → "Request the CarPlay entitlement" (developer.apple.com/contact/carplay),
   with the text below. Apple answers by email; the entitlement is for step 2.

EAS with an API key skips capability syncing, so it cannot do steps 1–3. Before the first Siri build: check with a
throwaway profile per bundle ID that the profile has `com.apple.developer.siri`,
`com.apple.developer.usernotifications.communication` (app) and `application-groups` (extensions). The new targets
need new provisioning profiles: `--non-interactive` cannot make them, so that build runs with the pty driver
(`eas-ios-build-from-vm` memory). If the portal is not ready, build with `ORBIT_SIRI=off` in `eas.json`'s production
env for that run only.

## Test on the device (after the build)

1. Settings → Apps → Orbit → Siri: "Use with Ask Siri" is on (the app asks once).
2. "Hey Siri, send a message to <colleague> with Orbit" → the message is in the DM. Also a channel name.
3. Somebody sends a DM: the notification shows their name and picture; "Hey Siri, read my Orbit messages" reads it,
   and the DM is read in the app.
4. "Hey Siri, call <colleague> on Orbit" → the app opens and rings them; their phone shows the call.
5. AirPods: Announce Notifications reads the message and the reply goes to the same conversation.

## CarPlay Communication entitlement request (text for the form)

**App name:** Orbit
**Bundle ID:** com.easytomanage.orbit
**App Store / TestFlight:** Orbit (App Store Connect app 6834309882)
**Category:** Communication (messaging and VoIP calling)

**App description:**
Orbit is a workspace app for teams: chat channels and direct messages, tasks, pages and voice calls ("huddles").
Teams use Orbit as their main way to message and call each other at work. The iPhone app has direct messages and
channels with push notifications, and audio calls between team members over VoIP.

**Messaging:**
Orbit supports SiriKit messaging in an Intents extension: INSendMessageIntent (send to a person or a channel, and
reply to an announced message), INSearchForMessagesIntent (read the newest unread messages) and
INSetMessageAttributeIntent (mark them read or unread). Message pushes are Communication Notifications
(INSendMessageIntent with the sender), so Siri can announce them. The app donates the messages the person sends, so
Siri suggests the right people.

**VoIP calling:**
Orbit calls use CallKit and PushKit: an incoming call shows on the system call screen, also on a locked phone.
INStartCallIntent is supported ("Call Rachel on Orbit"), and calls are donated.

**Why drivers need it:**
Our users are often on the road between customers, sites and offices, and their team writes and calls them on
Orbit. Today they must pick up the phone to read or answer a message, or to call a colleague back. With CarPlay
they can hear new messages, answer by voice and call a colleague with Siri, with their eyes on the road and hands
on the wheel, as with Messages and Phone.

**What we will build with the entitlement:**
A CarPlay communication app with the standard templates (contact, list, information), Siri for all messaging, and
CallKit for calls. No text entry in the car, and nothing on the CarPlay screen that needs a driver to read long text.
