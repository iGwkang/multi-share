# 贡献指南

感谢参与 `multi-share` 的开发与维护。请在提交代码或文档前阅读以下约定。

## 开发环境要求

- **Go**：`1.26+`（纯 Go，默认 `CGO_ENABLED=0`）
- **Node.js**：`22+`（用于浏览器 JS/WASM 密码学向量互通测试）
- **Flutter / Dart**：Flutter stable（当前 `gui/pubspec.yaml` 要求 Dart `^3.13.1`）
- **可选**：Docker（校验 `deploy/Dockerfile`）、Android SDK/NDK 或 macOS/Xcode（`gomobile bind` 移动端绑定）

## 提交前本地校验

按改动范围运行对应校验命令，并尽量保持与 `.github/workflows/ci.yml` 一致：

```bash
# Go 静态检查、全量测试与无 CGO 构建
go vet ./...
go test -count=1 ./...
CGO_ENABLED=0 go build -o ./bin/mshare-server ./cmd/mshare-server
CGO_ENABLED=0 go build -o ./bin/mshare ./cmd/mshare
CGO_ENABLED=0 go build -o ./bin/mshare-core ./cmd/mshare-core

# Web 密码学互通测试
node --test web/crypto_vectors.test.mjs

# Cloudflare Workers 服务端类型检查、双端一致性校验、测试与打包干跑
cd workers-server && npm test && npm run deploy:dry-run && cd ..

# Flutter 静态分析与测试
cd gui && flutter analyze && flutter test
```

## 重要工程约定

1. **协议与密码学三端互通**：改动 `pkg/protocol/`、`internal/crypto/`、`gui/lib/crypto/`、`web/static/crypto.js` 或错误码时，必须同步更新 `pkg/protocol/testdata/crypto_vectors.json`、相关规范文档（`docs/protocol.md`、`docs/security-and-ux.md`），并确保 Go ↔ Dart ↔ 浏览器 JS/WASM 三端测试全部通过。
2. **Go 服务端与 Cloudflare Workers 服务端双端同步**：改动 `internal/server/`、`internal/storage/serverdb/`、`pkg/protocol/` 或服务端配置/路由/错误码时，必须同步更新 `workers-server/` 对应模块，并确保 `cd workers-server && npm test && npm run deploy:dry-run` 通过（映射关系详见根目录 `AGENTS.md`）。
3. **安全默认值**：服务端默认保持 `relay.enabled: false`、`trust_proxy_headers: false`、`admin.enabled: false`；严禁在日志、Issue 或测试夹具中写入真实口令、私钥、令牌或 `#k=...` 端到端密钥片段。
4. **编码与行尾规范**：所有文本、文档、配置与脚本使用 **UTF-8 无 BOM**，行尾规则由 `.gitattributes` 统一管理（代码/文档/YAML 使用 LF，Windows 脚本使用 CRLF）。
5. **文档同步**：新增或变更 CLI 参数、配置项、环境变量、部署步骤或数据库结构时，同步更新 `README.md`、`deploy/config.example.yaml`、`workers-server/wrangler.jsonc` 及 `docs/` 下对应文档。
6. **避免提交生成产物**：请勿提交 `bin/`、`data/`、`*.db`、`config.yaml`、`.wrangler/`、`.dev.vars`、`msharecore.aar`、`MshareCore.xcframework` 或本地 `mshare-core` 二进制。

## 分支与提交规范

- 默认分支为 `main`，建议通过特性分支 + Pull Request 合入。
- 推荐使用 Conventional Commits 提交消息，例如：
  - `feat(server): 支持管理后台中转限速热更新`
  - `fix(cli): 修复空密码域加入提示文案`
  - `docs(deploy): 补充 Caddy 反代示例`
  - `ci: 增加并发取消配置`
