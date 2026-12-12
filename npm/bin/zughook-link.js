#!/usr/bin/env node
"use strict";

const { execFileSync, spawnSync } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const pkg = require("../package.json");

const DEFAULT_RELEASE_BASE = `https://github.com/dnoe/zughook-link/releases/download/v${pkg.version}`;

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
  if (!expected || actual.length !== expected.length) {
    return { ok: false, actual, expected };
  }
  const ok = crypto.timingSafeEqual(Buffer.from(actual, "hex"), Buffer.from(expected, "hex"));
  return { ok, actual, expected };
}

function defaultCacheDir(version = pkg.version) {
  if (process.env.ZUGHOOK_LINK_CACHE_DIR) {
    return path.join(process.env.ZUGHOOK_LINK_CACHE_DIR, `v${version}`);
  }
  const xdg = process.env.XDG_CACHE_HOME || path.join(os.homedir(), ".cache");
  return path.join(xdg, "zughook-link", `v${version}`);
}

async function downloadBuffer(url, fetchImpl = fetch) {
  const res = await fetchImpl(url, { redirect: "follow" });
  if (!res.ok) {
    throw new Error(`Failed downloading ${url}: HTTP ${res.status}`);
  }
  return Buffer.from(await res.arrayBuffer());
}

function extractArchive(archivePath, destDir, ext) {
  if (ext === "tar.gz") {
    execFileSync("tar", ["-xzf", archivePath, "-C", destDir], { stdio: "pipe" });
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

async function ensureBinary(opts = {}) {
  const version = opts.version || pkg.version;
  const target = resolveTarget(opts.platform || process.platform, opts.arch || process.arch, version);
  const cacheDir = opts.cacheDir || defaultCacheDir(version);
  const binPath = path.join(cacheDir, target.binName);

  if (!opts.force && fs.existsSync(binPath)) {
    return binPath;
  }

  fs.mkdirSync(cacheDir, { recursive: true });
  const baseUrl = (opts.baseUrl || process.env.ZUGHOOK_LINK_RELEASE_BASE_URL || DEFAULT_RELEASE_BASE).replace(/\/+$/, "");
  const fetchImpl = opts.fetch || fetch;

  const [checksumsBuf, archiveBuf] = await Promise.all([
    downloadBuffer(`${baseUrl}/checksums.txt`, fetchImpl),
    downloadBuffer(`${baseUrl}/${target.assetName}`, fetchImpl),
  ]);

  const map = parseChecksums(checksumsBuf.toString("utf8"));
  const expectedHex = map.get(target.assetName);
  if (!expectedHex) {
    throw new Error(`checksums.txt does not list ${target.assetName}`);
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
    if (!fs.existsSync(extractedBin)) {
      throw new Error(`Expected binary ${target.binName} not found after extracting ${target.assetName}`);
    }
    if ((opts.platform || process.platform) !== "win32") {
      fs.chmodSync(extractedBin, 0o755);
    }
    fs.renameSync(extractedBin, binPath);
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
  resolveTarget,
  parseChecksums,
  verifySha256,
  ensureBinary,
  runCLI,
};
