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
  for (const command of ["D:\\My Tools\\prereviewcal.exe", "custom-server"]) {
    assert.equal(await resolveWindowsServerCommand(command, "", unexpected, unexpected), command);
  }
});

test("the first match on the host PATH wins without starting PowerShell", async () => {
  const command = await resolveWindowsServerCommand(
    "prereviewcal", ';"D:\\My Tools";C:\\Other', unexpected, async () => true,
  );
  assert.equal(command, "D:\\My Tools\\prereviewcal.exe");
});

test("a stale extension host finds the server on the updated Windows PATH", async () => {
  const checked = [];
  const command = await resolveWindowsServerCommand(
    "prereviewcal.exe", "C:\\Windows", async () => 'c:\\WINDOWS;D:\\Программы\\NAV Tools;E:\\Other',
    async file => {
      checked.push(file);
      return file === "D:\\Программы\\NAV Tools\\prereviewcal.exe";
    },
  );
  assert.equal(command, "D:\\Программы\\NAV Tools\\prereviewcal.exe");
  assert.deepEqual(checked, ["C:\\Windows\\prereviewcal.exe", command]);
});

test("never search the workspace or use relative PATH entries", async () => {
  await assert.rejects(
    resolveWindowsServerCommand("prereviewcal", ";.;bin;C:tools;\\tools", async () => "..\\tools", unexpected),
    /Cannot find prereviewcal\.exe.*prereviewcal\.serverPath/,
  );
});

test("unavailable PowerShell still gives actionable serverPath guidance", async () => {
  await assert.rejects(
    resolveWindowsServerCommand("prereviewcal", "", async () => { throw new Error("blocked"); }),
    /prereviewcal\.serverPath.*User Settings/,
  );
});

test("Windows lookup skips a directory named prereviewcal.exe", { skip: process.platform !== "win32" }, async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "prereviewcal-path-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  fs.mkdirSync(path.join(dir, "prereviewcal.exe"));
  const bin = path.join(dir, "new tools");
  fs.mkdirSync(bin);
  const exe = path.join(bin, "prereviewcal.exe");
  fs.writeFileSync(exe, "");
  assert.equal(await resolveWindowsServerCommand("prereviewcal", dir, async () => bin), exe);
});
