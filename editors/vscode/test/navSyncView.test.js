const assert = require("node:assert/strict");
const { test } = require("node:test");
const {
  createNavSyncViewProvider,
  formatNavSyncHeader,
  formatNavSyncItemTooltip,
  formatNavSyncWorkspaceTooltip,
  navSyncGroups,
} = require("../out/navSyncView.js");

const WORKSPACE = "file:///C:/work";

const status = (over = {}) => ({
  workspace: "C:/work",
  server: "NAV2017",
  database: "CRONUS",
  branch: "feature/x",
  baseRef: "refs/remotes/origin/main",
  baseTipSHA: "abc123",
  headSHA: "def456",
  ...over,
});

const makeItem = (type, id, over = {}) => ({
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
});

function summary(over = {}) {
  return {
    status: status(over.status),
    branchChanges: over.branchChanges ?? [],
    modified: over.modified ?? [],
    uncompiled: over.uncompiled ?? [],
  };
}

function createView(response, options = {}) {
  const calls = [];
  const errors = [];
  const provider = createNavSyncViewProvider({
    sendRequest: async (method, params) => {
      calls.push({ method, params });
      if (typeof response === "function") return response(method, params, calls.length);
      if (response instanceof Error) throw response;
      return response;
    },
    getWorkspaceUri: () =>
      options.workspaceUri === undefined ? WORKSPACE : options.workspaceUri,
    getWorkspaceInfo: options.getWorkspaceInfo,
    getBaseParams: options.getBaseParams ?? (() => ({ baseRef: "refs/heads/develop" })),
    onError: (error) => errors.push(error),
  });
  return { provider, calls, errors };
}

test("renders workspace header and exactly three groups with count badges", async () => {
  const branchItem = makeItem("Codeunit", 50000, { name: "Sales Helper" });
  const unnamed = makeItem("Page", 18);
  const modifiedItem = makeItem("Table", 1, { name: "Customer", action: "export" });
  const uncompiledA = makeItem("Codeunit", 50001, { warning: "UNCOMPILED", compiled: false });
  const uncompiledB = makeItem("Page", 19, { warning: "UNCOMPILED", compiled: false });
  const uncompiledC = makeItem("Report", 2, { warning: "UNCOMPILED", compiled: false });
  const data = summary({
    branchChanges: [branchItem, unnamed],
    modified: [modifiedItem],
    uncompiled: [uncompiledA, uncompiledB, uncompiledC],
  });
  const { provider, calls } = createView(data);

  assert.deepEqual(navSyncGroups.map(g => g.id), ["branchChanges", "modified", "uncompiled"]);

  const root = await provider.getChildren();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].method, "prereviewcal/navSyncSummary");
  assert.deepEqual(calls[0].params, {
    workspaceUri: WORKSPACE,
    baseRef: "refs/heads/develop",
  });

  assert.equal(root.length, 4);
  const [header, ...groups] = root;
  assert.equal(header.kind, "header");
  assert.equal(header.label, "Branch: feature/x → Base: origin/main");
  assert.equal(header.description, "DB: CRONUS");
  assert.equal(header.contextValue, "navSyncHeader");
  assert.equal(header.command.command, "prereviewcal.navSync.selectBase");
  assert.match(formatNavSyncHeader(status()), /Branch: feature\/x → Base: origin\/main/);
  assert.match(header.tooltip, /Database: CRONUS/);

  assert.deepEqual(groups.map(g => g.kind), ["group", "group", "group"]);
  assert.deepEqual(groups.map(g => g.label), [
    "Branch Changes",
    "Modified in NAV",
    "Uncompiled",
  ]);
  assert.deepEqual(groups.map(g => g.description), ["2", "1", "3"]);
  assert.deepEqual(groups.map(g => g.contextValue), [
    "navSyncGroup.branchChanges",
    "navSyncGroup.modified",
    "navSyncGroup.uncompiled",
  ]);
  assert.equal(root.some(node => /conflict/i.test(node.label)), false);

  const headerTreeItem = provider.getTreeItem(header);
  assert.equal(headerTreeItem.collapsibleState, 0);
  assert.equal(headerTreeItem.command.command, "prereviewcal.navSync.selectBase");

  const groupTreeItem = provider.getTreeItem(groups[0]);
  assert.equal(groupTreeItem.collapsibleState, 1);
  assert.equal(groupTreeItem.description, "2");
  assert.equal(groupTreeItem.contextValue, "navSyncGroup.branchChanges");

  const branchChildren = await provider.getChildren(groups[0]);
  assert.equal(branchChildren.length, 2);
  assert.deepEqual(branchChildren.map(node => node.label), [
    "Codeunit 50000 Sales Helper",
    "Page 18",
  ]);
  assert.equal(branchChildren[0].kind, "item");
  assert.equal(branchChildren[0].contextValue, "navSyncItem.branchChanges");
  assert.equal(branchChildren[0].command.command, "prereviewcal.navSync.diff");
  assert.deepEqual(branchChildren[0].command.arguments, [{ ...branchItem, workspaceUri: WORKSPACE }]);
  const itemTreeItem = provider.getTreeItem(branchChildren[0]);
  assert.equal(itemTreeItem.label, "Codeunit 50000 Sales Helper");
  assert.equal(itemTreeItem.collapsibleState, 0);
  assert.equal(itemTreeItem.command.command, "prereviewcal.navSync.diff");
  assert.deepEqual(await provider.getChildren(branchChildren[0]), []);

  const modifiedChildren = await provider.getChildren(groups[1]);
  assert.equal(modifiedChildren[0].contextValue, "navSyncItem.modified");
  const uncompiledChildren = await provider.getChildren(groups[2]);
  assert.equal(uncompiledChildren.length, 3);
  assert.equal(uncompiledChildren[0].contextValue, "navSyncItem.uncompiled");
});

test("renders exact item badges for locked and warning states plus tooltip details", async () => {
  const items = [
    makeItem("Codeunit", 50100, {
      name: "Locked Object",
      warning: "OBJECT_LOCKED",
      locked: true,
      lockedBy: "ADMIN",
      selectable: false,
    }),
    makeItem("Page", 18, {
      name: "Sales Order",
      warning: "DB_MODIFIED",
      dbModified: true,
      message: "Object was modified in NAV DB.",
    }),
    makeItem("Table", 1, { warning: "NEW_OBJECT", existsInDB: false }),
    makeItem("Report", 2, { warning: "DELETED", selectable: false }),
    makeItem("Codeunit", 50001, { warning: "UNSAVED_DOCUMENT", selectable: false }),
    makeItem("Codeunit", 50002, { warning: "UNCOMPILED", compiled: false }),
    makeItem("Page", 19, { locked: true, lockedBy: "" }),
    makeItem("Table", 3, { name: "Clean" }),
  ];
  const { provider } = createView(summary({ branchChanges: items }));
  const root = await provider.getChildren();
  const children = await provider.getChildren(root[1]);

  const byLabel = new Map(children.map(node => [node.label, node]));
  assert.equal(byLabel.get("Codeunit 50100 Locked Object").description, "Locked by ADMIN");
  assert.equal(byLabel.get("Page 18 Sales Order").description, "Modified in DB");
  assert.equal(byLabel.get("Table 1").description, "New");
  assert.equal(byLabel.get("Report 2").description, "Deleted");
  assert.equal(byLabel.get("Codeunit 50001").description, "Unsaved");
  assert.equal(byLabel.get("Codeunit 50002").description, "Uncompiled");
  assert.equal(byLabel.get("Page 19").description, "Locked");
  assert.equal(byLabel.get("Table 3 Clean").description, "");

  const modifiedTooltip = byLabel.get("Page 18 Sales Order").tooltip;
  assert.match(modifiedTooltip, /Path: src\/page18\.txt/);
  assert.match(modifiedTooltip, /Exists in DB: Yes/);
  assert.match(modifiedTooltip, /Compiled: Yes/);
  assert.match(modifiedTooltip, /Modified in DB: Yes/);
  assert.match(modifiedTooltip, /Locked: No/);
  assert.match(modifiedTooltip, /Object was modified in NAV DB\./);
  assert.match(formatNavSyncItemTooltip(items[0]), /Locked: Yes \(ADMIN\)/);
});

test("handles BASE_REF_UNAVAILABLE with actionable select-base prompt", async () => {
  const error = Object.assign(new Error("base branch is missing"), {
    data: { code: "BASE_REF_UNAVAILABLE" },
  });
  const { provider, errors } = createView(error);
  const root = await provider.getChildren();
  assert.equal(errors.length, 1);
  assert.equal(root.length, 2);
  const [header, info] = root;
  assert.equal(header.kind, "header");
  assert.equal(header.errorCode, "BASE_REF_UNAVAILABLE");
  assert.equal(header.label, "Base branch unavailable");
  assert.equal(header.command.command, "prereviewcal.navSync.selectBase");
  assert.equal(info.kind, "info");
  assert.equal(info.contextValue, "navSyncInfo");
  assert.equal(info.command.command, "prereviewcal.navSync.selectBase");
  assert.match(info.label, /base branch/i);
  assert.match(info.description, /BASE_REF_UNAVAILABLE/);
  assert.match(info.description, /base branch is missing/);
});

test("handles offline, unconfigured, invalid git and unexpected errors without throwing", async () => {
  const cases = [
    ["DB_UNAVAILABLE", /NAV database is unavailable/i],
    ["DB_BUSY", /NAV database is unavailable/i],
    ["INVALID_CONFIG", /not configured/i],
    ["INVALID_GIT", /Git repository/i],
  ];
  for (const [code, pattern] of cases) {
    const error = Object.assign(new Error(`${code} detail`), { data: { code } });
    const { provider, errors } = createView(error);
    const root = await provider.getChildren();
    assert.equal(errors.length, 1, code);
    assert.equal(root[0].kind, "header", code);
    assert.equal(root[0].description, "unavailable", code);
    assert.equal(root[1].kind, "info", code);
    assert.match(root[1].label, pattern, code);
    assert.match(root[1].description, new RegExp(code), code);
    if (code === "INVALID_CONFIG") {
      assert.match(root[1].description, /\.prereviewcal\.local\.json/);
    }
    assert.equal(root[1].command, undefined, code);
  }

  const plainError = createView(new Error("unexpected boom"));
  const plainRoot = await plainError.provider.getChildren();
  assert.equal(plainRoot[1].kind, "info");
  assert.match(plainRoot[1].label, /NAV Sync unavailable/);
  assert.match(plainRoot[1].description, /unexpected boom/);

  const missingWorkspace = createView(summary(), { workspaceUri: null });
  const missingRoot = await missingWorkspace.provider.getChildren();
  assert.equal(missingWorkspace.calls.length, 0);
  assert.equal(missingRoot[0].description, "No workspace folder");
  assert.equal(missingRoot[1].kind, "info");
  assert.match(missingRoot[1].label, /Open a workspace folder/);
});

test("switching folders isolates groups, base refs and out-of-order summaries", async () => {
  const dev = "file:///dev", test = "file:///test";
  const options = {
    workspaceUri: dev,
    getBaseParams: uri => uri === dev ? { baseRef: "refs/heads/main" } : { autoBase: true },
  };
  let release;
  const { provider, calls } = createView((method, params, count) => {
    if (count === 2) return new Promise(resolve => { release = resolve; });
    return summary({
      status: { database: params.workspaceUri === dev ? "DEV" : "TEST" },
      branchChanges: [makeItem("Page", count)],
    });
  }, options);
  const oldGroup = (await provider.getChildren())[1];
  assert.equal(oldGroup.workspaceUri, dev);
  provider.refresh();
  const delayed = provider.getChildren();
  options.workspaceUri = test;
  provider.refresh();
  assert.deepEqual(await provider.getChildren(oldGroup), []);
  const current = await provider.getChildren();
  assert.equal(current[0].description, "DB: TEST");
  const [row] = await provider.getChildren(current[1]);
  assert.equal(row.workspaceUri, test);
  assert.equal(row.label, "Page 3");
  assert.equal(row.command.arguments[0].workspaceUri, test);
  release(summary({ status: { database: "DEV" } }));
  assert.equal(await delayed, current);
  assert.equal(await provider.getChildren(), current);
  assert.deepEqual(calls.map(c => c.params), [
    { workspaceUri: dev, baseRef: "refs/heads/main" },
    { workspaceUri: dev, baseRef: "refs/heads/main" },
    { workspaceUri: test, autoBase: true },
  ]);
});

test("refresh drops the unconfigured state after the first local setup", async () => {
  const { provider } = createView((method, params, count) => {
    if (count === 1) throw Object.assign(new Error("missing"), { data: { code: "INVALID_CONFIG" } });
    return summary();
  });
  assert.equal((await provider.getChildren())[1].errorCode, "INVALID_CONFIG");
  provider.refresh();
  assert.equal((await provider.getChildren())[0].description, "DB: CRONUS");
  provider.dispose();
});

test("caches summary until refresh and emits tree data changes", async () => {
  let count = 0;
  const { provider, calls } = createView(() => {
    count++;
    return summary({ branchChanges: [makeItem("Table", count)] });
  });
  const rootA = await provider.getChildren();
  const rootB = await provider.getChildren();
  assert.equal(calls.length, 1);
  assert.equal(rootA[1].description, "1");
  assert.equal(rootB[1].description, "1");

  const events = [];
  const subscription = provider.onDidChangeTreeData(node => events.push(node));
  provider.refresh();
  assert.equal(events.length, 1);
  const rootC = await provider.getChildren();
  assert.equal(calls.length, 2);
  assert.equal(rootC[1].description, "1");
  assert.equal((await provider.getChildren(rootC[1]))[0].label, `Table ${count}`);

  subscription.dispose();
  provider.refresh();
  assert.equal(events.length, 1);
  provider.dispose();
  assert.equal((await provider.getChildren())[1].description, "1");
  assert.equal(calls.length, 3);
});

const DEV_URI = "file:///C:/work/DEV";
const TEST_DB = "Demo Database NAV (10-0) test";
const TEST_FOLDER = { name: "TEST", path: "C:/work/TEST", multiRoot: true };
const DEV_FOLDER = { name: "DEV", path: "C:/work/DEV", multiRoot: true };
const SELECT_WORKSPACE = "prereviewcal.navSync.selectWorkspace";
const SELECT_BASE = "prereviewcal.navSync.selectBase";

test("formatNavSyncWorkspaceTooltip lists only the details that are known", () => {
  assert.equal(
    formatNavSyncWorkspaceTooltip({ name: "DEV", multiRoot: true }),
    "Folder: DEV\nClick to switch workspace folder / NAV database",
  );
  assert.equal(
    formatNavSyncWorkspaceTooltip({ name: "DEV", path: "C:/work/DEV", multiRoot: true }, status()),
    [
      "Folder: DEV", "Path: C:/work/DEV", "Server: NAV2017", "Database: CRONUS",
      "Click to switch workspace folder / NAV database",
    ].join("\n"),
  );
});

test("multi-root renders a clickable folder row and a separate branch row", async () => {
  const data = summary({
    status: { branch: "TEST", baseRef: "refs/heads/main", database: TEST_DB },
    branchChanges: [makeItem("Codeunit", 50000)],
  });
  const { provider, calls } = createView(data, { getWorkspaceInfo: () => TEST_FOLDER });
  const root = await provider.getChildren();

  assert.equal(calls.length, 1);
  assert.equal(root.length, 5);
  assert.deepEqual(root.map(node => node.kind), ["workspace", "header", "group", "group", "group"]);
  assert.deepEqual(root.slice(2).map(node => node.label), [
    "Branch Changes",
    "Modified in NAV",
    "Uncompiled",
  ]);
  assert.deepEqual(root.slice(2).map(node => node.description), ["1", "0", "0"]);

  const [folderRow, branchRow] = root;
  assert.equal(folderRow.id, "workspace");
  assert.equal(folderRow.workspaceUri, WORKSPACE);
  assert.equal(folderRow.label, "Folder: TEST");
  assert.equal(folderRow.description, `DB: ${TEST_DB}`);
  assert.equal(folderRow.contextValue, "navSyncWorkspace");
  assert.equal(folderRow.icon, "folder-opened");
  assert.deepEqual(folderRow.command, {
    command: SELECT_WORKSPACE, title: "Select Workspace Folder", arguments: [],
  });
  assert.equal(folderRow.tooltip, [
    "Folder: TEST", "Path: C:/work/TEST", "Server: NAV2017", `Database: ${TEST_DB}`,
    "Click to switch workspace folder / NAV database",
  ].join("\n"));
  assert.deepEqual(await provider.getChildren(folderRow), []);

  const folderItem = provider.getTreeItem(folderRow);
  assert.equal(folderItem.label, "Folder: TEST");
  assert.equal(folderItem.description, `DB: ${TEST_DB}`);
  assert.equal(folderItem.icon, "folder-opened");
  assert.equal(folderItem.collapsibleState, 0);
  assert.equal(folderItem.command.command, SELECT_WORKSPACE);

  assert.equal(branchRow.kind, "header");
  assert.equal(branchRow.id, "header");
  assert.equal(branchRow.label, "Branch: TEST → Base: main");
  assert.equal(branchRow.description, undefined);
  assert.equal(branchRow.contextValue, "navSyncHeader");
  assert.equal(branchRow.icon, "git-branch");
  assert.equal(branchRow.command.command, SELECT_BASE);
  assert.equal(branchRow.tooltip, [
    "Workspace: C:/work", "Server: NAV2017", `Database: ${TEST_DB}`, "Branch: TEST",
    "Base: refs/heads/main", "Base tip: abc123", "HEAD: def456",
  ].join("\n"));

  const branchItem = provider.getTreeItem(branchRow);
  assert.equal(branchItem.label, "Branch: TEST → Base: main");
  assert.equal(branchItem.description, undefined);
  assert.equal(branchItem.icon, "git-branch");
  assert.equal(branchItem.collapsibleState, 0);
  assert.equal(branchItem.command.command, SELECT_BASE);
});

test("multi-root folder row says Switch folder when no database is known", async () => {
  const { provider } = createView(summary({ status: { database: undefined } }), {
    getWorkspaceInfo: () => TEST_FOLDER,
  });
  const root = await provider.getChildren();

  assert.equal(root.length, 5);
  assert.equal(root[0].kind, "workspace");
  assert.equal(root[0].description, "Switch folder");
  assert.equal(root[1].kind, "header");
  assert.equal(root[1].description, undefined);
  assert.equal(root[1].label, "Branch: feature/x → Base: origin/main");
});

test("multi-root error states keep the clickable folder row first", async () => {
  const cases = [
    {
      code: "BASE_REF_UNAVAILABLE", errorCode: "BASE_REF_UNAVAILABLE",
      headerLabel: "Base branch unavailable", headerDescription: "Click to select a base branch",
      headerCommand: SELECT_BASE,
      infoId: "info:error:BASE_REF_UNAVAILABLE", infoLabel: "Select a base branch to continue",
      infoCommand: SELECT_BASE,
    },
    {
      code: "INVALID_CONFIG", errorCode: "INVALID_CONFIG",
      headerLabel: "NAV Sync", headerDescription: "unavailable", headerCommand: undefined,
      infoId: "info:error:INVALID_CONFIG", infoLabel: "NAV database is not configured",
      infoCommand: undefined,
    },
    {
      code: "DB_UNAVAILABLE", errorCode: "DB_UNAVAILABLE",
      headerLabel: "NAV Sync", headerDescription: "unavailable", headerCommand: undefined,
      infoId: "info:error:DB_UNAVAILABLE", infoLabel: "NAV database is unavailable",
      infoCommand: undefined,
    },
    {
      code: undefined, errorCode: undefined,
      headerLabel: "NAV Sync", headerDescription: "unavailable", headerCommand: undefined,
      infoId: "info:error:unknown", infoLabel: "NAV Sync unavailable",
      infoCommand: undefined,
    },
  ];
  for (const tc of cases) {
    const error = tc.code === undefined
      ? new Error("unexpected boom")
      : Object.assign(new Error(`${tc.code} detail`), { data: { code: tc.code } });
    const { provider, errors } = createView(error, { getWorkspaceInfo: () => TEST_FOLDER });
    const root = await provider.getChildren();

    assert.equal(errors.length, 1, String(tc.code));
    assert.equal(root.length, 3, String(tc.code));
    const [folderRow, header, info] = root;
    assert.equal(folderRow.kind, "workspace", String(tc.code));
    assert.equal(folderRow.label, "Folder: TEST", String(tc.code));
    assert.equal(folderRow.description, "Click to switch folder", String(tc.code));
    assert.equal(folderRow.command.command, SELECT_WORKSPACE, String(tc.code));
    assert.equal(folderRow.status, undefined, String(tc.code));

    assert.equal(header.kind, "header", String(tc.code));
    assert.equal(header.id, "header", String(tc.code));
    assert.equal(header.errorCode, tc.errorCode, String(tc.code));
    assert.equal(header.label, tc.headerLabel, String(tc.code));
    assert.equal(header.description, tc.headerDescription, String(tc.code));
    assert.equal(header.command?.command, tc.headerCommand, String(tc.code));

    assert.equal(info.kind, "info", String(tc.code));
    assert.equal(info.id, tc.infoId, String(tc.code));
    assert.equal(info.errorCode, tc.errorCode, String(tc.code));
    assert.equal(info.label, tc.infoLabel, String(tc.code));
    assert.equal(info.command?.command, tc.infoCommand, String(tc.code));
  }
});

test("multi-root folder switch from TEST to DEV updates the folder and branch rows", async () => {
  let folder = TEST_FOLDER;
  const options = {
    workspaceUri: WORKSPACE,
    getWorkspaceInfo: () => folder,
    getBaseParams: uri => ({ baseRef: uri === DEV_URI ? "refs/heads/release" : "refs/heads/main" }),
  };
  const { provider, calls } = createView((method, params) => summary({
    status: params.workspaceUri === DEV_URI
      ? { branch: "DEV", baseRef: params.baseRef, database: "Demo Database NAV (10-0)" }
      : { branch: "TEST", baseRef: params.baseRef, database: TEST_DB },
  }), options);

  const testRoot = await provider.getChildren();
  assert.equal(testRoot[0].label, "Folder: TEST");
  assert.equal(testRoot[0].description, `DB: ${TEST_DB}`);
  assert.equal(testRoot[1].label, "Branch: TEST → Base: main");

  folder = DEV_FOLDER;
  options.workspaceUri = DEV_URI;
  provider.refresh();
  const devRoot = await provider.getChildren();

  assert.equal(devRoot.length, 5);
  assert.equal(devRoot[0].kind, "workspace");
  assert.equal(devRoot[0].workspaceUri, DEV_URI);
  assert.equal(devRoot[0].label, "Folder: DEV");
  assert.equal(devRoot[0].description, "DB: Demo Database NAV (10-0)");
  assert.equal(devRoot[0].tooltip, [
    "Folder: DEV", "Path: C:/work/DEV", "Server: NAV2017", "Database: Demo Database NAV (10-0)",
    "Click to switch workspace folder / NAV database",
  ].join("\n"));
  assert.equal(devRoot[1].kind, "header");
  assert.equal(devRoot[1].label, "Branch: DEV → Base: release");
  assert.equal(devRoot[1].description, undefined);
  assert.equal(devRoot[1].command.command, SELECT_BASE);
  assert.deepEqual(calls.map(c => c.params), [
    { workspaceUri: WORKSPACE, baseRef: "refs/heads/main" },
    { workspaceUri: DEV_URI, baseRef: "refs/heads/release" },
  ]);
});

test("refresh adds the folder row when the workspace becomes multi-root", async () => {
  let multiRoot = false;
  const { provider } = createView(summary(), {
    getWorkspaceInfo: () => ({ name: "TEST", path: "C:/work/TEST", multiRoot }),
  });

  const single = await provider.getChildren();
  assert.deepEqual(single.map(node => node.kind), ["header", "group", "group", "group"]);

  multiRoot = true;
  provider.refresh();
  const multi = await provider.getChildren();
  assert.deepEqual(multi.map(node => node.kind), ["workspace", "header", "group", "group", "group"]);
  assert.equal(multi[0].label, "Folder: TEST");
  assert.equal(multi[1].description, undefined);
  provider.dispose();
});

test("single-root and folder-less states keep the original header without a folder row", async () => {
  const singleFolder = createView(summary(), {
    getWorkspaceInfo: () => ({ name: "DEV", path: "C:/work", multiRoot: false }),
  });
  const singleRoot = await singleFolder.provider.getChildren();
  assert.deepEqual(singleRoot.map(node => node.kind), ["header", "group", "group", "group"]);
  assert.equal(singleRoot[0].id, "header");
  assert.equal(singleRoot[0].label, "Branch: feature/x → Base: origin/main");
  assert.equal(singleRoot[0].description, "DB: CRONUS");
  assert.equal(singleRoot[0].icon, "git-branch");
  assert.equal(singleRoot[0].command.command, SELECT_BASE);
  assert.equal(singleFolder.provider.getTreeItem(singleRoot[0]).icon, "git-branch");

  const omitted = createView(summary());
  const omittedRoot = await omitted.provider.getChildren();
  assert.deepEqual(omittedRoot.map(node => node.kind), ["header", "group", "group", "group"]);
  assert.equal(omittedRoot[0].description, "DB: CRONUS");
  assert.equal(omittedRoot[0].command.command, SELECT_BASE);

  const singleError = createView(new Error("unexpected boom"), {
    getWorkspaceInfo: () => ({ name: "DEV", path: "C:/work", multiRoot: false }),
  });
  const singleErrorRoot = await singleError.provider.getChildren();
  assert.deepEqual(singleErrorRoot.map(node => node.kind), ["header", "info"]);
  assert.equal(singleErrorRoot[0].description, "unavailable");

  const missingWorkspace = createView(summary(), {
    workspaceUri: null,
    getWorkspaceInfo: () => TEST_FOLDER,
  });
  const missingRoot = await missingWorkspace.provider.getChildren();
  assert.equal(missingWorkspace.calls.length, 0);
  assert.deepEqual(missingRoot.map(node => node.kind), ["header", "info"]);
  assert.equal(missingRoot[0].description, "No workspace folder");
  assert.equal(missingRoot.some(node => node.kind === "workspace"), false);
});

test("formatNavSyncItemTooltip explains changed lines and keeps the legacy tooltip without a count", () => {
  const item = makeItem("Codeunit", 2, { name: "Company-Initialize" });
  assert.equal(
    formatNavSyncItemTooltip(item),
    "Codeunit 2 Company-Initialize\nPath: src/codeunit2.txt\nExists in DB: Yes\nCompiled: Yes\nModified in DB: No\nLocked: No",
  );
  assert.equal(formatNavSyncItemTooltip({ ...item, changedLines: 7 }).split("\n").at(-1), "Changed lines: 7");
  assert.equal(formatNavSyncItemTooltip({ ...item, changedLines: 0 }).split("\n").at(-1), "Changed lines: 0");
  assert.equal(
    formatNavSyncItemTooltip({ ...item, changedLines: 0, dbModified: true }).split("\n").at(-1),
    "Changed lines: 0 (Modified=Yes in NAV only)",
  );
  assert.equal(formatNavSyncItemTooltip({ ...item, changedLines: -1 }).includes("Changed lines"), false);
});

test("tree rows show changed-line counts from background updates only when present", async () => {
  const zero = makeItem("Codeunit", 2, {
    name: "Company-Initialize", changedLines: 0, dbModified: true, warning: "DB_MODIFIED",
  });
  const seven = makeItem("Codeunit", 11, { name: "Gen. Jnl.-Check Line", changedLines: 7 });
  const plain = makeItem("Page", 18);
  const { provider } = createView(summary({ branchChanges: [seven, plain], modified: [zero] }));
  const root = await provider.getChildren();

  const branchChildren = await provider.getChildren(root[1]);
  assert.deepEqual(branchChildren.map(node => node.label), [
    "Codeunit 11 Gen. Jnl.-Check Line (7)",
    "Page 18",
  ]);
  assert.equal(provider.getTreeItem(branchChildren[0]).label, "Codeunit 11 Gen. Jnl.-Check Line (7)");
  assert.match(branchChildren[0].tooltip, /Changed lines: 7/);
  assert.doesNotMatch(branchChildren[1].tooltip, /Changed lines/);

  const modifiedChildren = await provider.getChildren(root[2]);
  assert.equal(modifiedChildren[0].label, "Codeunit 2 Company-Initialize (0)");
  assert.match(modifiedChildren[0].tooltip, /Changed lines: 0 \(Modified=Yes in NAV only\)/);
});
