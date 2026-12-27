// Workers 顶层路由（静态资源 / SPA 落地页与 /api/v1/* DO 转发），无 cloudflare:workers 依赖以便单测直调。

import { isAdminEnabled, loadConfig } from "./config";
import type { Env } from "./env";

async function serveAsset(
  assets: Fetcher,
  baseURL: string,
  assetPath: string,
  headersOverride?: Record<string, string>,
): Promise<Response> {
  const target = new URL(assetPath, baseURL);
  const res = await assets.fetch(new Request(target.toString(), { method: "GET" }));
  if (!res.ok) {
    return new Response("Not Found", { status: 404 });
  }
  if (!headersOverride) {
    return res;
  }
  const headers = new Headers(res.headers);
  for (const [k, v] of Object.entries(headersOverride)) {
    headers.set(k, v);
  }
  return new Response(res.body, { status: res.status, headers });
}

export async function routeWorkerFetch(request: Request, env: Partial<Env>): Promise<Response> {
  const url = new URL(request.url);
  const pathname = url.pathname;

  // 所有控制面、公共 REST、中转与管理后台 API 统一交由全局 SQLite Durable Object 处理
  if (pathname.startsWith("/api/v1/")) {
    if (!env.MSHARE_HUB) {
      return new Response("Missing MSHARE_HUB binding", { status: 500 });
    }
    const hubName = env.MSHARE_HUB_NAME?.trim() || "global";
    const id = env.MSHARE_HUB.idFromName(hubName);
    const stub = env.MSHARE_HUB.get(id);
    return stub.fetch(request);
  }

  const method = request.method.toUpperCase();
  if (method !== "GET" && method !== "HEAD") {
    return new Response("Not Found", { status: 404 });
  }

  if (!env.ASSETS) {
    return new Response("Not Found", { status: 404 });
  }

  // 静态资源：/static/* -> web/static/*
  if (pathname.startsWith("/static/")) {
    const stripped = pathname.slice("/static".length);
    if (!stripped || stripped === "/" || stripped.includes("..")) {
      return new Response("Not Found", { status: 404 });
    }
    return serveAsset(env.ASSETS, request.url, stripped);
  }

  // Service Worker（流式解密下载支持）
  if (pathname === "/sw.js") {
    return serveAsset(env.ASSETS, request.url, "/sw.js", {
      "Content-Type": "application/javascript; charset=utf-8",
      "Service-Worker-Allowed": "/",
      "Cache-Control": "no-store",
    });
  }

  if (pathname === "/favicon.ico") {
    return serveAsset(env.ASSETS, request.url, "/favicon.ico", {
      "Content-Type": "image/x-icon",
      "Cache-Control": "public, max-age=86400",
    });
  }

  // SPA 落地页入口：/、/s/{token}、/u/{public_profile_token}
  if (pathname === "/" || /^\/s\/[^/]+$/.test(pathname) || /^\/u\/[^/]+$/.test(pathname)) {
    return serveAsset(env.ASSETS, request.url, "/index.html", {
      "Content-Type": "text/html; charset=utf-8",
      "Cache-Control": "no-store",
    });
  }

  // 可选管理后台入口：仅启用时返回 admin.html，未启用返回 404
  if (pathname === "/admin" || pathname === "/admin/") {
    const cfg = loadConfig(env);
    if (!isAdminEnabled(cfg)) {
      return new Response("Not Found", { status: 404 });
    }
    return serveAsset(env.ASSETS, request.url, "/admin.html", {
      "Content-Type": "text/html; charset=utf-8",
      "Cache-Control": "no-store",
    });
  }

  return new Response("Not Found", { status: 404 });
}
