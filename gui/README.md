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
