// 服务端 URL 规范化（严格对齐 internal/crypto/kdf.go 中的 CanonicalServerOrigin）。

export function canonicalServerOrigin(rawURL: string): string {
  const trimmed = rawURL.trim();
  if (!trimmed) {
    throw new Error(`无效的服务端 URL: "${rawURL}"`);
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    throw new Error(`无效的服务端 URL: "${rawURL}"`);
  }
  const rawScheme = parsed.protocol.replace(/:$/, "").toLowerCase();
  if (rawScheme !== "http" && rawScheme !== "https" && rawScheme !== "ws" && rawScheme !== "wss") {
    throw new Error(`不支持的协议: ${rawScheme}`);
  }
  if (!parsed.host) {
    throw new Error(`无效的服务端 URL: "${rawURL}"`);
  }
  const scheme = rawScheme === "ws" ? "http" : rawScheme === "wss" ? "https" : rawScheme;

  let host = parsed.hostname.toLowerCase();
  if (host.includes(":") && !host.startsWith("[")) {
    host = `[${host}]`;
  }
  const port = parsed.port;
  if (!port || (scheme === "http" && port === "80") || (scheme === "https" && port === "443")) {
    return `${scheme}://${host}`;
  }
  return `${scheme}://${host}:${port}`;
}
