import Flutter
import UIKit
#if canImport(MshareCore)
import MshareCore
#endif

/// iOS 主代理：通过 MethodChannel("com.multishare/native") 桥接 MshareCore.xcframework
/// 以及安全作用域文件书签（Security-Scoped Bookmark）管理。
@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  private let channelName = "com.multishare/native"
  private var activeScopedURLs: [URL] = []

  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  override func applicationWillTerminate(_ application: UIApplication) {
    for url in activeScopedURLs {
      url.stopAccessingSecurityScopedResource()
    }
    activeScopedURLs.removeAll()
    super.applicationWillTerminate(application)
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    if let registrar = engineBridge.pluginRegistry.registrar(forPlugin: "MultiShareNative") {
      let channel = FlutterMethodChannel(name: channelName, binaryMessenger: registrar.messenger())
      channel.setMethodCallHandler { [weak self] call, result in
        switch call.method {
        case "startMobileCore":
          let args = call.arguments as? [String: Any]
          let dataDir = (args?["dataDir"] as? String) ?? NSSearchPathForDirectoriesInDomains(.applicationSupportDirectory, .userDomainMask, true).first ?? NSTemporaryDirectory()
          let configJson = (args?["configJson"] as? String) ?? "{}"
          #if canImport(MshareCore)
          var err: NSError?
          let banner = MsharemobileStart(dataDir, configJson, &err)
          if let err = err {
            result(FlutterError(code: "MOBILE_CORE_ERROR", message: err.localizedDescription, details: nil))
          } else {
            result(banner)
          }
          #else
          result(
            FlutterError(
              code: "MOBILE_CORE_MISSING",
              message: "尚未链接 MshareCore.xcframework，请在 macOS 上按 mobile/README.md 构建并链接框架",
              details: nil
            )
          )
          #endif
        case "stopMobileCore":
          #if canImport(MshareCore)
          var err: NSError?
          let ok = MsharemobileStop(&err)
          result(ok && err == nil)
          #else
          result(false)
          #endif
        case "saveSecurityBookmark":
          guard let args = call.arguments as? [String: Any],
                let path = args["path"] as? String else {
            result(FlutterError(code: "INVALID_ARG", message: "缺少 path 参数", details: nil))
            return
          }
          let url = URL(fileURLWithPath: path)
          let granted = url.startAccessingSecurityScopedResource()
          defer {
            if granted { url.stopAccessingSecurityScopedResource() }
          }
          do {
            let data = try url.bookmarkData(options: [], includingResourceValuesForKeys: nil, relativeTo: nil)
            result(data.base64EncodedString())
          } catch {
            result(FlutterError(code: "BOOKMARK_ERROR", message: error.localizedDescription, details: nil))
          }
        case "resolveSecurityBookmark":
          guard let args = call.arguments as? [String: Any],
                let b64 = args["bookmark"] as? String,
                let data = Data(base64Encoded: b64) else {
            result(FlutterError(code: "INVALID_ARG", message: "缺少有效的 bookmark 数据", details: nil))
            return
          }
          var isStale = false
          do {
            let url = try URL(resolvingBookmarkData: data, options: [], relativeTo: nil, bookmarkDataIsStale: &isStale)
            let granted = url.startAccessingSecurityScopedResource()
            if granted {
              self?.activeScopedURLs.append(url)
            }
            let exists = FileManager.default.fileExists(atPath: url.path)
            result(["path": url.path, "stale": isStale || !exists])
          } catch {
            result(FlutterError(code: "BOOKMARK_INVALID", message: "文件授权书签已失效，请重新选择文件", details: nil))
          }
        default:
          result(FlutterMethodNotImplemented)
        }
      }
    }
  }
}
