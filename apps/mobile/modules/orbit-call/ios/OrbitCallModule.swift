import ExpoModulesCore
import UIKit

/// JavaScript's side of `OrbitCallCenter` (`modules/orbit-call/index.ts`).
public class OrbitCallModule: Module {
  public func definition() -> ModuleDefinition {
    Name("OrbitCall")

    Events("onCall", "onUnlock")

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
  }

  @objc
  func unlocked() {
    sendEvent("onUnlock", [:])
  }
}
