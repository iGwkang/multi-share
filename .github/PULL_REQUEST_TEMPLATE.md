## 变更摘要

<!-- 简要说明本次 PR 解决的问题或新增的能力 -->

## 变更类型

- [ ] 新功能（`feat`）
- [ ] 问题修复（`fix`）
- [ ] 文档更新（`docs`）
- [ ] 构建 / CI / 部署（`ci` / `build` / `chore`）
- [ ] 重构 / 性能优化（`refactor` / `perf`）
- [ ] 安全相关（`security`）

## 影响组件

- [ ] `mshare-server` / `internal/server`
- [ ] `workers-server`（Cloudflare Workers 服务端）
- [ ] `mshare` CLI / TUI
- [ ] `mshare-core` / `mobile` / `internal/core`
- [ ] `gui`（Flutter）
- [ ] `web`（SPA / `/admin`）
- [ ] `pkg/protocol` / `internal/crypto`
- [ ] `deploy` / `docs`

## 校验清单

- [ ] 已运行 `go vet ./...` 与 `go test -count=1 ./...`（如改动 Go 代码）
- [ ] 如改动 Go 服务端或协议，已同步更新 `workers-server/` 并通过 `cd workers-server && npm test && npm run deploy:dry-run`
- [ ] 已运行 `node --test web/crypto_vectors.test.mjs`（如改动 Web 或加解密逻辑）
- [ ] 已运行 `cd gui && flutter analyze && flutter test`（如改动 Flutter 或 Dart 加解密逻辑）
- [ ] 若变更协议、错误码或加密格式，已同步更新 `docs/protocol.md` / `docs/security-and-ux.md` 及三端互通向量
- [ ] 所有新增/修改的中文文件保持 UTF-8 无 BOM，且未提交密码、密钥、数据库或构建产物

## 关联 Issue（可选）

<!-- 例如：Closes #12 -->
