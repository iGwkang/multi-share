#!/usr/bin/env node
// 生成 Cloudflare Workers 服务端管理后台口令的 PBKDF2-SHA256 PHC 哈希（镜像 mshare-server hash-password）。

import crypto from "node:crypto";
import readline from "node:readline/promises";
import { stdin as input, stdout as output } from "node:process";

const ITERATIONS = 100_000;
const SALT_LEN = 16;
const KEY_LEN = 32;

function toBase64Url(buf) {
  return buf.toString("base64").replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

function hashPassword(password) {
  const salt = crypto.randomBytes(SALT_LEN);
  const dk = crypto.pbkdf2Sync(Buffer.from(password, "utf8"), salt, ITERATIONS, KEY_LEN, "sha256");
  return `$pbkdf2-sha256$i=${ITERATIONS}$${toBase64Url(salt)}$${toBase64Url(dk)}`;
}

async function main() {
  const args = process.argv.slice(2);
  let pwd = "";
  const idx = args.indexOf("--password");
  if (idx >= 0 && args[idx + 1]) {
    pwd = args[idx + 1];
  } else {
    const rl = readline.createInterface({ input, output });
    try {
      pwd = (await rl.question("请输入管理员口令：")).trim();
    } finally {
      rl.close();
    }
  }
  if (!pwd) {
    console.error("错误：口令不能为空");
    process.exit(1);
  }
  const phc = hashPassword(pwd);
  console.log(phc);
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
