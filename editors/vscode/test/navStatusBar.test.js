const assert = require("node:assert/strict");
const { test } = require("node:test");
const {
  canonicalUriKey,
  createNavStatusController,
  formatNavStatusBar,
  navStatusMenuCommand,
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

function setup({ platform = "win32", activeEditor, quickPickResult, useMarkdown = true } = {}) {
  const calls = {
    shows: 0,
    hides: 0,
    disposes: 0,
    focus: [],
    compile: [],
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
    refreshStatus: (uri) => calls.refresh.push(uri),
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
  compileCase.controller.handleStatus({ uri, configured: true, state: "ok" });
  await compileCase.controller.openMenu();
  assert.equal(compileCase.calls.quickPickItems[0][0].label, "$(play) Compile in NAV");
  assert.equal(compileCase.calls.quickPickItems[0][1].label, "$(refresh) Refresh NAV DB Status");
  assert.deepEqual(compileCase.calls.compile, [uri]);
  assert.deepEqual(compileCase.calls.refresh, []);

  const offlineCase = setup({
    activeEditor: editor,
    quickPickResult: (items) => items[0],
  });
  offlineCase.controller.handleStatus({ uri, configured: true, state: "offline", error: "down" });
  await offlineCase.controller.openMenu();
  assert.equal(offlineCase.calls.quickPickItems[0][0].label, "$(refresh) Refresh NAV DB Status (Retry)");
  assert.equal(offlineCase.calls.quickPickItems[0][1].label, "$(play) Compile in NAV");
  assert.deepEqual(offlineCase.calls.refresh, [uri]);
  assert.deepEqual(offlineCase.calls.compile, []);

  const cancelCase = setup({
    activeEditor: editor,
    quickPickResult: undefined,
  });
  cancelCase.controller.handleStatus({ uri, configured: true, state: "ok" });
  await cancelCase.controller.openMenu();
  assert.deepEqual(cancelCase.calls.compile, []);
  assert.deepEqual(cancelCase.calls.refresh, []);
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
