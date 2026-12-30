import Intents

/// The Siri extension (.ai/carplay.md): "Send a message to Rachel with Orbit", "Read my Orbit messages" (and marks
/// them read), and "Call Rachel on Orbit" (the app rings her). It acts as the account open in the app, in the
/// workspace chosen last there; the server finds who a spoken name means and checks every conversation id.
///
/// A person is an INPerson with the Orbit user id as its custom identifier; a channel said as a recipient
/// ("send a message to design team") is one with "channel:<conversation id>".
final class IntentHandler: INExtension, INSendMessageIntentHandling, INSearchForMessagesIntentHandling,
  INSetMessageAttributeIntentHandling, INStartCallIntentHandling
{
  private static let channelPrefix = "channel:"

  override func handler(for intent: INIntent) -> Any {
    self
  }

  private func api() -> OrbitAPI? {
    OrbitShared.active().map { OrbitAPI(account: $0) }
  }

  /// The candidates of one spoken name: people, and channels when they may be meant.
  private func resolve(_ person: INPerson, channels: Bool) async -> INPersonResolutionResult {
    if let id = person.customIdentifier, !id.isEmpty {
      return .success(with: person)
    }
    let spoken = person.displayName.isEmpty ? (person.personHandle?.value ?? "") : person.displayName
    guard let api = api(), !spoken.isEmpty else {
      return .unsupported()
    }
    guard let found = try? await api.recipients(spoken) else {
      return .unsupported()
    }
    let people = found.filter { $0.kind == "person" || channels && $0.kind == "channel" }.map { recipient in
      OrbitShared.person(
        id: recipient.kind == "channel" ? Self.channelPrefix + recipient.id : recipient.id, name: recipient.name)
    }
    switch people.count {
    case 0: return .unsupported()
    case 1: return .success(with: people[0])
    default: return .disambiguation(with: people)
    }
  }

  // MARK: - Send a message

  func resolveRecipients(
    for intent: INSendMessageIntent, with completion: @escaping ([INSendMessageRecipientResolutionResult]) -> Void
  ) {
    guard let recipients = intent.recipients, !recipients.isEmpty else {
      // A reply to a conversation (an announced message) or a message to a channel by its group name.
      if intent.conversationIdentifier != nil || intent.speakableGroupName != nil {
        completion([.notRequired()])
      } else {
        completion([.needsValue()])
      }
      return
    }
    Task {
      var results: [INSendMessageRecipientResolutionResult] = []
      for recipient in recipients {
        let result = await resolve(recipient, channels: recipients.count == 1)
        results.append(INSendMessageRecipientResolutionResult(personResolutionResult: result))
      }
      completion(results)
    }
  }

  func resolveSpeakableGroupName(
    for intent: INSendMessageIntent, with completion: @escaping (INSpeakableStringResolutionResult) -> Void
  ) {
    guard let group = intent.speakableGroupName else {
      completion(.notRequired())
      return
    }
    if group.vocabularyIdentifier != nil {
      completion(.success(with: group))
      return
    }
    guard let api = api() else {
      completion(.unsupported())
      return
    }
    Task {
      let channels = ((try? await api.recipients(group.spokenPhrase)) ?? []).filter { $0.kind == "channel" }.map {
        INSpeakableString(vocabularyIdentifier: $0.id, spokenPhrase: $0.name, pronunciationHint: nil)
      }
      switch channels.count {
      case 0: completion(.unsupported())
      case 1: completion(.success(with: channels[0]))
      default: completion(.disambiguation(with: channels))
      }
    }
  }

  func resolveContent(for intent: INSendMessageIntent, with completion: @escaping (INStringResolutionResult) -> Void) {
    if let text = intent.content, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
      completion(.success(with: text))
    } else {
      completion(.needsValue())
    }
  }

  func confirm(intent: INSendMessageIntent, completion: @escaping (INSendMessageIntentResponse) -> Void) {
    completion(INSendMessageIntentResponse(code: api() == nil ? .failureRequiringAppLaunch : .ready, userActivity: nil))
  }

  func handle(intent: INSendMessageIntent, completion: @escaping (INSendMessageIntentResponse) -> Void) {
    guard let api = api(), let text = intent.content else {
      completion(INSendMessageIntentResponse(code: .failureRequiringAppLaunch, userActivity: nil))
      return
    }
    Task {
      do {
        try await api.send(text, to: try await conversation(of: intent, api: api))
        completion(INSendMessageIntentResponse(code: .success, userActivity: nil))
      } catch {
        completion(INSendMessageIntentResponse(code: .failure, userActivity: nil))
      }
    }
  }

  /// Where the message goes: the channel, the conversation replied to, or the DM with the people.
  private func conversation(of intent: INSendMessageIntent, api: OrbitAPI) async throws -> String {
    if let channel = intent.speakableGroupName?.vocabularyIdentifier {
      return channel
    }
    let ids = (intent.recipients ?? []).compactMap(\.customIdentifier)
    if ids.count == 1, ids[0].hasPrefix(Self.channelPrefix) {
      return String(ids[0].dropFirst(Self.channelPrefix.count))
    }
    if ids.isEmpty, let conversationId = intent.conversationIdentifier {
      return conversationId
    }
    let people = ids.filter { !$0.hasPrefix(Self.channelPrefix) }
    guard !people.isEmpty else {
      throw OrbitAPIError.badAnswer
    }
    return try await api.openDm(people)
  }

  // MARK: - Read messages

  func handle(intent: INSearchForMessagesIntent, completion: @escaping (INSearchForMessagesIntentResponse) -> Void) {
    guard let api = api() else {
      completion(INSearchForMessagesIntentResponse(code: .failureRequiringAppLaunch, userActivity: nil))
      return
    }
    Task {
      guard let unread = try? await api.unread() else {
        completion(INSearchForMessagesIntentResponse(code: .failure, userActivity: nil))
        return
      }
      // "Read my messages from Rachel": the sender's id when Siri resolved it, else a part of the name.
      let senders = intent.senders ?? []
      let messages = unread.filter { message in
        senders.isEmpty
          || senders.contains { sender in
            sender.customIdentifier == message.sender.id
              || !sender.displayName.isEmpty
                && message.sender.name.range(of: sender.displayName, options: [.caseInsensitive, .diacriticInsensitive])
                  != nil
          }
      }.map { message in
        INMessage(
          identifier: "\(message.conversation_id)/\(message.id)", conversationIdentifier: message.conversation_id,
          content: message.text, dateSent: Date(timeIntervalSince1970: message.created_at / 1000),
          sender: OrbitShared.person(id: message.sender.id, name: message.sender.name), recipients: nil,
          groupName: message.group_name.map { INSpeakableString(spokenPhrase: $0) }, messageType: .text)
      }
      let response = INSearchForMessagesIntentResponse(code: .success, userActivity: nil)
      response.messages = messages
      completion(response)
    }
  }

  // MARK: - Mark read or unread

  func resolveAttribute(
    for intent: INSetMessageAttributeIntent, with completion: @escaping (INMessageAttributeResolutionResult) -> Void
  ) {
    switch intent.attribute {
    case .read, .unread: completion(.success(with: intent.attribute))
    default: completion(.unsupported())
    }
  }

  func handle(
    intent: INSetMessageAttributeIntent, completion: @escaping (INSetMessageAttributeIntentResponse) -> Void
  ) {
    guard let api = api() else {
      completion(INSetMessageAttributeIntentResponse(code: .failureRequiringAppLaunch, userActivity: nil))
      return
    }
    // "<conversation id>/<message id>", as the search made them.
    let pairs = (intent.identifiers ?? []).compactMap { identifier -> (String, String)? in
      let parts = identifier.split(separator: "/").map(String.init)
      return parts.count == 2 ? (parts[0], parts[1]) : nil
    }
    let attribute = intent.attribute
    Task {
      do {
        if attribute == .read {
          // Read up to the newest message: Siri read the conversation's unread messages out.
          for conversationId in Set(pairs.map(\.0)) {
            try await api.markRead(conversationId)
          }
        } else if attribute == .unread {
          for (_, messageId) in pairs {
            try await api.markUnread(messageId)
          }
        }
        completion(INSetMessageAttributeIntentResponse(code: .success, userActivity: nil))
      } catch {
        completion(INSetMessageAttributeIntentResponse(code: .failure, userActivity: nil))
      }
    }
  }

  // MARK: - Call

  func resolveContacts(
    for intent: INStartCallIntent, with completion: @escaping ([INStartCallContactResolutionResult]) -> Void
  ) {
    guard let contacts = intent.contacts, contacts.count == 1 else {
      // A huddle rings one person by voice; a group call starts in the app.
      completion([contacts?.isEmpty == false ? .unsupported(forReason: .multipleContactsUnsupported) : .needsValue()])
      return
    }
    Task {
      let result = await resolve(contacts[0], channels: false)
      completion([INStartCallContactResolutionResult(personResolutionResult: result)])
    }
  }

  func handle(intent: INStartCallIntent, completion: @escaping (INStartCallIntentResponse) -> Void) {
    guard let account = OrbitShared.active(), let workspaceId = account.workspaceId,
      let personId = intent.contacts?.first?.customIdentifier
    else {
      completion(INStartCallIntentResponse(code: .failureRequiringAppLaunch, userActivity: nil))
      return
    }
    // The app rings the person in the huddle of their DM (OrbitSiri.continueCall, src/callkit.ts).
    let activity = NSUserActivity(activityType: NSStringFromClass(INStartCallIntent.self))
    activity.userInfo = ["user_id": account.userId, "workspace_id": workspaceId, "person_id": personId]
    completion(INStartCallIntentResponse(code: .continueInApp, userActivity: activity))
  }
}
