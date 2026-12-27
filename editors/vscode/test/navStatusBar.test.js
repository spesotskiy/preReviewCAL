const assert = require("node:assert/strict");
const { test } = require("node:test");
const {
  buildNavDbUri,
  createNavDbContentProvider,
  navDbScheme,
} = require("../out/navDbContentProvider.js");
const {
  canonicalUriKey,
  createNavStatusController,
  formatNavStatusBar,
  navExportObjectRequestMethod,
  navExportToFileCommand,
  navStatusMenuCommand,
  runDiffWithNav,
  runExportFromNav,
} = require("../out/navStatusBar.js");

class FakeThemeColor {
  constructor(id) {
    this.id = id;
  }
}

class FakeMarkdownString {
  constructor(value) {
    this.value = value;
  }
}

function makeEditor(uri, languageId = "cal", scheme = "file") {
  return {
    document: {
      uri: {
        scheme,
        toString: () => uri,
      },
      languageId,
    },
  };
}

function setup({ platform = "win32", activeEditor, quickPickResult, useMarkdown = true, navSync } = {}) {
  const calls = {
    shows: 0,
    hides: 0,
    disposes: 0,
    focus: [],
    compile: [],
    diff: [],
    export: [],
    refresh: [],
    quickPickItems: [],
  };

  const item = {
    text: "",
    color: undefined,
    backgroundColor: undefined,
    tooltip: undefined,
    command: undefined,
    visible: false,
    show() {
      this.visible = true;
      calls.shows += 1;
    },
    hide() {
      this.visible = false;
      calls.hides += 1;
    },
    dispose() {
      calls.disposes += 1;
    },
  };

  const vscodeApi = {
    StatusBarAlignment: { Right: 2 },
    ThemeColor: FakeThemeColor,
    ...(useMarkdown ? { MarkdownString: FakeMarkdownString } : {}),
    window: {
      activeTextEditor: activeEditor,
      createStatusBarItem(alignment, priority) {
        assert.equal(alignment, 2);
        assert.equal(priority, 100);
        return item;
      },
      async showQuickPick(items) {
        calls.quickPickItems.push(items);
        if (typeof quickPickResult === "function") {
          return quickPickResult(items);
        }
        return quickPickResult;
      },
    },
  };

  const controller = createNavStatusController(vscodeApi, {
    platform,
    sendFocus: (uri) => calls.focus.push(uri),
    compile: (uri) => calls.compile.push(uri),
    diffWithNav: (uri) => calls.diff.push(uri),
    exportFromNav: (uri) => calls.export.push(uri),
    refreshStatus: (uri) => calls.refresh.push(uri),
    ...(navSync ? { navSync } : {}),
  });

  return { controller, item, vscodeApi, calls };
}

test("uncompiled status uses warning color without background and shows full tooltip details", () => {
  const { vscodeApi } = setup();

  const plain = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "uncompiled",
    objectType: "Codeunit",
    objectId: 12,
    compiled: false,
    modified: true,
    locked: false,
    versionList: "NAVW110.00,CUST1.0",
    dbDate: "2026-12-25",
    dbTime: "10:15:00",
    syncState: "match",
  }, vscodeApi);
  assert.equal(plain.text, "$(warning) NAV: Uncompiled");
  assert.ok(plain.color instanceof FakeThemeColor);
  assert.equal(plain.color.id, "editorWarning.foreground");
  assert.equal(plain.backgroundColor, undefined);
  assert.ok(plain.tooltip instanceof FakeMarkdownString);
  assert.match(plain.tooltip.value, /Codeunit 12/);
  assert.match(plain.tooltip.value, /Compiled: No/);
  assert.match(plain.tooltip.value, /Code vs DB: Matches/);
  assert.match(plain.tooltip.value, /Modified in DB: Yes/);
  assert.match(plain.tooltip.value, /Locked: No/);
  assert.match(plain.tooltip.value, /Version List: NAVW110\.00,CUST1\.0/);
  assert.match(plain.tooltip.value, /DB Date\/Time: 2026-12-25 10:15:00/);
  assert.match(plain.tooltip.value, /Click for NAV actions/);

  const withDiffAndLock = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "uncompiled",
    objectType: "Codeunit",
    objectId: 12,
    compiled: false,
    locked: true,
    lockedBy: "DOMAIN\\dev",
    syncState: "diff",
  }, vscodeApi);
  assert.equal(withDiffAndLock.text, "$(warning) NAV: Uncompiled · Diff $(lock)");
  assert.equal(withDiffAndLock.color.id, "editorWarning.foreground");
  assert.equal(withDiffAndLock.backgroundColor, undefined);
  assert.match(withDiffAndLock.tooltip.value, /Compiled: No/);
  assert.match(withDiffAndLock.tooltip.value, /Code vs DB: Differs/);
  assert.match(withDiffAndLock.tooltip.value, /Locked: Yes \(DOMAIN\\dev\)/);
});

test("ok, not_in_db, offline and loading states format with calm styling and plain tooltip fallback", () => {
  const { vscodeApi } = setup();
  const plainApi = { ThemeColor: FakeThemeColor };

  const okMatch = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "ok",
    compiled: true,
    syncState: "match",
  }, vscodeApi);
  assert.equal(okMatch.text, "$(check) NAV");
  assert.equal(okMatch.color, undefined);
  assert.equal(okMatch.backgroundColor, undefined);

  const okDiff = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "ok",
    compiled: true,
    locked: true,
    syncState: "diff",
  }, vscodeApi);
  assert.equal(okDiff.text, "$(git-compare) NAV: Diff $(lock)");
  assert.equal(okDiff.color, undefined);
  assert.equal(okDiff.backgroundColor, undefined);

  const okChecking = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "ok",
    compiled: true,
    syncState: "checking",
  }, vscodeApi);
  assert.equal(okChecking.text, "$(check) NAV $(sync~spin)");
  assert.equal(okChecking.color, undefined);
  assert.equal(okChecking.backgroundColor, undefined);

  const notInDb = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "not_in_db",
  }, plainApi);
  assert.equal(notInDb.text, "$(circle-slash) NAV: Not in DB");
  assert.equal(notInDb.color, undefined);
  assert.equal(notInDb.backgroundColor, undefined);
  assert.equal(typeof notInDb.tooltip, "string");

  const offline = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "offline",
    error: "SQL Server connection refused",
  }, vscodeApi);
  assert.equal(offline.text, "$(cloud-offline) NAV");
  assert.equal(offline.color, undefined);
  assert.equal(offline.backgroundColor, undefined);
  assert.match(offline.tooltip.value, /SQL Server connection refused/);

  const loading = formatNavStatusBar({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "loading",
  }, vscodeApi);
  assert.equal(loading.text, "$(sync~spin) NAV");
  assert.equal(loading.color, undefined);
  assert.equal(loading.backgroundColor, undefined);
});

test("configured false hides the status bar", () => {
  const editor = makeEditor("file:///C:/work/c12.txt");
  const { controller, item } = setup({ activeEditor: editor });
  assert.equal(item.command, navStatusMenuCommand);

  controller.handleStatus({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "ok",
  });
  assert.equal(item.visible, true);

  controller.handleStatus({
    uri: "file:///C:/work/c12.txt",
    configured: false,
    state: "offline",
  });
  assert.equal(item.visible, false);
});

test("switching to non-cal or untitled editor hides status bar and does not send navFocus", () => {
  const calEditor = makeEditor("file:///C:/work/c12.txt", "cal", "file");
  const jsonEditor = makeEditor("file:///C:/work/package.json", "json", "file");
  const untitledEditor = makeEditor("untitled:Untitled-1", "cal", "untitled");
  const { controller, item, vscodeApi, calls } = setup({ activeEditor: calEditor });

  controller.handleStatus({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "ok",
  });
  assert.equal(item.visible, true);

  vscodeApi.window.activeTextEditor = jsonEditor;
  controller.handleActiveEditorChange(jsonEditor);
  assert.equal(item.visible, false);
  assert.deepEqual(calls.focus, []);

  vscodeApi.window.activeTextEditor = untitledEditor;
  controller.handleActiveEditorChange(untitledEditor);
  assert.equal(item.visible, false);
  assert.deepEqual(calls.focus, []);

  vscodeApi.window.activeTextEditor = undefined;
  controller.handleActiveEditorChange(undefined);
  assert.equal(item.visible, false);
  assert.deepEqual(calls.focus, []);
});

test("notification for inactive URI is cached without overwriting active status bar", () => {
  const editorA = makeEditor("file:///C:/work/c12.txt");
  const editorB = makeEditor("file:///C:/work/c13.txt");
  const { controller, item, vscodeApi } = setup({ activeEditor: editorA });

  controller.handleStatus({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "ok",
  });
  assert.equal(item.text, "$(check) NAV");

  controller.handleStatus({
    uri: "file:///C:/work/c13.txt",
    configured: true,
    state: "uncompiled",
  });
  assert.equal(item.text, "$(check) NAV");
  assert.equal(item.color, undefined);

  vscodeApi.window.activeTextEditor = editorB;
  controller.handleActiveEditorChange(editorB);
  assert.equal(item.text, "$(warning) NAV: Uncompiled");
  assert.equal(item.color.id, "editorWarning.foreground");
});

test("window focus sends navFocus only when focused on a C/AL file", () => {
  const calUri = "file:///C:/work/c12.txt";
  const calEditor = makeEditor(calUri);
  const { controller, vscodeApi, calls } = setup({ activeEditor: calEditor });

  controller.handleWindowStateChange({ focused: false });
  assert.deepEqual(calls.focus, []);

  controller.handleWindowStateChange({ focused: true });
  assert.deepEqual(calls.focus, [calUri]);

  vscodeApi.window.activeTextEditor = makeEditor("file:///C:/work/readme.md", "markdown", "file");
  controller.handleWindowStateChange({ focused: true });
  assert.deepEqual(calls.focus, [calUri]);
});

test("windows URI normalization matches percent-encoded lowercase drive letter with uppercase URI", () => {
  assert.equal(
    canonicalUriKey("file:///c%3A/work/c12.txt", "win32"),
    canonicalUriKey("file:///C:/work/c12.txt", "win32"),
  );

  const editor = makeEditor("file:///C:/work/c12.txt");
  const { controller, item } = setup({ platform: "win32", activeEditor: editor });

  controller.handleStatus({
    uri: "file:///c%3A/work/c12.txt",
    configured: true,
    state: "ok",
  });
  assert.equal(item.visible, true);
  assert.equal(item.text, "$(check) NAV");
});

test("quick pick menu runs selected compile/refresh command and ignores cancellation", async () => {
  const uri = "file:///C:/work/c12.txt";
  const editor = makeEditor(uri);

  const compileCase = setup({
    activeEditor: editor,
    quickPickResult: (items) => items.find((entry) => entry.action === "compile"),
  });
  compileCase.controller.handleStatus({ uri, configured: true, state: "ok", syncState: "match" });
  await compileCase.controller.openMenu();
  assert.deepEqual(
    compileCase.calls.quickPickItems[0].map((entry) => entry.label),
    [
      "$(play) Compile in NAV",
      "$(cloud-download) Export from NAV to repo",
      "$(refresh) Refresh NAV DB Status",
    ],
  );
  assert.deepEqual(compileCase.calls.compile, [uri]);
  assert.deepEqual(compileCase.calls.diff, []);
  assert.deepEqual(compileCase.calls.export, []);
  assert.deepEqual(compileCase.calls.refresh, []);

  const offlineCase = setup({
    activeEditor: editor,
    quickPickResult: (items) => items[0],
  });
  offlineCase.controller.handleStatus({ uri, configured: true, state: "offline", error: "down" });
  await offlineCase.controller.openMenu();
  assert.deepEqual(
    offlineCase.calls.quickPickItems[0].map((entry) => entry.label),
    [
      "$(refresh) Refresh NAV DB Status (Retry)",
      "$(play) Compile in NAV",
      "$(diff) Diff with NAV DB",
      "$(cloud-download) Export from NAV to repo",
    ],
  );
  assert.deepEqual(offlineCase.calls.refresh, [uri]);
  assert.deepEqual(offlineCase.calls.compile, []);
  assert.deepEqual(offlineCase.calls.diff, []);
  assert.deepEqual(offlineCase.calls.export, []);

  const cancelCase = setup({
    activeEditor: editor,
    quickPickResult: undefined,
  });
  cancelCase.controller.handleStatus({ uri, configured: true, state: "ok" });
  await cancelCase.controller.openMenu();
  assert.deepEqual(cancelCase.calls.compile, []);
  assert.deepEqual(cancelCase.calls.diff, []);
  assert.deepEqual(cancelCase.calls.export, []);
  assert.deepEqual(cancelCase.calls.refresh, []);
});

test("quick pick prioritizes diff when syncState is diff and dispatches diff/export actions", async () => {
  const uri = "file:///C:/work/c12.txt";
  const editor = makeEditor(uri);

  const diffCase = setup({
    activeEditor: editor,
    quickPickResult: (items) => items.find((entry) => entry.action === "diff"),
  });
  diffCase.controller.handleStatus({ uri, configured: true, state: "ok", syncState: "diff" });
  await diffCase.controller.openMenu();
  assert.deepEqual(
    diffCase.calls.quickPickItems[0].map((entry) => entry.label),
    [
      "$(diff) Diff with NAV DB",
      "$(play) Compile in NAV",
      "$(cloud-download) Export from NAV to repo",
      "$(refresh) Refresh NAV DB Status",
    ],
  );
  assert.deepEqual(diffCase.calls.diff, [uri]);
  assert.deepEqual(diffCase.calls.compile, []);
  assert.deepEqual(diffCase.calls.export, []);
  assert.deepEqual(diffCase.calls.refresh, []);

  const exportCase = setup({
    activeEditor: editor,
    quickPickResult: (items) => items.find((entry) => entry.action === "export"),
  });
  exportCase.controller.handleStatus({ uri, configured: true, state: "ok", syncState: "diff" });
  await exportCase.controller.openMenu();
  assert.deepEqual(exportCase.calls.export, [uri]);
  assert.deepEqual(exportCase.calls.diff, []);
  assert.deepEqual(exportCase.calls.compile, []);
  assert.deepEqual(exportCase.calls.refresh, []);
});

test("quick pick menu hides Diff with NAV DB on match/not_in_db and keeps it otherwise", async () => {
  const uri = "file:///C:/work/c12.txt";
  const editor = makeEditor(uri);

  async function openMenuWith(statusFields, pickAction) {
    const ctx = setup({
      activeEditor: editor,
      quickPickResult: pickAction
        ? (items) => items.find((entry) => entry.action === pickAction)
        : undefined,
    });
    ctx.controller.handleStatus({ uri, configured: true, ...statusFields });
    await ctx.controller.openMenu();
    return ctx;
  }

  const labelsOf = (ctx) => ctx.calls.quickPickItems[0].map((entry) => entry.label);
  const actionsOf = (ctx) => ctx.calls.quickPickItems[0].map((entry) => entry.action);

  const noDiffLabels = [
    "$(play) Compile in NAV",
    "$(cloud-download) Export from NAV to repo",
    "$(refresh) Refresh NAV DB Status",
  ];
  const defaultLabels = [
    "$(play) Compile in NAV",
    "$(diff) Diff with NAV DB",
    "$(cloud-download) Export from NAV to repo",
    "$(refresh) Refresh NAV DB Status",
  ];
  const diffFirstLabels = [
    "$(diff) Diff with NAV DB",
    "$(play) Compile in NAV",
    "$(cloud-download) Export from NAV to repo",
    "$(refresh) Refresh NAV DB Status",
  ];

  // 1. ok + match: no Diff item.
  {
    const ctx = await openMenuWith({ state: "ok", syncState: "match" });
    assert.deepEqual(labelsOf(ctx), noDiffLabels);
    assert.ok(!actionsOf(ctx).includes("diff"));
  }

  // 2. uncompiled + match: no Diff item.
  {
    const ctx = await openMenuWith({ state: "uncompiled", syncState: "match" });
    assert.deepEqual(labelsOf(ctx), noDiffLabels);
    assert.ok(!actionsOf(ctx).includes("diff"));
  }

  // 3. not_in_db: no Diff item.
  {
    const ctx = await openMenuWith({ state: "not_in_db" });
    assert.deepEqual(labelsOf(ctx), noDiffLabels);
    assert.ok(!actionsOf(ctx).includes("diff"));
  }

  // 4-5. diff syncState: Diff item present and first (ok and uncompiled).
  for (const state of ["ok", "uncompiled"]) {
    const ctx = await openMenuWith({ state, syncState: "diff" });
    assert.deepEqual(labelsOf(ctx), diffFirstLabels);
    assert.equal(actionsOf(ctx)[0], "diff");
  }

  // 6. unknown/checking (and unchecked/loading fallback): Diff stays available.
  for (const statusFields of [
    { state: "ok", syncState: "unknown" },
    { state: "ok", syncState: "checking" },
    { state: "ok" },
    { state: "loading" },
  ]) {
    const ctx = await openMenuWith(statusFields);
    assert.deepEqual(labelsOf(ctx), defaultLabels);
    assert.ok(actionsOf(ctx).includes("diff"));
  }

  // 7. offline: Diff item present, order unchanged.
  {
    const ctx = await openMenuWith({ state: "offline", error: "down" });
    assert.deepEqual(labelsOf(ctx), [
      "$(refresh) Refresh NAV DB Status (Retry)",
      "$(play) Compile in NAV",
      "$(diff) Diff with NAV DB",
      "$(cloud-download) Export from NAV to repo",
    ]);
  }

  // 8. With Diff hidden (match), remaining items still dispatch their callbacks.
  for (const [action, callKey] of [
    ["compile", "compile"],
    ["export", "export"],
    ["refresh", "refresh"],
  ]) {
    const ctx = await openMenuWith({ state: "ok", syncState: "match" }, action);
    assert.deepEqual(labelsOf(ctx), noDiffLabels);
    assert.deepEqual(ctx.calls[callKey], [uri]);
    assert.deepEqual(ctx.calls.diff, []);
  }
});

test("navDbContentProvider builds virtual URIs, emits onDidChange, returns content and clears", () => {
  assert.equal(navDbScheme, "prereviewcal-navdb");
  assert.equal(navExportObjectRequestMethod, "prereviewcal/navExportObject");
  assert.equal(navExportToFileCommand, "prereviewcal.nav.exportToFile");

  const makeUri = (parts) => ({
    ...parts,
    toString: () => `${parts.scheme}:${parts.path}?${parts.query}`,
  });
  const sourceUri = "file:///C:/work/Codeunit 12.txt";
  const virtualUri = buildNavDbUri(makeUri, "Codeunit", 12, sourceUri);
  assert.equal(virtualUri.scheme, "prereviewcal-navdb");
  assert.equal(virtualUri.path, "/Codeunit 12 (NAV DB).txt");
  assert.equal(virtualUri.query, `src=${encodeURIComponent(sourceUri)}`);

  const provider = createNavDbContentProvider();
  const changed = [];
  const sub = provider.onDidChange((uri) => changed.push(uri.toString()));

  assert.equal(provider.provideTextDocumentContent(virtualUri), "");
  provider.setContent(virtualUri, "OBJECT Codeunit 12 Test\n");
  assert.equal(provider.provideTextDocumentContent(virtualUri), "OBJECT Codeunit 12 Test\n");
  assert.deepEqual(changed, [virtualUri.toString()]);

  sub.dispose();
  provider.setContent(virtualUri, "UPDATED");
  assert.equal(provider.provideTextDocumentContent(virtualUri), "UPDATED");
  assert.deepEqual(changed, [virtualUri.toString()]);

  provider.clear();
  assert.equal(provider.provideTextDocumentContent(virtualUri), "");
});

test("runDiffWithNav updates content provider and opens vscode.diff, and reports errors without opening diff", async () => {
  const uri = "file:///C:/work/c12.txt";
  const rightUri = { scheme: "file", path: "/C:/work/c12.txt", query: "", toString: () => uri };
  const makeUri = (parts) => ({
    ...parts,
    toString: () => `${parts.scheme}:${parts.path}?${parts.query}`,
  });

  const provider = createNavDbContentProvider();
  const commands = [];
  const errors = [];

  const ok = await runDiffWithNav({
    uri,
    rightUri,
    fileName: "c12.txt",
    uriBuilder: makeUri,
    contentProvider: provider,
    exportObject: async (target) => {
      assert.equal(target, uri);
      return {
        uri,
        objectType: "Codeunit",
        objectId: 12,
        text: "DB TEXT",
        hash: "abc",
      };
    },
    executeCommand: async (command, ...args) => {
      commands.push({ command, args });
    },
    showErrorMessage: (message) => errors.push(message),
  });

  assert.equal(ok, true);
  assert.deepEqual(errors, []);
  assert.equal(commands.length, 1);
  assert.equal(commands[0].command, "vscode.diff");
  const [leftUri, targetRightUri, title] = commands[0].args;
  assert.equal(leftUri.scheme, "prereviewcal-navdb");
  assert.equal(provider.provideTextDocumentContent(leftUri), "DB TEXT");
  assert.equal(targetRightUri, rightUri);
  assert.equal(title, "Codeunit 12 (NAV DB) ↔ c12.txt");

  const failCommands = [];
  const failErrors = [];
  const failed = await runDiffWithNav({
    uri,
    rightUri,
    fileName: "c12.txt",
    uriBuilder: makeUri,
    contentProvider: provider,
    exportObject: async () => {
      throw new Error("DB unreachable");
    },
    executeCommand: async (command, ...args) => failCommands.push({ command, args }),
    showErrorMessage: (message) => failErrors.push(message),
  });

  assert.equal(failed, false);
  assert.deepEqual(failCommands, []);
  assert.equal(failErrors.length, 1);
  assert.match(failErrors[0], /PreReviewCAL: Diff with NAV DB failed: DB unreachable/);
});

test("runExportFromNav handles cancel, clean overwrite, dirty overwrite with revert, and errors", async () => {
  const uri = "file:///C:/work/c12.txt";

  // 1. Cancel does nothing.
  {
    const exported = [];
    const commands = [];
    const warnings = [];
    const info = [];
    const errors = [];
    const ok = await runExportFromNav({
      uri,
      fileName: "c12.txt",
      isDirty: false,
      objectType: "Codeunit",
      objectId: 12,
      exportToFile: async (target) => {
        exported.push(target);
        return { uri, objectType: "Codeunit", objectId: 12, text: "", hash: "abc", written: true };
      },
      executeCommand: async (command) => commands.push(command),
      showWarningMessage: async (message, options) => {
        warnings.push({ message, options });
        return undefined;
      },
      showInformationMessage: (message) => info.push(message),
      showErrorMessage: (message) => errors.push(message),
    });
    assert.equal(ok, false);
    assert.equal(warnings[0].options.modal, true);
    assert.match(warnings[0].message, /Overwrite c12\.txt with Codeunit 12 from NAV DB\?/);
    assert.deepEqual(exported, []);
    assert.deepEqual(commands, []);
    assert.deepEqual(info, []);
    assert.deepEqual(errors, []);
  }

  // 2. Confirm on clean file exports without revert and shows info message.
  {
    const exported = [];
    const commands = [];
    const info = [];
    const errors = [];
    const ok = await runExportFromNav({
      uri,
      fileName: "c12.txt",
      isDirty: false,
      exportToFile: async (target) => {
        exported.push(target);
        return { uri, objectType: "Table", objectId: 18, text: "", hash: "def", written: true };
      },
      executeCommand: async (command) => commands.push(command),
      showWarningMessage: async (message) => {
        assert.match(message, /Overwrite c12\.txt with the object from NAV DB\?/);
        return "Overwrite";
      },
      showInformationMessage: (message) => info.push(message),
      showErrorMessage: (message) => errors.push(message),
    });
    assert.equal(ok, true);
    assert.deepEqual(exported, [uri]);
    assert.deepEqual(commands, []);
    assert.deepEqual(info, ["PreReviewCAL: Exported Table 18 from NAV DB."]);
    assert.deepEqual(errors, []);
  }

  // 3. Confirm on dirty file warns about unsaved changes and reverts after export.
  {
    const exported = [];
    const commands = [];
    const info = [];
    const warnings = [];
    const ok = await runExportFromNav({
      uri,
      fileName: "c12.txt",
      isDirty: true,
      objectType: "Codeunit",
      objectId: 12,
      exportToFile: async (target) => {
        exported.push(target);
        return { uri, objectType: "Codeunit", objectId: 12, text: "", hash: "ghi", written: true };
      },
      executeCommand: async (command) => commands.push(command),
      showWarningMessage: async (message, options) => {
        warnings.push({ message, options });
        return "Overwrite";
      },
      showInformationMessage: (message) => info.push(message),
      showErrorMessage: () => {},
    });
    assert.equal(ok, true);
    assert.equal(warnings[0].options.modal, true);
    assert.match(warnings[0].message, /unsaved changes/i);
    assert.deepEqual(exported, [uri]);
    assert.deepEqual(commands, ["workbench.action.files.revert"]);
    assert.deepEqual(info, ["PreReviewCAL: Exported Codeunit 12 from NAV DB."]);
  }

  // 4. Error on exportToFile shows error message and does NOT revert.
  {
    const commands = [];
    const errors = [];
    const ok = await runExportFromNav({
      uri,
      fileName: "c12.txt",
      isDirty: true,
      objectType: "Codeunit",
      objectId: 12,
      exportToFile: async () => {
        throw new Error("write denied");
      },
      executeCommand: async (command) => commands.push(command),
      showWarningMessage: async () => "Overwrite",
      showInformationMessage: () => {},
      showErrorMessage: (message) => errors.push(message),
    });
    assert.equal(ok, false);
    assert.deepEqual(commands, []);
    assert.equal(errors.length, 1);
    assert.match(errors[0], /PreReviewCAL: Export from NAV failed: write denied/);
  }
});

test("NAV Sync menu entries append to the existing NAV menu and dispatch their commands", async () => {
  const uri = "file:///C:/work/c12.txt";
  const editor = makeEditor(uri);
  const dispatched = [];
  const ctx = setup({
    activeEditor: editor,
    quickPickResult: (items) => items.find((entry) => entry.action === "prereviewcal.navSync.importBranch"),
    navSync: {
      entries: [
        { label: "$(cloud-download) NAV: Import Branch Changes…", command: "prereviewcal.navSync.importBranch" },
        { label: "$(refresh) NAV Sync: Refresh", command: "prereviewcal.navSync.refresh" },
      ],
      run: (command) => dispatched.push(command),
    },
  });
  ctx.controller.handleStatus({ uri, configured: true, state: "ok", syncState: "match" });
  await ctx.controller.openMenu();

  assert.deepEqual(
    ctx.calls.quickPickItems[0].map((entry) => entry.label),
    [
      "$(play) Compile in NAV",
      "$(cloud-download) Export from NAV to repo",
      "$(refresh) Refresh NAV DB Status",
      "$(cloud-download) NAV: Import Branch Changes…",
      "$(refresh) NAV Sync: Refresh",
    ],
  );
  assert.deepEqual(dispatched, ["prereviewcal.navSync.importBranch"]);
  assert.deepEqual(ctx.calls.compile, []);
  assert.deepEqual(ctx.calls.diff, []);
  assert.deepEqual(ctx.calls.export, []);
  assert.deepEqual(ctx.calls.refresh, []);

  // Cancelling the menu still performs no action.
  const cancelled = setup({
    activeEditor: editor,
    quickPickResult: undefined,
    navSync: { entries: [], run: () => assert.fail("must not run") },
  });
  cancelled.controller.handleStatus({ uri, configured: true, state: "ok" });
  await cancelled.controller.openMenu();
});

test("reset clears cached statuses and hides the status bar", () => {
  const editor = makeEditor("file:///C:/work/c12.txt");
  const { controller, item } = setup({ activeEditor: editor });

  controller.handleStatus({
    uri: "file:///C:/work/c12.txt",
    configured: true,
    state: "ok",
  });
  assert.equal(item.visible, true);

  controller.reset();
  assert.equal(item.visible, false);

  controller.handleActiveEditorChange(editor);
  assert.equal(item.visible, false);
});
