const assert = require("node:assert/strict");
const { test } = require("node:test");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const manifest = require("../package.json");
const { createDocumentHandler } = require("../out/documents.js");
const { configName, loadNaming } = require("../out/projectNaming.js");

const codeunit = "OBJECT Codeunit 1 ApplicationManagement";

function setup(t, associations = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "prereviewcal-docs-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const objects = path.join(root, "objects");
  fs.mkdirSync(objects);
  const events = [];
  const open = createDocumentHandler({
    workspace: {
      getWorkspaceFolder: () => ({ uri: { fsPath: root } }),
      getConfiguration: () => ({ get: () => associations }),
    },
    languages: {
      match: ({ pattern }) => pattern === "**/*.txt" ? 5 : 0,
      async setTextDocumentLanguage(doc, language) {
        events.push(language);
        doc.languageId = language;
        await open(doc);
        return doc;
      },
    },
  }, () => events.push("start"));
  function document(firstLine, name = "notes.txt", languageId = "plaintext", scheme = "file") {
    return {
      uri: { scheme, fsPath: path.join(objects, name) }, languageId,
      lineAt(index) {
        assert.equal(index, 0);
        return { text: firstLine };
      },
    };
  }
  function configure(fileNaming, dir = root) {
    fs.writeFileSync(path.join(dir, configName), JSON.stringify({ fileNaming }));
  }
  return { open, events, document, root, objects, configure };
}

test("the manifest cannot force a file extension or bypass the project filter", () => {
  assert.ok(manifest.activationEvents.includes("onLanguage:plaintext"));
  const lang = manifest.contributes.languages.find(lang => lang.id === "cal");
  assert.equal(lang.extensions, undefined);
  assert.equal(lang.firstLine, undefined);
});

test("a matching filename selects C/AL before reading an empty or broken header", async t => {
  const { open, document, events } = setup(t);
  const empty = document("", "c50000 - New Codeunit.txt");
  empty.lineAt = () => assert.fail("no header required");
  await open(empty);
  await open(document("OBJEKT", "t42 - Demo.TXT"));
  assert.deepEqual(events, ["cal", "start", "cal", "start"]);
});

test("an unusual filename can use the header, respecting later manual language changes", async t => {
  const { open, document, events } = setup(t);
  for (const line of [codeunit, "OBJECT Table 50100 Demo Table", "OBJECT XMLport 42 Example"]) {
    const doc = document(line, "test.TXT");
    await open(doc);
    assert.deepEqual(events.splice(0), ["cal", "start"]);
    doc.languageId = "plaintext";
    await open(doc);
    assert.deepEqual(events, []);
  }
});

test("unrelated files, invalid headers and other language choices do not start LSP", async t => {
  const { open, document, events } = setup(t);
  for (const line of ["", "Hello world", "OBJECT Table 123abc", "OBJECT Table 1", "OBJECT File 1 Demo"]) {
    await open(document(line));
  }
  await open(document(codeunit, "c1 - Test.cal"));
  await open(document(codeunit, "test.md"));
  await open(document(codeunit, "test.txt", "c-al"));
  await open(document(codeunit, "test.txt", "plaintext", "git"));
  assert.deepEqual(events, []);
  const pinned = setup(t, { "*.txt": "plaintext" });
  await pinned.open(pinned.document(codeunit, "c1 - Demo.txt"));
  assert.deepEqual(pinned.events, []);
});

test("project extension gates both detection paths and updates on the next open", async t => {
  const { configure, open, events, document } = setup(t);
  configure({ template: "{prefix}_{id}_{name}.export", typePrefixes: { Codeunit: "CU" } });
  await open(document(codeunit, "CU_1_Demo.txt"));
  await open(document("", "c_1_Demo.export"));
  await open(document("Hello", "notes.export"));
  assert.deepEqual(events, []);
  await open(document("", "CU_1_Demo.EXPORT"));
  await open(document(codeunit, "unknown.export"));
  assert.deepEqual(events.splice(0), ["cal", "start", "cal", "start"]);
  configure({ template: "{type}-{id}.src" });
  await open(document(codeunit, "unknown.export"));
  assert.deepEqual(events, []);
  await open(document("", "Table-42.src"));
  assert.deepEqual(events, ["cal", "start"]);
});

test("workspace config takes precedence, then parent search and invalid JSON fallback", async t => {
  const { configure, root, objects } = setup(t);
  configure({ template: "{type}-{id}.navobj" }, objects);
  configure({ template: "{prefix}{id}.obj" });
  assert.equal((await loadNaming(root, objects)).extension, ".obj");
  assert.equal((await loadNaming(undefined, objects)).extension, ".navobj");
  assert.equal((await loadNaming(path.join(objects, "sub"), objects)).extension, ".navobj");
  fs.writeFileSync(path.join(root, configName), "{oops");
  assert.equal((await loadNaming(root, objects)).extension, ".txt");
  fs.unlinkSync(path.join(root, configName));
  assert.equal((await loadNaming(root, objects)).extension, ".navobj");
});

test("closing the document or choosing a different language during lookup cancels detection", async t => {
  const { document, events, open } = setup(t);
  for (const update of [{ isClosed: true }, { languageId: "markdown" }]) {
    const doc = document(codeunit);
    const pending = open(doc);
    Object.assign(doc, update);
    await pending;
  }
  assert.deepEqual(events, []);
});

test("explicit C/AL mode still starts LSP for files and untitled buffers", async t => {
  const { document, events, open } = setup(t);
  for (const scheme of ["file", "untitled"]) {
    await open(document("", "demo.txt", "cal", scheme));
    assert.deepEqual(events.splice(0), ["start"]);
  }
});
