import Intents
import UserNotifications

/// Shows a chat message's push as a message from its sender (Communication Notifications, .ai/carplay.md): the
/// sender's name and picture, the channel's name, Siri can announce it and reply, and a Focus that allows the person
/// lets it through. The server sends a chat push with mutable-content and a "chat" object (sender, conversation,
/// channel, picture path); any other push shows as it came. Nothing here logs.
final class NotificationService: UNNotificationServiceExtension {
  private var contentHandler: ((UNNotificationContent) -> Void)?
  private var original: UNNotificationContent?

  override func didReceive(
    _ request: UNNotificationRequest, withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void
  ) {
    self.contentHandler = contentHandler
    original = request.content
    let info = request.content.userInfo
    guard let chat = info["chat"] as? [String: Any], let senderId = chat["sender_id"] as? String,
      let senderName = chat["sender_name"] as? String, let conversationId = chat["conversation_id"] as? String
    else {
      finish(request.content)
      return
    }
    let userId = info["user_id"] as? String
    let groupName = chat["group_name"] as? String
    let avatar = chat["avatar"] as? String
    Task {
      let image = await picture(avatar, userId: userId)
      let sender = OrbitShared.person(id: senderId, name: senderName, image: image)
      // A channel: the recipients are the person and the channel, so iOS shows it as a group conversation.
      var recipients: [INPerson]? = nil
      if groupName != nil, let userId {
        recipients = [OrbitShared.person(id: userId, name: nil, isMe: true), sender]
      }
      let intent = INSendMessageIntent(
        recipients: recipients, outgoingMessageType: .outgoingMessageText, content: request.content.body,
        speakableGroupName: groupName.map { INSpeakableString(spokenPhrase: $0) }, conversationIdentifier: conversationId,
        serviceName: nil, sender: sender, attachments: nil)
      if groupName != nil, let image {
        intent.setImage(image, forParameterNamed: \.speakableGroupName)
      }
      let interaction = INInteraction(intent: intent, response: nil)
      interaction.direction = .incoming
      do {
        try await interaction.donate()
        finish(try request.content.updating(from: intent))
      } catch {
        finish(request.content)
      }
    }
  }

  /// iOS stops the extension soon: the push shows as it came.
  override func serviceExtensionTimeWillExpire() {
    if let original {
      finish(original)
    }
  }

  /// The sender's picture, with the token of the push's account; nil without one or when it does not load.
  private func picture(_ path: String?, userId: String?) async -> INImage? {
    // Only the avatar route of the push's own server: the token goes nowhere else.
    guard let path, path.hasPrefix("/api/v1/users/"), let userId, let account = OrbitShared.account(userId: userId),
      let data = try? await OrbitAPI(account: account).request("GET", path)
    else {
      return nil
    }
    return INImage(imageData: data)
  }

  /// Hands the content to iOS once.
  private func finish(_ content: UNNotificationContent) {
    DispatchQueue.main.async {
      self.contentHandler?(content)
      self.contentHandler = nil
    }
  }
}
