const assert = require("node:assert/strict");
const { test } = require("node:test");
const { createStartupSaveHandler } = require("../out/startupSave.js");

function setup(settings = {}) {
  const document = { uri: { scheme: "file" }, languageId: "cal", isDirty: true, version: 2 };
  const edits = [{ newText: "\r\n        " }];
  const requests = [];
  const pending = [];
  const event = { document, reason: 1, waitUntil: promise => pending.push(promise) };
  const handle = createStartupSaveHandler({
    TextDocumentSaveReason: { Manual: 1 },
    workspace: {
      getConfiguration(section, scope) {
        assert.equal(section, "editor");
        assert.equal(scope, document);
        const values = { formatOnSave: true, ...settings };
        return { get: (name, fallback) => values[name] ?? fallback };
      },
    },
    commands: {
      async executeCommand(command, uri) {
        requests.push([command, uri]);
        return edits;
      },
    },
  }, () => true);
  return { handle, event, document, edits, requests, pending };
}

test("first manual C/AL save waits for the formatter, subsequent saves use VS Code", async () => {
  const { handle, event, document, edits, requests, pending } = setup();
  handle({ ...event, reason: 2 });
  handle({ ...event, document: { ...document, languageId: "plaintext" } });
  assert.equal(pending.length, 0);
  handle(event);
  handle(event);
  assert.deepEqual(requests, [["vscode.executeFormatDocumentProvider", document.uri]]);
  assert.deepEqual(await Promise.all(pending), [edits]);
});

test("startup formatting respects disabled formatting, modified lines and other formatters", () => {
  for (const settings of [
    { formatOnSave: false },
    { formatOnSaveMode: "modifications" },
    { formatOnSaveMode: "modificationsIfAvailable" },
    { defaultFormatter: "someone.else" },
  ]) {
    const { handle, event, requests, pending } = setup(settings);
    handle(event);
    assert.deepEqual(requests, []);
    assert.deepEqual(pending, []);
  }
});

test("startup formatting discards edits for stale or closed documents", async () => {
  for (const change of [{ version: 3 }, { isClosed: true }]) {
    const { handle, event, document, pending } = setup({ defaultFormatter: "spesotskiy.prereviewcal" });
    handle(event);
    Object.assign(document, change);
    assert.deepEqual(await Promise.all(pending), [[]]);
  }
});
