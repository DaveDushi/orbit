import AVFoundation
import CallKit
import PushKit
import StoreKit
import UIKit

/// A huddle's ring on this iPhone as a phone call (.ai/huddles.md, "CallKit"). The server sends the ring as a VoIP
/// push (PushKit); this reports it to CallKit at once, before JavaScript runs, as Apple asks: an app that gets a VoIP
/// push and reports no call is ended, and after some times iOS stops its VoIP pushes. Accept, Decline, End and Mute
/// of the system's call screen go to JavaScript as events (kept while no JavaScript listens: a call answered on the
/// lock screen starts the app), which joins, declines or leaves the huddle.
///
/// Everything here runs on the main queue: PushKit's queue, CallKit's delegate queue and the module's functions.
final class OrbitCallCenter: NSObject, PKPushRegistryDelegate, CXProviderDelegate {
  static let shared = OrbitCallCenter()

  /// One ring on this phone.
  private struct Call {
    let huddleId: String
    let workspaceId: String
    let conversationId: String
    let userId: String
    var answered: Bool

    func event(_ type: String) -> [String: Any] {
      ["type": type, "huddle_id": huddleId, "workspace_id": workspaceId, "conversation_id": conversationId,
       "user_id": userId]
    }
  }

  private var registry: PKPushRegistry?
  private var provider: CXProvider?
  private let controller = CXCallController()
  private var calls: [UUID: Call] = [:]
  private var timers: [UUID: Timer] = [:]
  private(set) var token: String?
  /// Whether CallKit's audio session is active (a call was answered): WebRTC must be told.
  private(set) var audioActive = false
  /// The events JavaScript did not take yet.
  private var pending: [[String: Any]] = []
  /// JavaScript's listener (the module), while it observes.
  var listener: (([String: Any]) -> Void)? {
    didSet {
      if listener != nil, !pending.isEmpty {
        let events = pending
        pending = []
        events.forEach { listener?($0) }
      }
    }
  }

  /// CallKit is off in China (App Store review, MIIT 2018): there the ring comes as a normal push.
  static var allowed: Bool {
    if Locale.current.region?.identifier == "CN" {
      return false
    }
    if SKPaymentQueue.default().storefront?.countryCode == "CHN" {
      return false
    }
    return true
  }

  /// CallKit and PushKit are on (iOS outside China).
  var enabled: Bool { registry != nil }

  /// At the app's launch, also when PushKit starts the app for a ring.
  func start() {
    guard registry == nil, OrbitCallCenter.allowed else {
      return
    }
    let configuration = CXProviderConfiguration()
    configuration.supportsVideo = false
    configuration.maximumCallGroups = 1
    configuration.maximumCallsPerCallGroup = 1
    configuration.supportedHandleTypes = [.generic]
    configuration.includesCallsInRecents = false
    let provider = CXProvider(configuration: configuration)
    provider.setDelegate(self, queue: nil)
    self.provider = provider

    let registry = PKPushRegistry(queue: .main)
    registry.delegate = self
    registry.desiredPushTypes = [.voIP]
    self.registry = registry
  }

  /// An event of another part of the app (OrbitSiri), kept like the call's own until JavaScript listens.
  func deliver(_ event: [String: Any]) {
    send(event)
  }

  private func send(_ event: [String: Any]) {
    if let listener {
      listener(event)
    } else {
      pending.append(event)
    }
  }

  private func uuid(of huddleId: String) -> UUID? {
    calls.first(where: { $0.value.huddleId == huddleId })?.key
  }

  private func forget(_ uuid: UUID) {
    timers.removeValue(forKey: uuid)?.invalidate()
    calls.removeValue(forKey: uuid)
  }

  // MARK: - PushKit

  func pushRegistry(_ registry: PKPushRegistry, didUpdate pushCredentials: PKPushCredentials, for type: PKPushType) {
    guard type == .voIP else {
      return
    }
    let token = pushCredentials.token.map { String(format: "%02x", $0) }.joined()
    self.token = token
    // Not kept: JavaScript asks for the token when it starts.
    listener?(["type": "token", "token": token])
  }

  func pushRegistry(_ registry: PKPushRegistry, didInvalidatePushTokenFor type: PKPushType) {
    if type == .voIP {
      token = nil
    }
  }

  func pushRegistry(
    _ registry: PKPushRegistry,
    didReceiveIncomingPushWith payload: PKPushPayload,
    for type: PKPushType,
    completion: @escaping () -> Void
  ) {
    guard type == .voIP else {
      completion()
      return
    }
    let call = payload.dictionaryPayload["orbit_call"] as? [String: Any] ?? [:]
    if call["type"] as? String == "end" {
      end(huddleId: call["huddle_id"] as? String ?? "", reason: call["reason"] as? String ?? "", completion: completion)
    } else {
      ring(call, completion: completion)
    }
  }

  /// Shows the ring as an incoming call, at once. It ends by itself after ring_seconds without an answer.
  private func ring(_ push: [String: Any], completion: @escaping () -> Void) {
    guard let provider else {
      completion()
      return
    }
    let huddleId = push["huddle_id"] as? String ?? ""
    // The same ring again (APNs may deliver twice): its call shows already, and a call is active.
    if !huddleId.isEmpty, uuid(of: huddleId) != nil {
      completion()
      return
    }
    let id = UUID()
    let update = CXCallUpdate()
    update.remoteHandle = CXHandle(type: .generic, value: huddleId.isEmpty ? "orbit" : huddleId)
    update.localizedCallerName = (push["caller"] as? String).flatMap { $0.isEmpty ? nil : $0 } ?? "Orbit"
    update.hasVideo = false
    update.supportsHolding = false
    update.supportsGrouping = false
    update.supportsUngrouping = false
    update.supportsDTMF = false
    let call = Call(
      huddleId: huddleId,
      workspaceId: push["workspace_id"] as? String ?? "",
      conversationId: push["conversation_id"] as? String ?? "",
      userId: push["user_id"] as? String ?? "",
      answered: false)
    if !huddleId.isEmpty {
      calls[id] = call
    }
    let seconds = (push["ring_seconds"] as? NSNumber)?.doubleValue ?? 30
    provider.reportNewIncomingCall(with: id, update: update) { [weak self] error in
      guard let self else {
        completion()
        return
      }
      if error != nil {
        // "Do not disturb", a blocked caller or another call: iOS shows nothing.
        self.forget(id)
      } else if huddleId.isEmpty {
        // A push without a huddle: Apple still wants a call; it ends at once.
        provider.reportCall(with: id, endedAt: nil, reason: .failed)
      } else {
        self.timers[id] = Timer.scheduledTimer(withTimeInterval: max(1, seconds), repeats: false) { [weak self] _ in
          self?.ringOut(id)
        }
      }
      completion()
    }
  }

  /// Nobody answered in time: the server marks the ring missed by itself.
  private func ringOut(_ id: UUID) {
    guard let call = calls[id], !call.answered else {
      return
    }
    forget(id)
    provider?.reportCall(with: id, endedAt: nil, reason: .unanswered)
  }

  /// The server ended the ring: answered or declined on another device, or the caller left.
  private func end(huddleId: String, reason: String, completion: @escaping () -> Void) {
    if let id = uuid(of: huddleId), let call = calls[id] {
      // Answered on this phone: the push is about this answer.
      if !(call.answered && reason == "answered") {
        forget(id)
        let why: CXCallEndedReason
        switch reason {
        case "answered": why = .answeredElsewhere
        case "declined": why = .declinedElsewhere
        default: why = .remoteEnded
        }
        provider?.reportCall(with: id, endedAt: nil, reason: why)
        if call.answered {
          send(call.event("end"))
        }
      }
      completion()
      return
    }
    // A call is active: no other call needs to be reported.
    if !calls.isEmpty || provider == nil {
      completion()
      return
    }
    // The call is over on this phone already. Apple asks for a call for every VoIP push: one that ends at once.
    let id = UUID()
    let update = CXCallUpdate()
    update.remoteHandle = CXHandle(type: .generic, value: huddleId.isEmpty ? "orbit" : huddleId)
    update.localizedCallerName = "Orbit"
    provider?.reportNewIncomingCall(with: id, update: update) { [weak self] error in
      if error == nil {
        self?.provider?.reportCall(with: id, endedAt: nil, reason: .remoteEnded)
      }
      completion()
    }
  }

  // MARK: - From JavaScript

  /// The app's Join on a ring that CallKit shows: answered through CallKit, so the call and its audio are the system's.
  func answer(huddleId: String, done: @escaping (Bool) -> Void) {
    guard let id = uuid(of: huddleId), calls[id]?.answered == false else {
      done(false)
      return
    }
    controller.request(CXTransaction(action: CXAnswerCallAction(call: id))) { error in
      done(error == nil)
    }
  }

  /// The app's Decline or Leave: the system's call ends too.
  func end(huddleId: String, done: @escaping (Bool) -> Void) {
    guard let id = uuid(of: huddleId) else {
      done(false)
      return
    }
    controller.request(CXTransaction(action: CXEndCallAction(call: id))) { [weak self] error in
      if error != nil, let self, let call = self.calls[id] {
        // CallKit refused (the call is gone there): the app ends it here.
        self.forget(id)
        self.provider?.reportCall(with: id, endedAt: nil, reason: .remoteEnded)
        self.send(call.event(call.answered ? "end" : "decline"))
      }
      done(true)
    }
  }

  /// The app's mute button: the system's call screen shows it too.
  func setMuted(huddleId: String, muted: Bool) {
    guard let id = uuid(of: huddleId), calls[id]?.answered == true else {
      return
    }
    controller.request(CXTransaction(action: CXSetMutedCallAction(call: id, muted: muted))) { _ in }
  }

  /// What JavaScript needs when it starts: the token, the answered call, and whether the audio session is active.
  func state() -> [String: Any] {
    var state: [String: Any] = ["enabled": enabled, "audio_active": audioActive]
    if let token {
      state["token"] = token
    }
    if let call = calls.values.first(where: { $0.answered }) {
      state["call"] = call.event("answer")
    }
    return state
  }

  // MARK: - CallKit

  func providerDidReset(_ provider: CXProvider) {
    for call in calls.values where call.answered {
      send(call.event("end"))
    }
    timers.values.forEach { $0.invalidate() }
    timers = [:]
    calls = [:]
    audioActive = false
  }

  func provider(_ provider: CXProvider, perform action: CXAnswerCallAction) {
    guard var call = calls[action.callUUID] else {
      action.fail()
      return
    }
    timers.removeValue(forKey: action.callUUID)?.invalidate()
    call.answered = true
    calls[action.callUUID] = call
    // CallKit activates the session (didActivate); it must have the call's category first. A huddle plays on the
    // loudspeaker unless a device is connected (OrbitAudioRoute keeps that once WebRTC set the session again).
#if compiler(>=6.2) // Xcode 26
    let bluetooth: AVAudioSession.CategoryOptions = .allowBluetoothHFP
#else
    let bluetooth: AVAudioSession.CategoryOptions = .allowBluetooth
#endif
    try? AVAudioSession.sharedInstance().setCategory(.playAndRecord, mode: .voiceChat, options: [bluetooth, .defaultToSpeaker])
    send(call.event("answer"))
    action.fulfill()
  }

  func provider(_ provider: CXProvider, perform action: CXEndCallAction) {
    guard let call = calls[action.callUUID] else {
      action.fulfill()
      return
    }
    forget(action.callUUID)
    send(call.event(call.answered ? "end" : "decline"))
    action.fulfill()
  }

  func provider(_ provider: CXProvider, perform action: CXSetMutedCallAction) {
    if let call = calls[action.callUUID] {
      var event = call.event("mute")
      event["muted"] = action.isMuted
      send(event)
    }
    action.fulfill()
  }

  func provider(_ provider: CXProvider, didActivate audioSession: AVAudioSession) {
    audioActive = true
    send(["type": "audio", "active": true])
  }

  func provider(_ provider: CXProvider, didDeactivate audioSession: AVAudioSession) {
    audioActive = false
    send(["type": "audio", "active": false])
  }
}
