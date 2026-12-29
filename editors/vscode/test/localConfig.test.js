const assert = require("node:assert/strict");
const { test } = require("node:test");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const { createLocalConfig, localConfigState, localConfigName } = require("../out/localConfig.js");
const template = require("../../../.ripside.local.example.json");

async function setup(t) {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "ripside-local-"));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  await fs.writeFile(path.join(root, ".ripside.json"), "{}");
  return { root, file: path.join(root, localConfigName) };
}

test("NAV Sync offers creation only while the project has no local file", async t => {
  const { root, file } = await setup(t);
  assert.equal(await localConfigState(undefined), undefined);
  assert.deepEqual(await localConfigState(root), { target: file, missing: true });
  assert.equal(await createLocalConfig(root), file);
  const created = JSON.parse(await fs.readFile(file, "utf8"));
  assert.deepEqual(created, template);
  assert.deepEqual(created.lsp, {
    showFormatDiagnostics: false, hideGetInlayHints: false, fixScope: "diff",
    formatOnType: true, formatGroupThreshold: 5,
  });
  assert.deepEqual(await localConfigState(root), { target: file, missing: false });
  await fs.unlink(file);
  assert.equal((await localConfigState(root)).missing, true);
  for (const original of ["", "{", '{"finsql":{"database":"private"}}']) {
    await fs.writeFile(file, original);
    assert.equal((await localConfigState(root)).missing, false);
    assert.equal(await createLocalConfig(root), undefined);
    assert.equal(await fs.readFile(file, "utf8"), original);
  }
});

test("a legacy local file counts as configured and is never shadowed by a new one", async t => {
  const { root, file } = await setup(t);
  const legacy = path.join(root, ".prereviewcal.local.json");
  await fs.writeFile(legacy, "legacy");
  assert.deepEqual(await localConfigState(root), { target: legacy, missing: false });
  assert.equal(await createLocalConfig(root), undefined);
  await assert.rejects(fs.access(file));
  assert.equal(await fs.readFile(legacy, "utf8"), "legacy");
  await fs.writeFile(file, "current");
  assert.deepEqual(await localConfigState(root), { target: file, missing: false });
});

test("a project that predates the rename gets the new local file beside it", async t => {
  const { root, file } = await setup(t);
  await fs.unlink(path.join(root, ".ripside.json"));
  await fs.writeFile(path.join(root, ".prereviewcal.json"), "{}");
  assert.deepEqual(await localConfigState(root), { target: file, missing: true });
  assert.equal(await createLocalConfig(root), file);
  assert.deepEqual(JSON.parse(await fs.readFile(file, "utf8")), template);
});

test("creation uses the same nearest project as NAV Sync and never overwrites on double click", async t => {
  const { root, file } = await setup(t);
  const child = path.join(root, "objects");
  await fs.mkdir(child);
  assert.deepEqual(await localConfigState(child), { target: file, missing: true });
  await fs.writeFile(file, "parent");
  assert.equal((await localConfigState(child)).missing, false);
  await fs.writeFile(path.join(child, ".ripside.json"), "{}");
  const target = path.join(child, localConfigName);
  const results = await Promise.all([createLocalConfig(child), createLocalConfig(child)]);
  assert.deepEqual(results.filter(Boolean), [target]);
  assert.deepEqual(JSON.parse(await fs.readFile(target, "utf8")), template);
  assert.equal(await fs.readFile(file, "utf8"), "parent");
});
