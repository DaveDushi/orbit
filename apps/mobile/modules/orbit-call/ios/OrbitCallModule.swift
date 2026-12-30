import ExpoModulesCore
import UIKit

/// JavaScript's side of `OrbitCallCenter` (`modules/orbit-call/index.ts`).
public class OrbitCallModule: Module {
  public func definition() -> ModuleDefinition {
    Name("OrbitCall")

    Events("onCall", "onUnlock", "onRoute")

    /// This build keeps the huddle's audio route (OrbitAudioRoute) and has the route picker view.
    Constant("audioRoute") {
      true
    }

    OnStartObserving("onCall") {
      DispatchQueue.main.async { [weak self] in
        OrbitCallCenter.shared.listener = { event in
          self?.sendEvent("onCall", event)
        }
      }
    }

    OnStopObserving("onCall") {
      DispatchQueue.main.async {
        OrbitCallCenter.shared.listener = nil
      }
    }

    OnStartObserving("onRoute") {
      DispatchQueue.main.async { [weak self] in
        OrbitAudioRoute.shared.listener = { event in
          self?.sendEvent("onRoute", event)
        }
      }
    }

    OnStopObserving("onRoute") {
      DispatchQueue.main.async {
        OrbitAudioRoute.shared.listener = nil
      }
    }

    OnStartObserving("onUnlock") {
      NotificationCenter.default.addObserver(
        self,
        selector: #selector(self.unlocked),
        name: UIApplication.protectedDataDidBecomeAvailableNotification,
        object: nil
      )
    }

    OnStopObserving("onUnlock") {
      NotificationCenter.default.removeObserver(
        self, name: UIApplication.protectedDataDidBecomeAvailableNotification, object: nil)
    }

    AsyncFunction("state") { () -> [String: Any] in
      var state = OrbitCallCenter.shared.state()
      // A call answered on a locked phone starts the app before the first unlock can have happened: the keychain
      // waits for it.
      state["unlocked"] = UIApplication.shared.isProtectedDataAvailable
      return state
    }.runOnQueue(.main)

    AsyncFunction("answer") { (huddleId: String, promise: Promise) in
      OrbitCallCenter.shared.answer(huddleId: huddleId) { promise.resolve($0) }
    }.runOnQueue(.main)

    AsyncFunction("end") { (huddleId: String, promise: Promise) in
      OrbitCallCenter.shared.end(huddleId: huddleId) { promise.resolve($0) }
    }.runOnQueue(.main)

    AsyncFunction("setMuted") { (huddleId: String, muted: Bool) in
      OrbitCallCenter.shared.setMuted(huddleId: huddleId, muted: muted)
    }.runOnQueue(.main)

    /// A huddle connected (`running`) or ended; while it runs, `speaker` is the app's speaker button.
    AsyncFunction("setAudioRoute") { (running: Bool, speaker: Bool?) -> [String: Any] in
      if !running {
        OrbitAudioRoute.shared.stop()
      } else if let speaker {
        OrbitAudioRoute.shared.set(speaker: speaker)
      } else {
        OrbitAudioRoute.shared.start()
      }
      return OrbitAudioRoute.shared.state()
    }.runOnQueue(.main)

    /// This build plays the caller's ringback (OrbitRingback).
    Constant("ringback") {
      true
    }

    /// This build plays the reconnect beeps (cue "reconnecting", 2026-12-30 and later).
    Constant("reconnectTone") {
      true
    }

    /// The caller's side of a ring: "ringback" (loops), "connected" or "ended" (once), through the call's route; and
    /// "reconnecting" (soft beeps, loops) while the call is lost.
    AsyncFunction("playTone") { (cue: String, frequencies: [Double], onMs: Double, offMs: Double) in
      OrbitRingback.shared.play(cue: cue, frequencies: frequencies, onMs: onMs, offMs: offMs)
    }.runOnQueue(.main)

    AsyncFunction("stopTone") {
      OrbitRingback.shared.stop()
    }.runOnQueue(.main)

    /// This build has Siri (OrbitSiri, the Siri and notification extensions): the plugin (plugins/with-siri.js) added
    /// the Siri text and the entitlements. Without them, asking for Siri would end the app.
    Constant("siri") {
      Bundle.main.object(forInfoDictionaryKey: "NSSiriUsageDescription") != nil
    }

    AsyncFunction("requestSiri") { (promise: Promise) in
      OrbitSiri.request { promise.resolve($0) }
    }

    AsyncFunction("setVocabulary") { (people: [String], channels: [String]) in
      OrbitSiri.setVocabulary(people: people, channels: channels)
    }

    AsyncFunction("donateMessage") { (conversationId: String, recipients: [[String: String]], groupName: String?) in
      OrbitSiri.donateMessage(conversationId: conversationId, recipients: recipients, groupName: groupName)
    }

    AsyncFunction("donateCall") { (personId: String, name: String) in
      OrbitSiri.donateCall(personId: personId, name: name)
    }

    View(OrbitRoutePickerView.self) {
      Prop("color") { (view, color: UIColor?) in
        view.picker.tintColor = color
      }

      Prop("activeColor") { (view, color: UIColor?) in
        view.picker.activeTintColor = color
      }
    }
  }

  @objc
  func unlocked() {
    sendEvent("onUnlock", [:])
  }
}
