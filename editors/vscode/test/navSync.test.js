const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const {
  collectNavSyncKeys,
  createNavSyncController,
  formatNavSyncFilter,
  formatNavSyncRunSummary,
  navSyncErrorCode,
  navSyncMethods,
  parseNavSyncObjectKeys,
} = require("../out/navSync.js");
const { createMemoryBaseStore } = require("../out/navSyncBase.js");
const { navDbScheme } = require("../out/navDbContentProvider.js");

const WORKSPACE = "file:///C:/work";

function makeUri(scheme, uriPath, query, value) {
  return { scheme, path: uriPath, query, toString: () => value };
}

function createFakeUi(handlers = {}) {
  const calls = {
    quickPicks: [],
    inputs: [],
    infos: [],
    warnings: [],
    errors: [],
    progress: [],
    clipboard: [],
    executed: [],
    contents: new Map(),
  };
  const ui = {
    calls,
    showQuickPick(items, options) {
      calls.quickPicks.push({ items, options });
      return typeof handlers.pick === "function" ? handlers.pick(items, options) : handlers.pick;
    },
    showInputBox(options) {
      calls.inputs.push(options);
      return typeof handlers.input === "function" ? handlers.input(options) : handlers.input;
    },
    showInformationMessage(message, ...items) {
      calls.infos.push({ message, items });
      return undefined;
    },
    showWarningMessage(message, options, ...items) {
      calls.warnings.push({ message, options, items });
      return typeof handlers.warning === "function"
        ? handlers.warning(message, options, items)
        : undefined;
    },
    showErrorMessage(message) {
      calls.errors.push(message);
      return undefined;
    },
    async withProgress(title, task) {
      calls.progress.push(title);
      if (typeof handlers.withProgress === "function") {
        return handlers.withProgress(title, task);
      }
      return task();
    },
    async writeClipboard(text) {
      if (typeof handlers.clipboard === "function") handlers.clipboard(text);
      calls.clipboard.push(text);
    },
    async executeCommand(command, ...args) {
      calls.executed.push({ command, args });
      return undefined;
    },
    createFileUri(workspaceUri, relativePath) {
      const query = `workspace=${encodeURIComponent(workspaceUri)}`;
      return makeUri("file", `/${relativePath}`, query, `file:///${relativePath}?${query}`);
    },
    setContent(uri, text) {
      calls.contents.set(uri.toString(), text);
    },
    uriBuilder(components) {
      const value = `${components.scheme}:${components.path}?${components.query}`;
      return makeUri(components.scheme, components.path, components.query, value);
    },
  };
  return ui;
}

function createHarness(responses, options = {}) {
  const requests = [];
  const refreshes = 0;
  const refreshLog = [];
  const baseStore = options.baseStore ?? createMemoryBaseStore();
  const ui = createFakeUi(options.ui);
  const workspace = {
    uri: options.workspaceUri === undefined ? WORKSPACE : options.workspaceUri,
    generation: 0,
  };
  const deps = {
    sendRequest: async (method, params) => {
      requests.push({ method, params });
      const entry = responses[method];
      if (typeof entry === "function") return entry(params, requests.length);
      if (entry instanceof Error) throw entry;
      if (entry && Object.prototype.hasOwnProperty.call(entry, "error")) throw entry.error;
      return entry;
    },
    getWorkspaceUri: () => workspace.uri,
    getWorkspaceGeneration: () => workspace.generation,
    baseStore,
    ui,
    onDidChange: () => refreshLog.push(refreshes + refreshLog.length + 1),
  };
  const controller = createNavSyncController(deps);
  return { controller, requests, refreshes: refreshLog, baseStore, ui, deps, workspace };
}

const OTHER_WORKSPACE = "file:///D:/other";

function switchWorkspace(harness, uri) {
  harness.workspace.generation += 1;
  harness.workspace.uri = uri;
}

function makeItem(type, id, over = {}) {
  return {
    key: { type, id },
    name: "",
    path: `src/${type.toLowerCase()}${id}.txt`,
    action: "import",
    existsInDB: true,
    compiled: true,
    dbModified: false,
    locked: false,
    lockedBy: "",
    warning: "",
    message: "",
    selectable: true,
    ...over,
  };
}

const STATUS = {
  workspace: "C:/work",
  server: "NAV2017",
  database: "CRONUS",
  branch: "feature/x",
  baseRef: "refs/heads/main",
  baseTipSHA: "abc",
  headSHA: "def",
};

function runResult(mode, succeeded, failed = 0, steps = []) {
  return {
    status: failed > 0 ? "partial" : "succeeded",
    mode,
    branch: "feature/x",
    succeeded,
    failed,
    steps,
  };
}

test("importBranch preselects clean items, leaves DB_MODIFIED unpicked and excludes non-selectable items", async () => {
  const table1 = makeItem("Table", 1, { name: "Customer" });
  const codeunit = makeItem("Codeunit", 50000, {
    name: "Helper",
    warning: "NEW_OBJECT",
    existsInDB: false,
    compiled: false,
  });
  const pageDb = makeItem("Page", 18, {
    name: "Sales Order",
    warning: "DB_MODIFIED",
    dbModified: true,
    message: "Modified in NAV",
  });
  const locked = makeItem("Codeunit", 50100, {
    warning: "OBJECT_LOCKED",
    locked: true,
    lockedBy: "ADMIN",
    selectable: false,
  });
  const deleted = makeItem("Report", 2, { warning: "DELETED", selectable: false });

  const harness = createHarness(
    {
      [navSyncMethods.list]: {
        status: STATUS,
        mode: "importBranch",
        items: [table1, codeunit, pageDb, locked, deleted],
      },
      [navSyncMethods.run]: runResult("importBranch", 2, 0, [
        { key: table1.key, action: "import", ok: true },
        { key: codeunit.key, action: "import", ok: true },
      ]),
    },
    { ui: { pick: (items) => items.filter(item => item.picked) } },
  );

  await harness.controller.importBranch();

  assert.equal(harness.requests.length, 2);
  assert.equal(harness.requests[0].method, navSyncMethods.list);
  assert.deepEqual(harness.requests[0].params, {
    workspaceUri: WORKSPACE,
    mode: "importBranch",
  });
  const pick = harness.ui.calls.quickPicks[0];
  assert.equal(pick.options.canPickMany, true);
  assert.deepEqual(pick.items.map(item => item.label), [
    "Table 1 Customer",
    "Codeunit 50000 Helper",
    "Page 18 Sales Order",
  ]);
  assert.deepEqual(pick.items.map(item => item.picked), [true, true, false]);
  assert.equal(pick.items.some(item => item.key.type === "Codeunit" && item.key.id === 50100), false);
  assert.equal(pick.items.some(item => item.key.type === "Report" && item.key.id === 2), false);
  assert.match(pick.options.placeHolder, /2 preselected, 2 excluded/);
  assert.equal(pick.items[1].description, "New");
  assert.equal(pick.items[2].description, "Modified in DB");

  const run = harness.requests[1];
  assert.equal(run.method, navSyncMethods.run);
  assert.deepEqual(run.params, {
    workspaceUri: WORKSPACE,
    mode: "importBranch",
    keys: [{ type: "Table", id: 1 }, { type: "Codeunit", id: 50000 }],
    modified: true,
  });
  assert.equal(harness.ui.calls.warnings.length, 0);
  assert.equal(harness.ui.calls.errors.length, 0);
  assert.equal(harness.ui.calls.progress.length, 1);
  assert.match(harness.ui.calls.infos[0].message, /Imported 2\/2 objects/);
  assert.equal(harness.refreshes.length, 1);
});

test("importBranch requires explicit confirmation for DB_MODIFIED and never runs non-selectable keys", async () => {
  const table1 = makeItem("Table", 1, { name: "Customer" });
  const clean = makeItem("Codeunit", 50000, { name: "Helper", warning: "NEW_OBJECT" });
  const dbModified = makeItem("Page", 18, {
    name: "Sales Order",
    warning: "DB_MODIFIED",
    dbModified: true,
  });
  const locked = makeItem("Codeunit", 50100, {
    warning: "OBJECT_LOCKED",
    locked: true,
    lockedBy: "ADMIN",
    selectable: false,
  });
  const deleted = makeItem("Report", 2, { warning: "DELETED", selectable: false });
  const responses = {
    [navSyncMethods.list]: {
      status: STATUS,
      mode: "importBranch",
      items: [table1, clean, dbModified, locked, deleted],
    },
    [navSyncMethods.run]: runResult("importBranch", 3, 0, []),
  };

  let warningChoice;
  const cancelled = createHarness(responses, {
    ui: {
      pick: (items) => items,
      warning: () => warningChoice,
    },
  });
  await cancelled.controller.importBranch();
  assert.equal(cancelled.requests.some(request => request.method === navSyncMethods.run), false);
  assert.equal(cancelled.ui.calls.warnings.length, 1);
  assert.equal(
    cancelled.ui.calls.warnings[0].message,
    "1 selected object(s) are Modified in NAV DB. Overwrite?",
  );
  assert.equal(cancelled.ui.calls.warnings[0].options.modal, true);
  assert.deepEqual(cancelled.ui.calls.warnings[0].items, ["Overwrite"]);
  assert.equal(cancelled.refreshes.length, 0);
  assert.equal(cancelled.ui.calls.errors.length, 0);

  warningChoice = "Overwrite";
  const confirmed = createHarness(responses, {
    ui: {
      // Simulate a buggy picker returning even excluded items; they must be filtered out.
      pick: (items) => [...items, locked, deleted],
      warning: () => warningChoice,
    },
  });
  await confirmed.controller.importBranch();
  assert.equal(confirmed.ui.calls.warnings.length, 1);
  const run = confirmed.requests.find(request => request.method === navSyncMethods.run);
  assert.ok(run);
  assert.deepEqual(run.params.keys, [
    { type: "Table", id: 1 },
    { type: "Codeunit", id: 50000 },
    { type: "Page", id: 18 },
  ]);
  assert.equal(run.params.keys.some(key => key.type === "Codeunit" && key.id === 50100), false);
  assert.equal(run.params.keys.some(key => key.type === "Report" && key.id === 2), false);
  assert.equal(run.params.modified, true);
  assert.match(confirmed.ui.calls.infos[0].message, /Imported 3\/3 objects/);
  assert.equal(confirmed.refreshes.length, 1);
});

test("importBranch handles empty lists, all-blocked lists and list errors", async () => {
  const empty = createHarness({
    [navSyncMethods.list]: { status: STATUS, mode: "importBranch", items: [] },
  });
  await empty.controller.importBranch();
  assert.equal(empty.requests.length, 1);
  assert.equal(empty.ui.calls.quickPicks.length, 0);
  assert.match(empty.ui.calls.infos[0].message, /No branch changes to import/);

  const locked = makeItem("Codeunit", 50100, {
    warning: "OBJECT_LOCKED",
    locked: true,
    lockedBy: "ADMIN",
    selectable: false,
  });
  const blocked = createHarness({
    [navSyncMethods.list]: { status: STATUS, mode: "importBranch", items: [locked] },
  });
  await blocked.controller.importBranch();
  assert.equal(blocked.ui.calls.quickPicks.length, 0);
  assert.match(blocked.ui.calls.infos[0].message, /No selectable objects \(1 excluded\)/);

  const failed = createHarness({
    [navSyncMethods.list]: {
      error: Object.assign(new Error("git broken"), { data: { code: "INVALID_GIT" } }),
    },
  });
  await failed.controller.importBranch();
  assert.equal(failed.ui.calls.errors.length, 1);
  assert.match(failed.ui.calls.errors[0], /INVALID_GIT/);
  assert.match(failed.ui.calls.errors[0], /git broken/);
});

test("restoreBase sends mode restoreBase with base override, modified=false and refreshes tree", async () => {
  const baseStore = createMemoryBaseStore({
    [WORKSPACE]: JSON.stringify({ kind: "ref", ref: "refs/heads/develop" }),
  });
  const table1 = makeItem("Table", 1, { name: "Customer", action: "restore" });
  const dbModified = makeItem("Page", 18, {
    name: "Sales Order",
    action: "restore",
    warning: "DB_MODIFIED",
    dbModified: true,
  });
  const noBase = makeItem("Report", 2, {
    action: "restore",
    warning: "NO_BASE_OBJECT",
    existsInDB: false,
    selectable: false,
  });
  const harness = createHarness(
    {
      [navSyncMethods.list]: {
        status: STATUS,
        mode: "restoreBase",
        items: [table1, dbModified, noBase],
      },
      [navSyncMethods.run]: runResult("restoreBase", 1, 0, [
        { key: table1.key, action: "restore", ok: true },
      ]),
    },
    { baseStore, ui: { pick: (items) => items.filter(item => item.picked) } },
  );
  await harness.controller.restoreBase();

  assert.deepEqual(harness.requests[0].params, {
    workspaceUri: WORKSPACE,
    baseRef: "refs/heads/develop",
    mode: "restoreBase",
  });
  const pick = harness.ui.calls.quickPicks[0];
  assert.equal(pick.items.length, 2);
  assert.deepEqual(pick.items.map(item => item.picked), [true, false]);
  assert.equal(pick.items[1].description, "Modified in DB");

  assert.deepEqual(harness.requests[1].params, {
    workspaceUri: WORKSPACE,
    baseRef: "refs/heads/develop",
    mode: "restoreBase",
    keys: [{ type: "Table", id: 1 }],
    modified: false,
  });
  assert.match(harness.ui.calls.infos[0].message, /Restored 1\/1 objects/);
  assert.equal(harness.refreshes.length, 1);
  assert.equal(harness.ui.calls.errors.length, 0);
});

test("exportModified sends selected keys and reports partial failures accurately", async () => {
  const codeunit = makeItem("Codeunit", 50000, {
    name: "Helper",
    action: "export",
    warning: "NEW_OBJECT",
  });
  const table = makeItem("Table", 1, { name: "Customer", action: "export" });
  const unsaved = makeItem("Codeunit", 50001, {
    action: "export",
    warning: "UNSAVED_DOCUMENT",
    selectable: false,
  });
  const denied = makeItem("Page", 18, {
    action: "export",
    warning: "ACCESS_DENIED",
    selectable: false,
  });
  const harness = createHarness(
    {
      [navSyncMethods.list]: {
        status: STATUS,
        mode: "exportModified",
        items: [codeunit, table, unsaved, denied],
      },
      [navSyncMethods.run]: runResult("exportModified", 1, 1, [
        { key: codeunit.key, action: "export", ok: true },
        {
          key: table.key,
          action: "export",
          ok: false,
          code: "EXPORT_FAILED",
          message: "Object locked in C/SIDE",
        },
      ]),
    },
    { ui: { pick: (items) => items } },
  );
  await harness.controller.exportModified();

  assert.deepEqual(harness.requests[0].params, {
    workspaceUri: WORKSPACE,
    mode: "exportModified",
  });
  const pick = harness.ui.calls.quickPicks[0];
  assert.deepEqual(pick.items.map(item => item.label), [
    "Codeunit 50000 Helper",
    "Table 1 Customer",
  ]);
  assert.deepEqual(pick.items.map(item => item.picked), [true, true]);
  assert.match(pick.options.placeHolder, /2 preselected, 2 excluded/);

  const run = harness.requests[1];
  assert.equal(run.method, navSyncMethods.run);
  assert.deepEqual(run.params, {
    workspaceUri: WORKSPACE,
    mode: "exportModified",
    keys: [{ type: "Codeunit", id: 50000 }, { type: "Table", id: 1 }],
  });
  assert.equal("modified" in run.params, false);
  assert.equal(harness.ui.calls.infos.length, 0);
  assert.equal(harness.ui.calls.warnings.length, 1);
  const message = harness.ui.calls.warnings[0].message;
  assert.match(message, /Exported 1\/2 objects/);
  assert.match(message, /1 failed/);
  assert.match(message, /Table 1 \[EXPORT_FAILED\]: Object locked in C\/SIDE/);
  assert.equal(harness.refreshes.length, 1);
});

test("exportById parses canonical keys and rejects invalid input with zero LSP calls", async () => {
  assert.deepEqual(parseNavSyncObjectKeys("Codeunit 50000, page:18").keys, [
    { type: "Codeunit", id: 50000 },
    { type: "Page", id: 18 },
  ]);
  assert.deepEqual(parseNavSyncObjectKeys("Table 50001").keys, [
    { type: "Table", id: 50001 },
  ]);
  assert.deepEqual(
    parseNavSyncObjectKeys(
      "table 1, FORM 2, report:3, dataport 4, xmlport 6, menusuite 7, query 9",
    ).keys.map(key => key.type),
    ["Table", "Form", "Report", "Dataport", "XMLport", "MenuSuite", "Query"],
  );
  assert.equal(parseNavSyncObjectKeys("Table 1, table:1").keys.length, 1);

  for (const invalid of [
    "Bogus 1",
    "Codeunit 0",
    "",
    "   ",
    "Codeunit -5",
    "Codeunit abc",
    "Table 1, Bogus 2",
  ]) {
    const parsed = parseNavSyncObjectKeys(invalid);
    assert.ok(parsed.error, `expected error for ${JSON.stringify(invalid)}`);
    assert.deepEqual(parsed.keys, []);
  }

  for (const input of ["Bogus 1", "Codeunit 0", ""]) {
    const harness = createHarness({}, { ui: { input: () => input } });
    await harness.controller.exportById();
    assert.equal(harness.requests.length, 0);
    assert.equal(harness.ui.calls.inputs.length, 1);
    assert.equal(harness.ui.calls.errors.length, 1);
    assert.equal(harness.refreshes.length, 0);
    assert.equal(typeof harness.ui.calls.inputs[0].validateInput, "function");
    assert.ok(harness.ui.calls.inputs[0].validateInput(input));
  }

  const cancel = createHarness({}, { ui: { input: () => undefined } });
  await cancel.controller.exportById();
  assert.equal(cancel.requests.length, 0);
  assert.equal(cancel.ui.calls.errors.length, 0);

  const valid = createHarness(
    {
      [navSyncMethods.run]: runResult("exportById", 2, 0, [
        { key: { type: "Codeunit", id: 50000 }, action: "export", ok: true },
        { key: { type: "Page", id: 18 }, action: "export", ok: true },
      ]),
    },
    { ui: { input: () => "Codeunit 50000, page:18" } },
  );
  await valid.controller.exportById();
  assert.equal(valid.requests.length, 1);
  assert.equal(valid.requests[0].method, navSyncMethods.run);
  assert.deepEqual(valid.requests[0].params, {
    workspaceUri: WORKSPACE,
    mode: "exportById",
    keys: [{ type: "Codeunit", id: 50000 }, { type: "Page", id: 18 }],
  });
  assert.equal(valid.ui.calls.inputs[0].validateInput("Codeunit 50000, page:18"), undefined);
  assert.ok(valid.ui.calls.inputs[0].validateInput("Bogus 1"));
  assert.match(valid.ui.calls.infos[0].message, /Exported 2\/2 objects/);
  assert.equal(valid.refreshes.length, 1);
});

test("compileExisting runs uncompiled keys and reports succeeded and failed counts", async () => {
  const first = makeItem("Codeunit", 50000, {
    action: "compile",
    warning: "UNCOMPILED",
    compiled: false,
  });
  const second = makeItem("Codeunit", 50100, {
    action: "compile",
    warning: "UNCOMPILED",
    compiled: false,
  });
  const locked = makeItem("Page", 18, {
    action: "compile",
    warning: "OBJECT_LOCKED",
    locked: true,
    lockedBy: "ADMIN",
    selectable: false,
  });
  const harness = createHarness(
    {
      [navSyncMethods.list]: {
        status: STATUS,
        mode: "compileExisting",
        items: [first, second, locked],
      },
      [navSyncMethods.run]: runResult("compileExisting", 1, 1, [
        { key: first.key, action: "compile", ok: true },
        {
          key: second.key,
          action: "compile",
          ok: false,
          code: "COMPILE_FAILED",
          message: "syntax error",
        },
      ]),
    },
    { ui: { pick: (items) => items } },
  );
  await harness.controller.compileExisting();

  assert.deepEqual(harness.requests[0].params, {
    workspaceUri: WORKSPACE,
    mode: "compileExisting",
  });
  const pick = harness.ui.calls.quickPicks[0];
  assert.deepEqual(pick.items.map(item => item.label), ["Codeunit 50000", "Codeunit 50100"]);
  assert.deepEqual(pick.items.map(item => item.picked), [true, true]);
  assert.match(pick.options.placeHolder, /1 excluded/);
  assert.deepEqual(harness.requests[1].params, {
    workspaceUri: WORKSPACE,
    mode: "compileExisting",
    keys: [{ type: "Codeunit", id: 50000 }, { type: "Codeunit", id: 50100 }],
  });
  assert.equal(harness.ui.calls.warnings.length, 1);
  const message = harness.ui.calls.warnings[0].message;
  assert.match(message, /Compiled 1\/2 objects/);
  assert.match(message, /Codeunit 50100 \[COMPILE_FAILED\]: syntax error/);
  assert.equal(harness.refreshes.length, 1);
  assert.match(
    formatNavSyncRunSummary("compileExisting", runResult("compileExisting", 2, 0)),
    /^Compiled 2\/2 objects$/,
  );
});

test("failed run reports error without refreshing and does not throw", async () => {
  const table = makeItem("Table", 1);
  const harness = createHarness(
    {
      [navSyncMethods.list]: { status: STATUS, mode: "exportModified", items: [table] },
      [navSyncMethods.run]: {
        error: Object.assign(new Error("nav lock busy"), { data: { code: "DB_BUSY" } }),
      },
    },
    { ui: { pick: (items) => items } },
  );
  await harness.controller.exportModified();
  assert.equal(harness.ui.calls.errors.length, 1);
  assert.match(harness.ui.calls.errors[0], /NAV Sync failed: DB_BUSY: nav lock busy/);
  assert.equal(harness.refreshes.length, 0);
  assert.equal(navSyncErrorCode(harness.ui.calls.errors[0]), "NAV");
});

test("diff uses navSyncDiff and opens DB vs worktree, base vs DB and single sides", async () => {
  const item = makeItem("Codeunit", 50000, { name: "Sales Helper" });
  const baseStore = createMemoryBaseStore({
    [WORKSPACE]: JSON.stringify({ kind: "auto" }),
  });

  const dbVsFile = createHarness(
    {
      [navSyncMethods.diff]: {
        key: item.key,
        path: "src/codeunit50000.txt",
        file: "FILE TEXT",
        db: "DB TEXT",
        base: "BASE TEXT",
      },
    },
    { baseStore },
  );
  assert.equal(await dbVsFile.controller.showDiff(item), true);
  assert.equal(dbVsFile.requests.length, 1);
  assert.equal(dbVsFile.requests[0].method, navSyncMethods.diff);
  assert.deepEqual(dbVsFile.requests[0].params, {
    workspaceUri: WORKSPACE,
    autoBase: true,
    key: item.key,
  });
  const diffCall = dbVsFile.ui.calls.executed[0];
  assert.equal(diffCall.command, "vscode.diff");
  const [left, right, title] = diffCall.args;
  assert.equal(left.scheme, navDbScheme);
  assert.match(left.toString(), /NAV DB/);
  assert.equal(dbVsFile.ui.calls.contents.get(left.toString()), "DB TEXT");
  assert.equal(right.scheme, "file");
  assert.match(right.toString(), /src\/codeunit50000\.txt/);
  assert.equal(title, "Codeunit 50000 (NAV DB) ↔ src/codeunit50000.txt");

  const baseVsDb = createHarness({
    [navSyncMethods.diff]: {
      key: item.key,
      path: "",
      file: "",
      db: "DB ONLY",
      base: "BASE ONLY",
    },
  });
  assert.equal(await baseVsDb.controller.showDiff(item), true);
  const baseDiff = baseVsDb.ui.calls.executed[0];
  assert.equal(baseDiff.command, "vscode.diff");
  assert.match(baseDiff.args[0].toString(), /\(Base\)/);
  assert.equal(baseVsDb.ui.calls.contents.get(baseDiff.args[0].toString()), "BASE ONLY");
  assert.match(baseDiff.args[1].toString(), /\(NAV DB\)/);
  assert.equal(baseVsDb.ui.calls.contents.get(baseDiff.args[1].toString()), "DB ONLY");
  assert.equal(baseDiff.args[2], "Codeunit 50000 (Base) ↔ (NAV DB)");

  const dbOnly = createHarness({
    [navSyncMethods.diff]: {
      key: item.key,
      path: "",
      file: "",
      db: "SINGLE DB",
      base: "",
    },
  });
  assert.equal(await dbOnly.controller.showDiff(item), true);
  assert.equal(dbOnly.ui.calls.executed[0].command, "vscode.open");
  const opened = dbOnly.ui.calls.executed[0].args[0];
  assert.equal(opened.scheme, navDbScheme);
  assert.match(opened.toString(), /NAV DB/);
  assert.equal(dbOnly.ui.calls.contents.get(opened.toString()), "SINGLE DB");

  const baseOnly = createHarness({
    [navSyncMethods.diff]: {
      key: item.key,
      path: "",
      file: "",
      db: "",
      base: "SINGLE BASE",
    },
  });
  assert.equal(await baseOnly.controller.showDiff(item), true);
  assert.equal(baseOnly.ui.calls.executed[0].command, "vscode.open");
  assert.match(baseOnly.ui.calls.executed[0].args[0].toString(), /Base/);

  const failed = createHarness({
    [navSyncMethods.diff]: {
      error: Object.assign(new Error("DB offline"), { data: { code: "DB_UNAVAILABLE" } }),
    },
  });
  assert.equal(await failed.controller.showDiff(item), false);
  assert.equal(failed.ui.calls.errors.length, 1);
  assert.match(failed.ui.calls.errors[0], /DB_UNAVAILABLE/);
  assert.equal(failed.ui.calls.executed.length, 0);

  const missing = createHarness({});
  assert.equal(await missing.controller.showDiff(undefined), false);
  assert.equal(missing.requests.length, 0);
  assert.equal(missing.ui.calls.infos.length, 1);

  // Inline tree context menu passes the tree node wrapping the item.
  const treeNode = createHarness({
    [navSyncMethods.diff]: { key: item.key, path: "", file: "", db: "DB", base: "" },
  });
  assert.equal(await treeNode.controller.showDiff({ kind: "item", item }), true);
  assert.equal(treeNode.ui.calls.executed[0].command, "vscode.open");
});

test("copyFilter formats deterministic C/SIDE filter and collects keys from tree nodes", async () => {
  const keys = [
    { type: "Codeunit", id: 50001 },
    { type: "Table", id: 1 },
    { type: "Codeunit", id: 50000 },
    { type: "Codeunit", id: 50001 },
    { type: "Table", id: 1 },
  ];
  const expected = "Type=Codeunit;ID=50000|50001\nType=Table;ID=1";
  assert.equal(formatNavSyncFilter(keys), expected);
  assert.equal(formatNavSyncFilter([...keys].reverse()), expected);

  const harness = createHarness({});
  await harness.controller.copyFilter(keys);
  assert.equal(harness.ui.calls.clipboard.length, 1);
  assert.equal(harness.ui.calls.clipboard[0], expected);
  assert.match(harness.ui.calls.infos[0].message, /Copied NAV ID filter for 3 object\(s\)/);
  assert.equal(harness.requests.length, 0);

  const itemA = makeItem("Codeunit", 50000);
  const itemB = makeItem("Table", 1);
  assert.deepEqual(collectNavSyncKeys({ kind: "group", items: [itemA, itemB] }), [itemA.key, itemB.key]);
  assert.deepEqual(collectNavSyncKeys({ kind: "item", item: itemA }), [itemA.key]);
  assert.deepEqual(collectNavSyncKeys(itemA), [itemA.key]);
  assert.deepEqual(collectNavSyncKeys(itemA.key), [itemA.key]);
  assert.deepEqual(
    collectNavSyncKeys([
      { kind: "item", item: itemA },
      { kind: "item", item: itemA },
      { kind: "item", item: itemB },
    ]),
    [itemA.key, itemB.key],
  );
  assert.deepEqual(collectNavSyncKeys(undefined), []);

  const empty = createHarness({});
  await empty.controller.copyFilter([]);
  assert.equal(empty.ui.calls.clipboard.length, 0);
  assert.match(empty.ui.calls.infos[0].message, /Select a NAV Sync group or object/);
});

test("selectBase loads base refs, persists selection and refreshes tree", async () => {
  const refs = {
    configuredRef: "refs/heads/main",
    autoRef: "main",
    branches: [
      { ref: "refs/heads/main", name: "main", remote: false },
      { ref: "refs/heads/develop", name: "develop", remote: false },
      { ref: "refs/remotes/origin/main", name: "origin/main", remote: true },
    ],
  };
  let pickItem;
  const harness = createHarness(
    { [navSyncMethods.baseRefs]: refs },
    {
      ui: {
        pick: (items, options) => {
          assert.equal(options.canPickMany, undefined);
          assert.match(options.placeHolder, /base branch/i);
          return items.find(item => item.label === pickItem);
        },
      },
    },
  );

  pickItem = "develop";
  await harness.controller.selectBase();
  assert.equal(harness.requests.length, 1);
  assert.equal(harness.requests[0].method, navSyncMethods.baseRefs);
  assert.deepEqual(harness.requests[0].params, { workspaceUri: WORKSPACE });
  assert.match(harness.ui.calls.quickPicks[0].items[0].label, /^Auto \(main\)/);
  assert.deepEqual(harness.baseStore.get(WORKSPACE), { kind: "ref", ref: "refs/heads/develop" });
  assert.equal(harness.refreshes.length, 1);
  assert.equal(harness.ui.calls.errors.length, 0);

  pickItem = "Auto (main)";
  await harness.controller.selectBase();
  assert.equal(harness.requests.length, 2);
  assert.deepEqual(harness.requests[1].params, {
    workspaceUri: WORKSPACE,
  });
  assert.deepEqual(harness.baseStore.get(WORKSPACE), { kind: "auto" });
  assert.equal(harness.refreshes.length, 2);

  const cancelled = createHarness(
    { [navSyncMethods.baseRefs]: refs },
    { ui: { pick: () => undefined } },
  );
  await cancelled.controller.selectBase();
  assert.deepEqual(cancelled.baseStore.get(WORKSPACE), { kind: "project" });
  assert.equal(cancelled.refreshes.length, 0);

  const failed = createHarness({
    [navSyncMethods.baseRefs]: {
      error: Object.assign(new Error("no git"), { data: { code: "INVALID_GIT" } }),
    },
  });
  await failed.controller.selectBase();
  assert.equal(failed.ui.calls.errors.length, 1);
  assert.match(failed.ui.calls.errors[0], /INVALID_GIT/);
  assert.equal(failed.refreshes.length, 0);
});

test("checkChanges sends one check request with the stored base selection and workspace root", async () => {
  const response = { checked: 2, diagnostics: 0, errors: 0, message: "Checked 2 objects: no diagnostics." };

  const project = createHarness({ [navSyncMethods.check]: response });
  await project.controller.checkChanges();
  assert.equal(project.requests.length, 1);
  assert.equal(project.requests[0].method, navSyncMethods.check);
  assert.deepEqual(project.requests[0].params, { workspaceUri: WORKSPACE });
  assert.deepEqual(project.ui.calls.progress, ["Проверка изменений…"]);

  const auto = createHarness({ [navSyncMethods.check]: response });
  await auto.baseStore.set(WORKSPACE, { kind: "auto" });
  await auto.controller.checkChanges();
  assert.equal(auto.requests.length, 1);
  assert.deepEqual(auto.requests[0].params, { workspaceUri: WORKSPACE, autoBase: true });

  const explicit = createHarness({ [navSyncMethods.check]: response });
  await explicit.baseStore.set(WORKSPACE, { kind: "ref", ref: "refs/heads/develop" });
  await explicit.controller.checkChanges();
  assert.equal(explicit.requests.length, 1);
  assert.deepEqual(explicit.requests[0].params, { workspaceUri: WORKSPACE, baseRef: "refs/heads/develop" });
  assert.equal(explicit.refreshes.length, 0);
});

test("checkChanges shows the server message and opens Problems only when diagnostics exist", async () => {
  const clean = createHarness({
    [navSyncMethods.check]: { checked: 2, diagnostics: 0, errors: 0, message: "Checked 2 objects: no diagnostics." },
  });
  await clean.controller.checkChanges();
  assert.deepEqual(clean.ui.calls.infos.map(info => info.message), ["Checked 2 objects: no diagnostics."]);
  assert.deepEqual(clean.ui.calls.executed, []);
  assert.equal(clean.ui.calls.warnings.length, 0);
  assert.equal(clean.ui.calls.errors.length, 0);

  const found = createHarness({
    [navSyncMethods.check]: { checked: 2, diagnostics: 4, errors: 0, message: "Checked 2 objects: 4 diagnostics." },
  });
  await found.controller.checkChanges();
  assert.deepEqual(found.ui.calls.infos.map(info => info.message), ["Checked 2 objects: 4 diagnostics."]);
  assert.deepEqual(found.ui.calls.executed, [{ command: "workbench.actions.view.problems", args: [] }]);
  assert.equal(found.ui.calls.warnings.length, 0);
  assert.equal(found.ui.calls.errors.length, 0);
  assert.equal(found.refreshes.length, 0);
});

test("checkChanges treats check errors as a warning, never as success", async () => {
  const warned = createHarness({
    [navSyncMethods.check]: { checked: 3, diagnostics: 2, errors: 2, message: "Checked 3 objects: 2 errors." },
  });
  await warned.controller.checkChanges();
  assert.equal(warned.ui.calls.infos.length, 0);
  assert.deepEqual(warned.ui.calls.warnings.map(warning => warning.message), ["Checked 3 objects: 2 errors."]);
  assert.deepEqual(warned.ui.calls.executed, [{ command: "workbench.actions.view.problems", args: [] }]);
});

test("checkChanges reports an empty selection as a clean result without opening Problems", async () => {
  const empty = createHarness({
    [navSyncMethods.check]: { checked: 0, diagnostics: 0, errors: 0, message: "No changes to check." },
  });
  await empty.controller.checkChanges();
  assert.deepEqual(empty.ui.calls.infos.map(info => info.message), ["No changes to check."]);
  assert.deepEqual(empty.ui.calls.executed, []);
  assert.equal(empty.ui.calls.warnings.length, 0);
  assert.equal(empty.ui.calls.errors.length, 0);
});

test("checkChanges reports request failures and invalid responses without a success message", async () => {
  const failed = createHarness({
    [navSyncMethods.check]: {
      error: Object.assign(new Error("boom"), { data: { code: "INVALID_GIT" } }),
    },
  });
  await failed.controller.checkChanges();
  assert.equal(failed.ui.calls.errors.length, 1);
  assert.match(failed.ui.calls.errors[0], /INVALID_GIT: boom/);
  assert.equal(failed.ui.calls.infos.length, 0);
  assert.equal(failed.ui.calls.warnings.length, 0);
  assert.deepEqual(failed.ui.calls.executed, []);

  await failed.controller.checkChanges();
  assert.equal(failed.requests.length, 2);

  const invalid = createHarness({ [navSyncMethods.check]: { checked: 1, diagnostics: 0, errors: 0 } });
  await invalid.controller.checkChanges();
  assert.equal(invalid.ui.calls.errors.length, 1);
  assert.match(invalid.ui.calls.errors[0], /Некорректный ответ сервера/);
  assert.equal(invalid.ui.calls.infos.length, 0);
});

test("checkChanges without a workspace folder sends no request", async () => {
  const harness = createHarness({}, { workspaceUri: null });
  await harness.controller.checkChanges();
  assert.equal(harness.requests.length, 0);
  assert.equal(harness.ui.calls.progress.length, 0);
  assert.equal(harness.ui.calls.infos.length, 1);
  assert.match(harness.ui.calls.infos[0].message, /Open a workspace folder/);
  assert.deepEqual(harness.ui.calls.executed, []);
});

test("checkChanges ignores a second click while a check is running", async () => {
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const harness = createHarness({
    [navSyncMethods.check]: async () => {
      await gate;
      return { checked: 1, diagnostics: 0, errors: 0, message: "Checked 1 object: no diagnostics." };
    },
  });
  const first = harness.controller.checkChanges();
  const second = harness.controller.checkChanges();
  await second;
  assert.equal(harness.requests.length, 1);
  assert.equal(harness.ui.calls.progress.length, 1);
  assert.equal(harness.ui.calls.infos.length, 0);

  release();
  await first;
  assert.equal(harness.requests.length, 1);
  assert.equal(harness.ui.calls.infos.length, 1);
  assert.deepEqual(harness.ui.calls.executed, []);

  await harness.controller.checkChanges();
  assert.equal(harness.requests.length, 2);
});

test("stale list results after workspace changes, including A->B->A, open no picker and send no run", async () => {
  const item = makeItem("Table", 1);
  for (const roundTrip of [false, true]) {
    let harness;
    harness = createHarness(
      {
        [navSyncMethods.list]: () => {
          switchWorkspace(harness, OTHER_WORKSPACE);
          if (roundTrip) switchWorkspace(harness, WORKSPACE);
          return { status: STATUS, mode: "importBranch", items: [item] };
        },
        [navSyncMethods.run]: runResult("importBranch", 1),
      },
      { ui: { pick: (items) => items } },
    );
    await harness.controller.importBranch();
    assert.equal(harness.requests.length, 1);
    assert.equal(harness.requests[0].method, navSyncMethods.list);
    assert.deepEqual(harness.requests[0].params, {
      workspaceUri: WORKSPACE,
      mode: "importBranch",
    });
    assert.equal(harness.ui.calls.quickPicks.length, 0);
    assert.equal(harness.ui.calls.progress.length, 0);
    assert.equal(harness.ui.calls.infos.length, 0);
    assert.equal(harness.ui.calls.warnings.length, 0);
    assert.equal(harness.ui.calls.errors.length, 0);
    assert.equal(harness.refreshes.length, 0);
  }

  let failed;
  failed = createHarness({
    [navSyncMethods.list]: () => {
      switchWorkspace(failed, OTHER_WORKSPACE);
      throw Object.assign(new Error("stale git failure"), { data: { code: "INVALID_GIT" } });
    },
  });
  await failed.controller.importBranch();
  assert.equal(failed.requests.length, 1);
  assert.equal(failed.ui.calls.quickPicks.length, 0);
  assert.equal(failed.ui.calls.infos.length, 0);
  assert.equal(failed.ui.calls.errors.length, 0);
  assert.equal(failed.refreshes.length, 0);
});

test("folder change during picker or modal confirmation never sends run", async () => {
  const dbModified = makeItem("Page", 18, {
    warning: "DB_MODIFIED",
    dbModified: true,
  });
  let picked;
  picked = createHarness(
    {
      [navSyncMethods.list]: { status: STATUS, mode: "importBranch", items: [dbModified] },
      [navSyncMethods.run]: runResult("importBranch", 1),
    },
    {
      ui: {
        pick: (items) => {
          switchWorkspace(picked, OTHER_WORKSPACE);
          return items;
        },
        warning: () => "Overwrite",
      },
    },
  );
  await picked.controller.importBranch();
  assert.equal(picked.requests.length, 1);
  assert.equal(picked.requests[0].method, navSyncMethods.list);
  assert.deepEqual(picked.requests[0].params, {
    workspaceUri: WORKSPACE,
    mode: "importBranch",
  });
  assert.equal(picked.ui.calls.quickPicks.length, 1);
  assert.equal(picked.ui.calls.warnings.length, 0);
  assert.equal(picked.ui.calls.progress.length, 0);
  assert.equal(picked.ui.calls.infos.length, 0);
  assert.equal(picked.ui.calls.errors.length, 0);
  assert.equal(picked.refreshes.length, 0);

  let confirmed;
  confirmed = createHarness(
    {
      [navSyncMethods.list]: { status: STATUS, mode: "importBranch", items: [dbModified] },
      [navSyncMethods.run]: runResult("importBranch", 1),
    },
    {
      ui: {
        pick: (items) => items,
        warning: () => {
          switchWorkspace(confirmed, OTHER_WORKSPACE);
          switchWorkspace(confirmed, WORKSPACE);
          return "Overwrite";
        },
      },
    },
  );
  await confirmed.controller.importBranch();
  assert.equal(confirmed.requests.length, 1);
  assert.equal(confirmed.requests[0].method, navSyncMethods.list);
  assert.deepEqual(confirmed.requests[0].params, {
    workspaceUri: WORKSPACE,
    mode: "importBranch",
  });
  assert.equal(confirmed.ui.calls.quickPicks.length, 1);
  assert.equal(confirmed.ui.calls.warnings.length, 1);
  assert.equal(
    confirmed.ui.calls.warnings[0].message,
    "1 selected object(s) are Modified in NAV DB. Overwrite?",
  );
  assert.equal(confirmed.ui.calls.progress.length, 0);
  assert.equal(confirmed.ui.calls.infos.length, 0);
  assert.equal(confirmed.ui.calls.errors.length, 0);
  assert.equal(confirmed.refreshes.length, 0);
});

test("folder change during exportById input sends no run and shows no stale error", async () => {
  let harness;
  harness = createHarness(
    { [navSyncMethods.run]: runResult("exportById", 1) },
    {
      ui: {
        input: () => {
          switchWorkspace(harness, OTHER_WORKSPACE);
          return "Table 1";
        },
      },
    },
  );
  await harness.controller.exportById();
  assert.equal(harness.requests.length, 0);
  assert.equal(harness.ui.calls.inputs.length, 1);
  assert.equal(harness.ui.calls.progress.length, 0);
  assert.equal(harness.ui.calls.infos.length, 0);
  assert.equal(harness.ui.calls.warnings.length, 0);
  assert.equal(harness.ui.calls.errors.length, 0);
  assert.equal(harness.refreshes.length, 0);
});

test("folder change before withProgress callback aborts run and check requests", async () => {
  const table = makeItem("Table", 1);
  let runHarness;
  runHarness = createHarness(
    {
      [navSyncMethods.list]: { status: STATUS, mode: "exportModified", items: [table] },
      [navSyncMethods.run]: runResult("exportModified", 1),
    },
    {
      ui: {
        pick: (items) => items,
        withProgress: async (title, task) => {
          assert.equal(title, "Export Modified Objects...");
          switchWorkspace(runHarness, OTHER_WORKSPACE);
          return task();
        },
      },
    },
  );
  await runHarness.controller.exportModified();
  assert.equal(runHarness.requests.length, 1);
  assert.equal(runHarness.requests[0].method, navSyncMethods.list);
  assert.deepEqual(runHarness.requests[0].params, {
    workspaceUri: WORKSPACE,
    mode: "exportModified",
  });
  assert.deepEqual(runHarness.ui.calls.progress, ["Export Modified Objects..."]);
  assert.equal(runHarness.ui.calls.infos.length, 0);
  assert.equal(runHarness.ui.calls.warnings.length, 0);
  assert.equal(runHarness.ui.calls.errors.length, 0);
  assert.equal(runHarness.refreshes.length, 0);

  let checkHarness;
  checkHarness = createHarness(
    {
      [navSyncMethods.check]: {
        checked: 1,
        diagnostics: 1,
        errors: 0,
        message: "Must not run.",
      },
    },
    {
      ui: {
        withProgress: async (title, task) => {
          assert.equal(title, "Проверка изменений…");
          switchWorkspace(checkHarness, OTHER_WORKSPACE);
          return task();
        },
      },
    },
  );
  await checkHarness.controller.checkChanges();
  assert.equal(checkHarness.requests.length, 0);
  assert.deepEqual(checkHarness.ui.calls.progress, ["Проверка изменений…"]);
  assert.deepEqual(checkHarness.ui.calls.executed, []);
  assert.equal(checkHarness.ui.calls.infos.length, 0);
  assert.equal(checkHarness.ui.calls.warnings.length, 0);
  assert.equal(checkHarness.ui.calls.errors.length, 0);
});

test("a run result is still reported after a folder change once the request was sent", async () => {
  const table = makeItem("Table", 1);
  let harness;
  harness = createHarness(
    {
      [navSyncMethods.list]: { status: STATUS, mode: "exportModified", items: [table] },
      [navSyncMethods.run]: () => {
        switchWorkspace(harness, OTHER_WORKSPACE);
        return runResult("exportModified", 1);
      },
    },
    { ui: { pick: (items) => items } },
  );
  await harness.controller.exportModified();
  assert.equal(harness.requests.length, 2);
  assert.equal(harness.requests[1].method, navSyncMethods.run);
  assert.deepEqual(harness.requests[1].params, {
    workspaceUri: WORKSPACE,
    mode: "exportModified",
    keys: [{ type: "Table", id: 1 }],
  });
  assert.equal(harness.ui.calls.infos.length, 1);
  assert.match(harness.ui.calls.infos[0].message, /Exported 1\/1 objects/);
  assert.equal(harness.ui.calls.errors.length, 0);
  assert.equal(harness.refreshes.length, 1);
});

test("selectBase ignores stale refs, errors or choices after folder changes", async () => {
  const refs = {
    configuredRef: "refs/heads/main",
    autoRef: "main",
    branches: [
      { ref: "refs/heads/main", name: "main", remote: false },
      { ref: "refs/heads/develop", name: "develop", remote: false },
    ],
  };
  let refsHarness;
  refsHarness = createHarness(
    {
      [navSyncMethods.baseRefs]: () => {
        switchWorkspace(refsHarness, OTHER_WORKSPACE);
        return refs;
      },
    },
    { ui: { pick: (items) => items.find(item => item.label === "develop") } },
  );
  await refsHarness.controller.selectBase();
  assert.equal(refsHarness.requests.length, 1);
  assert.equal(refsHarness.requests[0].method, navSyncMethods.baseRefs);
  assert.deepEqual(refsHarness.requests[0].params, { workspaceUri: WORKSPACE });
  assert.equal(refsHarness.ui.calls.quickPicks.length, 0);
  assert.deepEqual(refsHarness.baseStore.get(WORKSPACE), { kind: "project" });
  assert.deepEqual(refsHarness.baseStore.get(OTHER_WORKSPACE), { kind: "project" });
  assert.equal(refsHarness.refreshes.length, 0);
  assert.equal(refsHarness.ui.calls.errors.length, 0);

  let pickHarness;
  pickHarness = createHarness(
    { [navSyncMethods.baseRefs]: refs },
    {
      ui: {
        pick: (items) => {
          switchWorkspace(pickHarness, OTHER_WORKSPACE);
          switchWorkspace(pickHarness, WORKSPACE);
          return items.find(item => item.label === "develop");
        },
      },
    },
  );
  await pickHarness.controller.selectBase();
  assert.equal(pickHarness.requests.length, 1);
  assert.equal(pickHarness.requests[0].method, navSyncMethods.baseRefs);
  assert.deepEqual(pickHarness.requests[0].params, { workspaceUri: WORKSPACE });
  assert.equal(pickHarness.ui.calls.quickPicks.length, 1);
  assert.deepEqual(pickHarness.baseStore.get(WORKSPACE), { kind: "project" });
  assert.deepEqual(pickHarness.baseStore.get(OTHER_WORKSPACE), { kind: "project" });
  assert.equal(pickHarness.refreshes.length, 0);
  assert.equal(pickHarness.ui.calls.errors.length, 0);

  let failed;
  failed = createHarness({
    [navSyncMethods.baseRefs]: () => {
      switchWorkspace(failed, OTHER_WORKSPACE);
      throw Object.assign(new Error("stale git failure"), { data: { code: "INVALID_GIT" } });
    },
  });
  await failed.controller.selectBase();
  assert.equal(failed.requests.length, 1);
  assert.equal(failed.ui.calls.quickPicks.length, 0);
  assert.equal(failed.ui.calls.errors.length, 0);
  assert.equal(failed.refreshes.length, 0);
});

test("showDiff suppresses stale diffs after folder changes and preserves explicit workspaceUri", async () => {
  const item = makeItem("Codeunit", 50000);
  let stale;
  stale = createHarness({
    [navSyncMethods.diff]: () => {
      switchWorkspace(stale, OTHER_WORKSPACE);
      return { key: item.key, path: "src/codeunit50000.txt", file: "FILE", db: "DB", base: "BASE" };
    },
  });
  assert.equal(await stale.controller.showDiff(item), false);
  assert.equal(stale.requests.length, 1);
  assert.equal(stale.requests[0].method, navSyncMethods.diff);
  assert.deepEqual(stale.requests[0].params, {
    workspaceUri: WORKSPACE,
    key: item.key,
  });
  assert.equal(stale.ui.calls.contents.size, 0);
  assert.equal(stale.ui.calls.executed.length, 0);
  assert.equal(stale.ui.calls.infos.length, 0);
  assert.equal(stale.ui.calls.errors.length, 0);

  let roundTrip;
  roundTrip = createHarness({
    [navSyncMethods.diff]: () => {
      switchWorkspace(roundTrip, OTHER_WORKSPACE);
      switchWorkspace(roundTrip, WORKSPACE);
      return { key: item.key, path: "", file: "", db: "DB", base: "" };
    },
  });
  assert.equal(await roundTrip.controller.showDiff(item), false);
  assert.equal(roundTrip.requests.length, 1);
  assert.equal(roundTrip.ui.calls.contents.size, 0);
  assert.equal(roundTrip.ui.calls.executed.length, 0);
  assert.equal(roundTrip.ui.calls.errors.length, 0);

  const explicitWorkspace = "file:///D:/project";
  const explicitBaseStore = createMemoryBaseStore({
    [explicitWorkspace]: JSON.stringify({ kind: "ref", ref: "refs/heads/develop" }),
  });
  const explicit = createHarness(
    {
      [navSyncMethods.diff]: {
        key: item.key,
        path: "",
        file: "",
        db: "EXPLICIT DB",
        base: "",
      },
    },
    { workspaceUri: OTHER_WORKSPACE, baseStore: explicitBaseStore },
  );
  assert.equal(
    await explicit.controller.showDiff({ ...item, workspaceUri: explicitWorkspace }),
    true,
  );
  assert.equal(explicit.requests.length, 1);
  assert.equal(explicit.requests[0].method, navSyncMethods.diff);
  assert.deepEqual(explicit.requests[0].params, {
    workspaceUri: explicitWorkspace,
    baseRef: "refs/heads/develop",
    key: item.key,
  });
  assert.equal(explicit.ui.calls.executed.length, 1);
  assert.equal(explicit.ui.calls.executed[0].command, "vscode.open");
  const opened = explicit.ui.calls.executed[0].args[0];
  assert.equal(opened.query, `src=${encodeURIComponent(explicitWorkspace)}&navSync=1`);
  assert.equal(explicit.ui.calls.contents.get(opened.toString()), "EXPLICIT DB");
  assert.equal(explicit.ui.calls.errors.length, 0);
});

test("checkChanges suppresses stale Problems and messages after folder changes", async () => {
  let stale;
  stale = createHarness({
    [navSyncMethods.check]: () => {
      switchWorkspace(stale, OTHER_WORKSPACE);
      return {
        checked: 2,
        diagnostics: 3,
        errors: 0,
        message: "Checked 2 objects: 3 diagnostics.",
      };
    },
  });
  await stale.controller.checkChanges();
  assert.equal(stale.requests.length, 1);
  assert.equal(stale.requests[0].method, navSyncMethods.check);
  assert.deepEqual(stale.requests[0].params, { workspaceUri: WORKSPACE });
  assert.deepEqual(stale.ui.calls.progress, ["Проверка изменений…"]);
  assert.deepEqual(stale.ui.calls.executed, []);
  assert.equal(stale.ui.calls.infos.length, 0);
  assert.equal(stale.ui.calls.warnings.length, 0);
  assert.equal(stale.ui.calls.errors.length, 0);

  let failed;
  failed = createHarness({
    [navSyncMethods.check]: () => {
      switchWorkspace(failed, OTHER_WORKSPACE);
      throw Object.assign(new Error("stale failure"), { data: { code: "INVALID_GIT" } });
    },
  });
  await failed.controller.checkChanges();
  assert.equal(failed.requests.length, 1);
  assert.deepEqual(failed.ui.calls.executed, []);
  assert.equal(failed.ui.calls.infos.length, 0);
  assert.equal(failed.ui.calls.warnings.length, 0);
  assert.equal(failed.ui.calls.errors.length, 0);
});

test("controller remains compatible without optional getWorkspaceGeneration", async () => {
  const table = makeItem("Table", 1);
  const harness = createHarness(
    {
      [navSyncMethods.list]: { status: STATUS, mode: "exportModified", items: [table] },
      [navSyncMethods.run]: runResult("exportModified", 1),
    },
    { ui: { pick: (items) => items } },
  );
  delete harness.deps.getWorkspaceGeneration;
  await harness.controller.exportModified();
  assert.equal(harness.requests.length, 2);
  assert.equal(harness.requests[1].method, navSyncMethods.run);
  assert.deepEqual(harness.requests[1].params, {
    workspaceUri: WORKSPACE,
    mode: "exportModified",
    keys: [{ type: "Table", id: 1 }],
  });
  assert.equal(harness.ui.calls.infos.length, 1);
  assert.match(harness.ui.calls.infos[0].message, /Exported 1\/1 objects/);
  assert.equal(harness.refreshes.length, 1);
});

test("package.json exposes only lean v2 NAV Sync commands and extension.ts wires them", () => {
  const pkgPath = path.join(__dirname, "..", "package.json");
  const raw = fs.readFileSync(pkgPath, "utf8");
  const pkg = JSON.parse(raw);
  const extensionSource = fs.readFileSync(
    path.join(__dirname, "..", "src", "extension.ts"),
    "utf8",
  );

  assert.deepEqual(navSyncMethods, {
    status: "prereviewcal/navSyncStatus",
    baseRefs: "prereviewcal/navSyncBaseRefs",
    summary: "prereviewcal/navSyncSummary",
    list: "prereviewcal/navSyncList",
    run: "prereviewcal/navSyncRun",
    diff: "prereviewcal/navSyncDiff",
    check: "prereviewcal/navSyncCheck",
  });

  const expectedTitles = {
    "prereviewcal.navSync.importBranch": "PreReviewCAL: NAV: Import Branch Changes…",
    "prereviewcal.navSync.restoreBase": "PreReviewCAL: NAV: Restore from Base Branch…",
    "prereviewcal.navSync.exportModified": "PreReviewCAL: NAV: Export Modified Objects…",
    "prereviewcal.navSync.exportById": "PreReviewCAL: NAV: Export Object by Type + ID…",
    "prereviewcal.navSync.compileExisting": "PreReviewCAL: NAV: Compile Uncompiled Objects…",
    "prereviewcal.navSync.createLocalConfig": "PreReviewCAL: NAV Sync: Create .prereviewcal.local.json",
    "prereviewcal.navSync.selectBase": "PreReviewCAL: NAV: Select Base Branch…",
    "prereviewcal.navSync.checkChanges": "Проверить изменения",
    "prereviewcal.navSync.refresh": "PreReviewCAL: NAV Sync: Refresh",
    "prereviewcal.navSync.diff": "PreReviewCAL: NAV Sync: Show Diff",
    "prereviewcal.navSync.copyFilter": "PreReviewCAL: NAV: Copy ID Filter",
  };
  const navSyncCommands = (pkg.contributes.commands ?? [])
    .filter(command => command.command.startsWith("prereviewcal.navSync."));
  assert.deepEqual(
    navSyncCommands.map(command => command.command).sort(),
    Object.keys(expectedTitles).sort(),
  );
  for (const command of navSyncCommands) {
    assert.equal(command.title, expectedTitles[command.command]);
  }
  assert.equal(
    pkg.contributes.commands.find(c => c.command === "prereviewcal.navSync.selectBase").icon,
    "$(git-branch)",
  );
  assert.equal(
    pkg.contributes.commands.find(c => c.command === "prereviewcal.navSync.refresh").icon,
    "$(refresh)",
  );
  assert.equal(
    pkg.contributes.commands.find(c => c.command === "prereviewcal.navSync.diff").icon,
    "$(diff)",
  );

  for (const removed of [
    "clearModified",
    "switchBranch",
    "compareBranch",
    "exportChanged",
    "restoreBackup",
    "navSync.history",
    "navSync.menu",
  ]) {
    assert.equal(raw.includes(removed), false, `removed v1 command still present: ${removed}`);
    assert.equal(extensionSource.includes(removed), false);
  }

  assert.deepEqual(pkg.contributes.views.scm, [{
    id: "prereviewcal.navSync",
    name: "NAV Sync",
    contextualTitle: "PreReviewCAL NAV Sync",
  }]);
  assert.ok(pkg.activationEvents.includes("onView:prereviewcal.navSync"));

  const titleMenu = pkg.contributes.menus["view/title"];
  const createConfig = "prereviewcal.navSync.createLocalConfig";
  assert.equal(navSyncCommands.find(c => c.command === createConfig).icon, "$(new-file)");
  const createButton = titleMenu.find(item => item.command === createConfig);
  assert.equal(createButton.when, "view == prereviewcal.navSync && prereviewcal.navSync.localConfigMissing");
  assert.match(createButton.group, /^navigation/);
  assert.equal(pkg.contributes.menus.commandPalette.find(item => item.command === createConfig).when, "false");
  for (const command of ["prereviewcal.navSync.selectBase", "prereviewcal.navSync.refresh"]) {
    const entry = titleMenu.find(item => item.command === command);
    assert.ok(entry, `missing view/title entry for ${command}`);
    assert.match(entry.when, /view == prereviewcal\.navSync/);
  }

  const itemMenu = pkg.contributes.menus["view/item/context"];
  const diffMenu = itemMenu.find(item => item.command === "prereviewcal.navSync.diff");
  assert.ok(diffMenu);
  assert.equal(diffMenu.group, "inline");
  for (const group of ["branchChanges", "modified", "uncompiled"]) {
    assert.ok(diffMenu.when.includes(`viewItem == navSyncItem.${group}`));
  }
  for (const action of [
    "importBranch",
    "restoreBase",
    "exportModified",
    "compileExisting",
    "copyFilter",
  ]) {
    const command = `prereviewcal.navSync.${action}`;
    const entry = itemMenu.find(item => item.command === command);
    assert.ok(entry, `missing view/item/context entry for ${command}`);
    assert.match(entry.when, /view == prereviewcal\.navSync/);
    assert.match(entry.when, /viewItem == navSyncGroup\./);
    assert.match(entry.when, /viewItem == navSyncItem\./);
  }

  const palette = pkg.contributes.menus.commandPalette ?? [];
  const hiddenDiff = palette.find(item => item.command === "prereviewcal.navSync.diff");
  assert.ok(hiddenDiff);
  assert.equal(hiddenDiff.when, "false");

  for (const command of Object.keys(expectedTitles)) {
    assert.ok(
      extensionSource.includes(`registerCommand("${command}"`),
      `extension.ts does not register ${command}`,
    );
  }
  for (const symbol of [
    "createNavSyncController",
    "createNavSyncViewProvider",
    "createWorkspaceStateBaseStore",
    "collectNavSyncKeys",
    "baseSelectionToParams",
  ]) {
    assert.ok(extensionSource.includes(symbol), `extension.ts missing ${symbol}`);
  }
});
