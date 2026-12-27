const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const {
  createNavSyncViewProvider,
  formatNavSyncHeader,
  navSyncViewGroups,
} = require("../out/navSyncView.js");
const { navSyncCommands, navSyncMethods } = require("../out/navSyncTypes.js");

const key = (type, id) => ({ type, id });
const status = (over = {}) => ({
  schemaVersion: 1,
  workspace: "C:\\work\\orders",
  server: "NAV-SERVER",
  database: "DEV_NAV",
  branch: "feature/orders",
  dbBranch: "mixed",
  baseRef: "master",
  baseTipSHA: "abc1234",
  headSHA: "def5678",
  revision: 2,
  ...over,
});
const action = (type, id, over = {}) => ({
  key: key(type, id),
  name: `Name ${id}`,
  path: `src/${type} ${id}.txt`,
  action: "import",
  code: "",
  message: "",
  selected: true,
  compiled: true,
  dbModified: false,
  compile: true,
  ...over,
});
const plan = (over = {}) => ({
  ...status(),
  planId: "plan-1",
  expires: "2026-12-26T01:00:00Z",
  request: { mode: "importBranch" },
  actions: [],
  canApply: true,
  ...over,
});

function harness(overrides = {}) {
  const calls = { requests: [], statusChanges: [] };
  const responses = overrides.responses ?? {};
  const provider = createNavSyncViewProvider({
    sendRequest: async (method, params) => {
      calls.requests.push({ method, params });
      const handler = responses[method];
      if (handler === undefined) {
        throw new Error(`unexpected request ${method}`);
      }
      return typeof handler === "function" ? handler(params) : handler;
    },
    getWorkspaceUri: () =>
      "workspaceUri" in overrides ? overrides.workspaceUri : "file:///C:/work/orders",
    getDirtyUris: () => overrides.dirtyUris ?? ["file:///dirty"],
    getBaseParams: overrides.getBaseParams,
    onStatusChange: (value, header) => calls.statusChanges.push({ value, header }),
  });
  return { provider, calls };
}

test("panel groups are lazy, cached and use list without requesting status", async () => {
  const branchActions = [action("Codeunit", 1), action("Table", 2, { code: "NEW_OBJECT" })];
  const { provider, calls } = harness({
    responses: {
      [navSyncMethods.list]: (params) => {
        assert.equal(params.workspaceUri, "file:///C:/work/orders");
        assert.deepEqual(params.dirtyUris, ["file:///dirty"]);
        return plan({ actions: params.request.mode === "importBranch" ? branchActions : [action("Page", 3)] });
      },
    },
  });

  const groups = await provider.getChildren();
  assert.deepEqual(
    groups.map((group) => group.label),
    navSyncViewGroups.map((group) => group.label),
  );
  assert.deepEqual(groups.map((group) => group.label), [
    "Branch Changes",
    "Modified in NAV",
    "Conflicts",
    "Uncompiled",
  ]);
  assert.equal(calls.requests.length, 0);
  assert.equal(provider.getTreeItem(groups[0]).collapsibleState, 1);

  const branchNodes = await provider.getChildren(groups[0]);
  assert.equal(calls.requests.length, 1);
  assert.equal(calls.requests[0].method, navSyncMethods.list);
  assert.deepEqual(calls.requests[0].params.request, { mode: "importBranch" });
  assert.equal(calls.requests.some((request) => request.method === navSyncMethods.status), false);
  assert.deepEqual(branchNodes.map((node) => node.label), [
    "Codeunit 1 Name 1",
    "Table 2 Name 2",
  ]);
  assert.equal(branchNodes[0].contextValue, "navSyncAction.branchChanges");
  assert.equal(branchNodes[0].workspaceUri, "file:///C:/work/orders");
  const item = provider.getTreeItem(branchNodes[0]);
  assert.equal(item.contextValue, "navSyncAction.branchChanges");
  assert.deepEqual(item.command, {
    command: navSyncCommands.diff,
    title: "Show Diff",
    arguments: [{
      workspaceUri: "file:///C:/work/orders",
      key: key("Codeunit", 1),
      action: "import",
    }],
  });
  assert.match(item.description, /import/);

  // Cached group does not issue another list request.
  await provider.getChildren(groups[0]);
  assert.equal(calls.requests.length, 1);

  const modifiedNodes = await provider.getChildren(groups[1]);
  const uncompiledNodes = await provider.getChildren(groups[3]);
  assert.equal(calls.requests.length, 3);
  assert.deepEqual(calls.requests[1].params.request, { mode: "exportModified" });
  assert.deepEqual(calls.requests[2].params.request, { mode: "compileExisting" });
  assert.equal(modifiedNodes.length, 1);
  assert.equal(uncompiledNodes.length, 1);
  assert.equal(calls.requests.some((request) => request.method === navSyncMethods.status), false);
});

test("conflicts group shows the last comparison/plan result and never calls the server", async () => {
  const { provider, calls } = harness();
  const groups = await provider.getChildren();
  const conflictsGroup = groups[2];
  let nodes = await provider.getChildren(conflictsGroup);
  assert.equal(nodes[0].kind, "placeholder");
  assert.match(nodes[0].label, /Run Compare Branch with DB or a plan/);
  assert.equal(calls.requests.length, 0);

  provider.setLastPlan(
    plan({
      actions: [
        action("Codeunit", 1, { selected: false, resolvable: true, code: "CONFLICT", message: "Both changed" }),
        action("Table", 2),
        action("Page", 3, { selected: false, code: "OBJECT_LOCKED", message: "Locked" }),
      ],
    }),
  );
  nodes = await provider.getChildren(conflictsGroup);
  assert.deepEqual(nodes.map((node) => node.action.key), [key("Codeunit", 1), key("Page", 3)]);
  assert.match(provider.getTreeItem(nodes[0]).description, /CONFLICT/);
  assert.match(provider.getTreeItem(nodes[0]).description, /Both changed/);
  assert.equal(provider.getTreeItem(conflictsGroup).description, "2");
  assert.equal(calls.requests.length, 0);

  provider.setLastPlan(plan({ actions: [action("Table", 2)] }));
  nodes = await provider.getChildren(conflictsGroup);
  assert.equal(nodes[0].kind, "placeholder");
  assert.match(nodes[0].label, /No conflicts/);
  assert.equal(calls.requests.length, 0);
});

test("header shows database, DBBranch and active Base; status refresh not called by group loads", async () => {
  assert.equal(formatNavSyncHeader(undefined), "NAV Sync");
  assert.equal(
    formatNavSyncHeader(status({ dbBranch: "unknown" })),
    "Base: master · DB: DEV_NAV · DB branch: unknown",
  );
  assert.equal(
    formatNavSyncHeader(status({ dbBranch: "mixed" })),
    "Base: master · DB: DEV_NAV · DB branch: mixed",
  );
  assert.equal(
    formatNavSyncHeader(status({ dbBranch: "mixed", baseRef: "refs/heads/A" })),
    "Base: A · DB: DEV_NAV · DB branch: mixed",
  );
  assert.equal(
    formatNavSyncHeader(status({ baseRef: "refs/remotes/origin/main" })),
    "Base: origin/main · DB: DEV_NAV · DB branch: mixed",
  );
  assert.equal(
    formatNavSyncHeader(status({ baseRef: "" })),
    "Base: unknown · DB: DEV_NAV · DB branch: mixed",
  );

  const { provider, calls } = harness({
    responses: {
      [navSyncMethods.status]: status({ dbBranch: "unknown" }),
    },
  });
  provider.setWorkspaceUri("file:///C:/work/orders");
  assert.equal(provider.getHeader(), "NAV Sync");
  const loaded = await provider.refreshStatus();
  assert.equal(loaded.dbBranch, "unknown");
  assert.equal(provider.getHeader(), "Base: master · DB: DEV_NAV · DB branch: unknown");
  assert.equal(calls.statusChanges.at(-1).header, "Base: master · DB: DEV_NAV · DB branch: unknown");
  assert.deepEqual(calls.requests, [
    { method: navSyncMethods.status, params: { workspaceUri: "file:///C:/work/orders" } },
  ]);
  provider.setStatus(status({ dbBranch: "mixed" }));
  assert.equal(provider.getHeader(), "Base: master · DB: DEV_NAV · DB branch: mixed");
  assert.equal(calls.statusChanges.at(-1).header, "Base: master · DB: DEV_NAV · DB branch: mixed");
});

test("errors become placeholders, are cached until refresh, and missing workspace does not request", async () => {
  const { provider, calls } = harness({
    responses: {
      [navSyncMethods.list]: () => {
        throw new Error("DB down");
      },
    },
  });
  const groups = await provider.getChildren();
  let nodes = await provider.getChildren(groups[0]);
  assert.equal(nodes[0].kind, "placeholder");
  assert.match(nodes[0].label, /Error: DB down/);
  await provider.getChildren(groups[0]);
  assert.equal(calls.requests.length, 1);
  assert.equal(provider.getTreeItem(groups[0]).description, "error");

  let changes = 0;
  const sub = provider.onDidChangeTreeData(() => {
    changes += 1;
  });
  provider.refresh();
  assert.equal(changes, 1);
  nodes = await provider.getChildren(groups[0]);
  assert.match(nodes[0].label, /Error: DB down/);
  assert.equal(calls.requests.length, 2);
  sub.dispose();

  const noWorkspace = harness({ workspaceUri: undefined });
  const emptyGroups = await noWorkspace.provider.getChildren();
  const noWsNodes = await noWorkspace.provider.getChildren(emptyGroups[0]);
  assert.equal(noWsNodes[0].kind, "placeholder");
  assert.match(noWsNodes[0].label, /Open a workspace folder/);
  assert.equal(noWorkspace.calls.requests.length, 0);
});

test("multiple selection, workspace changes, refresh and dispose clear cached state", async () => {
  const { provider, calls } = harness({
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1), action("Table", 2)] }),
    },
  });
  provider.setWorkspaceUri("file:///C:/work/orders");
  const groups = await provider.getChildren();
  const nodes = await provider.getChildren(groups[0]);
  provider.handleSelectionChange([nodes[0], nodes[1], nodes[1], groups[0]]);
  assert.deepEqual(provider.getSelectionKeys(), [key("Codeunit", 1), key("Table", 2)]);

  provider.setLastPlan(plan({ actions: [action("Codeunit", 1, { selected: false, resolvable: true, code: "CONFLICT" })] }));
  let changes = 0;
  const sub = provider.onDidChangeTreeData(() => {
    changes += 1;
  });
  provider.setWorkspaceUri("file:///C:/work/other");
  assert.equal(changes, 1);
  assert.deepEqual(provider.getSelectionKeys(), []);
  assert.equal(provider.getStatus(), undefined);
  assert.equal(provider.getHeader(), "NAV Sync");
  const conflicts = await provider.getChildren(groups[2]);
  assert.match(conflicts[0].label, /Run Compare Branch with DB or a plan/);

  await provider.getChildren(groups[0]);
  assert.equal(calls.requests.length, 2);
  // Group cache population also refreshes the group node itself (count/error badge).
  assert.equal(changes, 2);
  provider.refresh();
  assert.equal(changes, 3);
  await provider.getChildren(groups[0]);
  assert.equal(calls.requests.length, 3);

  provider.dispose();
  sub.dispose();
  assert.deepEqual(provider.getSelectionKeys(), []);
});

test("a late list cannot populate another worktree", async () => {
  let complete;
  const slow = new Promise(resolve => { complete = resolve; });
  const { provider } = harness({
    responses: {
      [navSyncMethods.list]: params => params.workspaceUri.endsWith("/orders")
        ? slow : plan({actions: [action("Table", 2)]}),
    },
  });
  const [group] = await provider.getChildren();
  const first = provider.getChildren(group);
  provider.setWorkspaceUri("file:///C:/work/next");
  const next = await provider.getChildren(group);
  complete(plan({ actions: [action("Table", 1)] }));
  await first;
  assert.equal(next[0].action.key.id, 2);
  assert.deepEqual(await provider.getChildren(group), next);
});

test("group load fires onDidChangeTreeData for the group node once when cached", async () => {
  const { provider } = harness({
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
    },
  });
  const events = [];
  const sub = provider.onDidChangeTreeData((node) => events.push(node));
  const groups = await provider.getChildren();
  const [nodes] = await Promise.all([
    provider.getChildren(groups[0]),
    provider.getChildren(groups[0]),
  ]);
  assert.equal(nodes.length, 1);
  assert.equal(events.length, 1);
  assert.equal(events[0], groups[0]);
  assert.equal(provider.getTreeItem(groups[0]).description, "1");

  await provider.getChildren(groups[0]);
  assert.equal(events.length, 1);

  await provider.getChildren(groups[1]);
  assert.equal(events.length, 2);
  assert.equal(events[1], groups[1]);

  provider.refresh();
  assert.equal(events.length, 3);
  await provider.getChildren(groups[0]);
  assert.equal(events.length, 4);
  assert.equal(events[3], groups[0]);
  sub.dispose();
});

test("group contextValue values match package.json view/item/context scoping", async () => {
  const { provider } = harness({
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
    },
  });
  const groups = await provider.getChildren();
  const branch = await provider.getChildren(groups[0]);
  const modified = await provider.getChildren(groups[1]);
  provider.setLastPlan(
    plan({
      request: { mode: "importBranch" },
      actions: [action("Codeunit", 1, { selected: false, resolvable: true, code: "CONFLICT" })],
    }),
    "file:///C:/work/orders",
  );
  const conflicts = await provider.getChildren(groups[2]);
  const uncompiled = await provider.getChildren(groups[3]);
  const expected = [
    [branch[0], "navSyncAction.branchChanges"],
    [modified[0], "navSyncAction.modified"],
    [conflicts[0], "navSyncAction.conflicts"],
    [uncompiled[0], "navSyncAction.uncompiled"],
  ];
  for (const [node, contextValue] of expected) {
    assert.equal(node.contextValue, contextValue);
    assert.equal(provider.getTreeItem(node).contextValue, contextValue);
  }

  const pkg = JSON.parse(
    fs.readFileSync(path.join(__dirname, "..", "package.json"), "utf8"),
  );
  const menu = pkg.contributes.menus["view/item/context"];
  const whenFor = (command) =>
    menu.filter((entry) => entry.command === command).map((entry) => entry.when).join(" || ");
  for (const suffix of ["branchChanges", "modified", "conflicts", "uncompiled"]) {
    assert.ok(whenFor(navSyncCommands.diff).includes(`viewItem == navSyncAction.${suffix}`));
    assert.ok(whenFor(navSyncCommands.copyFilter).includes(`viewItem == navSyncAction.${suffix}`));
  }
  assert.ok(
    whenFor(navSyncCommands.clearModified).includes("viewItem == navSyncAction.modified"),
  );
  assert.equal(
    whenFor(navSyncCommands.clearModified).includes("navSyncAction.branchChanges"),
    false,
  );
  assert.ok(
    whenFor(navSyncCommands.compileExisting).includes("viewItem == navSyncAction.uncompiled"),
  );
  assert.equal(
    whenFor(navSyncCommands.compileExisting).includes("navSyncAction.modified"),
    false,
  );
  assert.ok(
    whenFor(navSyncCommands.importBranch).includes("viewItem == navSyncAction.branchChanges"),
  );
  assert.equal(
    whenFor(navSyncCommands.importBranch).includes("navSyncAction.uncompiled"),
    false,
  );
  assert.ok(
    whenFor(navSyncCommands.exportModified).includes("viewItem == navSyncAction.modified"),
  );
  assert.equal(
    whenFor(navSyncCommands.exportModified).includes("navSyncAction.uncompiled"),
    false,
  );
});

test("Compare Branch with DB excludes one-sided FILE_CHANGED/DB_CHANGED from Conflicts", async () => {
  const { provider } = harness();
  const groups = await provider.getChildren();
  const conflictsGroup = groups[2];
  provider.setLastPlan(
    plan({
      request: { mode: "compareBranch" },
      actions: [
        action("Codeunit", 1, { selected: false, code: "FILE_CHANGED" }),
        action("Codeunit", 2, { selected: false, code: "DB_CHANGED" }),
        action("Codeunit", 3, { selected: false, resolvable: true, code: "CONFLICT", message: "both" }),
        action("Codeunit", 4, { selected: false, code: "OBJECT_LOCKED" }),
      ],
    }),
    "file:///C:/work/orders",
  );
  const nodes = await provider.getChildren(conflictsGroup);
  assert.deepEqual(nodes.map((node) => node.action.key), [
    key("Codeunit", 3),
    key("Codeunit", 4),
  ]);
  assert.equal(provider.getTreeItem(conflictsGroup).description, "2");

  provider.setLastPlan(
    plan({
      request: { mode: "importBranch" },
      actions: [action("Codeunit", 5, { selected: false, code: "FILE_CHANGED" })],
    }),
    "file:///C:/work/orders",
  );
  const importNodes = await provider.getChildren(conflictsGroup);
  assert.deepEqual(importNodes.map((node) => node.action.key), [key("Codeunit", 5)]);
});

test("setLastPlan captures file:// workspaceUri instead of lastPlan.workspace path", async () => {
  const { provider } = harness({ workspaceUri: undefined });
  const groups = await provider.getChildren();
  provider.setLastPlan(
    plan({
      workspace: "C:\\work\\orders",
      request: { mode: "importBranch" },
      actions: [
        action("Codeunit", 1, { selected: false, resolvable: true, code: "CONFLICT" }),
      ],
    }),
    "file:///C:/work/orders",
  );
  const nodes = await provider.getChildren(groups[2]);
  assert.equal(nodes[0].workspaceUri, "file:///C:/work/orders");
  assert.equal(
    provider.getTreeItem(nodes[0]).command.arguments[0].workspaceUri,
    "file:///C:/work/orders",
  );
});

test("onDidChangeTreeData honors thisArgs and disposables", () => {
  const { provider } = harness();
  const seen = [];
  const owner = { tag: "owner" };
  const disposables = [];
  const sub = provider.onDidChangeTreeData(
    function (node) {
      seen.push([this && this.tag, node]);
    },
    owner,
    disposables,
  );
  assert.equal(disposables.length, 1);
  provider.refresh();
  assert.deepEqual(seen, [["owner", undefined]]);
  sub.dispose();
  provider.refresh();
  assert.equal(seen.length, 1);
});

test("view workspace switch clears status immediately and late status is ignored", async () => {
  {
    const { provider, calls } = harness({
      responses: {
        [navSyncMethods.status]: (params) =>
          status({ database: params.workspaceUri.endsWith("/a") ? "A_DB" : "B_DB" }),
      },
    });
    provider.setWorkspaceUri("file:///C:/work/a");
    await provider.refreshStatus();
    assert.equal(provider.getStatus().database, "A_DB");
    provider.setWorkspaceUri("file:///C:/work/b");
    assert.equal(provider.getStatus(), undefined);
    assert.equal(provider.getHeader(), "NAV Sync");
    assert.equal(calls.statusChanges.at(-1).value, undefined);
  }
  {
    let completeA;
    const slowA = new Promise((resolve) => {
      completeA = resolve;
    });
    const { provider, calls } = harness({
      responses: {
        [navSyncMethods.status]: (params) =>
          params.workspaceUri.endsWith("/a") ? slowA : status({ database: "B_DB" }),
      },
    });
    provider.setWorkspaceUri("file:///C:/work/a");
    const pending = provider.refreshStatus();
    provider.setWorkspaceUri("file:///C:/work/b");
    completeA(status({ database: "A_DB" }));
    assert.equal(await pending, undefined);
    assert.equal(provider.getStatus(), undefined);
    assert.equal(calls.statusChanges.at(-1).header, "NAV Sync");
  }
});

test("view list and status requests honor the selected base override", async () => {
  let baseParams = { baseRef: "refs/heads/A" };
  const { provider, calls } = harness({
    getBaseParams: () => baseParams,
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      [navSyncMethods.status]: status({ baseRef: "refs/heads/A" }),
    },
  });
  provider.setWorkspaceUri("file:///C:/work/orders");
  const groups = await provider.getChildren();
  await provider.getChildren(groups[0]);
  assert.deepEqual(calls.requests[0], {
    method: navSyncMethods.list,
    params: {
      workspaceUri: "file:///C:/work/orders",
      request: { mode: "importBranch" },
      dirtyUris: ["file:///dirty"],
      baseRef: "refs/heads/A",
    },
  });
  await provider.refreshStatus();
  assert.deepEqual(calls.requests[1], {
    method: navSyncMethods.status,
    params: {
      workspaceUri: "file:///C:/work/orders",
      baseRef: "refs/heads/A",
    },
  });
  assert.equal(provider.getHeader(), "Base: A · DB: DEV_NAV · DB branch: mixed");

  provider.invalidateForBaseChange();
  baseParams = { autoBase: true };
  await provider.getChildren(groups[0]);
  assert.deepEqual(calls.requests[2].params, {
    workspaceUri: "file:///C:/work/orders",
    request: { mode: "importBranch" },
    dirtyUris: ["file:///dirty"],
    autoBase: true,
  });
  await provider.refreshStatus();
  assert.deepEqual(calls.requests[3].params, {
    workspaceUri: "file:///C:/work/orders",
    autoBase: true,
  });
});

test("invalidateForBaseChange clears SCM cache, selection, conflicts and status; late results are ignored", async () => {
  // Cached content and selections are cleared immediately.
  {
    let baseParams = { baseRef: "refs/heads/A" };
    const { provider, calls } = harness({
      getBaseParams: () => baseParams,
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.status]: status({ baseRef: "refs/heads/A" }),
      },
    });
    provider.setWorkspaceUri("file:///C:/work/orders");
    const groups = await provider.getChildren();
    const branch = await provider.getChildren(groups[0]);
    provider.handleSelectionChange([branch[0]]);
    provider.setLastPlan(
      plan({
        actions: [action("Page", 2, { selected: false, resolvable: true, code: "CONFLICT" })],
      }),
      "file:///C:/work/orders",
    );
    assert.deepEqual(provider.getSelectionKeys(), [key("Codeunit", 1)]);
    assert.equal(provider.getTreeItem(groups[2]).description, "1");
    await provider.refreshStatus();
    assert.equal(provider.getStatus().baseRef, "refs/heads/A");

    const events = [];
    const sub = provider.onDidChangeTreeData((node) => events.push(node));
    provider.invalidateForBaseChange();
    assert.deepEqual(events, [undefined]);
    assert.deepEqual(provider.getSelectionKeys(), []);
    assert.equal(provider.getStatus(), undefined);
    assert.equal(provider.getHeader(), "NAV Sync");
    assert.equal(calls.statusChanges.at(-1).header, "NAV Sync");
    const conflicts = await provider.getChildren(groups[2]);
    assert.match(conflicts[0].label, /Run Compare Branch with DB or a plan/);
    assert.equal(calls.requests.length, 2);

    baseParams = { baseRef: "refs/heads/main" };
    await provider.getChildren(groups[0]);
    assert.equal(calls.requests[2].method, navSyncMethods.list);
    assert.equal(calls.requests[2].params.baseRef, "refs/heads/main");
    sub.dispose();
  }
  // A late list from the previous base cannot repopulate the cache.
  {
    let baseParams = { baseRef: "refs/heads/A" };
    let completeOld;
    const oldList = new Promise((resolve) => {
      completeOld = resolve;
    });
    const { provider } = harness({
      getBaseParams: () => baseParams,
      responses: {
        [navSyncMethods.list]: (params) =>
          params.baseRef === "refs/heads/A"
            ? oldList
            : plan({ actions: [action("Table", 2)] }),
      },
    });
    provider.setWorkspaceUri("file:///C:/work/orders");
    const groups = await provider.getChildren();
    const oldRequest = provider.getChildren(groups[0]);
    baseParams = { baseRef: "refs/heads/main" };
    provider.invalidateForBaseChange();
    const fresh = await provider.getChildren(groups[0]);
    completeOld(plan({ actions: [action("Table", 1)] }));
    await oldRequest;
    assert.equal(fresh[0].action.key.id, 2);
    assert.deepEqual(await provider.getChildren(groups[0]), fresh);
  }
  // A late status from the previous base is ignored.
  {
    let completeOld;
    const oldStatus = new Promise((resolve) => {
      completeOld = resolve;
    });
    const { provider, calls } = harness({
      responses: {
        [navSyncMethods.status]: () => oldStatus,
      },
    });
    provider.setWorkspaceUri("file:///C:/work/orders");
    const pending = provider.refreshStatus();
    provider.invalidateForBaseChange();
    completeOld(status({ baseRef: "refs/heads/A" }));
    assert.equal(await pending, undefined);
    assert.equal(provider.getStatus(), undefined);
    assert.equal(provider.getHeader(), "NAV Sync");
    assert.equal(calls.statusChanges.at(-1).header, "NAV Sync");
  }
});
