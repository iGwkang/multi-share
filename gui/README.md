# multi-share GUI（Flutter 5 端统一客户端）

`gui/` 目录为 `multi-share` 的跨平台图形客户端，覆盖 Windows、macOS、Linux、Android 与 iOS。

## 进程架构说明

- **桌面端（Windows / macOS / Linux）**：Flutter 应用启动时拉起受管本地子进程 `mshare-core`（监听 `127.0.0.1:0`），通过 `internal/localrpc` 与单行握手 JSON（含随机 Bearer Token）通信，支持系统托盘保活。
- **移动端（Android / iOS）**：通过 `gomobile` 将同一套 Go 核心编译为原生库嵌入应用进程内；构建方式见 [../mobile/README.md](../mobile/README.md)。

## 目录概览

- `lib/crypto/`：Dart 侧 `EnvelopeV1`（AES-256-GCM / Argon2id）互通实现
- `lib/models/`：本地状态与协议数据模型
- `lib/screens/`：域管理、我的分享、传输任务、局域网直连、设置等页面
- `lib/services/`：核心进程桥接（`core_bridge.dart`）、本地 API 客户端与平台系统集成
- `lib/state/`：全局应用状态管理
- `lib/widgets/`：发布弹窗与链接预览等复用组件
- `test/`：三端密码学互通向量测试与策略组件测试

## 本地校验与运行

```bash
# 获取依赖并运行静态分析与测试
flutter pub get
flutter analyze
flutter test
```

### 桌面端联调（需先构建 `mshare-core`）

```bash
# 在仓库根目录构建核心子进程
CGO_ENABLED=0 go build -o ./gui/mshare-core ./cmd/mshare-core        # macOS / Linux
CGO_ENABLED=0 go build -o ./gui/mshare-core.exe ./cmd/mshare-core    # Windows

# 进入 gui/ 运行应用
cd gui
flutter run -d windows   # 或 macos / linux
```

### 移动端构建前置

Android 需先生成 `gui/android/app/libs/msharecore.aar`，iOS 需先生成 `gui/ios/Frameworks/MshareCore.xcframework`（均已加入 `.gitignore`，不会提交至仓库）。详细步骤见 [../mobile/README.md](../mobile/README.md)。

## 静态链接策略

| 平台 / 产物 | 当前策略 | 说明 |
| :--- | :--- | :--- |
| Go（`mshare-server` / `mshare` / `mshare-core`） | `CGO_ENABLED=0` 全静态链接 | Linux/Windows/macOS 均无 glibc、libstdc++ 或 VC++ 运行时依赖（Linux 为静态 ELF） |
| Windows GUI（`multi_share_gui.exe` 与 C++ 插件） | MSVC `/MT`（Debug 为 `/MTd`） | 在 `windows/CMakeLists.txt` 的 `project()` 前设置 `CMAKE_POLICY_DEFAULT_CMP0091=NEW` 与 `CMAKE_MSVC_RUNTIME_LIBRARY`；无 `VCRUNTIME140.dll` / `MSVCP140.dll` 依赖（`flutter_windows.dll` 为引擎自带预编译 DLL，亦不依赖外部 VC++ 运行库） |
| Linux GUI（`multi_share_gui` 与 C++ 插件） | `-static-libgcc -static-libstdc++` | 已静态链接 libgcc/libstdc++ 并隐藏符号；`libflutter_linux_gtk.so`、`libapp.so` 与 GTK3/GLib/EGL 等图形栈必须动态链接，无法对 GUI 启用全量 `-static` |
| Android（`cnativeapi` / `msharecore.aar`） | `c++_static` | `cnativeapi` 已静态链接 NDK `libc++`，无 `libc++_shared.so` 依赖 |
