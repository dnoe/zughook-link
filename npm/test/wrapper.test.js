"use strict";

const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");

const wrapper = require("../bin/zughook-link.js");
const pkg = require("../package.json");

test("resolveTarget maps supported OS/arch and rejects unsupported platforms", () => {
  assert.deepEqual(wrapper.resolveTarget("darwin", "arm64", "0.1.0"), {
    goos: "darwin",
    goarch: "arm64",
    ext: "tar.gz",
    binName: "zughook-link",
    assetName: "zughook-link_0.1.0_darwin_arm64.tar.gz",
  });
  assert.deepEqual(wrapper.resolveTarget("linux", "x64", "0.1.0"), {
    goos: "linux",
    goarch: "amd64",
    ext: "tar.gz",
    binName: "zughook-link",
    assetName: "zughook-link_0.1.0_linux_amd64.tar.gz",
  });
  assert.deepEqual(wrapper.resolveTarget("win32", "x64", "0.1.0"), {
    goos: "windows",
    goarch: "amd64",
    ext: "zip",
    binName: "zughook-link.exe",
    assetName: "zughook-link_0.1.0_windows_amd64.zip",
  });
  assert.throws(() => wrapper.resolveTarget("freebsd", "x64"), /Unsupported platform/);
});

test("parseChecksums and verifySha256 validate hex format and digests", () => {
  const payload = Buffer.from("hello zughook binary");
  const digest = crypto.createHash("sha256").update(payload).digest("hex");
  const checksumText = `${digest}  zughook-link_0.1.0_linux_amd64.tar.gz\n` +
    "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  other.tar.gz\n";

  const parsed = wrapper.parseChecksums(checksumText);
  assert.equal(parsed.get("zughook-link_0.1.0_linux_amd64.tar.gz"), digest);

  assert.equal(wrapper.verifySha256(payload, digest.toUpperCase()).ok, true);
  assert.equal(wrapper.verifySha256(Buffer.from("tampered"), digest).ok, false);
  assert.equal(wrapper.verifySha256(payload, "").ok, false);
  assert.equal(wrapper.verifySha256(payload, "short").ok, false);
  assert.equal(wrapper.verifySha256(payload, "z".repeat(64)).ok, false);
  assert.equal(wrapper.verifySha256(payload, digest.slice(0, 62) + "gg").ok, false);
});

test("assertAllowedUrl and downloadBuffer enforce HTTPS, loopback HTTP, and size bounds", async () => {
  assert.doesNotThrow(() => wrapper.assertAllowedUrl("https://github.com/dnoe/zughook-link/releases/download/v0.2.1/checksums.txt"));
  assert.doesNotThrow(() => wrapper.assertAllowedUrl("http://127.0.0.1:8080/test.tar.gz"));
  assert.doesNotThrow(() => wrapper.assertAllowedUrl("http://localhost:8080/test.tar.gz"));
  assert.throws(() => wrapper.assertAllowedUrl("http://example.com/archive.tar.gz"), /https: is required/);
  assert.throws(() => wrapper.assertAllowedUrl("file:///etc/passwd"), /https: is required/);

  // Redirect downgrade to non-loopback HTTP must be rejected.
  const redirectSrv = http.createServer((req, res) => {
    if (req.url === "/redirect-downgrade") {
      res.statusCode = 302;
      res.setHeader("Location", "http://example.com/evil.tar.gz");
      res.end();
      return;
    }
    if (req.url === "/too-big") {
      res.setHeader("Content-Length", "2048");
      res.end(Buffer.alloc(2048, "a"));
      return;
    }
    if (req.url === "/stream-too-big") {
      res.writeHead(200, { "Content-Type": "application/octet-stream" });
      res.end(Buffer.alloc(1500, "b"));
      return;
    }
    res.end("ok");
  });
  await new Promise((resolve) => redirectSrv.listen(0, "127.0.0.1", resolve));
  const baseUrl = `http://127.0.0.1:${redirectSrv.address().port}`;
  try {
    await assert.rejects(() => wrapper.downloadBuffer(`${baseUrl}/redirect-downgrade`), /https: is required/);
    await assert.rejects(() => wrapper.downloadBuffer(`${baseUrl}/too-big`, fetch, { maxBytes: 1024 }), /exceeds 1024 byte limit/);
    await assert.rejects(() => wrapper.downloadBuffer(`${baseUrl}/stream-too-big`, fetch, { maxBytes: 1024 }), /exceeds 1024 byte limit/);
  } finally {
    redirectSrv.close();
  }
});

test("installExtractedBinary rejects symlinks and handles Windows rename race cleanly", () => {
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), "zh-install-test-"));
  try {
    const src = path.join(workDir, "extracted.exe");
    const dst = path.join(workDir, "zughook-link.exe");
    fs.writeFileSync(src, "new-bin");
    fs.writeFileSync(dst, "existing-bin");

    let unlinked = false;
    const mockFs = {
      lstatSync: (p) => fs.lstatSync(p),
      chmodSync: () => {},
      existsSync: (p) => fs.existsSync(p),
      unlinkSync: (p) => {
        unlinked = true;
        return fs.unlinkSync(p);
      },
      renameSync: () => {
        const err = new Error("busy");
        err.code = "EBUSY";
        throw err;
      },
    };
    const installed = wrapper.installExtractedBinary(src, dst, "win32", mockFs);
    assert.equal(installed, dst);
    assert.equal(unlinked, true);

    if (process.platform !== "win32") {
      const targetFile = path.join(workDir, "target.txt");
      const linkFile = path.join(workDir, "sym-bin");
      fs.writeFileSync(targetFile, "hi");
      fs.symlinkSync(targetFile, linkFile);
      assert.throws(
        () => wrapper.installExtractedBinary(linkFile, path.join(workDir, "out-bin"), "linux", fs),
        /Refusing non-regular binary or symlink/
      );
    }
  } finally {
    fs.rmSync(workDir, { recursive: true, force: true });
  }
});

test("ensureBinary uses pinned checksums, rejects tampered archives and symlinks, caches, and forwards CLI exit code", { skip: process.platform === "win32" }, async () => {
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), "zh-npm-test-"));
  const stagingDir = path.join(workDir, "staging");
  const symlinkStagingDir = path.join(workDir, "sym-staging");
  const cacheRoot = path.join(workDir, "cache");
  fs.mkdirSync(stagingDir, { recursive: true });
  fs.mkdirSync(symlinkStagingDir, { recursive: true });

  const target = wrapper.resolveTarget(process.platform, process.arch, pkg.version);
  const binScript = path.join(stagingDir, target.binName);
  fs.writeFileSync(binScript, "#!/bin/sh\necho \"stub $*\"\nif [ \"$1\" = \"fail2\" ]; then exit 2; fi\n", { mode: 0o755 });

  const archivePath = path.join(workDir, target.assetName);
  execFileSync("tar", ["-czf", archivePath, "-C", stagingDir, target.binName]);
  const archiveBuf = fs.readFileSync(archivePath);
  const validSha = crypto.createHash("sha256").update(archiveBuf).digest("hex");

  // Also build an archive containing a symlink masquerading as the binary.
  fs.symlinkSync("/bin/sh", path.join(symlinkStagingDir, target.binName));
  const symArchivePath = path.join(workDir, "sym.tar.gz");
  execFileSync("tar", ["-czf", symArchivePath, "-C", symlinkStagingDir, target.binName]);
  const symArchiveBuf = fs.readFileSync(symArchivePath);
  const symSha = crypto.createHash("sha256").update(symArchiveBuf).digest("hex");

  let serveMode = "valid";
  let downloadHits = 0;
  let checksumHits = 0;
  const srv = http.createServer((req, res) => {
    downloadHits++;
    if (req.url === "/checksums.txt") {
      checksumHits++;
      res.end(`${serveMode === "symlink" ? symSha : validSha}  ${target.assetName}\n`);
      return;
    }
    if (req.url === `/${target.assetName}`) {
      if (serveMode === "tampered") {
        res.end(Buffer.from("corrupted tar bytes"));
      } else if (serveMode === "symlink") {
        res.end(symArchiveBuf);
      } else {
        res.end(archiveBuf);
      }
      return;
    }
    res.statusCode = 404;
    res.end("not found");
  });

  await new Promise((resolve) => srv.listen(0, "127.0.0.1", resolve));
  const baseUrl = `http://127.0.0.1:${srv.address().port}`;

  try {
    // 1. Tampered archive MUST fail SHA-256 verification before extraction.
    serveMode = "tampered";
    await assert.rejects(
      () => wrapper.ensureBinary({ baseUrl, cacheDir: path.join(cacheRoot, "bad") }),
      /SHA-256 verification failed/
    );

    // 2. Archive whose binary entry is a symlink MUST be rejected before chmod/rename.
    serveMode = "symlink";
    await assert.rejects(
      () => wrapper.ensureBinary({ baseUrl, cacheDir: path.join(cacheRoot, "symlink") }),
      /Refusing non-regular binary or symlink/
    );

    // 3. Pinned checksums bypass /checksums.txt completely while verifying archive SHA-256.
    serveMode = "valid";
    downloadHits = 0;
    checksumHits = 0;
    const pinnedDir = path.join(cacheRoot, "pinned");
    const pinnedBin = await wrapper.ensureBinary({
      baseUrl,
      cacheDir: pinnedDir,
      checksums: { [target.assetName]: validSha },
    });
    assert.equal(fs.existsSync(pinnedBin), true);
    assert.equal(downloadHits, 1);
    assert.equal(checksumHits, 0, "pinned checksum should not request checksums.txt");

    await assert.rejects(
      () => wrapper.ensureBinary({
        baseUrl,
        cacheDir: path.join(cacheRoot, "pinned-bad"),
        checksums: { [target.assetName]: "0".repeat(64) },
      }),
      /SHA-256 verification failed/
    );

    // 4. Fallback mode downloads checksums.txt + archive, caches, and avoids re-downloading.
    downloadHits = 0;
    const cacheDir = path.join(cacheRoot, "good");
    const binPath1 = await wrapper.ensureBinary({ baseUrl, cacheDir, checksums: null });
    assert.equal(fs.existsSync(binPath1), true);
    assert.equal(downloadHits, 2);

    const binPath2 = await wrapper.ensureBinary({ baseUrl, cacheDir, checksums: null });
    assert.equal(binPath2, binPath1);
    assert.equal(downloadHits, 2, "second ensureBinary call should hit disk cache");

    // 5. runCLI forwards exit code 0 and exit code 2 accurately.
    const code0 = await wrapper.runCLI(["ok"], { baseUrl, cacheDir });
    assert.equal(code0, 0);
    const code2 = await wrapper.runCLI(["fail2"], { baseUrl, cacheDir });
    assert.equal(code2, 2);

    // 6. Parallel ensureBinary calls share cacheDir safely via atomic temp extraction + rename.
    const parallelDir = path.join(cacheRoot, "parallel");
    const bins = await Promise.all(
      Array.from({ length: 6 }, () => wrapper.ensureBinary({ baseUrl, cacheDir: parallelDir, force: true }))
    );
    for (const b of bins) {
      assert.equal(b, path.join(parallelDir, target.binName));
      assert.equal(fs.existsSync(b), true);
    }
    const leftovers = fs.readdirSync(parallelDir).filter((name) => name.startsWith(".tmp-"));
    assert.equal(leftovers.length, 0);

    // 7. Cached symlink at binPath must be rejected on cache hit.
    const symCacheDir = path.join(cacheRoot, "sym-cache");
    fs.mkdirSync(symCacheDir, { recursive: true });
    fs.symlinkSync("/bin/sh", path.join(symCacheDir, target.binName));
    await assert.rejects(
      () => wrapper.ensureBinary({ baseUrl, cacheDir: symCacheDir }),
      /Refusing non-regular cached binary or symlink/
    );
  } finally {
    srv.close();
    fs.rmSync(workDir, { recursive: true, force: true });
  }
});
