const assert = require("node:assert/strict");
const { test } = require("node:test");
const {
  buildDidChangeWatchedFilesParams,
  createNavSyncWorkspaceSelector,
  forwardLocalConfigFileEvent,
  isPathInsideWorkspaceFolders,
  isPathOutsideWorkspaceFolders,
  localConfigFileChangeTypes,
  NAV_SYNC_WORKSPACE_URI_KEY,
} = require("../out/navSyncWorkspace.js");

const KEY = "prereviewcal.navSync.workspaceUri";
const CURRENT_DETAIL = "Current NAV Sync folder";
const DEV = { uri: "file:///C:/DEV/nav", name: "nav", path: "C:\\DEV\\nav" };
const TEST = { uri: "file:///C:/TEST/nav", name: "nav", path: "C:\\TEST\\nav" };
const OTHER = { uri: "file:///C:/DEV/other", name: "other", path: "C:\\DEV\\other" };

const flush = () => new Promise(resolve => setImmediate(resolve));

function setup({ folders = [DEV, TEST], stored, picker = () => undefined, onError, deferWrites = false, beforeWrite } = {}) {
  const store = new Map();
  if (stored !== undefined) {
    store.set(KEY, stored);
  }
  const env = {
    folders: [...folders],
    store,
    events: 0,
    writes: [],
    picks: [],
    pendingWrites: [],
  };
  const state = {
    get: key => store.get(key),
    update(key, value) {
      env.writes.push([key, value]);
      if (beforeWrite) return beforeWrite();
      const apply = () => {
        if (value === undefined) {
          store.delete(key);
        } else {
          store.set(key, value);
        }
      };
      if (!deferWrites) {
        apply();
        return Promise.resolve();
      }
      return new Promise(resolve => env.pendingWrites.push(() => {
        apply();
        resolve();
      }));
    },
  };
  const deps = {
    getFolders: () => env.folders,
    state,
    pick: async items => {
      env.picks.push(items);
      return picker(items);
    },
    onChange: () => {
      env.events += 1;
    },
  };
  if (onError !== undefined) {
    deps.onError = onError;
  }
  const selector = createNavSyncWorkspaceSelector(deps);
  return { selector, env };
}

test("restores the saved URI on creation without events or state writes", async () => {
  const { selector, env } = setup({ stored: TEST.uri });
  await flush();
  assert.equal(selector.current().uri, TEST.uri);
  assert.equal(selector.current().path, TEST.path);
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);
  assert.deepEqual(env.writes, []);
});

test("selection is saved and restored by a new selector with the same state", async () => {
  const { selector, env } = setup({ picker: items => items.find(item => item.uri === TEST.uri) });
  await selector.select();
  await flush();
  assert.deepEqual(env.writes, [[KEY, TEST.uri]]);
  assert.equal(env.store.get(KEY), TEST.uri);

  const restored = createNavSyncWorkspaceSelector({
    getFolders: () => env.folders,
    state: { get: key => env.store.get(key), update: () => Promise.resolve() },
    pick: async () => undefined,
    onChange: () => {
      throw new Error("restore must not emit events");
    },
  });
  assert.equal(restored.current().uri, TEST.uri);
  assert.equal(restored.generation(), 0);
});

test("folders with the same name are told apart by URI and path", async () => {
  const { selector, env } = setup({ stored: TEST.uri, picker: () => undefined });
  assert.equal(selector.current().uri, TEST.uri);
  assert.equal(selector.current().path, TEST.path);
  await selector.select();
  assert.deepEqual(env.picks[0], [
    { label: "nav", description: DEV.path, uri: DEV.uri },
    { label: "$(check) nav", description: TEST.path, uri: TEST.uri, detail: CURRENT_DETAIL },
  ]);
});

test("invalid stored values fall back to the first folder without events or writes", async () => {
  const invalid = [
    "file:///c:/DEV/nav",
    "file:///C:/DEV/nav/",
    "unknown",
    "",
    42,
    null,
    { uri: DEV.uri },
    [TEST.uri],
  ];
  for (const stored of invalid) {
    const { selector, env } = setup({ stored, folders: [TEST, DEV] });
    await flush();
    assert.equal(selector.current().uri, TEST.uri, `stored=${JSON.stringify(stored)}`);
    assert.equal(selector.generation(), 0);
    assert.equal(env.events, 0);
    assert.deepEqual(env.writes, []);
  }
});

test("empty folder list: no current folder, select does nothing, sync selects the first appearing folder", async () => {
  const { selector, env } = setup({ folders: [], stored: TEST.uri });
  assert.equal(selector.current(), undefined);
  assert.equal(selector.generation(), 0);
  await selector.select();
  assert.equal(env.picks.length, 0);
  selector.sync();
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);

  env.folders = [TEST, DEV];
  selector.sync();
  await flush();
  assert.equal(selector.current().uri, TEST.uri);
  assert.equal(selector.generation(), 1);
  assert.equal(env.events, 1);
  assert.deepEqual(env.writes, [[KEY, TEST.uri]]);
});

test("a single folder is still offered in the picker and can be re-selected without changes", async () => {
  const { selector, env } = setup({ folders: [DEV], picker: items => items[0] });
  await selector.select();
  assert.equal(env.picks.length, 1);
  assert.deepEqual(env.picks[0], [
    { label: "$(check) nav", description: DEV.path, uri: DEV.uri, detail: CURRENT_DETAIL },
  ]);
  assert.equal(selector.current().uri, DEV.uri);
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);
  assert.deepEqual(env.writes, []);
});

test("select shows names, paths and a visible mark on the current folder, then changes the URI once", async () => {
  const { selector, env } = setup({ picker: items => items.find(item => item.uri === TEST.uri) });
  await selector.select();
  await flush();
  assert.deepEqual(env.picks[0], [
    { label: "$(check) nav", description: DEV.path, uri: DEV.uri, detail: CURRENT_DETAIL },
    { label: "nav", description: TEST.path, uri: TEST.uri },
  ]);
  assert.equal(selector.current().uri, TEST.uri);
  assert.equal(selector.current().path, TEST.path);
  assert.equal(selector.generation(), 1);
  assert.equal(env.events, 1);
  assert.deepEqual(env.writes, [[KEY, TEST.uri]]);
  assert.equal(env.store.get(KEY), TEST.uri);
});

test("cancelled pick changes nothing", async () => {
  const { selector, env } = setup({ picker: () => undefined });
  await selector.select();
  await flush();
  assert.equal(selector.current().uri, DEV.uri);
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);
  assert.deepEqual(env.writes, []);
});

test("picking the current URI changes nothing", async () => {
  const { selector, env } = setup({ picker: items => items.find(item => item.uri === DEV.uri) });
  await selector.select();
  await flush();
  assert.equal(selector.current().uri, DEV.uri);
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);
  assert.deepEqual(env.writes, []);
});

test("generation grows only when the URI really changes", async () => {
  let next = TEST;
  const { selector, env } = setup({ picker: items => items.find(item => item.uri === next.uri) });
  await selector.select();
  assert.equal(selector.generation(), 1);
  selector.sync();
  assert.equal(selector.generation(), 1);
  next = DEV;
  await selector.select();
  assert.equal(selector.generation(), 2);
  await selector.select();
  assert.equal(selector.generation(), 2);
  assert.equal(selector.current().uri, DEV.uri);
  assert.equal(env.events, 2);
  await flush();
  assert.deepEqual(env.writes, [[KEY, TEST.uri], [KEY, DEV.uri]]);
});

test("sync keeps the current folder after reordering and adding folders", async () => {
  const { selector, env } = setup({ stored: TEST.uri });
  env.folders = [OTHER, TEST, DEV];
  selector.sync();
  env.folders = [DEV, OTHER, TEST];
  selector.sync();
  await flush();
  assert.equal(selector.current().uri, TEST.uri);
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);
  assert.deepEqual(env.writes, []);
});

test("sync replaces a removed current folder with the first remaining one and saves it", async () => {
  const { selector, env } = setup({ stored: TEST.uri });
  env.folders = [DEV];
  selector.sync();
  await flush();
  assert.equal(selector.current().uri, DEV.uri);
  assert.equal(selector.generation(), 1);
  assert.equal(env.events, 1);
  assert.deepEqual(env.writes, [[KEY, DEV.uri]]);
  assert.equal(env.store.get(KEY), DEV.uri);
});

test("sync with a removed current folder picks the first remaining folder, not the old position", async () => {
  const { selector, env } = setup({ stored: TEST.uri });
  env.folders = [OTHER, DEV];
  selector.sync();
  await flush();
  assert.equal(selector.current().uri, OTHER.uri);
  assert.equal(selector.generation(), 1);
  assert.deepEqual(env.writes, [[KEY, OTHER.uri]]);
});

test("removing the last folder clears the current folder and the saved URI", async () => {
  const { selector, env } = setup({ stored: TEST.uri });
  env.folders = [];
  selector.sync();
  await flush();
  assert.equal(selector.current(), undefined);
  assert.equal(selector.generation(), 1);
  assert.equal(env.events, 1);
  assert.deepEqual(env.writes, [[KEY, undefined]]);
  assert.equal(env.store.has(KEY), false);
});

test("sync with no folders and no current folder does nothing", async () => {
  const { selector, env } = setup({ folders: [] });
  selector.sync();
  await flush();
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);
  assert.deepEqual(env.writes, []);
});

test("stale pick: the picked folder disappeared while the picker was open", async () => {
  let release;
  const gate = new Promise(resolve => {
    release = resolve;
  });
  const { selector, env } = setup({
    folders: [DEV, TEST],
    picker: async items => {
      await gate;
      return items.find(item => item.uri === TEST.uri);
    },
  });
  const selecting = selector.select();
  env.folders = [DEV];
  selector.sync();
  release();
  await selecting;
  await flush();
  assert.equal(selector.current().uri, DEV.uri);
  assert.equal(selector.generation(), 0);
  assert.equal(env.events, 0);
  assert.deepEqual(env.writes, []);
});

test("stale pick: a newer selection made while the picker was open is not overridden", async () => {
  let release;
  const gate = new Promise(resolve => {
    release = resolve;
  });
  const { selector, env } = setup({
    folders: [DEV, TEST, OTHER],
    picker: async items => {
      await gate;
      return items.find(item => item.uri === OTHER.uri);
    },
  });
  const selecting = selector.select();
  env.folders = [TEST, OTHER];
  selector.sync();
  assert.equal(selector.current().uri, TEST.uri);
  assert.equal(selector.generation(), 1);
  release();
  await selecting;
  await flush();
  assert.equal(selector.current().uri, TEST.uri);
  assert.equal(selector.generation(), 1);
  assert.equal(env.events, 1);
  assert.deepEqual(env.writes, [[KEY, TEST.uri]]);
});

test("saves are applied in order, so the last change wins in the state", async () => {
  const { selector, env } = setup({
    deferWrites: true,
    picker: items => items.find(item => item.uri === TEST.uri),
  });
  await selector.select();
  env.folders = [DEV];
  selector.sync();
  await flush();
  assert.deepEqual(env.writes, [[KEY, TEST.uri]]);
  env.pendingWrites.shift()();
  await flush();
  assert.deepEqual(env.writes, [[KEY, TEST.uri], [KEY, DEV.uri]]);
  env.pendingWrites.shift()();
  await flush();
  assert.equal(env.store.get(KEY), DEV.uri);
  assert.equal(selector.current().uri, DEV.uri);
});

for (const handler of ["report", "absent", "throw"]) {
  test(`rejected save keeps the selection and handles errors with handler "${handler}"`, async () => {
    const errors = [];
    const failure = new Error("disk full");
    const { selector, env } = setup({
      picker: items => items[1],
      beforeWrite: () => Promise.reject(failure),
      onError: handler === "absent" ? undefined : error => {
        errors.push(error);
        if (handler === "throw") throw new Error("handler failed");
      },
    });
    await selector.select();
    // Node's test runner fails the test on any unhandled rejection.
    await flush();
    assert.deepEqual(errors, handler === "absent" ? [] : [failure]);
    assert.equal(selector.current().uri, TEST.uri);
    assert.equal(selector.generation(), 1);
    assert.equal(env.events, 1);
    assert.deepEqual(env.writes, [[KEY, TEST.uri]]);
  });
}

test("a synchronous throw from state.update is reported and later saves still run", async () => {
  const errors = [];
  const failure = new Error("store locked");
  const { selector, env } = setup({
    picker: items => items[1],
    beforeWrite: () => {
      if (env.writes.length === 1) throw failure;
      return Promise.resolve();
    },
    onError: error => errors.push(error),
  });
  await selector.select();
  await flush();
  assert.deepEqual(errors, [failure]);
  env.folders = [DEV];
  selector.sync();
  await flush();
  assert.deepEqual(env.writes, [[KEY, TEST.uri], [KEY, DEV.uri]]);
  assert.equal(env.events, 2);
  assert.equal(selector.generation(), 2);
});

test("the exported state key matches the documented workspaceState key", () => {
  assert.equal(NAV_SYNC_WORKSPACE_URI_KEY, KEY);
});

function forwardHarness({ uri, filePath, folderPaths, type, running = true }) {
  const sent = [];
  let refreshes = 0;
  const result = forwardLocalConfigFileEvent({
    uri,
    filePath,
    folderPaths,
    type,
    isRunning: () => running,
    sendNotification: (method, params) => sent.push({ method, params }),
    refresh: () => { refreshes += 1; },
  });
  return { result, sent, refreshes: () => refreshes };
}

test("parent .prereviewcal.local.json outside workspace folders forwards exact LSP change types", () => {
  assert.deepEqual(localConfigFileChangeTypes, { created: 1, changed: 2, deleted: 3 });
  const folderPaths = ["C:\\repo\\STR"];
  for (const [type, label] of [[1, "created"], [2, "changed"], [3, "deleted"]]) {
    const uri = "file:///C:/repo/.prereviewcal.local.json";
    const filePath = "C:\\repo\\.prereviewcal.local.json";
    assert.equal(isPathOutsideWorkspaceFolders(filePath, folderPaths), true, label);
    assert.deepEqual(buildDidChangeWatchedFilesParams(uri, filePath, type, folderPaths), {
      changes: [{ uri, type }],
    });
    const { result, sent, refreshes } = forwardHarness({ uri, filePath, folderPaths, type });
    assert.equal(result, true, label);
    assert.equal(refreshes(), 1, label);
    assert.deepEqual(sent, [{
      method: "workspace/didChangeWatchedFiles",
      params: { changes: [{ uri, type }] },
    }], label);
  }
});

test(".prereviewcal.local.json inside a workspace folder does not emit a duplicate forwarding", () => {
  const folderPaths = ["C:\\repo\\STR"];
  for (const filePath of [
    "C:\\repo\\STR\\.prereviewcal.local.json",
    "C:\\repo\\STR\\sub\\.prereviewcal.local.json",
    "c:\\REPO\\str\\.prereviewcal.local.json",
  ]) {
    assert.equal(isPathInsideWorkspaceFolders(filePath, folderPaths), true, filePath);
    assert.equal(isPathOutsideWorkspaceFolders(filePath, folderPaths), false, filePath);
    assert.equal(
      buildDidChangeWatchedFilesParams("file:///C:/repo/STR/.prereviewcal.local.json", filePath, 2, folderPaths),
      undefined,
      filePath,
    );
    const { result, sent, refreshes } = forwardHarness({
      uri: "file:///C:/repo/STR/.prereviewcal.local.json",
      filePath,
      folderPaths,
      type: localConfigFileChangeTypes.changed,
    });
    assert.equal(result, false, filePath);
    assert.deepEqual(sent, [], filePath);
    // The view still refreshes; only the duplicate LSP notification is suppressed.
    assert.equal(refreshes(), 1, filePath);
  }
});

test("sibling directory sharing a path prefix is outside, not inside, the workspace folder", () => {
  const folderPaths = ["C:\\repo\\STR"];
  const filePath = "C:\\repo\\STR2\\.prereviewcal.local.json";
  assert.equal(isPathInsideWorkspaceFolders(filePath, folderPaths), false);
  assert.equal(isPathOutsideWorkspaceFolders(filePath, folderPaths), true);
  const uri = "file:///C:/repo/STR2/.prereviewcal.local.json";
  assert.deepEqual(buildDidChangeWatchedFilesParams(uri, filePath, 1, folderPaths), {
    changes: [{ uri, type: 1 }],
  });
  const { result, sent, refreshes } = forwardHarness({
    uri, filePath, folderPaths, type: localConfigFileChangeTypes.created,
  });
  assert.equal(result, true);
  assert.equal(refreshes(), 1);
  assert.deepEqual(sent, [{
    method: "workspace/didChangeWatchedFiles",
    params: { changes: [{ uri, type: 1 }] },
  }]);
});

test("forwarding refreshes but sends nothing when the language client is not running", () => {
  const { result, sent, refreshes } = forwardHarness({
    uri: "file:///C:/repo/.prereviewcal.local.json",
    filePath: "C:\\repo\\.prereviewcal.local.json",
    folderPaths: ["C:\\repo\\STR"],
    type: localConfigFileChangeTypes.deleted,
    running: false,
  });
  assert.equal(result, false);
  assert.deepEqual(sent, []);
  assert.equal(refreshes(), 1);
});
