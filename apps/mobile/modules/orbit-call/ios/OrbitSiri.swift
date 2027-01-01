#if ORBIT_SIRI
import Intents
import UIKit

/// Siri in the app (.ai/carplay.md): the names Siri learns, the donations that make Siri suggest people, and the
/// call that the Siri extension hands to the app. The Siri extension (targets/OrbitIntents) does the rest: it finds
/// the person or channel, sends, reads out and marks read without the app.
///
/// A person is an INPerson with the Orbit user id as its custom identifier and handle, as the extension makes them.
enum OrbitSiri {
  /// Asks for Siri while the choice is open; the status after.
  static func request(_ done: @escaping (String) -> Void) {
    let finish = { (status: INSiriAuthorizationStatus) in
      DispatchQueue.main.async { done(name(of: status)) }
    }
    let status = INPreferences.siriAuthorizationStatus()
    if status != .notDetermined {
      finish(status)
      return
    }
    INPreferences.requestSiriAuthorization(finish)
  }

  private static func name(of status: INSiriAuthorizationStatus) -> String {
    switch status {
    case .authorized: return "authorized"
    case .denied: return "denied"
    case .restricted: return "restricted"
    default: return "notDetermined"
    }
  }

  /// The names of people and channels, the most important first (Apple reads the first ones first).
  static func setVocabulary(people: [String], channels: [String]) {
    let vocabulary = INVocabulary.shared()
    vocabulary.setVocabularyStrings(NSOrderedSet(array: people), of: .contactName)
    vocabulary.setVocabularyStrings(NSOrderedSet(array: channels), of: .contactGroupName)
  }

  static func person(id: String, name: String) -> INPerson {
    INPerson(
      personHandle: INPersonHandle(value: id, type: .unknown), nameComponents: nil, displayName: name, image: nil,
      contactIdentifier: nil, customIdentifier: id)
  }

  /// A message the person sent: Siri suggests its people (or its channel) for the next one.
  static func donateMessage(conversationId: String, recipients: [[String: String]], groupName: String?) {
    let people = recipients.compactMap { recipient -> INPerson? in
      guard let id = recipient["id"], let name = recipient["name"] else {
        return nil
      }
      return person(id: id, name: name)
    }
    let intent = INSendMessageIntent(
      recipients: people, outgoingMessageType: .outgoingMessageText, content: nil,
      speakableGroupName: groupName.map { INSpeakableString(spokenPhrase: $0) }, conversationIdentifier: conversationId,
      serviceName: nil, sender: nil, attachments: nil)
    let interaction = INInteraction(intent: intent, response: nil)
    interaction.direction = .outgoing
    interaction.groupIdentifier = conversationId
    interaction.donate(completion: nil)
  }

  /// A call the person started.
  static func donateCall(personId: String, name: String) {
    let intent = INStartCallIntent(
      callRecordFilter: nil, callRecordToCallBack: nil, audioRoute: .unknown, destinationType: .normal,
      contacts: [person(id: personId, name: name)], callCapability: .audioCall)
    let interaction = INInteraction(intent: intent, response: nil)
    interaction.direction = .outgoing
    interaction.donate(completion: nil)
  }

  /// The call of a user activity from Siri (the extension's, or one from a suggestion): JavaScript rings the person
  /// in the huddle of their DM. The extension names the account and the workspace; without them the open ones.
  static func continueCall(_ activity: NSUserActivity) -> Bool {
    let contact = (activity.interaction?.intent as? INStartCallIntent)?.contacts?.first
    guard activity.activityType == NSStringFromClass(INStartCallIntent.self) || contact != nil,
      let personId = activity.userInfo?["person_id"] as? String ?? contact?.customIdentifier
        ?? contact?.personHandle?.value
    else {
      return false
    }
    var event: [String: Any] = ["type": "siri_call", "person_id": personId]
    if let userId = activity.userInfo?["user_id"] as? String {
      event["user_id"] = userId
    }
    if let workspaceId = activity.userInfo?["workspace_id"] as? String {
      event["workspace_id"] = workspaceId
    }
    DispatchQueue.main.async {
      OrbitCallCenter.shared.deliver(event)
    }
    return true
  }
}
#else
import Foundation

/// A build without Siri (ORBIT_SIRI off, plugins/with-siri.js): nothing of Intents is compiled. JavaScript does not
/// call these (`siri` is false without the Siri text).
enum OrbitSiri {
  static func request(_ done: @escaping (String) -> Void) {
    done("notDetermined")
  }

  static func setVocabulary(people: [String], channels: [String]) {}

  static func donateMessage(conversationId: String, recipients: [[String: String]], groupName: String?) {}

  static func donateCall(personId: String, name: String) {}

  static func continueCall(_ activity: NSUserActivity) -> Bool {
    false
  }
}
#endif
