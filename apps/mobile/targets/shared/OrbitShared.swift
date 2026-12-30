import Foundation
import Intents
import Security

/// What the Siri and notification extensions share (.ai/carplay.md): the accounts that the app saves in a keychain
/// item of the app group (src/siri-accounts.ts), and the calls to the Orbit server. They act as the person signed in
/// to the app, with that account's token; the server checks every conversation they name. Nothing here logs.

struct OrbitAccount: Decodable {
  struct Access: Decodable {
    let clientId: String
    let clientSecret: String
  }

  let server: String
  let userId: String
  let token: String
  let access: Access?
  let workspaceId: String?
}

struct OrbitAccounts: Decodable {
  let active: String?
  let accounts: [OrbitAccount]
}

enum OrbitShared {
  static let appGroup = "group.com.easytomanage.orbit"
  static let key = "orbit.siri.accounts"

  /// The accounts the app saved; nil before the first save or when the keychain is closed (before the first unlock).
  static func accounts() -> OrbitAccounts? {
    // expo-secure-store's item: service "app:no-auth", the key as the account.
    let query: [String: Any] = [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: "app:no-auth",
      kSecAttrAccount as String: Data(key.utf8),
      kSecAttrAccessGroup as String: appGroup,
      kSecMatchLimit as String: kSecMatchLimitOne,
      kSecReturnData as String: true,
    ]
    var item: CFTypeRef?
    guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess, let data = item as? Data else {
      return nil
    }
    return try? JSONDecoder().decode(OrbitAccounts.self, from: data)
  }

  /// The account open in the app: Siri acts as this one.
  static func active() -> OrbitAccount? {
    guard let saved = accounts(), let active = saved.active else {
      return nil
    }
    return saved.accounts.first { $0.userId == active }
  }

  /// The account a push is for.
  static func account(userId: String) -> OrbitAccount? {
    accounts()?.accounts.first { $0.userId == userId }
  }

  /// A person as Siri and the notifications know them: the Orbit user id is the handle and the custom identifier.
  static func person(id: String, name: String?, image: INImage? = nil, isMe: Bool = false) -> INPerson {
    INPerson(
      personHandle: INPersonHandle(value: id, type: .unknown), nameComponents: nil, displayName: name, image: image,
      contactIdentifier: nil, customIdentifier: id, isMe: isMe, suggestionType: .none)
  }
}

enum OrbitAPIError: Error {
  case noAccount
  case noWorkspace
  case status(Int)
  case badAnswer
}

struct OrbitRecipient: Decodable {
  /// "person" or "channel".
  let kind: String
  let id: String
  let name: String
}

struct OrbitUnread: Decodable {
  struct Sender: Decodable {
    let id: String
    let name: String
  }

  let id: String
  let conversation_id: String
  let group_name: String?
  let sender: Sender
  let text: String
  /// Milliseconds since 1970.
  let created_at: Double
}

/// The Orbit routes the extensions use, as one account in its workspace.
struct OrbitAPI {
  let account: OrbitAccount

  private struct Items<T: Decodable>: Decodable {
    let items: [T]
  }

  private struct Written: Decodable {
    struct Result: Decodable {
      let id: String
    }

    let result: Result
  }

  private func workspace() throws -> String {
    guard let workspaceId = account.workspaceId else {
      throw OrbitAPIError.noWorkspace
    }
    return "/api/v1/workspaces/\(workspaceId)"
  }

  /// The body of a request to the account's server; throws on any answer but 2xx.
  func request(_ method: String, _ path: String, query: [URLQueryItem] = [], body: [String: Any]? = nil) async throws
    -> Data
  {
    guard var components = URLComponents(string: account.server + path) else {
      throw OrbitAPIError.badAnswer
    }
    if !query.isEmpty {
      components.queryItems = query
    }
    guard let url = components.url else {
      throw OrbitAPIError.badAnswer
    }
    var request = URLRequest(url: url, timeoutInterval: 10)
    request.httpMethod = method
    request.setValue("Bearer \(account.token)", forHTTPHeaderField: "Authorization")
    // The server sends a file's bytes itself: a redirect to the bucket would carry the token's headers there.
    request.setValue("1", forHTTPHeaderField: "X-Orbit-No-Redirect")
    if let access = account.access {
      request.setValue(access.clientId, forHTTPHeaderField: "CF-Access-Client-Id")
      request.setValue(access.clientSecret, forHTTPHeaderField: "CF-Access-Client-Secret")
    }
    if let body {
      request.setValue("application/json", forHTTPHeaderField: "Content-Type")
      request.httpBody = try JSONSerialization.data(withJSONObject: body)
    }
    let (data, response) = try await URLSession.shared.data(for: request)
    let status = (response as? HTTPURLResponse)?.statusCode ?? 0
    guard (200..<300).contains(status) else {
      throw OrbitAPIError.status(status)
    }
    return data
  }

  /// The people and channels the spoken name can mean, the best first.
  func recipients(_ name: String) async throws -> [OrbitRecipient] {
    let data = try await request("GET", try workspace() + "/siri/recipients", query: [URLQueryItem(name: "name", value: name)])
    return try JSONDecoder().decode(Items<OrbitRecipient>.self, from: data).items
  }

  /// The DM with these people (made when there is none); its conversation id.
  func openDm(_ userIds: [String]) async throws -> String {
    let data = try await request("POST", try workspace() + "/chat/dms", body: ["user_ids": userIds])
    return try JSONDecoder().decode(Written.self, from: data).result.id
  }

  func send(_ text: String, to conversationId: String) async throws {
    _ = try await request(
      "POST", try workspace() + "/chat/conversations/\(conversationId)/messages",
      body: ["body": text, "nonce": UUID().uuidString])
  }

  /// The newest unread messages, newest first.
  func unread(limit: Int = 10) async throws -> [OrbitUnread] {
    let data = try await request("GET", try workspace() + "/siri/unread", query: [URLQueryItem(name: "limit", value: String(limit))])
    return try JSONDecoder().decode(Items<OrbitUnread>.self, from: data).items
  }

  func markRead(_ conversationId: String) async throws {
    _ = try await request("POST", try workspace() + "/chat/conversations/\(conversationId)/read")
  }

  func markUnread(_ messageId: String) async throws {
    _ = try await request("POST", try workspace() + "/chat/messages/\(messageId)/unread")
  }
}
