# 移动端 `gomobile` 绑定说明

由于 iOS 禁止应用拉起外部子进程，Android 与 iOS 端均通过 `gomobile` 将同一套 Go 核心与本地控制面服务（`internal/localrpc`）嵌入应用进程内。

导出接口（包名 `msharemobile`）：

- `Start(dataDir string, configJSON string) (string, error)`：启动核心并监听 `127.0.0.1:0`，返回单行握手 JSON `{"port":...,"token":...,"version":...,"pid":...}`。
- `Stop() error`：优雅关闭本地控制面与核心连接。
- `IsRunning() bool`：查询当前运行状态。

## 构建 Android `.aar`

需预先安装 Android SDK 与 NDK，并配置 `ANDROID_HOME`、`ANDROID_NDK_HOME`：

```bash
gomobile init
gomobile bind -target=android/arm64,android/amd64 -androidapi 24 -ldflags=-checklinkname=0 -o gui/android/app/libs/msharecore.aar ./mobile
```

在 `gui/android/app/build.gradle.kts`（或 `.gradle`）中确保包含 `implementation(files("libs/msharecore.aar"))` 后，`MainActivity.kt` 会通过反射自动调用 `msharemobile.Msharemobile.start/stop`。

## 构建 iOS `.xcframework`（需 macOS + Xcode，或由 GitHub Actions 自动构建）

```bash
gomobile init
gomobile bind -target=ios -iosversion 15.0 -ldflags=-checklinkname=0 -o gui/ios/Frameworks/MshareCore.xcframework ./mobile
```

创建 `gui/ios/Flutter/MshareCore.xcconfig`（`Debug.xcconfig` / `Release.xcconfig` 已通过 `#include?` 自动可选加载，无需手改 Xcode 工程文件）：

```text
FRAMEWORK_SEARCH_PATHS[sdk=iphoneos*] = $(inherited) "$(PROJECT_DIR)/Frameworks/MshareCore.xcframework/ios-arm64"
FRAMEWORK_SEARCH_PATHS[sdk=iphonesimulator*] = $(inherited) "$(PROJECT_DIR)/Frameworks/MshareCore.xcframework/ios-arm64_x86_64-simulator"
OTHER_LDFLAGS = $(inherited) -framework MshareCore -framework Security -framework SystemConfiguration -framework CFNetwork -lresolv
```

在无 Apple 开发者账号时，GitHub Actions（`.github/workflows/release.yml`）会自动构建内嵌 `MshareCore.xcframework` 的 `multi-share-ios-unsigned.ipa`（可使用 AltStore / Sideloadly / SideStore 等侧载工具安装）与 ad-hoc 签名的 macOS Universal `.dmg`（首次运行若遇 Gatekeeper 提示，可执行 `xattr -cr /Applications/multi-share.app` 后打开）。
