const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { defaultServerCommand, prepareServerOptions, serverCommandFromSettings } = require("../out/serverOptions.js");

test("the server binary defaults to rs when ripside.serverPath is empty", () => {
  assert.equal(defaultServerCommand, "rs");
  assert.equal(serverCommandFromSettings(undefined), "rs");
  assert.equal(serverCommandFromSettings(""), "rs");
  assert.equal(serverCommandFromSettings("   "), "rs");
});

test("ripside.serverPath overrides the default binary and is trimmed", () => {
  assert.equal(serverCommandFromSettings("  C:\\Tools\\rs\\rs.exe  "), "C:\\Tools\\rs\\rs.exe");
  assert.equal(serverCommandFromSettings("/opt/ripside/rs"), "/opt/ripside/rs");
  assert.deepEqual(
    prepareServerOptions({
      serverCommand: serverCommandFromSettings("C:\\Tools\\rs\\rs.exe"),
      logPath: "",
      cwd: os.tmpdir(),
    }).serverOptions,
    { command: "C:\\Tools\\rs\\rs.exe", args: ["lsp"] },
  );
});

function tempDir(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "ripside-server-options-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function prepare(cwd, logPath, allowCreateDirectories = true) {
  return prepareServerOptions({ serverCommand: "rs", logPath, cwd, allowCreateDirectories });
}

function assertFallback(result) {
  assert.deepEqual(result.serverOptions, { command: "rs", args: ["lsp"] });
  assert.match(result.warning, /ripSide:.*without --log/);
}

test("uses default stdio without transport or --stdio and keeps the configured command", () => {
  const command = "C:\\Tools\\rs.exe";
  const result = prepareServerOptions({ serverCommand: command, logPath: "", cwd: process.cwd() });
  assert.deepEqual(result, { serverOptions: { command, args: ["lsp"] } });
});

test("keeps the PATH command and ignores empty and whitespace-only log paths", () => {
  for (const value of ["", "   ", "\t\r\n "]) {
    assert.deepEqual(prepare(process.cwd(), value), {
      serverOptions: { command: "rs", args: ["lsp"] },
    });
  }
});

test("existing log contents survive whitespace trimming and both settings scopes", (t) => {
  const root = tempDir(t);
  const logPath = path.join(root, "existing.log");
  const original = "first line\r\nsecond line\n";
  fs.writeFileSync(logPath, original);
  for (const allowCreate of [true, false]) {
    const result = prepare(root, "  " + logPath + "  ", allowCreate);
    assert.deepEqual(result, {
      serverOptions: { command: "rs", args: ["lsp", "--log", logPath] },
    });
    assert.equal(fs.readFileSync(logPath, "utf8"), original);
  }
});

for (const kind of ["absolute", "relative"]) {
  test("creates nested log directories for a user " + kind + " path", (t) => {
    const cwd = tempDir(t);
    const logPath = path.join(kind === "absolute" ? cwd : "", "new folder", "logs", "lsp.log");
    const target = path.resolve(cwd, logPath);
    assert.deepEqual(prepare(cwd, logPath), {
      serverOptions: { command: "rs", args: ["lsp", "--log", logPath] },
    });
    assert.ok(fs.statSync(path.dirname(target)).isDirectory());
    assert.equal(fs.existsSync(target), false);
    fs.appendFileSync(target, "server log\n");
    assert.equal(fs.readFileSync(target, "utf8"), "server log\n");
  });
}

test("a file in place of a directory is preserved and disables --log", (t) => {
  const root = tempDir(t);
  const blocker = path.join(root, "blocker");
  fs.writeFileSync(blocker, "not a directory");
  assertFallback(prepare(root, path.join(blocker, "lsp.log")));
  assert.equal(fs.readFileSync(blocker, "utf8"), "not a directory");
});

test("a directory in place of a log file disables --log", (t) => {
  const root = tempDir(t);
  assertFallback(prepare(root, root));
  assert.ok(fs.statSync(root).isDirectory());
});

test("workspace settings cannot create directories", (t) => {
  const root = tempDir(t);
  const dir = path.join(root, "missing");
  assertFallback(prepare(root, path.join(dir, "nested", "lsp.log"), false));
  assert.equal(fs.existsSync(dir), false);
});
