#!/usr/bin/env node
"use strict";

const { execFileSync, spawnSync } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const pkg = require("../package.json");

const DEFAULT_RELEASE_BASE = `https://github.com/dnoe/zughook-link/releases/download/v${pkg.version}`;
const DEFAULT_MAX_DOWNLOAD_BYTES = 64 * 1024 * 1024;
const DEFAULT_DOWNLOAD_TIMEOUT_MS = 30 * 1000;
const LOOPBACK_HOSTS = new Set(["127.0.0.1", "localhost", "::1", "[::1]"]);

function resolveTarget(platform = process.platform, arch = process.arch, version = pkg.version) {
  const osMap = {
    darwin: "darwin",
    linux: "linux",
    win32: "windows",
  };
  const archMap = {
    x64: "amd64",
    arm64: "arm64",
  };

  const goos = osMap[platform];
  const goarch = archMap[arch];
  if (!goos || !goarch) {
    throw new Error(`Unsupported platform ${platform}/${arch}; build from source with go install github.com/dnoe/zughook-link/cmd/zughook-link@latest`);
  }

  const ext = goos === "windows" ? "zip" : "tar.gz";
  const binName = goos === "windows" ? "zughook-link.exe" : "zughook-link";
  const assetName = `zughook-link_${version}_${goos}_${goarch}.${ext}`;
  return { goos, goarch, ext, binName, assetName };
}

function parseChecksums(text) {
  const out = new Map();
  for (const rawLine of String(text).split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line) continue;
    const match = line.match(/^([a-fA-F0-9]{64})\s+\*?(.+)$/);
    if (match) {
      out.set(match[2].trim(), match[1].toLowerCase());
    }
  }
  return out;
}

function verifySha256(buf, expectedHex) {
  const actual = crypto.createHash("sha256").update(buf).digest("hex").toLowerCase();
  const expected = String(expectedHex || "").trim().toLowerCase();
  if (!/^[0-9a-f]{64}$/.test(expected)) {
    return { ok: false, actual, expected };
  }
  const ok = crypto.timingSafeEqual(Buffer.from(actual, "hex"), Buffer.from(expected, "hex"));
  return { ok, actual, expected };
}

function assertAllowedUrl(rawUrl) {
  let parsed;
  try {
    parsed = new URL(rawUrl);
  } catch {
    throw new Error(`Invalid release URL: ${rawUrl}`);
  }
  if (parsed.protocol === "https:") {
    return parsed;
  }
  if (parsed.protocol === "http:" && LOOPBACK_HOSTS.has(parsed.hostname.toLowerCase())) {
    return parsed;
  }
  throw new Error(`Refusing insecure release URL protocol ${parsed.protocol} for host ${parsed.hostname}; https: is required`);
}

function defaultCacheDir(version = pkg.version) {
  if (process.env.ZUGHOOK_LINK_CACHE_DIR) {
    return path.join(process.env.ZUGHOOK_LINK_CACHE_DIR, `v${version}`);
  }
  const xdg = process.env.XDG_CACHE_HOME || path.join(os.homedir(), ".cache");
  return path.join(xdg, "zughook-link", `v${version}`);
}

async function downloadBuffer(url, fetchImpl = fetch, opts = {}) {
  const maxBytes = typeof opts.maxBytes === "number" && opts.maxBytes > 0 ? opts.maxBytes : DEFAULT_MAX_DOWNLOAD_BYTES;
  const timeoutMs = typeof opts.timeoutMs === "number" && opts.timeoutMs > 0 ? opts.timeoutMs : DEFAULT_DOWNLOAD_TIMEOUT_MS;
  const maxRedirects = typeof opts.maxRedirects === "number" && opts.maxRedirects >= 0 ? opts.maxRedirects : 5;

  let currentUrl = url;
  for (let hop = 0; hop <= maxRedirects; hop++) {
    assertAllowedUrl(currentUrl);
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(new Error(`Download timed out after ${timeoutMs}ms: ${currentUrl}`)), timeoutMs);
    let res;
    try {
      res = await fetchImpl(currentUrl, { redirect: "manual", signal: controller.signal });
    } catch (err) {
      clearTimeout(timer);
      if (err && err.name === "AbortError") {
        throw new Error(`Download timed out after ${timeoutMs}ms: ${currentUrl}`);
      }
      throw err;
    }

    if (res.status >= 300 && res.status < 400) {
      clearTimeout(timer);
      const location = res.headers && typeof res.headers.get === "function" ? res.headers.get("location") : null;
      if (!location) {
        throw new Error(`Redirect HTTP ${res.status} without Location header from ${currentUrl}`);
      }
      if (hop === maxRedirects) {
        throw new Error(`Too many redirects fetching ${url}`);
      }
      currentUrl = new URL(location, currentUrl).toString();
      if (res.body && typeof res.body.cancel === "function") {
        await res.body.cancel().catch(() => {});
      }
      continue;
    }

    if (!res.ok) {
      clearTimeout(timer);
      throw new Error(`Failed downloading ${currentUrl}: HTTP ${res.status}`);
    }

    const lenHdr = res.headers && typeof res.headers.get === "function" ? res.headers.get("content-length") : null;
    if (lenHdr && /^\d+$/.test(lenHdr.trim()) && Number(lenHdr.trim()) > maxBytes) {
      clearTimeout(timer);
      if (res.body && typeof res.body.cancel === "function") {
        await res.body.cancel().catch(() => {});
      }
      throw new Error(`Download exceeds ${maxBytes} byte limit: ${currentUrl}`);
    }

    try {
      if (res.body && typeof res.body.getReader === "function") {
        const reader = res.body.getReader();
        const chunks = [];
        let total = 0;
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          const chunk = Buffer.from(value);
          total += chunk.length;
          if (total > maxBytes) {
            await reader.cancel().catch(() => {});
            throw new Error(`Download exceeds ${maxBytes} byte limit: ${currentUrl}`);
          }
          chunks.push(chunk);
        }
        return Buffer.concat(chunks, total);
      }
      const buf = Buffer.from(await res.arrayBuffer());
      if (buf.length > maxBytes) {
        throw new Error(`Download exceeds ${maxBytes} byte limit: ${currentUrl}`);
      }
      return buf;
    } finally {
      clearTimeout(timer);
    }
  }
  throw new Error(`Too many redirects fetching ${url}`);
}

function extractArchive(archivePath, destDir, ext) {
  if (ext === "tar.gz") {
    // Use portable -o (no-same-owner) instead of GNU-only --no-same-permissions so BusyBox tar on Alpine works.
    execFileSync("tar", ["-o", "-xzf", archivePath, "-C", destDir], { stdio: "pipe" });
    return;
  }
  if (ext === "zip") {
    if (process.platform === "win32") {
      execFileSync("powershell", [
        "-NoProfile",
        "-NonInteractive",
        "-Command",
        `Expand-Archive -Path '${archivePath.replace(/'/g, "''")}' -DestinationPath '${destDir.replace(/'/g, "''")}' -Force`,
      ], { stdio: "pipe" });
      return;
    }
    execFileSync("unzip", ["-o", archivePath, "-d", destDir], { stdio: "pipe" });
    return;
  }
  throw new Error(`Unsupported archive extension: ${ext}`);
}

function installExtractedBinary(extractedBin, binPath, platform = process.platform, fsImpl = fs) {
  let st;
  try {
    st = fsImpl.lstatSync(extractedBin);
  } catch (err) {
    if (err && err.code === "ENOENT") {
      throw new Error(`Expected binary ${path.basename(binPath)} not found after extraction`);
    }
    throw err;
  }
  if (st.isSymbolicLink() || !st.isFile()) {
    throw new Error(`Refusing non-regular binary or symlink at ${extractedBin}`);
  }
  if (platform !== "win32") {
    fsImpl.chmodSync(extractedBin, 0o755);
  }
  try {
    fsImpl.renameSync(extractedBin, binPath);
  } catch (err) {
    if (
      err &&
      (err.code === "EPERM" || err.code === "EBUSY" || err.code === "EEXIST") &&
      fsImpl.existsSync(binPath) &&
      fsImpl.lstatSync(binPath).isFile()
    ) {
      try {
        fsImpl.unlinkSync(extractedBin);
      } catch {}
      return binPath;
    }
    throw err;
  }
  return binPath;
}

async function ensureBinary(opts = {}) {
  const version = opts.version || pkg.version;
  const platform = opts.platform || process.platform;
  const target = resolveTarget(platform, opts.arch || process.arch, version);
  const cacheDir = opts.cacheDir || defaultCacheDir(version);
  const binPath = path.join(cacheDir, target.binName);

  if (!opts.force && fs.existsSync(binPath)) {
    const st = fs.lstatSync(binPath);
    if (st.isSymbolicLink() || !st.isFile()) {
      throw new Error(`Refusing non-regular cached binary or symlink at ${binPath}`);
    }
    return binPath;
  }

  fs.mkdirSync(cacheDir, { recursive: true });
  const baseUrl = (opts.baseUrl || process.env.ZUGHOOK_LINK_RELEASE_BASE_URL || DEFAULT_RELEASE_BASE).replace(/\/+$/, "");
  assertAllowedUrl(baseUrl);
  const fetchImpl = opts.fetch || fetch;
  const downloadOpts = {
    maxBytes: opts.maxBytes || DEFAULT_MAX_DOWNLOAD_BYTES,
    timeoutMs: opts.timeoutMs || DEFAULT_DOWNLOAD_TIMEOUT_MS,
  };

  const pinnedChecksums = opts.checksums !== undefined ? opts.checksums : pkg.checksums;
  const pinnedHex =
    pinnedChecksums && typeof pinnedChecksums[target.assetName] === "string"
      ? pinnedChecksums[target.assetName]
      : null;

  let expectedHex = pinnedHex;
  let archiveBuf;
  if (expectedHex) {
    archiveBuf = await downloadBuffer(`${baseUrl}/${target.assetName}`, fetchImpl, downloadOpts);
  } else {
    const [checksumsBuf, fetchedArchiveBuf] = await Promise.all([
      downloadBuffer(`${baseUrl}/checksums.txt`, fetchImpl, downloadOpts),
      downloadBuffer(`${baseUrl}/${target.assetName}`, fetchImpl, downloadOpts),
    ]);
    archiveBuf = fetchedArchiveBuf;
    const map = parseChecksums(checksumsBuf.toString("utf8"));
    expectedHex = map.get(target.assetName);
    if (!expectedHex) {
      throw new Error(`checksums.txt does not list ${target.assetName}`);
    }
  }

  const check = verifySha256(archiveBuf, expectedHex);
  if (!check.ok) {
    throw new Error(`SHA-256 verification failed for ${target.assetName}: got ${check.actual}, expected ${check.expected}`);
  }

  const tmpDir = fs.mkdtempSync(path.join(cacheDir, ".tmp-"));
  const archivePath = path.join(tmpDir, target.assetName);
  fs.writeFileSync(archivePath, archiveBuf);
  try {
    extractArchive(archivePath, tmpDir, target.ext);
    const extractedBin = path.join(tmpDir, target.binName);
    installExtractedBinary(extractedBin, binPath, platform, fs);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
  return binPath;
}

async function runCLI(argv = process.argv.slice(2), opts = {}) {
  const binPath = await ensureBinary(opts);
  const res = spawnSync(binPath, argv, { stdio: "inherit" });
  if (res.error) {
    throw res.error;
  }
  return typeof res.status === "number" ? res.status : 1;
}

if (require.main === module) {
  runCLI()
    .then((code) => process.exit(code))
    .catch((err) => {
      console.error(`zughook-link wrapper error: ${err.message}`);
      process.exit(1);
    });
}

module.exports = {
  DEFAULT_RELEASE_BASE,
  assertAllowedUrl,
  downloadBuffer,
  resolveTarget,
  parseChecksums,
  verifySha256,
  installExtractedBinary,
  ensureBinary,
  runCLI,
};
