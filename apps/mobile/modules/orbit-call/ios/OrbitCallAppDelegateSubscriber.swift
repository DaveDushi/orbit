import ExpoModulesCore

/// Starts PushKit and CallKit at every launch: PushKit starts the app for a ring, and the call must be reported
/// before the push's handler returns.
public class OrbitCallAppDelegateSubscriber: ExpoAppDelegateSubscriber {
  public func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
  ) -> Bool {
    OrbitCallCenter.shared.start()
    return true
  }
}
