const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { resolveWindowsServerCommand } = require("../out/windowsServer.js");

function unexpected() {
  assert.fail("unexpected lookup");
}

test("explicit serverPath and custom commands bypass Windows PATH lookup", async () => {
  for (const command of ["D:\\My Tools\\rs.exe", "custom-server"]) {
    assert.equal(await resolveWindowsServerCommand(command, "", unexpected, unexpected), command);
  }
});

test("the first match on the host PATH wins without starting PowerShell", async () => {
  const command = await resolveWindowsServerCommand(
    "rs", ';"D:\\My Tools";C:\\Other', unexpected, async () => true,
  );
  assert.equal(command, "D:\\My Tools\\rs.exe");
});

test("a stale extension host finds the server on the updated Windows PATH", async () => {
  const checked = [];
  const command = await resolveWindowsServerCommand(
    "rs.exe", "C:\\Windows", async () => 'c:\\WINDOWS;D:\\Программы\\NAV Tools;E:\\Other',
    async file => {
      checked.push(file);
      return file === "D:\\Программы\\NAV Tools\\rs.exe";
    },
  );
  assert.equal(command, "D:\\Программы\\NAV Tools\\rs.exe");
  assert.deepEqual(checked, ["C:\\Windows\\rs.exe", command]);
});

test("never search the workspace or use relative PATH entries", async () => {
  await assert.rejects(
    resolveWindowsServerCommand("rs", ";.;bin;C:tools;\\tools", async () => "..\\tools", unexpected),
    /Cannot find rs\.exe.*ripside\.serverPath/,
  );
});

test("unavailable PowerShell still gives actionable serverPath guidance", async () => {
  await assert.rejects(
    resolveWindowsServerCommand("rs", "", async () => { throw new Error("blocked"); }),
    /ripside\.serverPath.*User Settings/,
  );
});

test("Windows lookup skips a directory named rs.exe", { skip: process.platform !== "win32" }, async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "ripside-path-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  fs.mkdirSync(path.join(dir, "rs.exe"));
  const bin = path.join(dir, "new tools");
  fs.mkdirSync(bin);
  const exe = path.join(bin, "rs.exe");
  fs.writeFileSync(exe, "");
  assert.equal(await resolveWindowsServerCommand("rs", dir, async () => bin), exe);
});
