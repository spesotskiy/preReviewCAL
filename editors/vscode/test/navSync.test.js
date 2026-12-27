const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const {
  applyParams,
  baseRefsParams,
  buildActionQuickPickItems,
  buildListRequest,
  buildPlanConfirmation,
  buildSelectionRequest,
  collectDirtyUris,
  createNavSyncController,
  diffParams,
  formatActionDescription,
  formatActionLabel,
  formatError,
  formatNavSyncStatusBar,
  formatNavSyncTooltip,
  formatObjectFilter,
  formatOperationReport,
  historyParams,
  listParams,
  modeLabel,
  operationParams,
  planFlags,
  planParams,
  sendNavSyncRequest,
  statusParams,
} = require("../out/navSync.js");
const {
  NavSyncModes,
  navSyncCommands,
  navSyncMethods,
} = require("../out/navSyncTypes.js");
const {
  createMemoryBaseStore,
  createWorkspaceStateBaseStore,
  navSyncBaseStorageKey,
} = require("../out/navSyncBase.js");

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
  revision: 4,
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
  schemaSync: "yes",
  ...over,
});
const plan = (over = {}) => ({
  ...status(),
  planId: "plan-1",
  expires: "2026-12-26T01:00:00Z",
  request: { mode: "importBranch" },
  actions: [action("Codeunit", 50010)],
  canApply: true,
  ...over,
});
const result = (over = {}) => ({
  schemaVersion: 1,
  operationId: "plan-1",
  planId: "plan-1",
  started: "2026-12-26T00:00:00Z",
  finished: "2026-12-26T00:00:01Z",
  status: "succeeded",
  owner: "test",
  branch: "feature/orders",
  mode: "importBranch",
  succeeded: 1,
  failed: 0,
  steps: [{ key: key("Codeunit", 50010), action: "import", import: "ok", compile: "ok", schemaSync: "ok", verify: "ok" }],
  ...over,
});

function harness(options = {}) {
  const folders = options.folders ?? [
    {
      name: "orders",
      uri: { scheme: "file", fsPath: "C:\\work\\orders", toString: () => "file:///C:/work/orders" },
    },
  ];
  const documents = options.documents ?? [];
  const calls = {
    requests: [],
    quickPick: [],
    warning: [],
    info: [],
    error: [],
    input: [],
    progress: [],
    commands: [],
    clipboard: [],
  };
  const queues = {
    quickPick: [...(options.quickPick ?? [])],
    warning: [...(options.warning ?? [])],
    info: [...(options.info ?? [])],
    error: [...(options.error ?? [])],
    input: [...(options.input ?? [])],
  };
  const next = (queue, items) => {
    const handler = queue.shift();
    return typeof handler === "function" ? handler(items) : handler;
  };
  const ui = {
    workspaceFolders: folders,
    textDocuments: documents,
    async showQuickPick(items, pickOptions) {
      calls.quickPick.push({ items, options: pickOptions });
      return next(queues.quickPick, items);
    },
    async showInputBox(inputOptions) {
      calls.input.push(inputOptions);
      return next(queues.input, inputOptions);
    },
    async showWarningMessage(message, messageOptions, ...buttons) {
      calls.warning.push({ message, options: messageOptions, buttons });
      return next(queues.warning, { message, buttons });
    },
    async showInformationMessage(message, ...buttons) {
      calls.info.push({ message, buttons });
      return next(queues.info, { message, buttons });
    },
    async showErrorMessage(message, ...buttons) {
      calls.error.push({ message, buttons });
      return next(queues.error, { message, buttons });
    },
    async withProgress(title, task) {
      calls.progress.push(title);
      calls.progressCalls = (calls.progressCalls ?? 0) + 1;
      let cancelled = false;
      const token = {
        get isCancellationRequested() {
          return cancelled;
        },
        onCancellationRequested() {
          return { dispose() {} };
        },
      };
      const progress = { report: (message) => calls.progress.push(message) };
      if (options.cancelProgress) {
        cancelled = true;
        throw Object.assign(new Error("cancelled"), { name: "CancellationError", code: -32800 });
      }
      if (options.cancelAtProgress === calls.progressCalls) {
        cancelled = true;
      }
      return task(progress, token);
    },
    makeDiffButton(workspaceUri, objectKey) {
      return {
        command: navSyncCommands.diff,
        arguments: [{ workspaceUri, key: objectKey }],
      };
    },
    async executeCommand(command, ...args) {
      calls.commands.push({ command, args });
    },
    writeClipboard(text) {
      calls.clipboard.push(text);
    },
    createFileUri(workspaceUri, relativePath) {
      return {
        scheme: "file",
        path: `${workspaceUri}/${relativePath}`,
        toString: () => `file:///workspace/${relativePath}`,
      };
    },
    uriBuilder(components) {
      return {
        ...components,
        toString: () => `${components.scheme}:${components.path}?${components.query}`,
      };
    },
    contentProvider: {
      contents: new Map(),
      setContent(uri, text) {
        this.contents.set(uri.toString(), text);
      },
    },
  };
  const responses = options.responses ?? {};
  const sendRequest = async (method, params, token) => {
    calls.requests.push({ method, params, token });
    if (token && token.isCancellationRequested) {
      throw Object.assign(new Error("cancelled"), { name: "CancellationError", code: -32800 });
    }
    const handler = responses[method];
    if (handler === undefined) {
      throw new Error(`unexpected request ${method}`);
    }
    if (typeof handler === "function") {
      return handler(params, token);
    }
    const queue = Array.isArray(handler) ? handler : [handler];
    if (queue.length === 0) {
      throw new Error(`no response left for ${method}`);
    }
    return queue.length > 1 ? queue.shift() : queue[0];
  };
  const hooks = { plan: [], refresh: 0, workspace: [], status: [], baseChange: [] };
  const baseStore = options.baseStore ?? createMemoryBaseStore();
  // The store is exposed so tests can share workspaceState across reloads.
  const controller = createNavSyncController({
    ui,
    sendRequest,
    initialWorkspaceUri: options.initialWorkspaceUri ?? "file:///C:/work/orders",
    baseStore,
    onPlan: (value) => hooks.plan.push(value),
    onRefresh: (refreshOptions) => {
      hooks.refresh += 1;
      hooks.lastRefreshOptions = refreshOptions;
      if (options.onRefresh) {
        options.onRefresh(refreshOptions);
      }
    },
    onWorkspaceChange: (uri) => hooks.workspace.push(uri),
    onStatus: (value) => hooks.status.push(value),
    onBaseChange: (uri) => hooks.baseChange.push(uri),
    getSelectionKeys: options.getSelectionKeys,
  });
  return { controller, ui, calls, queues, hooks, documents, folders, baseStore };
}

test("request contract: methods, params builders, selection exclusivity and flag separation", () => {
  assert.deepEqual(navSyncMethods, {
    status: "prereviewcal/navSync/status",
    list: "prereviewcal/navSync/list",
    diff: "prereviewcal/navSync/diff",
    plan: "prereviewcal/navSync/plan",
    apply: "prereviewcal/navSync/apply",
    operation: "prereviewcal/navSync/operation",
    history: "prereviewcal/navSync/history",
    baseRefs: "prereviewcal/navSync/baseRefs",
  });
  assert.equal(modeLabel(NavSyncModes.Import), "Import Branch Changes");
  assert.equal(modeLabel(NavSyncModes.ExportByID), "Export Object by Type + ID");

  const k1 = key("Codeunit", 50010);
  const k2 = key("Page", 50015);
  assert.deepEqual(buildListRequest("importBranch"), { mode: "importBranch" });
  assert.deepEqual(buildListRequest("exportById", [k1, k1]), { mode: "exportById", keys: [k1] });

  assert.deepEqual(buildSelectionRequest("importBranch", { keys: [k1, k1, k2] }, { modified: false }), {
    mode: "importBranch",
    keys: [k1, k2],
    modified: false,
  });
  assert.deepEqual(buildSelectionRequest("restoreBase", { allEligible: true }, { restoreModified: true }), {
    mode: "restoreBase",
    allEligible: true,
    restoreModified: true,
  });
  assert.deepEqual(buildSelectionRequest("switchBranch", { keys: [k1] }, { modified: false, restoreModified: true }), {
    mode: "switchBranch",
    keys: [k1],
    modified: false,
    restoreModified: true,
  });
  assert.deepEqual(
    buildSelectionRequest("importBranch", { keys: [k1] }, { modified: true }, { resolve: [k1] }),
    { mode: "importBranch", keys: [k1], modified: true, resolve: [k1] },
  );
  assert.throws(() => buildSelectionRequest("importBranch", { keys: [k1], allEligible: true }), /mutually exclusive/);
  assert.throws(() => buildSelectionRequest("importBranch", {}), /empty selection/);

  assert.deepEqual(planFlags("importBranch", false, true), { modified: false });
  assert.deepEqual(planFlags("restoreBase", false, true), { restoreModified: true });
  assert.deepEqual(planFlags("switchBranch", false, true), { modified: false, restoreModified: true });
  assert.deepEqual(planFlags("exportModified", false, true), {});

  assert.deepEqual(statusParams("file:///w"), { workspaceUri: "file:///w" });
  assert.deepEqual(listParams("file:///w", { mode: "importBranch" }, ["file:///dirty"]), {
    workspaceUri: "file:///w",
    request: { mode: "importBranch" },
    dirtyUris: ["file:///dirty"],
  });
  assert.deepEqual(diffParams("file:///w", k1), { workspaceUri: "file:///w", key: k1 });
  assert.deepEqual(diffParams("file:///w", k1, "origin/master"), {
    workspaceUri: "file:///w",
    key: k1,
    baseRef: "origin/master",
  });
  assert.deepEqual(planParams("file:///w", { mode: "importBranch" }, []), {
    workspaceUri: "file:///w",
    request: { mode: "importBranch" },
    dirtyUris: [],
  });
  assert.deepEqual(applyParams("file:///w", "plan-1", ["file:///dirty"]), {
    workspaceUri: "file:///w",
    planId: "plan-1",
    dirtyUris: ["file:///dirty"],
  });
  assert.deepEqual(operationParams("file:///w", "plan-1"), {
    workspaceUri: "file:///w",
    planId: "plan-1",
  });
  assert.deepEqual(historyParams("file:///w"), { workspaceUri: "file:///w" });
  assert.deepEqual(historyParams("file:///w", 20), { workspaceUri: "file:///w", limit: 20 });

  // Base overrides are top-level only for the read-only/planning methods.
  assert.deepEqual(baseRefsParams("file:///w"), { workspaceUri: "file:///w" });
  assert.deepEqual(statusParams("file:///w", { baseRef: "refs/heads/A" }), {
    workspaceUri: "file:///w",
    baseRef: "refs/heads/A",
  });
  assert.deepEqual(statusParams("file:///w", { autoBase: true }), {
    workspaceUri: "file:///w",
    autoBase: true,
  });
  assert.deepEqual(statusParams("file:///w", {}), { workspaceUri: "file:///w" });
  assert.deepEqual(listParams("file:///w", { mode: "importBranch" }, [], { baseRef: "refs/heads/A" }), {
    workspaceUri: "file:///w",
    request: { mode: "importBranch" },
    dirtyUris: [],
    baseRef: "refs/heads/A",
  });
  assert.deepEqual(planParams("file:///w", { mode: "importBranch" }, [], { autoBase: true }), {
    workspaceUri: "file:///w",
    request: { mode: "importBranch" },
    dirtyUris: [],
    autoBase: true,
  });
  assert.deepEqual(diffParams("file:///w", k1, { baseRef: "refs/heads/A" }), {
    workspaceUri: "file:///w",
    key: k1,
    baseRef: "refs/heads/A",
  });
  assert.deepEqual(diffParams("file:///w", k1, { autoBase: true }), {
    workspaceUri: "file:///w",
    key: k1,
    autoBase: true,
  });
  assert.deepEqual(applyParams("file:///w", "plan-1", []), {
    workspaceUri: "file:///w",
    planId: "plan-1",
    dirtyUris: [],
  });
  assert.deepEqual(operationParams("file:///w", "plan-1"), {
    workspaceUri: "file:///w",
    planId: "plan-1",
  });
  assert.deepEqual(historyParams("file:///w"), { workspaceUri: "file:///w" });
});

test("data formatting and confirmation data", () => {
  assert.equal(formatNavSyncStatusBar(undefined), "$(database) NAV Sync");
  assert.equal(formatNavSyncStatusBar(status({ dbBranch: "unknown" })), "$(database) DEV_NAV: unknown");
  assert.equal(formatNavSyncStatusBar(status({ dbBranch: "mixed" })), "$(database) DEV_NAV: mixed");
  assert.match(formatNavSyncTooltip(status()), /DB branch: mixed/);
  assert.match(formatNavSyncTooltip(status()), /Base: master @ abc1234/);

  assert.deepEqual(
    collectDirtyUris([
      { uri: { scheme: "file", toString: () => "file:///a" }, isDirty: true },
      { uri: { scheme: "file", toString: () => "file:///a" }, isDirty: true },
      { uri: { scheme: "file", toString: () => "file:///b" }, isDirty: false },
      { uri: { scheme: "untitled", toString: () => "untitled:1" }, isDirty: true },
    ]),
    ["file:///a"],
  );

  assert.equal(
    formatObjectFilter([key("Page", 50015), key("Codeunit", 50010), key("Table", 18), key("Table", 50001)]),
    "Codeunit: 50010\nPage: 50015\nTable: 18, 50001",
  );

  const a = action("Codeunit", 50010, { name: "Sales Post", code: "NEW_OBJECT", message: "New object" });
  assert.equal(formatActionLabel(a), "Codeunit 50010 Sales Post");
  assert.equal(formatActionDescription(a), "import [NEW_OBJECT] New object");

  const items = buildActionQuickPickItems(
    [
      action("Codeunit", 1),
      action("Codeunit", 2, { code: "NEW_OBJECT" }),
      action("Table", 3, { selected: false, code: "OBJECT_LOCKED", message: "Locked" }),
      action("Page", 4, { code: "UNKNOWN_HISTORY", message: "Check" }),
    ],
    "file:///w",
    { makeDiffButton: (workspaceUri, k) => ({ workspaceUri, k }) },
  );
  assert.deepEqual(items.map((item) => item.picked), [true, true, false, false]);
  assert.equal(items[0].buttons[0].k.id, 1);

  const confirm = buildPlanConfirmation(
    plan({
      actions: [
        action("Codeunit", 1, { action: "restore", code: "FILE_CHANGED" }),
        action("Page", 2, { action: "import", code: "NEW_OBJECT" }),
      ],
    }),
    { mode: "switchBranch", modified: false, restoreModified: true },
  );
  assert.equal(confirm.replaces, 1);
  assert.equal(confirm.creates, 1);
  assert.equal(confirm.message, "PreReviewCAL: Apply NAV Sync plan? (1 replace, 1 create)");
  assert.deepEqual(confirm.buttons, ["Apply", "Change Modified", "Cancel"]);
  assert.match(confirm.detail, /Workspace: C:\\work\\orders/);
  assert.match(confirm.detail, /Branch: feature\/orders/);
  assert.match(confirm.detail, /Base: master @ abc1234/);
  assert.match(confirm.detail, /Server: NAV-SERVER/);
  assert.match(confirm.detail, /Database: DEV_NAV \(DB branch: mixed\)/);
  assert.match(confirm.detail, /→ DEV_NAV/);
  assert.match(confirm.detail, /Modified \(import\): No; Restore Modified: Yes/);
  assert.match(confirm.detail, /Compile: required/);
  assert.match(confirm.detail, /Schema sync: required/);

  const blocked = buildPlanConfirmation(
    plan({
      canApply: false,
      planId: "",
      actions: [action("Codeunit", 1, { selected: false, resolvable: true, code: "CONFLICT" })],
    }),
    { mode: "importBranch", modified: true, restoreModified: false },
  );
  assert.equal(blocked.message, "PreReviewCAL: NAV Sync plan cannot be applied");
  assert.ok(!blocked.buttons.includes("Apply"));
  assert.ok(blocked.buttons.includes("Resolve Conflicts"));
  assert.ok(blocked.buttons.includes("Replan"));
  assert.match(blocked.detail, /Conflicts: 1/);
  assert.match(blocked.detail, /Codeunit 1: CONFLICT/);

  const report = formatOperationReport(
    result({
      status: "partial",
      succeeded: 1,
      failed: 1,
      steps: [
        { key: key("Codeunit", 1), action: "import", import: "ok" },
        { key: key("Table", 2), action: "import", import: "failed", code: "IMPORT_FAILED", message: "bad text" },
      ],
    }),
  );
  assert.match(report, /NAV Sync partial: 1 succeeded, 1 failed\./);
  assert.match(report, /Table 2 import: IMPORT_FAILED — bad text/);
});

test("importBranch: list, full selection allEligible, modal confirmation, fresh dirtyUris and apply", async () => {
  const docs = [
    { uri: { scheme: "file", toString: () => "file:///dirty-a" }, isDirty: true },
    { uri: { scheme: "file", toString: () => "file:///clean" }, isDirty: false },
  ];
  const planValue = plan({
    actions: [action("Codeunit", 1), action("Page", 2, { code: "NEW_OBJECT" })],
  });
  const ctx = harness({
    documents: docs,
    responses: {
      [navSyncMethods.list]: plan({ actions: planValue.actions }),
      [navSyncMethods.plan]: planValue,
      [navSyncMethods.apply]: result(),
    },
    quickPick: [(items) => items],
    warning: [
      () => {
        docs.splice(0, docs.length, {
          uri: { scheme: "file", toString: () => "file:///dirty-b" },
          isDirty: true,
        });
        return "Apply";
      },
    ],
  });

  await ctx.controller.runCommand(NavSyncModes.Import);

  assert.deepEqual(
    ctx.calls.requests.map((request) => request.method),
    [navSyncMethods.list, navSyncMethods.plan, navSyncMethods.apply],
  );
  const [list, planRequest, apply] = ctx.calls.requests;
  assert.deepEqual(list.params, {
    workspaceUri: "file:///C:/work/orders",
    request: { mode: "importBranch" },
    dirtyUris: ["file:///dirty-a"],
  });
  assert.deepEqual(planRequest.params, {
    workspaceUri: "file:///C:/work/orders",
    request: { mode: "importBranch", allEligible: true, modified: true },
    dirtyUris: ["file:///dirty-a"],
  });
  assert.equal(planRequest.params.request.keys, undefined);
  assert.equal(planRequest.params.request.restoreModified, undefined);
  assert.deepEqual(apply.params, {
    workspaceUri: "file:///C:/work/orders",
    planId: "plan-1",
    dirtyUris: ["file:///dirty-b"],
  });
  assert.ok(apply.token);
  assert.equal(ctx.calls.quickPick[0].options.canPickMany, true);
  assert.match(ctx.calls.quickPick[0].options.placeHolder, /2 available, 0 blocked/);
  assert.equal(ctx.calls.warning[0].options.modal, true);
  assert.ok(ctx.calls.warning[0].buttons.includes("Apply"));
  assert.match(ctx.calls.warning[0].message, /Apply NAV Sync plan/);
  assert.match(ctx.calls.info[0].message, /NAV Sync succeeded: 1 succeeded, 0 failed/);
  assert.equal(ctx.hooks.plan.length, 1);
  assert.equal(ctx.hooks.refresh, 1);
  assert.ok(!ctx.calls.commands.some((call) => /saveAll|revert/i.test(call.command)));
});

test("partial import sends keys; restore sends restoreModified only; switch flags replan separately", async () => {
  // Partial import.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1), action("Page", 2)] }),
        [navSyncMethods.plan]: plan({ actions: [action("Page", 2)] }),
      },
      quickPick: [(items) => [items[1]]],
      warning: ["Cancel"],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    const planRequest = ctx.calls.requests.find((request) => request.method === navSyncMethods.plan);
    assert.deepEqual(planRequest.params.request, {
      mode: "importBranch",
      keys: [key("Page", 2)],
      modified: true,
    });
    assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
  }
  // Restore uses restoreModified and never modified.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan({ actions: [action("Codeunit", 1, { action: "restore" })] }),
      },
      quickPick: [(items) => items],
      warning: ["Cancel"],
    });
    await ctx.controller.runCommand(NavSyncModes.Restore);
    const planRequest = ctx.calls.requests.find((request) => request.method === navSyncMethods.plan);
    assert.deepEqual(planRequest.params.request, {
      mode: "restoreBase",
      allEligible: true,
      restoreModified: false,
    });
    assert.equal(planRequest.params.request.modified, undefined);
    assert.match(ctx.calls.warning[0].options.detail, /Restore Modified: No/);
    assert.match(ctx.calls.warning[0].options.detail, /master @ abc1234/);
  }
  // Switch changes import and restore flags independently, re-planning each time.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan({ actions: [action("Codeunit", 1, { action: "restore" })] }),
      },
      quickPick: [
        (items) => items,
        (items) => items.find((item) => item.flag === "modified" && item.value === false),
        (items) => items.find((item) => item.flag === "restoreModified" && item.value === true),
      ],
      warning: ["Change Modified", "Change Modified", "Cancel"],
    });
    await ctx.controller.runCommand(NavSyncModes.Switch);
    const plans = ctx.calls.requests.filter((request) => request.method === navSyncMethods.plan);
    assert.equal(plans.length, 3);
    assert.deepEqual(plans[0].params.request, {
      mode: "switchBranch",
      allEligible: true,
      modified: true,
      restoreModified: false,
    });
    assert.deepEqual(plans[1].params.request, {
      mode: "switchBranch",
      allEligible: true,
      modified: false,
      restoreModified: false,
    });
    assert.deepEqual(plans[2].params.request, {
      mode: "switchBranch",
      allEligible: true,
      modified: false,
      restoreModified: true,
    });
  }
});

test("conflicts require explicit resolution and re-plan with resolve", async () => {
  const conflict = action("Codeunit", 1, {
    selected: false,
    resolvable: true,
    code: "CONFLICT",
    message: "Both sides changed",
  });
  const ctx = harness({
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      [navSyncMethods.plan]: [
        plan({ canApply: false, planId: "", actions: [conflict] }),
        plan({ canApply: true, planId: "plan-2", actions: [{ ...conflict, selected: true }] }),
      ],
    },
    quickPick: [(items) => items, (items) => [items[0]]],
    warning: ["Resolve Conflicts", "Cancel"],
  });
  await ctx.controller.runCommand(NavSyncModes.Import);

  const plans = ctx.calls.requests.filter((request) => request.method === navSyncMethods.plan);
  assert.equal(plans.length, 2);
  assert.equal(plans[0].params.request.resolve, undefined);
  assert.deepEqual(plans[1].params.request.resolve, [key("Codeunit", 1)]);
  assert.deepEqual(plans[1].params.request.allEligible, true);
  assert.equal(ctx.calls.warning[0].buttons.includes("Apply"), false);
  assert.ok(ctx.calls.warning[0].buttons.includes("Resolve Conflicts"));
  assert.ok(ctx.calls.warning[1].buttons.includes("Apply"));
  assert.equal(ctx.calls.quickPick[1].options.canPickMany, true);
  assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
});

test("plan without canApply or planId never applies, even if a fake modal returns Apply", async () => {
  for (const planValue of [
    plan({ canApply: false, planId: "plan-no" }),
    plan({ canApply: true, planId: "" }),
  ]) {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: planValue,
        [navSyncMethods.plan]: planValue,
      },
      quickPick: [(items) => items],
      warning: ["Apply"],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
    assert.equal(ctx.calls.warning[0].buttons.includes("Apply"), false);
    assert.match(ctx.calls.warning[1].message, /cannot be applied/);
  }
});

test("empty selection, cancel, missing workspace and invalid exportById input make no plan calls", async () => {
  // Empty quick pick selection.
  {
    const ctx = harness({
      responses: { [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }) },
      quickPick: [() => []],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.list]);
    assert.match(ctx.calls.info[0].message, /No objects selected/);
  }
  // Cancelled quick pick.
  {
    const ctx = harness({
      responses: { [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }) },
      quickPick: [undefined],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.list]);
    assert.equal(ctx.calls.info.length, 0);
  }
  // No workspace folders.
  {
    const ctx = harness({ folders: [] });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(ctx.calls.requests.length, 0);
    assert.equal(ctx.calls.error.length, 1);
    assert.match(ctx.calls.error[0].message, /Open a workspace folder/);
  }
  // Cancelled workspace selection in multi-root.
  {
    const ctx = harness({
      folders: [
        { name: "a", uri: { scheme: "file", toString: () => "file:///a" } },
        { name: "b", uri: { scheme: "file", toString: () => "file:///b" } },
      ],
      quickPick: [undefined],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(ctx.calls.requests.length, 0);
    assert.equal(ctx.calls.quickPick.length, 1);
  }
  // Invalid and cancelled exportById input.
  for (const input of ["abc", undefined]) {
    const ctx = harness({
      quickPick: [() => ({ label: "Table" })],
      input: [input],
    });
    await ctx.controller.runCommand(NavSyncModes.ExportByID);
    assert.equal(ctx.calls.requests.length, 0);
    if (input === "abc") {
      assert.match(ctx.calls.error[0].message, /Invalid NAV object ID/);
    }
  }
});

test("negative scenarios do not call unwanted requests or commands", async () => {
  // List failure: no plan/apply.
  {
    const ctx = harness({
      responses: { [navSyncMethods.list]: () => { throw new Error("DB down"); } },
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.list]);
    assert.match(ctx.calls.error[0].message, /list failed: DB down/);
  }
  // Plan failure: retry offered, no apply.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: () => { throw new Error("stale"); },
      },
      quickPick: [(items) => items],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
    assert.deepEqual(ctx.calls.error[0].buttons, ["Retry"]);
    assert.match(ctx.calls.error[0].message, /plan failed: stale/);
  }
  // Apply failure: no operation/history call, no refresh.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan(),
        [navSyncMethods.apply]: () => { throw new Error("write denied"); },
      },
      quickPick: [(items) => items],
      warning: ["Apply"],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.deepEqual(
      ctx.calls.requests.map((request) => request.method),
      [navSyncMethods.list, navSyncMethods.plan, navSyncMethods.apply],
    );
    assert.match(ctx.calls.error[0].message, /NAV Sync failed: write denied/);
    assert.equal(ctx.hooks.refresh, 0);
  }
  // Diff failure: no vscode.diff command.
  {
    const ctx = harness({
      responses: { [navSyncMethods.diff]: () => { throw new Error("export failed"); } },
    });
    const ok = await ctx.controller.showDiff("file:///C:/work/orders", key("Codeunit", 1));
    assert.equal(ok, false);
    assert.equal(ctx.calls.commands.length, 0);
    assert.match(ctx.calls.error[0].message, /Diff failed: export failed/);
  }
  // Progress cancellation during apply: no report/retry/operation.
  {
    const ctx = harness({
      cancelProgress: true,
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan(),
        [navSyncMethods.apply]: result(),
      },
      quickPick: [(items) => items],
      warning: ["Apply"],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    // The first progress call is cancelled before the request is sent.
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), []);
    assert.match(ctx.calls.info[0].message, /cancelled/);
  }
  // Cancellation during apply: refresh and query the operation; NOT_FOUND means nothing persisted.
  {
    const ctx = harness({
      cancelAtProgress: 3,
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan(),
        [navSyncMethods.apply]: result(),
        [navSyncMethods.operation]: () => {
          throw Object.assign(new Error("Operation not found"), {
            code: -32602,
            data: { code: "NOT_FOUND" },
          });
        },
      },
      quickPick: [(items) => items],
      warning: ["Apply"],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.deepEqual(
      ctx.calls.requests.map((request) => request.method),
      [navSyncMethods.list, navSyncMethods.plan, navSyncMethods.apply, navSyncMethods.operation],
    );
    assert.equal(ctx.calls.requests[2].token.isCancellationRequested, true);
    assert.match(ctx.calls.info[0].message, /cancelled/);
    assert.equal(ctx.calls.error.length, 0);
    assert.equal(ctx.hooks.refresh, 1);
  }
  // History empty and backup without backed-up steps.
  {
    const ctx = harness({ responses: { [navSyncMethods.history]: () => [] } });
    await ctx.controller.history();
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.history]);
    assert.match(ctx.calls.info[0].message, /No NAV Sync history found/);
  }
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.history]: () => [
          result({ steps: [{ key: key("Codeunit", 1), action: "import" }] }),
        ],
      },
    });
    await ctx.controller.runCommand(NavSyncModes.Backup);
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.history]);
    assert.match(ctx.calls.info[0].message, /No backed-up/);
  }
});

test("all main modes send the expected list/plan mode and flags", async () => {
  const cases = [
    [NavSyncModes.Import, "importBranch", { modified: true }],
    [NavSyncModes.Restore, "restoreBase", { restoreModified: false }],
    [NavSyncModes.Export, "exportModified", {}],
    [NavSyncModes.Changed, "exportChanged", {}],
    [NavSyncModes.Compile, "compileExisting", {}],
  ];
  for (const [mode, wireMode, flags] of cases) {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan({ canApply: true, planId: "plan-1" }),
      },
      quickPick: [(items) => items],
      warning: ["Cancel"],
    });
    await ctx.controller.runCommand(mode);
    assert.equal(ctx.calls.requests[0].method, navSyncMethods.list);
    assert.deepEqual(ctx.calls.requests[0].params.request, { mode: wireMode });
    assert.equal(ctx.calls.requests[1].method, navSyncMethods.plan);
    assert.deepEqual(ctx.calls.requests[1].params.request, {
      mode: wireMode,
      allEligible: true,
      ...flags,
    });
    assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
  }
});

test("compareBranch plans without write, shows comparison and opens diff on selection", async () => {
  const compareAction = action("Codeunit", 7, { code: "FILE_CHANGED", selected: false });
  const ctx = harness({
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 7)] }),
      [navSyncMethods.plan]: plan({
        request: { mode: "compareBranch" },
        canApply: false,
        planId: "",
        actions: [compareAction],
      }),
      [navSyncMethods.diff]: {
        key: key("Codeunit", 7),
        path: "src/c7.txt",
        file: "FILE TEXT",
        db: "DB TEXT",
        base: "BASE TEXT",
      },
    },
    quickPick: [(items) => items, (items) => items[0]],
  });
  await ctx.controller.runCommand(NavSyncModes.Compare);
  assert.deepEqual(
    ctx.calls.requests.map((request) => request.method),
    [navSyncMethods.list, navSyncMethods.plan, navSyncMethods.diff],
  );
  assert.deepEqual(ctx.calls.requests[1].params.request, {
    mode: "compareBranch",
    allEligible: true,
  });
  assert.equal(ctx.calls.warning.length, 0);
  assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
  const diffCall = ctx.calls.commands[0];
  assert.equal(diffCall.command, "vscode.diff");
  assert.equal(diffCall.args[0].scheme, "prereviewcal-navdb");
  assert.equal(diffCall.args[1].scheme, "file");
  assert.match(diffCall.args[2], /Codeunit 7 \(NAV DB\) ↔ src\/c7\.txt/);
  assert.equal(ctx.ui.contentProvider.contents.get(diffCall.args[0].toString()), "DB TEXT");
});

test("exportById, restoreBackup, history, copyFilter and menu flows", async () => {
  // exportById requires keys.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 50010, { action: "export" })] }),
        [navSyncMethods.plan]: plan({ actions: [action("Codeunit", 50010, { action: "export" })] }),
      },
      quickPick: [() => ({ label: "Codeunit" }), (items) => items],
      input: ["50010"],
      warning: ["Cancel"],
    });
    await ctx.controller.runCommand(NavSyncModes.ExportByID);
    assert.deepEqual(ctx.calls.requests[0].params.request, {
      mode: "exportById",
      keys: [key("Codeunit", 50010)],
    });
    assert.deepEqual(ctx.calls.requests[1].params.request, {
      mode: "exportById",
      keys: [key("Codeunit", 50010)],
    });
  }
  // restoreBackup picks a backed-up operation and keys.
  {
    const backed = result({
      operationId: "op-1",
      planId: "op-1",
      mode: "importBranch",
      steps: [
        { key: key("Codeunit", 1), action: "import", backedUp: true, path: "src/c1.txt" },
        { key: key("Page", 2), action: "import", backedUp: false },
      ],
    });
    const ctx = harness({
      responses: {
        [navSyncMethods.history]: () => [backed],
        [navSyncMethods.plan]: plan({ actions: [action("Codeunit", 1, { action: "restore" })] }),
      },
      quickPick: [(items) => items[0], (items) => items],
      warning: ["Cancel"],
    });
    await ctx.controller.runCommand(NavSyncModes.Backup);
    assert.equal(ctx.calls.requests[0].method, navSyncMethods.history);
    assert.deepEqual(ctx.calls.requests[0].params, {
      workspaceUri: "file:///C:/work/orders",
      limit: 50,
    });
    assert.deepEqual(ctx.calls.requests[1].params.request, {
      mode: "restoreBackup",
      keys: [key("Codeunit", 1)],
      restoreModified: false,
      backupId: "op-1",
    });
  }
  // history lists results and opens details.
  {
    const ctx = harness({
      responses: { [navSyncMethods.history]: () => [result({ mode: "exportModified", status: "succeeded" })] },
      quickPick: [(items) => items[0]],
    });
    await ctx.controller.history();
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.history]);
    assert.match(ctx.calls.info[0].message, /NAV Sync succeeded/);
  }
  // copyFilter with explicit keys does not call the server.
  {
    const ctx = harness();
    await ctx.controller.copyFilter([key("Table", 18), key("Codeunit", 50010), key("Table", 50001)]);
    assert.deepEqual(ctx.calls.clipboard, ["Codeunit: 50010\nTable: 18, 50001"]);
    assert.equal(ctx.calls.requests.length, 0);
  }
  // copyFilter from palette lists compareBranch and copies the chosen keys.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1), action("Table", 2)] }),
      },
      quickPick: [(items) => [items[0]]],
    });
    await ctx.controller.copyFilter();
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.list]);
    assert.deepEqual(ctx.calls.requests[0].params.request, { mode: "compareBranch" });
    assert.deepEqual(ctx.calls.clipboard, ["Codeunit: 1"]);
  }
  // Empty copyFilter selection writes no clipboard.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      },
      quickPick: [() => []],
    });
    await ctx.controller.copyFilter();
    assert.deepEqual(ctx.calls.clipboard, []);
  }
  // Menu entries dispatch command IDs.
  {
    const ctx = harness({
      responses: { [navSyncMethods.status]: status() },
      quickPick: [(items) => items.find((item) => item.action === navSyncCommands.compareBranch)],
    });
    await ctx.controller.refreshStatus("file:///C:/work/orders");
    await ctx.controller.openMenu();
    assert.match(ctx.calls.quickPick[0].options.placeHolder, /DEV_NAV: mixed/);
    assert.deepEqual(ctx.calls.commands[0], {
      command: navSyncCommands.compareBranch,
      args: [],
    });
  }
});

test("operation report shows errors, retry re-plans, and Refresh uses the operation request", async () => {
  const failed = result({
    status: "failed",
    succeeded: 0,
    failed: 1,
    steps: [
      { key: key("Codeunit", 1), action: "import", import: "failed", code: "COMPILE_FAILED", message: "syntax" },
    ],
  });
  const ctx = harness({
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      [navSyncMethods.plan]: plan(),
      [navSyncMethods.apply]: failed,
    },
    quickPick: [(items) => items],
    warning: ["Apply", "Retry", "Cancel"],
  });
  await ctx.controller.runCommand(NavSyncModes.Import);
  const reportWarning = ctx.calls.warning.find((entry) => /NAV Sync failed: 0 succeeded, 1 failed/.test(entry.message));
  assert.ok(reportWarning);
  assert.match(reportWarning.message, /COMPILE_FAILED — syntax/);
  assert.ok(reportWarning.buttons.includes("Retry"));
  assert.ok(reportWarning.buttons.includes("Show Details"));
  const planCalls = ctx.calls.requests.filter((request) => request.method === navSyncMethods.plan);
  assert.equal(planCalls.length, 2);
  assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), true);
  assert.equal(ctx.calls.requests.filter((request) => request.method === navSyncMethods.apply).length, 1);

  // Refresh in the report queries operation by planId.
  const partial = result({ status: "partial", succeeded: 1, failed: 1, steps: [
    { key: key("Codeunit", 1), action: "import", import: "ok" },
    { key: key("Page", 2), action: "import", code: "IMPORT_FAILED", message: "bad" },
  ] });
  const refreshCtx = harness({
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      [navSyncMethods.plan]: plan(),
      [navSyncMethods.apply]: partial,
      [navSyncMethods.operation]: result(),
    },
    quickPick: [(items) => items],
    warning: ["Apply", "Refresh"],
  });
  await refreshCtx.controller.runCommand(NavSyncModes.Import);
  const operation = refreshCtx.calls.requests.find((request) => request.method === navSyncMethods.operation);
  assert.ok(operation);
  assert.deepEqual(operation.params, {
    workspaceUri: "file:///C:/work/orders",
    planId: "plan-1",
  });
});

test("manifest keeps old commands and declares NAV Sync commands, SCM view and menus", () => {
  const pkg = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "package.json"), "utf8"));
  const commands = pkg.contributes.commands.map((entry) => entry.command);
  for (const oldCommand of [
    "prereviewcal.restartServer",
    "prereviewcal.refreshNavStatus",
    "prereviewcal.compileInNav",
    "prereviewcal.diffWithNav",
    "prereviewcal.exportFromNav",
  ]) {
    assert.ok(commands.includes(oldCommand), `missing old command ${oldCommand}`);
  }
  for (const command of Object.values(navSyncCommands)) {
    assert.ok(commands.includes(command), `missing NAV Sync command ${command}`);
  }
  assert.equal(pkg.contributes.views.scm[0].id, "prereviewcal.navSync");
  assert.ok(pkg.activationEvents.includes("onView:prereviewcal.navSync"));
  assert.ok(pkg.activationEvents.includes("workspaceContains:.prereviewcal.json"));
  const diffCommand = pkg.contributes.commands.find(
    (entry) => entry.command === navSyncCommands.diff,
  );
  assert.equal(diffCommand.icon, "$(diff)");
  const selectBaseCommand = pkg.contributes.commands.find(
    (entry) => entry.command === navSyncCommands.selectBase,
  );
  assert.equal(selectBaseCommand.title, "PreReviewCAL: NAV: Select Base Branch…");
  assert.equal(selectBaseCommand.icon, "$(git-branch)");
  const titleMenu = pkg.contributes.menus["view/title"];
  assert.ok(
    titleMenu.some(
      (entry) => entry.command === navSyncCommands.refresh && entry.when.includes("prereviewcal.navSync"),
    ),
  );
  assert.ok(
    titleMenu.some(
      (entry) =>
        entry.command === navSyncCommands.selectBase &&
        entry.when === "view == prereviewcal.navSync" &&
        entry.group === "navigation",
    ),
  );
  assert.equal(
    pkg.contributes.menus.commandPalette.some(
      (entry) => entry.command === navSyncCommands.selectBase && entry.when === "false",
    ),
    false,
  );
  const itemMenu = pkg.contributes.menus["view/item/context"];
  assert.ok(
    itemMenu.some(
      (entry) => entry.command === navSyncCommands.copyFilter && entry.when.includes("navSyncAction"),
    ),
  );
  assert.ok(
    itemMenu.some(
      (entry) =>
        entry.command === navSyncCommands.clearModified &&
        entry.when.includes("viewItem == navSyncAction.modified"),
    ),
  );
  for (const entry of itemMenu) {
    assert.equal(
      /viewItem == navSyncAction(?!\.)/.test(entry.when),
      false,
      `${entry.command} must use group-qualified contextValue`,
    );
  }
  assert.ok(
    itemMenu.every((entry) =>
      /navSyncAction\.(branchChanges|modified|conflicts|uncompiled)/.test(entry.when),
    ),
  );
});

test("diff opens virtual DB/base documents without writing", async () => {
  const ctx = harness({
    responses: {
      [navSyncMethods.diff]: {
        key: key("Codeunit", 1),
        path: "",
        file: "",
        db: "",
        base: "BASE",
      },
    },
  });
  const ok = await ctx.controller.showDiff("file:///C:/work/orders", key("Codeunit", 1));
  assert.equal(ok, true);
  assert.equal(ctx.calls.requests[0].method, navSyncMethods.diff);
  assert.deepEqual(ctx.calls.requests[0].params, {
    workspaceUri: "file:///C:/work/orders",
    key: key("Codeunit", 1),
  });
  const call = ctx.calls.commands[0];
  assert.equal(call.command, "vscode.diff");
  assert.match(call.args[2], /Codeunit 1 \(Base\) ↔ File/);
  assert.equal(ctx.ui.contentProvider.contents.get(call.args[0].toString()), "BASE");
});

test("confirmation separates tracking, skipped objects and Clear Modified", () => {
  const confirm = buildPlanConfirmation(plan({actions: [
    action("Table", 1, {action: "trackBase", compile: false}),
    action("Table", 2, {selected: false, code: "UNSAVED_DOCUMENT"}),
    action("Page", 42, {indexDiff: true}),
  ]}), {mode: NavSyncModes.Switch, modified: true, restoreModified: false});
  assert.equal(confirm.replaces, 1);
  assert.match(confirm.detail, /history only: 1/);
  assert.match(confirm.detail, /Table 2: UNSAVED_DOCUMENT/);
  assert.match(confirm.detail, /unstaged changes/);
  const clear = buildPlanConfirmation(plan(), {mode: NavSyncModes.ClearModified});
  assert.match(clear.detail, /Modified: No/);
  assert.ok(!clear.buttons.includes("Change Modified"));
  assert.match(formatActionDescription(action("Page", 4, {outsideBranch: true})), /Outside branch/);
});

test("Exclude Unsaved replans only the remaining keys without saving or writing", async () => {
  const actions = [action("Table", 1), action("Page", 2)];
  const ctx = harness({
    responses: {
      [navSyncMethods.list]: plan({actions}),
      [navSyncMethods.plan]: plan({actions: [actions[0], {...actions[1], selected: false, code: "UNSAVED_DOCUMENT"}]}),
    },
    quickPick: [items => items],
    warning: ["Exclude Unsaved", "Cancel"],
  });
  await ctx.controller.runCommand(NavSyncModes.Import);
  assert.ok(ctx.calls.warning[0].buttons.includes("Exclude Unsaved"));
  const requests = ctx.calls.requests;
  assert.deepEqual(requests.map(r => r.method), [navSyncMethods.list, navSyncMethods.plan, navSyncMethods.plan]);
  assert.deepEqual(requests[2].params.request.keys, [key("Table", 1)]);
  assert.equal(requests[2].params.request.allEligible, undefined);
});

test("sendNavSyncRequest forwards a token only when defined", async () => {
  const calls = [];
  const client = {
    sendRequest: (...args) => {
      calls.push(args);
      return Promise.resolve("ok");
    },
  };
  const params = { workspaceUri: "file:///C:/work/orders" };
  const token = {
    isCancellationRequested: false,
    onCancellationRequested: () => ({ dispose() {} }),
  };

  assert.equal(await sendNavSyncRequest(client, "m", params), "ok");
  assert.equal(calls[0].length, 2);
  assert.equal(calls[0][0], "m");
  assert.equal(calls[0][1], params);

  await sendNavSyncRequest(client, "m2", params, token);
  assert.equal(calls[1].length, 3);
  assert.equal(calls[1][2], token);

  await sendNavSyncRequest(client, "m3", params, undefined);
  assert.equal(calls[2].length, 2);
  assert.equal(calls[2].includes(undefined), false);
});

test("formatError prefers server data.code and never prints numeric JSON-RPC codes", () => {
  const responseError = Object.assign(new Error("Plan expired"), {
    code: -32602,
    data: { code: "PLAN_STALE" },
  });
  assert.equal(formatError(responseError), "PLAN_STALE: Plan expired");

  const numericOnly = Object.assign(new Error("Bad params"), { code: -32602 });
  assert.equal(formatError(numericOnly), "Bad params");
  assert.equal(formatError(numericOnly).includes("-32602"), false);

  const stringCode = Object.assign(new Error("busy"), { code: "DB_BUSY" });
  assert.equal(formatError(stringCode), "DB_BUSY: busy");
  assert.equal(formatError(new Error("plain")), "plain");
  assert.equal(formatError("raw"), "raw");
});

test("applyPlan cancellation refreshes and shows the persisted partial operation report", async () => {
  const partial = result({
    status: "partial",
    succeeded: 1,
    failed: 1,
    steps: [
      { key: key("Codeunit", 1), action: "import", import: "ok" },
      { key: key("Page", 2), action: "import", code: "IMPORT_FAILED", message: "bad" },
    ],
  });
  const ctx = harness({
    cancelAtProgress: 3,
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      [navSyncMethods.plan]: plan(),
      [navSyncMethods.apply]: result(),
      [navSyncMethods.operation]: partial,
    },
    quickPick: [(items) => items],
    warning: ["Apply"],
  });
  await ctx.controller.runCommand(NavSyncModes.Import);

  assert.deepEqual(
    ctx.calls.requests.map((request) => request.method),
    [navSyncMethods.list, navSyncMethods.plan, navSyncMethods.apply, navSyncMethods.operation],
  );
  assert.deepEqual(ctx.calls.requests[3].params, {
    workspaceUri: "file:///C:/work/orders",
    planId: "plan-1",
  });
  assert.equal(ctx.hooks.refresh, 1);
  assert.ok(
    ctx.calls.warning.some((entry) => /NAV Sync partial: 1 succeeded, 1 failed/.test(entry.message)),
  );
  assert.equal(ctx.calls.info.some((entry) => /cancelled/i.test(entry.message)), false);
  assert.equal(ctx.calls.error.length, 0);
});

test("applyPlan cancellation with NOT_FOUND still refreshes and reports cancellation without error", async () => {
  const ctx = harness({
    cancelAtProgress: 3,
    responses: {
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      [navSyncMethods.plan]: plan(),
      [navSyncMethods.apply]: result(),
      [navSyncMethods.operation]: () => {
        throw Object.assign(new Error("Operation not found"), {
          code: -32602,
          data: { code: "NOT_FOUND" },
        });
      },
    },
    quickPick: [(items) => items],
    warning: ["Apply"],
  });
  await ctx.controller.runCommand(NavSyncModes.Import);

  assert.deepEqual(
    ctx.calls.requests.map((request) => request.method),
    [navSyncMethods.list, navSyncMethods.plan, navSyncMethods.apply, navSyncMethods.operation],
  );
  assert.equal(ctx.hooks.refresh, 1);
  assert.equal(ctx.calls.error.length, 0);
  assert.match(ctx.calls.info.at(-1).message, /cancelled/);
  assert.equal(
    ctx.calls.warning.some((entry) => /NAV Sync (partial|failed|succeeded)/.test(entry.message)),
    false,
  );
});

test("refreshStatus ignores stale responses and clears status immediately on workspace switch", async () => {
  let completeA;
  const slowA = new Promise((resolve) => {
    completeA = resolve;
  });
  const ctx = harness({
    responses: {
      [navSyncMethods.status]: (params) =>
        params.workspaceUri.endsWith("/a")
          ? slowA
          : status({ workspace: "C:\\work\\b", database: "B_DB" }),
    },
  });
  ctx.controller.setWorkspaceUri("file:///C:/work/a");
  const pendingA = ctx.controller.refreshStatus(undefined, true);

  ctx.controller.setWorkspaceUri("file:///C:/work/b");
  assert.equal(ctx.controller.getStatus(), undefined);
  assert.equal(ctx.hooks.status.length > 0, true);
  assert.equal(ctx.hooks.status.at(-1), undefined);

  completeA(status({ workspace: "C:\\work\\a", database: "A_DB" }));
  assert.equal(await pendingA, undefined);
  assert.equal(ctx.controller.getStatus(), undefined);
  assert.equal(ctx.hooks.status.at(-1), undefined);

  const resultB = await ctx.controller.refreshStatus(undefined, true);
  assert.equal(resultB.database, "B_DB");
  assert.equal(ctx.controller.getStatus().database, "B_DB");
  assert.equal(ctx.hooks.status.at(-1).database, "B_DB");

  ctx.controller.setWorkspaceUri(undefined);
  assert.equal(ctx.controller.getStatus(), undefined);
  assert.equal(ctx.hooks.status.at(-1), undefined);
});

test("non-silent refreshStatus cancellation shows no error toast; real errors still do", async () => {
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.status]: () => {
          throw Object.assign(new Error("cancelled"), {
            name: "CancellationError",
            code: -32800,
          });
        },
      },
    });
    const value = await ctx.controller.refreshStatus("file:///C:/work/orders", false);
    assert.equal(value, undefined);
    assert.equal(ctx.calls.error.length, 0);
  }
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.status]: () => {
          throw Object.assign(new Error("busy"), {
            code: -32602,
            data: { code: "DB_BUSY" },
          });
        },
      },
    });
    const value = await ctx.controller.refreshStatus("file:///C:/work/orders", false);
    assert.equal(value, undefined);
    assert.equal(ctx.calls.error.length, 1);
    assert.match(ctx.calls.error[0].message, /DB_BUSY: busy/);
  }
});

test("Exclude Unsaved drops unsaved and locked actions and is omitted when nothing remains", async () => {
  const eligible = action("Table", 1);
  const unsaved = action("Page", 2, { selected: false, code: "UNSAVED_DOCUMENT" });
  const locked = action("Page", 3, { selected: false, code: "OBJECT_LOCKED" });

  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [eligible] }),
        [navSyncMethods.plan]: [
          plan({
            canApply: false,
            planId: "",
            request: { mode: "importBranch", allEligible: true },
            actions: [eligible, unsaved, locked],
          }),
          plan({ canApply: true, planId: "plan-2", actions: [eligible] }),
        ],
      },
      quickPick: [(items) => items],
      warning: ["Exclude Unsaved", "Cancel"],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(ctx.calls.warning[0].options.modal, false);
    assert.ok(ctx.calls.warning[0].buttons.includes("Exclude Unsaved"));
    const planRequests = ctx.calls.requests.filter(
      (request) => request.method === navSyncMethods.plan,
    );
    assert.equal(planRequests.length, 2);
    assert.deepEqual(planRequests[1].params.request.keys, [key("Table", 1)]);
    assert.equal(planRequests[1].params.request.allEligible, undefined);
    assert.ok(!planRequests[1].params.request.keys.some((item) => item.id === 2 || item.id === 3));
  }
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [unsaved] }),
        [navSyncMethods.plan]: plan({
          canApply: false,
          planId: "",
          actions: [unsaved, locked],
        }),
      },
      quickPick: [(items) => items],
      warning: ["Cancel"],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(ctx.calls.warning[0].options.modal, false);
    assert.equal(ctx.calls.warning[0].buttons.includes("Exclude Unsaved"), false);
  }
});

test("showDiff maps restore actions to NAV DB <-> Base and keeps import/export on File", async () => {
  const diffValue = {
    key: key("Codeunit", 1),
    path: "src/codeunit1.txt",
    file: "FILE",
    db: "DB",
    base: "BASE",
  };
  const cases = [
    [{ action: "restore" }, true],
    ["restore", true],
    [{ mode: NavSyncModes.Switch }, true],
    [{ mode: NavSyncModes.Switch, action: "import" }, false],
    [{ action: "import" }, false],
    [{ action: "export" }, false],
  ];
  for (const [options, expectBase] of cases) {
    const ctx = harness({ responses: { [navSyncMethods.diff]: diffValue } });
    const ok = await ctx.controller.showDiff("file:///C:/work/orders", key("Codeunit", 1), options);
    assert.equal(ok, true);
    const call = ctx.calls.commands[0];
    assert.equal(call.command, "vscode.diff");
    if (expectBase) {
      assert.equal(call.args[0].scheme, "prereviewcal-navdb");
      assert.equal(call.args[1].scheme, "prereviewcal-navdb");
      assert.match(call.args[1].toString(), /Base/);
      assert.match(call.args[2], /Codeunit 1 \(NAV DB\) ↔ Base/);
      assert.equal(ctx.ui.contentProvider.contents.get(call.args[0].toString()), "DB");
      assert.equal(ctx.ui.contentProvider.contents.get(call.args[1].toString()), "BASE");
    } else {
      assert.equal(call.args[0].scheme, "prereviewcal-navdb");
      assert.equal(call.args[1].scheme, "file");
      assert.match(call.args[2], /Codeunit 1 \(NAV DB\) ↔ src\/codeunit1\.txt/);
      assert.equal(ctx.ui.contentProvider.contents.get(call.args[0].toString()), "DB");
    }
  }
});

test("refreshAll does not issue duplicate concurrent status requests", async () => {
  let statusRequests = 0;
  let controller;
  const ctx = harness({
    responses: {
      [navSyncMethods.status]: () => {
        statusRequests += 1;
        return status();
      },
    },
    onRefresh: (refreshOptions) => {
      if (refreshOptions?.refreshStatus !== false) {
        void controller.refreshStatus(undefined, true);
      }
    },
  });
  controller = ctx.controller;
  await controller.refreshAll();
  assert.equal(ctx.hooks.refresh, 1);
  assert.deepEqual(ctx.hooks.lastRefreshOptions, { refreshStatus: false });
  assert.equal(statusRequests, 1);
});

test("formatOperationReport tolerates missing steps", () => {
  assert.equal(
    formatOperationReport(result({ steps: null, succeeded: 0, failed: 0, status: "succeeded" })),
    "PreReviewCAL: NAV Sync succeeded: 0 succeeded, 0 failed.",
  );
});

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function waitFor(predicate) {
  for (let i = 0; i < 100; i += 1) {
    if (predicate()) {
      return;
    }
    await new Promise((resolve) => setImmediate(resolve));
  }
  throw new Error("condition was not reached");
}

const baseRefsValue = (over = {}) => ({
  configuredRef: "",
  autoRef: "main",
  branches: [
    { ref: "refs/heads/main", name: "main", remote: false },
    { ref: "refs/heads/A", name: "A", remote: false },
    { ref: "refs/heads/feature/slash", name: "feature/slash", remote: false },
    { ref: "refs/remotes/origin/main", name: "origin/main", remote: true },
  ],
  ...over,
});

test("selectBase sends full ref overrides for status/list/plan/diff and never for apply/operation/history", async () => {
  const ctx = harness({
    responses: {
      [navSyncMethods.baseRefs]: baseRefsValue(),
      [navSyncMethods.status]: (params) => {
        assert.equal(params.baseRef, "refs/heads/A");
        return status({ baseRef: "refs/heads/A" });
      },
      [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
      [navSyncMethods.plan]: plan({ baseRef: "refs/heads/A" }),
      [navSyncMethods.apply]: result(),
      [navSyncMethods.diff]: {
        key: key("Codeunit", 1),
        path: "src/c1.txt",
        file: "FILE",
        db: "DB",
        base: "BASE",
      },
      [navSyncMethods.operation]: result(),
      [navSyncMethods.history]: () => [],
    },
    quickPick: [
      (items) => items.find((item) => item.label === "A"),
      (items) => items,
    ],
    warning: ["Apply"],
  });

  await ctx.controller.selectBase("file:///C:/work/orders");
  assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "ref", ref: "refs/heads/A" });
  assert.deepEqual(ctx.controller.getBaseOverride(), { baseRef: "refs/heads/A" });
  assert.deepEqual(ctx.calls.requests[0], {
    method: navSyncMethods.baseRefs,
    params: { workspaceUri: "file:///C:/work/orders" },
    token: ctx.calls.requests[0].token,
  });
  assert.deepEqual(ctx.calls.requests[1].params, {
    workspaceUri: "file:///C:/work/orders",
    baseRef: "refs/heads/A",
  });
  assert.equal(ctx.calls.quickPick[0].options.matchOnDescription, true);
  assert.equal(ctx.calls.quickPick[0].options.matchOnDetail, true);
  assert.ok(ctx.calls.quickPick[0].items.some((item) => item.label === "feature/slash"));
  assert.deepEqual(ctx.hooks.baseChange, ["file:///C:/work/orders"]);

  await ctx.controller.runCommand(NavSyncModes.Import);
  const list = ctx.calls.requests.find((request) => request.method === navSyncMethods.list);
  const planRequest = ctx.calls.requests.find((request) => request.method === navSyncMethods.plan);
  const apply = ctx.calls.requests.find((request) => request.method === navSyncMethods.apply);
  assert.deepEqual(list.params, {
    workspaceUri: "file:///C:/work/orders",
    request: { mode: "importBranch" },
    dirtyUris: [],
    baseRef: "refs/heads/A",
  });
  assert.deepEqual(planRequest.params, {
    workspaceUri: "file:///C:/work/orders",
    request: { mode: "importBranch", allEligible: true, modified: true },
    dirtyUris: [],
    baseRef: "refs/heads/A",
  });
  assert.deepEqual(apply.params, {
    workspaceUri: "file:///C:/work/orders",
    planId: "plan-1",
    dirtyUris: [],
  });
  assert.equal("baseRef" in apply.params, false);
  assert.equal("autoBase" in apply.params, false);

  const diffOk = await ctx.controller.showDiff(
    "file:///C:/work/orders",
    key("Codeunit", 1),
    { action: "restore" },
  );
  assert.equal(diffOk, true);
  const diff = ctx.calls.requests.find((request) => request.method === navSyncMethods.diff);
  assert.deepEqual(diff.params, {
    workspaceUri: "file:///C:/work/orders",
    key: key("Codeunit", 1),
    baseRef: "refs/heads/A",
  });

  await ctx.controller.history();
  const history = ctx.calls.requests.find((request) => request.method === navSyncMethods.history);
  assert.deepEqual(history.params, { workspaceUri: "file:///C:/work/orders", limit: 50 });
  assert.equal("baseRef" in history.params, false);
  assert.equal("autoBase" in history.params, false);
  await ctx.controller.getOperation("file:///C:/work/orders", "plan-1");
  const operation = ctx.calls.requests.find((request) => request.method === navSyncMethods.operation);
  assert.deepEqual(operation.params, {
    workspaceUri: "file:///C:/work/orders",
    planId: "plan-1",
  });
  assert.equal("baseRef" in operation.params, false);
  assert.equal("autoBase" in operation.params, false);
});

test("Auto uses autoBase, project setting restores configured base, empty config Auto resets, unchanged is a no-op", async () => {
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.baseRefs]: baseRefsValue({ configuredRef: "refs/heads/main" }),
        [navSyncMethods.status]: status({ baseRef: "main" }),
      },
      quickPick: [
        (items) => items.find((item) => item.baseSelection.kind === "auto"),
        (items) => items.find((item) => item.baseSelection.kind === "project"),
        (items) => items.find((item) => item.label === "A"),
        (items) => items.find((item) => item.label === "A"),
      ],
    });
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "auto" });
    let statusRequest = ctx.calls.requests.filter((request) => request.method === navSyncMethods.status).at(-1);
    assert.deepEqual(statusRequest.params, {
      workspaceUri: "file:///C:/work/orders",
      autoBase: true,
    });
    assert.equal("baseRef" in statusRequest.params, false);

    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "project" });
    statusRequest = ctx.calls.requests.filter((request) => request.method === navSyncMethods.status).at(-1);
    assert.deepEqual(statusRequest.params, { workspaceUri: "file:///C:/work/orders" });
    assert.equal("autoBase" in statusRequest.params, false);

    await ctx.controller.selectBase("file:///C:/work/orders");
    statusRequest = ctx.calls.requests.filter((request) => request.method === navSyncMethods.status).at(-1);
    assert.deepEqual(statusRequest.params, {
      workspaceUri: "file:///C:/work/orders",
      baseRef: "refs/heads/A",
    });
    const baseChanges = ctx.hooks.baseChange.length;
    const statusCalls = ctx.calls.requests.filter((request) => request.method === navSyncMethods.status).length;
    const requestCount = ctx.calls.requests.length;
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.equal(ctx.calls.requests.length, requestCount + 1);
    assert.equal(ctx.calls.requests.at(-1).method, navSyncMethods.baseRefs);
    assert.equal(ctx.hooks.baseChange.length, baseChanges);
    assert.equal(
      ctx.calls.requests.filter((request) => request.method === navSyncMethods.status).length,
      statusCalls,
    );
  }
  {
    const ctx = harness({
      baseStore: createMemoryBaseStore({
        "file:///C:/work/orders": JSON.stringify({ kind: "ref", ref: "refs/heads/A" }),
      }),
      responses: {
        [navSyncMethods.baseRefs]: baseRefsValue({ configuredRef: "" }),
        [navSyncMethods.status]: status({ baseRef: "main" }),
      },
      quickPick: [(items) => items.find((item) => item.label.startsWith("Auto"))],
    });
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "project" });
    const statusRequest = ctx.calls.requests.find((request) => request.method === navSyncMethods.status);
    assert.deepEqual(statusRequest.params, { workspaceUri: "file:///C:/work/orders" });
    assert.equal(ctx.calls.quickPick[0].items.some((item) => item.label.startsWith("Project setting")), false);
  }
});

test("base selection persists across reload and stays isolated per worktree URI", async () => {
  const values = new Map();
  const workspaceState = {
    get: (key) => values.get(key),
    update: (key, value) => {
      if (value === undefined) {
        values.delete(key);
      } else {
        values.set(key, value);
      }
    },
  };
  const worktreeA = "file:///C:/work/tree-a";
  const worktreeB = "file:///C:/work/tree-b";

  const first = harness({
    initialWorkspaceUri: worktreeA,
    baseStore: createWorkspaceStateBaseStore(workspaceState),
    responses: {
      [navSyncMethods.baseRefs]: baseRefsValue(),
      [navSyncMethods.status]: status({ workspace: "C:\\work\\tree-a", baseRef: "refs/heads/A" }),
    },
    quickPick: [(items) => items.find((item) => item.label === "A")],
  });
  await first.controller.selectBase(worktreeA);
  assert.equal(values.has(navSyncBaseStorageKey(worktreeA)), true);
  assert.equal(values.has(navSyncBaseStorageKey(worktreeB)), false);

  // A fresh controller/store over the same workspaceState mimics an extension reload.
  const reloaded = harness({
    initialWorkspaceUri: worktreeA,
    baseStore: createWorkspaceStateBaseStore(workspaceState),
    responses: {
      [navSyncMethods.status]: status({ workspace: "C:\\work\\tree-a", baseRef: "refs/heads/A" }),
    },
  });
  assert.deepEqual(reloaded.controller.getBaseSelection(), { kind: "ref", ref: "refs/heads/A" });
  await reloaded.controller.refreshStatus(worktreeA, true);
  assert.deepEqual(reloaded.calls.requests[0].params, {
    workspaceUri: worktreeA,
    baseRef: "refs/heads/A",
  });

  const second = harness({
    initialWorkspaceUri: worktreeB,
    baseStore: createWorkspaceStateBaseStore(workspaceState),
    responses: {
      [navSyncMethods.baseRefs]: baseRefsValue(),
      [navSyncMethods.status]: status({ workspace: "C:\\work\\tree-b", baseRef: "refs/heads/main" }),
    },
    quickPick: [(items) => items.find((item) => item.label === "main")],
  });
  assert.deepEqual(second.controller.getBaseSelection(), { kind: "project" });
  await second.controller.selectBase(worktreeB);
  assert.deepEqual(second.controller.getBaseSelection(), { kind: "ref", ref: "refs/heads/main" });
  assert.deepEqual(
    createWorkspaceStateBaseStore(workspaceState).get(worktreeA),
    { kind: "ref", ref: "refs/heads/A" },
  );
  assert.deepEqual(
    createWorkspaceStateBaseStore(workspaceState).get(worktreeB),
    { kind: "ref", ref: "refs/heads/main" },
  );
});

test("negative: cancel, baseRefs error, unchanged ref and storage failure leave base state intact", async () => {
  // Cancel the picker.
  {
    const ctx = harness({
      responses: { [navSyncMethods.baseRefs]: baseRefsValue() },
      quickPick: [undefined],
    });
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.equal(ctx.calls.requests.length, 1);
    assert.equal(ctx.calls.requests[0].method, navSyncMethods.baseRefs);
    assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "project" });
    assert.deepEqual(ctx.hooks.baseChange, []);
    assert.equal(ctx.hooks.status.length, 0);
    assert.equal(ctx.calls.info.length, 0);
    assert.equal(ctx.calls.error.length, 0);
  }
  // baseRefs failure shows an error and does not change state or refresh status.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.baseRefs]: () => {
          throw new Error("not a git repository");
        },
      },
    });
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.baseRefs]);
    assert.match(ctx.calls.error[0].message, /base branches failed: not a git repository/);
    assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "project" });
    assert.deepEqual(ctx.hooks.baseChange, []);
  }
  // Choosing the current ref again does not invalidate anything.
  {
    const ctx = harness({
      baseStore: createMemoryBaseStore({
        "file:///C:/work/orders": JSON.stringify({ kind: "ref", ref: "refs/heads/A" }),
      }),
      responses: { [navSyncMethods.baseRefs]: baseRefsValue() },
      quickPick: [(items) => items.find((item) => item.label === "A")],
    });
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.deepEqual(ctx.calls.requests.map((request) => request.method), [navSyncMethods.baseRefs]);
    assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "ref", ref: "refs/heads/A" });
    assert.deepEqual(ctx.hooks.baseChange, []);
  }
  // Failure while persisting the selection does not switch the active base.
  {
    const ctx = harness({
      baseStore: {
        get: () => ({ kind: "project" }),
        set: async () => {
          throw new Error("state is read-only");
        },
      },
      responses: { [navSyncMethods.baseRefs]: baseRefsValue() },
      quickPick: [(items) => items.find((item) => item.label === "A")],
    });
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.match(ctx.calls.error[0].message, /Failed to save NAV Sync base branch: state is read-only/);
    assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "project" });
    assert.deepEqual(ctx.hooks.baseChange, []);
  }
});

test("choosing another folder only switches the panel after accepting a new base", async () => {
  const other = "file:///C:/work/other";
  const ctx = harness({
    responses: {
      [navSyncMethods.baseRefs]: baseRefsValue(),
      [navSyncMethods.status]: params => status({ baseRef: params.baseRef ?? "main" }),
    },
    quickPick: [
      items => items[1], undefined,
      items => items[1], items => items.find(item => item.label === "A"),
    ],
  });
  ctx.folders.push({ name: "other", uri: { toString: () => other } });
  const original = await ctx.controller.refreshStatus();
  await ctx.controller.selectBase();
  assert.equal(ctx.calls.requests[1].params.workspaceUri, other);
  assert.deepEqual(ctx.hooks.workspace, []);
  assert.equal(ctx.controller.getStatus(), original);
  await ctx.controller.selectBase();
  assert.deepEqual(ctx.hooks.workspace, [other]);
  assert.deepEqual(ctx.calls.requests.at(-1).params, { workspaceUri: other, baseRef: "refs/heads/A" });
  assert.equal(ctx.controller.getStatus().baseRef, "refs/heads/A");
  assert.deepEqual(ctx.controller.getBaseSelection("file:///C:/work/orders"), { kind: "project" });
});

test("a missing base invalidates the displayed status and rows while retaining the choice", async () => {
  let deleted = false;
  const ctx = harness({
    responses: {
      [navSyncMethods.baseRefs]: baseRefsValue(),
      [navSyncMethods.status]: params => {
        if (deleted) {
          throw Object.assign(new Error("deleted"), { data: { code: "BASE_REF_UNAVAILABLE" } });
        }
        return status({ baseRef: params.baseRef });
      },
    },
    quickPick: [items => items.find(item => item.label === "A")],
  });
  await ctx.controller.selectBase();
  assert.equal(ctx.controller.getStatus().baseRef, "refs/heads/A");
  deleted = true;
  await ctx.controller.refreshStatus();
  assert.equal(ctx.controller.getStatus(), undefined);
  assert.equal(ctx.hooks.status.at(-1), undefined);
  assert.equal(ctx.hooks.baseChange.length, 2);
  assert.deepEqual(ctx.controller.getBaseOverride(), { baseRef: "refs/heads/A" });
});

test("negative: a deleted base branch is never silently replaced and the selector still works", async () => {
  const refGone = JSON.stringify({ kind: "ref", ref: "refs/heads/gone" });
  const ctx = harness({
    baseStore: createMemoryBaseStore({ "file:///C:/work/orders": refGone }),
    responses: {
      [navSyncMethods.baseRefs]: baseRefsValue(),
      [navSyncMethods.status]: (params) => {
        if (params.baseRef === "refs/heads/gone") {
          throw Object.assign(new Error("base ref is unavailable"), {
            code: -32602,
            data: { code: "BASE_REF_UNAVAILABLE" },
          });
        }
        return status({ baseRef: params.baseRef });
      },
    },
    quickPick: [
      (items) => {
        const missing = items.find((item) => item.label === "gone");
        assert.ok(missing);
        assert.match(missing.description, /Current/);
        assert.match(missing.description, /unavailable/);
        return undefined;
      },
      (items) => items.find((item) => item.label === "main"),
    ],
  });
  const failed = await ctx.controller.refreshStatus("file:///C:/work/orders", true);
  assert.equal(failed, undefined);
  assert.deepEqual(ctx.calls.requests[0].params, {
    workspaceUri: "file:///C:/work/orders",
    baseRef: "refs/heads/gone",
  });
  assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "ref", ref: "refs/heads/gone" });

  await ctx.controller.selectBase("file:///C:/work/orders");
  assert.equal(ctx.calls.requests[1].method, navSyncMethods.baseRefs);
  assert.deepEqual(ctx.calls.requests[1].params, { workspaceUri: "file:///C:/work/orders" });
  assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "ref", ref: "refs/heads/gone" });
  assert.deepEqual(ctx.hooks.baseChange, []);

  await ctx.controller.selectBase("file:///C:/work/orders");
  assert.deepEqual(ctx.controller.getBaseSelection(), { kind: "ref", ref: "refs/heads/main" });
  assert.deepEqual(ctx.calls.requests.at(-1).params, {
    workspaceUri: "file:///C:/work/orders",
    baseRef: "refs/heads/main",
  });
});

test("stale baseRefs and status responses cannot change another workspace or a newer base", async () => {
  {
    const pendingRefs = deferred();
    const ctx = harness({
      initialWorkspaceUri: "file:///C:/work/a",
      responses: {
        [navSyncMethods.baseRefs]: pendingRefs.promise,
      },
    });
    const selecting = ctx.controller.selectBase("file:///C:/work/a");
    await waitFor(() => ctx.calls.requests.length === 1);
    ctx.controller.setWorkspaceUri("file:///C:/work/b");
    pendingRefs.resolve(baseRefsValue());
    await selecting;
    assert.equal(ctx.calls.quickPick.length, 0);
    assert.deepEqual(ctx.controller.getBaseSelection("file:///C:/work/a"), { kind: "project" });
    assert.deepEqual(ctx.hooks.baseChange, []);
  }
  {
    const oldStatus = deferred();
    const ctx = harness({
      responses: {
        [navSyncMethods.status]: (params) => {
          if (params.baseRef === "refs/heads/A") {
            return status({ baseRef: "refs/heads/A", revision: 2 });
          }
          return oldStatus.promise;
        },
        [navSyncMethods.baseRefs]: baseRefsValue(),
      },
      quickPick: [(items) => items.find((item) => item.label === "A")],
    });
    const pendingOld = ctx.controller.refreshStatus("file:///C:/work/orders", true);
    await waitFor(() => ctx.calls.requests.length === 1);
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.equal(ctx.controller.getStatus().baseRef, "refs/heads/A");
    oldStatus.resolve(status({ baseRef: "main", revision: 99 }));
    assert.equal(await pendingOld, undefined);
    assert.equal(ctx.controller.getStatus().baseRef, "refs/heads/A");
    assert.equal(ctx.hooks.status.at(-1).baseRef, "refs/heads/A");
  }
});

test("switching base during plan or confirmation discards the stale plan instead of applying it", async () => {
  // Plan response arrives after the base switch.
  {
    const pendingPlan = deferred();
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: pendingPlan.promise,
        [navSyncMethods.baseRefs]: baseRefsValue(),
        [navSyncMethods.status]: status({ baseRef: "refs/heads/A" }),
      },
      quickPick: [
        (items) => items,
        (items) => items.find((item) => item.label === "A"),
      ],
    });
    const importRun = ctx.controller.runCommand(NavSyncModes.Import);
    await waitFor(() =>
      ctx.calls.requests.some((request) => request.method === navSyncMethods.plan),
    );
    await ctx.controller.selectBase("file:///C:/work/orders");
    pendingPlan.resolve(plan());
    await importRun;
    assert.equal(ctx.calls.warning.length, 0);
    assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
    assert.equal(ctx.hooks.plan.length, 0);
    assert.equal(ctx.hooks.baseChange.length, 1);
  }
  // Confirmation returns Apply after the base switch.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan(),
        [navSyncMethods.baseRefs]: baseRefsValue(),
        [navSyncMethods.status]: status({ baseRef: "refs/heads/A" }),
      },
      quickPick: [
        (items) => items,
        (items) => items.find((item) => item.label === "A"),
      ],
      warning: [
        async () => {
          await ctx.controller.selectBase("file:///C:/work/orders");
          return "Apply";
        },
      ],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(ctx.calls.warning.length, 1);
    assert.equal(ctx.calls.requests.some((request) => request.method === navSyncMethods.apply), false);
  }
});

test("an executing apply is not canceled by a base switch; retry and replan stay on the original context", async () => {
  // Base switch while apply is in flight: the write finishes and is reported.
  {
    const pendingApply = deferred();
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan(),
        [navSyncMethods.apply]: () => pendingApply.promise,
        [navSyncMethods.baseRefs]: baseRefsValue(),
        [navSyncMethods.status]: status({ baseRef: "refs/heads/A" }),
      },
      quickPick: [
        (items) => items,
        (items) => items.find((item) => item.label === "A"),
      ],
      warning: ["Apply"],
    });
    const run = ctx.controller.runCommand(NavSyncModes.Import);
    await waitFor(() =>
      ctx.calls.requests.some((request) => request.method === navSyncMethods.apply),
    );
    const applyRequest = ctx.calls.requests.find((request) => request.method === navSyncMethods.apply);
    await ctx.controller.selectBase("file:///C:/work/orders");
    assert.equal(applyRequest.token.isCancellationRequested, false);
    pendingApply.resolve(result());
    await run;
    assert.equal(ctx.calls.requests.filter((request) => request.method === navSyncMethods.apply).length, 1);
    assert.ok(ctx.calls.info.some((entry) => /NAV Sync succeeded/.test(entry.message)));
    assert.equal(ctx.calls.info.some((entry) => /cancelled/i.test(entry.message)), false);
  }
  // Apply failure offers Retry after the base changed: no stale replan is issued.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan(),
        [navSyncMethods.apply]: () => {
          throw new Error("write failed");
        },
        [navSyncMethods.baseRefs]: baseRefsValue(),
        [navSyncMethods.status]: status({ baseRef: "refs/heads/A" }),
      },
      quickPick: [
        (items) => items,
        (items) => items.find((item) => item.label === "A"),
      ],
      warning: ["Apply"],
    });
    ctx.queues.error.push(async () => {
      await ctx.controller.selectBase("file:///C:/work/orders");
      return "Retry";
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(
      ctx.calls.requests.filter((request) => request.method === navSyncMethods.plan).length,
      1,
    );
    assert.equal(ctx.calls.requests.filter((request) => request.method === navSyncMethods.apply).length, 1);
  }
  // Replan choice after the base changed is ignored.
  {
    const ctx = harness({
      responses: {
        [navSyncMethods.list]: plan({ actions: [action("Codeunit", 1)] }),
        [navSyncMethods.plan]: plan({ canApply: false, planId: "" }),
        [navSyncMethods.baseRefs]: baseRefsValue(),
        [navSyncMethods.status]: status({ baseRef: "refs/heads/A" }),
      },
      quickPick: [
        (items) => items,
        (items) => items.find((item) => item.label === "A"),
      ],
      warning: [
        async () => {
          await ctx.controller.selectBase("file:///C:/work/orders");
          return "Replan";
        },
      ],
    });
    await ctx.controller.runCommand(NavSyncModes.Import);
    assert.equal(
      ctx.calls.requests.filter((request) => request.method === navSyncMethods.plan).length,
      1,
    );
  }
});

test("NAV Sync status menu exposes Select Base Branch", async () => {
  const ctx = harness({
    quickPick: [(items) => items.find((item) => item.action === navSyncCommands.selectBase)],
  });
  await ctx.controller.openMenu();
  assert.ok(ctx.calls.quickPick[0].items.some((item) => /Select Base Branch/.test(item.label)));
  assert.deepEqual(ctx.calls.commands[0], {
    command: navSyncCommands.selectBase,
    args: [],
  });
});
