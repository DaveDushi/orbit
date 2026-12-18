import AVFoundation
import AVKit
import ExpoModulesCore

/// Where a huddle's sound plays on this iPhone (.ai/huddles.md, "Audio route"). A huddle starts on the loudspeaker,
/// as in Slack or Teams, unless headphones, a Bluetooth device or a car already take the sound. The choice stays when
/// WebRTC or CallKit set the audio session again (WebRTC's own configuration has no "default to speaker", so the
/// call fell back to the earpiece), and the speaker button of the system's call screen and the app's button follow
/// each other: both change the same output override, and each change comes back as an `onRoute` event.
///
/// Everything here runs on the main queue.
final class OrbitAudioRoute: NSObject {
  static let shared = OrbitAudioRoute()

  /// The person wants the loudspeaker (true) or the phone's earpiece; another device takes the sound by itself.
  private(set) var speaker = true
  private var running = false
  /// JavaScript's listener (the module), for `onRoute`.
  var listener: (([String: Any]) -> Void)?

  /// A huddle connected: the loudspeaker, unless a device is connected.
  func start() {
    if !running {
      running = true
      NotificationCenter.default.addObserver(
        self, selector: #selector(routeChanged(_:)), name: AVAudioSession.routeChangeNotification, object: nil)
    }
    speaker = !external
    apply()
  }

  /// The huddle ended: the output is the system's again (voice notes set their own).
  func stop() {
    guard running else {
      return
    }
    running = false
    NotificationCenter.default.removeObserver(self, name: AVAudioSession.routeChangeNotification, object: nil)
    try? AVAudioSession.sharedInstance().overrideOutputAudioPort(.none)
  }

  /// The app's speaker button: the loudspeaker, or back to the earpiece (or the connected device).
  func set(speaker: Bool) {
    self.speaker = speaker
    apply()
  }

  /// A device other than the phone's own earpiece and loudspeaker plays the sound now.
  private var external: Bool {
    AVAudioSession.sharedInstance().currentRoute.outputs.contains {
      $0.portType != .builtInReceiver && $0.portType != .builtInSpeaker
    }
  }

  private func apply() {
    let session = AVAudioSession.sharedInstance()
    guard running, session.category == .playAndRecord else {
      send()
      return
    }
    if !speaker, !external, session.categoryOptions.contains(.defaultToSpeaker) {
      // "Default to speaker" (set by the voice notes' audio mode) would keep the loudspeaker without an override.
      try? session.setCategory(.playAndRecord, mode: session.mode, options: session.categoryOptions.subtracting(.defaultToSpeaker))
    }
    try? session.overrideOutputAudioPort(speaker ? .speaker : .none)
    send()
  }

  @objc private func routeChanged(_ notification: Notification) {
    let raw = notification.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt ?? 0
    let reason = AVAudioSession.RouteChangeReason(rawValue: raw) ?? .unknown
    DispatchQueue.main.async { [weak self] in
      guard let self, self.running else {
        return
      }
      let output = AVAudioSession.sharedInstance().currentRoute.outputs.first?.portType
      switch reason {
      case .override:
        // The system's call screen (or this app) chose the output: the app's button shows it.
        self.speaker = output == .builtInSpeaker
        self.send()
      case .newDeviceAvailable:
        // Headphones or a Bluetooth device came: they take the sound, as in a phone call.
        self.speaker = false
        self.apply()
      case .oldDeviceUnavailable:
        // The device went: back to the loudspeaker, the huddle's default.
        self.speaker = true
        self.apply()
      default:
        // WebRTC or CallKit set the session again (category change), or the route picker chose a device: the
        // person's choice stays.
        if self.external {
          self.send()
        } else {
          self.apply()
        }
      }
    }
  }

  /// The output now: `speaker`, `phone`, `bluetooth`, `headphones`, `car` or `other`, and its name.
  func state() -> [String: Any] {
    let output = AVAudioSession.sharedInstance().currentRoute.outputs.first
    let kind: String
    switch output?.portType {
    case .some(.builtInSpeaker): kind = "speaker"
    case .some(.builtInReceiver): kind = "phone"
    case .some(.bluetoothA2DP), .some(.bluetoothHFP), .some(.bluetoothLE): kind = "bluetooth"
    case .some(.headphones), .some(.headsetMic), .some(.usbAudio): kind = "headphones"
    case .some(.carAudio): kind = "car"
    default: kind = "other"
    }
    return ["speaker": speaker, "output": kind, "name": output?.portName ?? ""]
  }

  private func send() {
    var event = state()
    event["type"] = "route"
    listener?(event)
  }
}

/// The system's audio route picker (iPhone, speaker, AirPods, car …) as a button, for the huddle bar.
final class OrbitRoutePickerView: ExpoView {
  let picker = AVRoutePickerView()

  required init(appContext: AppContext? = nil) {
    super.init(appContext: appContext)
    picker.prioritizesVideoDevices = false
    addSubview(picker)
  }

  override func layoutSubviews() {
    super.layoutSubviews()
    picker.frame = bounds
  }
}
