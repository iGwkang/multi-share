#!/usr/bin/env node
// Go 服务端 ↔ Cloudflare Workers 服务端自动一致性校验脚本。
// 校验维度：
// 1. 服务端版本号（internal/server/server.go <-> workers-server/src/version.ts）
// 2. 全部错误码、HTTP 状态码与标准简体中文文案（pkg/protocol/errors.go <-> workers-server/src/protocol/errors.ts）
// 3. 全部控制面 WebSocket 消息类型（pkg/protocol/types.go <-> workers-server/src/protocol/types.ts）
// 4. 全部核心 SQLite 表名（internal/storage/serverdb/schema.go <-> workers-server/src/storage/schema.ts）
// 5. 全部 HTTP 路由挂载覆盖（internal/server/api/api.go + admin/admin.go <-> workers-server/src/do/* + src/router.ts）

import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..", "..");

function read(relPath) {
  return fs.readFileSync(path.join(repoRoot, relPath), "utf8");
}

const HTTP_STATUS_MAP = {
  "http.StatusOK": 200,
  "http.StatusBadRequest": 400,
  "http.StatusUnauthorized": 401,
  "http.StatusForbidden": 403,
  "http.StatusNotFound": 404,
  "http.StatusConflict": 409,
  "http.StatusGone": 410,
  "http.StatusRequestEntityTooLarge": 413,
  "http.StatusTooManyRequests": 429,
  "http.StatusInternalServerError": 500,
  "http.StatusServiceUnavailable": 503,
  "http.StatusInsufficientStorage": 507,
};

const failures = [];

function fail(msg) {
  failures.push(msg);
}

// 1. 版本号一致性
{
  const goSrc = read("internal/server/server.go");
  const tsSrc = read("workers-server/src/version.ts");
  const goVer = /const\s+Version\s*=\s*"([^"]+)"/.exec(goSrc)?.[1];
  const tsVer = /export\s+const\s+SERVER_VERSION\s*=\s*"([^"]+)"/.exec(tsSrc)?.[1];
  if (!goVer || !tsVer || goVer !== tsVer) {
    fail(`服务端版本号不一致: Go=${goVer ?? "<missing>"} vs Workers=${tsVer ?? "<missing>"}`);
  }
}

// 2. 错误码、HTTP 状态码与默认中文文案一致性
{
  const goErr = read("pkg/protocol/errors.go");
  const tsErr = read("workers-server/src/protocol/errors.ts");

  const goConstMap = new Map();
  for (const m of goErr.matchAll(/^\s*(Err\w+)\s*=\s*"(ERR_[^"]+)"/gm)) {
    goConstMap.set(m[1], m[2]);
  }
  const goCatalog = new Map();
  for (const m of goErr.matchAll(/^\s*(Err\w+)\s*:\s*\{(http\.Status\w+)\s*,\s*"([^"]+)"\}/gm)) {
    const code = goConstMap.get(m[1]);
    const status = HTTP_STATUS_MAP[m[2]];
    if (!code) {
      fail(`Go errorCatalog 引用了未知常量: ${m[1]}`);
      continue;
    }
    if (!status) {
      fail(`check-parity.mjs 未映射 HTTP 状态常量: ${m[2]}`);
      continue;
    }
    goCatalog.set(code, { status, message: m[3] });
  }

  const tsConstMap = new Map();
  for (const m of tsErr.matchAll(/^export\s+const\s+(Err\w+)\s*=\s*"(ERR_[^"]+)";/gm)) {
    tsConstMap.set(m[1], m[2]);
  }
  const tsCatalog = new Map();
  for (const m of tsErr.matchAll(/^\s*\[(Err\w+)\]\s*:\s*\{\s*status:\s*(\d+)\s*,\s*message:\s*"([^"]+)"\s*\}/gm)) {
    const code = tsConstMap.get(m[1]);
    if (!code) {
      fail(`Workers ERROR_CATALOG 引用了未知常量: ${m[1]}`);
      continue;
    }
    tsCatalog.set(code, { status: Number(m[2]), message: m[3] });
  }

  for (const [code, meta] of goCatalog.entries()) {
    const tsMeta = tsCatalog.get(code);
    if (!tsMeta) {
      fail(`Workers 缺少错误码: ${code}`);
    } else if (tsMeta.status !== meta.status || tsMeta.message !== meta.message) {
      fail(
        `错误码 ${code} 定义不一致: Go=(${meta.status}, "${meta.message}") vs Workers=(${tsMeta.status}, "${tsMeta.message}")`,
      );
    }
  }
  for (const code of tsCatalog.keys()) {
    if (!goCatalog.has(code)) {
      fail(`Workers 多出未在 Go 定义的错误码: ${code}`);
    }
  }
}

// 3. 控制面消息类型一致性
{
  const goTypes = read("pkg/protocol/types.go");
  const tsTypes = read("workers-server/src/protocol/types.ts");

  const goMsgs = new Map();
  for (const m of goTypes.matchAll(/^\s*(Msg\w+)\s*=\s*"([^"]+)"/gm)) {
    goMsgs.set(m[1], m[2]);
  }
  const tsMsgs = new Map();
  for (const m of tsTypes.matchAll(/^export\s+const\s+(Msg\w+)\s*=\s*"([^"]+)";/gm)) {
    tsMsgs.set(m[1], m[2]);
  }

  for (const [name, val] of goMsgs.entries()) {
    if (tsMsgs.get(name) !== val) {
      fail(`消息类型常量不一致: ${name} (Go="${val}", Workers="${tsMsgs.get(name) ?? "<missing>"}")`);
    }
  }
  for (const [name, val] of tsMsgs.entries()) {
    if (!goMsgs.has(name)) {
      fail(`Workers 多出未在 Go 定义的消息类型常量: ${name}="${val}"`);
    }
  }
}

// 4. 核心 SQLite 表名一致性
{
  const goSchema = read("internal/storage/serverdb/schema.go");
  const tsSchema = read("workers-server/src/storage/schema.ts");

  const goTables = [...goSchema.matchAll(/CREATE TABLE IF NOT EXISTS\s+(\w+)/g)].map((m) => m[1]);
  const tsCoreTables = [...tsSchema.matchAll(/CREATE TABLE IF NOT EXISTS\s+([a-z][a-z0-9_]*)/g)]
    .map((m) => m[1])
    .filter((t) => !t.startsWith("_cf_"));

  for (const t of goTables) {
    if (!tsCoreTables.includes(t)) {
      fail(`Workers SQLite Schema 缺少核心表: ${t}`);
    }
  }
  for (const t of tsCoreTables) {
    if (!goTables.includes(t)) {
      fail(`Workers SQLite Schema 多出非 _cf_ 前缀核心表: ${t}`);
    }
  }
}

// 5. HTTP 路由覆盖检查
{
  const goAPI = read("internal/server/api/api.go");
  const goAdmin = read("internal/server/admin/admin.go");
  const workersHub = read("workers-server/src/do/hub.ts");
  const workersAdmin = read("workers-server/src/do/api_admin.ts");
  const workersRouter = read("workers-server/src/router.ts");
  const combinedWorkers = `${workersHub}\n${workersAdmin}\n${workersRouter}`;

  const goRoutes = [];
  for (const src of [goAPI, goAdmin]) {
    for (const m of src.matchAll(/mux\.Handle(?:Func)?\("([A-Z]+)\s+([^"]+)"/g)) {
      goRoutes.push({ method: m[1], route: m[2] });
    }
  }

  // 将 Go ServeMux 路径模板映射到 Workers 匹配校验模式
  const routeChecks = new Map([
    ["GET /api/v1/ws", /pathname\s*===\s*"\/api\/v1\/ws"/],
    ["GET /api/v1/relay/{session_id}", /\\\/api\\\/v1\\\/relay\\\//],
    ["GET /api/v1/public/info", /pathname\s*===\s*"\/api\/v1\/public\/info"/],
    ["GET /api/v1/public/shares/{token}", /handlePublicShareMeta/],
    ["POST /api/v1/public/shares/{token}/verify", /action\s*===\s*"verify"\s*&&\s*method\s*===\s*"POST"/],
    ["GET /api/v1/public/shares/{token}/text", /action\s*===\s*"text"\s*&&\s*method\s*===\s*"GET"/],
    ["GET /api/v1/public/shares/{token}/download", /action\s*===\s*"download"\s*&&\s*method\s*===\s*"GET"/],
    ["POST /api/v1/public/shares/{token}/relay-sessions", /action\s*===\s*"relay-sessions"\s*&&\s*method\s*===\s*"POST"/],
    ["GET /api/v1/public/shares/{token}/signal", /action\s*===\s*"signal"\s*&&\s*method\s*===\s*"GET"/],
    ["GET /api/v1/public/users/{public_profile_token}", /\\\/api\\\/v1\\\/public\\\/users\\\//],
    ["POST /api/v1/admin/login", /pathname\s*===\s*"\/api\/v1\/admin\/login"/],
    ["POST /api/v1/admin/logout", /pathname\s*===\s*"\/api\/v1\/admin\/logout"/],
    ["GET /api/v1/admin/overview", /pathname\s*===\s*"\/api\/v1\/admin\/overview"/],
    ["GET /api/v1/admin/nodes", /pathname\s*===\s*"\/api\/v1\/admin\/nodes"/],
    ["GET /api/v1/admin/domains", /pathname\s*===\s*"\/api\/v1\/admin\/domains"/],
    ["PATCH /api/v1/admin/relay", /pathname\s*===\s*"\/api\/v1\/admin\/relay"/],
    ["PATCH /api/v1/admin/text-cache", /pathname\s*===\s*"\/api\/v1\/admin\/text-cache"/],
    ["GET /static/", /pathname\.startsWith\("\/static\/"\)/],
    ["GET /sw.js", /pathname\s*===\s*"\/sw\.js"/],
    ["GET /favicon.ico", /pathname\s*===\s*"\/favicon\.ico"/],
    ["GET /s/{token}", /\\\/s\\\//],
    ["GET /u/{public_profile_token}", /\\\/u\\\//],
    ["GET /", /pathname\s*===\s*"\/"/],
    ["GET /admin", /pathname\s*===\s*"\/admin"/],
    ["GET /admin/", /pathname\s*===\s*"\/admin\/"/],
  ]);

  for (const { method, route } of goRoutes) {
    const key = `${method} ${route}`;
    const check = routeChecks.get(key);
    if (!check) {
      fail(`Go 服务端新增了未在 Workers 同步校验表登记的路由: ${key}（请同步实现并更新 workers-server/scripts/check-parity.mjs）`);
    } else if (!check.test(combinedWorkers)) {
      fail(`Workers 服务端未覆盖 Go 路由: ${key}`);
    }
  }
}

// 6. 关键配置默认值一致性（idle_ttl_days / tombstone_ttl_days）
{
  const goCfg = read("internal/server/config/config.go");
  const tsCfg = read("workers-server/src/config.ts");
  const wrangler = read("workers-server/wrangler.jsonc");

  const goIdle = /IdleTTLDays:\s*(\d+)/.exec(goCfg)?.[1];
  const tsIdle = /MSHARE_DOMAIN_IDLE_TTL_DAYS,\s*(\d+)/.exec(tsCfg)?.[1];
  const wrIdle = /"MSHARE_DOMAIN_IDLE_TTL_DAYS"\s*:\s*"(\d+)"/.exec(wrangler)?.[1];
  if (!goIdle || goIdle !== tsIdle || goIdle !== wrIdle) {
    fail(`默认 domain.idle_ttl_days 不一致: Go=${goIdle}, Workers config.ts=${tsIdle}, wrangler.jsonc=${wrIdle}`);
  }

  const goTomb = /TombstoneTTLDays:\s*(\d+)/.exec(goCfg)?.[1];
  const tsTomb = /MSHARE_SHARE_TOMBSTONE_TTL_DAYS,\s*(\d+)/.exec(tsCfg)?.[1];
  const wrTomb = /"MSHARE_SHARE_TOMBSTONE_TTL_DAYS"\s*:\s*"(\d+)"/.exec(wrangler)?.[1];
  if (!goTomb || goTomb !== tsTomb || goTomb !== wrTomb) {
    fail(`默认 share.tombstone_ttl_days 不一致: Go=${goTomb}, Workers config.ts=${tsTomb}, wrangler.jsonc=${wrTomb}`);
  }

  // 默认内置公开 STUN 列表三方一致性校验（Go config.go <-> Workers config.ts <-> wrangler.jsonc）
  const goStunBlock = /func\s+DefaultPublicICEServers\(\)[\s\S]*?\n\}/.exec(goCfg)?.[0] ?? "";
  const goStuns = [...goStunBlock.matchAll(/"(stun:[^"]+)"/g)].map((m) => m[1]);
  const tsStunBlock = /const\s+DEFAULT_PUBLIC_ICE_SERVERS\b[\s\S]*?\];/.exec(tsCfg)?.[0] ?? "";
  const tsStuns = [...tsStunBlock.matchAll(/"(stun:[^"]+)"/g)].map((m) => m[1]);
  const wrStunRaw = /"MSHARE_ICE_SERVERS_JSON"\s*:\s*"((?:[^"\\]|\\.)*)"/.exec(wrangler)?.[1];
  let wrStuns = [];
  if (wrStunRaw) {
    try {
      const parsed = JSON.parse(JSON.parse(`"${wrStunRaw}"`));
      if (Array.isArray(parsed)) {
        wrStuns = parsed.flatMap((item) => (Array.isArray(item?.urls) ? item.urls : []));
      }
    } catch {
      fail("wrangler.jsonc 中 MSHARE_ICE_SERVERS_JSON 无法解析为合法 JSON");
    }
  }
  const goStunSig = JSON.stringify(goStuns);
  if (goStuns.length === 0 || goStunSig !== JSON.stringify(tsStuns) || goStunSig !== JSON.stringify(wrStuns)) {
    fail(`默认内置公开 STUN 列表不一致: Go=${goStunSig}, Workers config.ts=${JSON.stringify(tsStuns)}, wrangler.jsonc=${JSON.stringify(wrStuns)}`);
  }
}

if (failures.length > 0) {
  console.error("Go ↔ Cloudflare Workers 服务端一致性校验失败：");
  for (const f of failures) {
    console.error(`  - ${f}`);
  }
  process.exit(1);
}

console.log("Go ↔ Cloudflare Workers 服务端一致性校验通过（版本号、33 项错误码、消息类型、SQLite 核心表、全部 HTTP 路由完全同步）。");
