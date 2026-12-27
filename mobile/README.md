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

## 构建 iOS `.xcframework`（需 macOS + Xcode）

```bash
gomobile init
gomobile bind -target=ios -ldflags=-checklinkname=0 -o gui/ios/Frameworks/MshareCore.xcframework ./mobile
```

在 Xcode Runner Target 的 **Frameworks, Libraries, and Embedded Content** 中拖入 `MshareCore.xcframework`（设置为 Do Not Embed 或按静态框架链接）。
