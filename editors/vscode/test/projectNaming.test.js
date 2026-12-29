const assert = require("node:assert/strict");
const { test } = require("node:test");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const { configName, legacyConfigName, loadNaming, readProjectConfig } = require("../out/projectNaming.js");

const navobj = '{"fileNaming":{"template":"{type}-{id}.navobj"}}';
const txt = '{"fileNaming":{"template":"{type}-{id}.txt"}}';

async function setup(t) {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "ripside-naming-"));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  return root;
}

test("project config is read from .ripside.json", async t => {
  const root = await setup(t);
  assert.equal(configName, ".ripside.json");
  await fs.writeFile(path.join(root, ".ripside.json"), navobj);
  assert.deepEqual(await readProjectConfig(root), { dir: root, json: navobj });
  assert.equal((await loadNaming(root, root)).extension, ".navobj");
});

test("a project that predates the rename is read from .prereviewcal.json", async t => {
  const root = await setup(t);
  assert.equal(legacyConfigName, ".prereviewcal.json");
  await fs.writeFile(path.join(root, ".prereviewcal.json"), navobj);
  assert.deepEqual(await readProjectConfig(root), { dir: root, json: navobj });
  assert.equal((await loadNaming(root, root)).extension, ".navobj");
});

test("when both names exist in one folder, .ripside.json wins", async t => {
  const root = await setup(t);
  await fs.writeFile(path.join(root, ".ripside.json"), navobj);
  await fs.writeFile(path.join(root, ".prereviewcal.json"), txt);
  assert.deepEqual(await readProjectConfig(root), { dir: root, json: navobj });
  assert.equal((await loadNaming(root, root)).extension, ".navobj");
});

test("the nearest folder wins over a parent, even when it uses the legacy name", async t => {
  const root = await setup(t);
  const child = path.join(root, "objects");
  await fs.mkdir(child);
  await fs.writeFile(path.join(root, ".ripside.json"), txt);
  await fs.writeFile(path.join(child, ".prereviewcal.json"), navobj);
  assert.deepEqual(await readProjectConfig(child), { dir: child, json: navobj });
  assert.equal((await loadNaming(child)).extension, ".navobj");
});

test("a missing config in both names falls back to the default naming", async t => {
  const root = await setup(t);
  const subdir = path.join(root, "objects");
  await fs.mkdir(subdir);
  assert.equal((await loadNaming(undefined, subdir)).extension, ".txt");
});

test("a malformed .ripside.json keeps its folder and yields default naming", async t => {
  const root = await setup(t);
  await fs.writeFile(path.join(root, ".ripside.json"), "{oops");
  await fs.writeFile(path.join(root, ".prereviewcal.json"), navobj);
  assert.deepEqual(await readProjectConfig(root), { dir: root, json: "{oops" });
  assert.equal((await loadNaming(root, root)).extension, ".txt");
});
