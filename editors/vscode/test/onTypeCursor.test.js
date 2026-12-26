const assert = require("node:assert/strict");
const { test } = require("node:test");
const {
  createOnTypeCursorMiddleware,
  findInsertedProcVarCursor,
} = require("../out/onTypeCursor.js");

function pos(line, character) {
  return { line, character };
}

function range(startLine, startChar, endLine, endChar) {
  return { start: pos(startLine, startChar), end: pos(endLine, endChar) };
}

class FakeSelection {
  constructor(anchorLine, anchorCharacter, activeLine, activeCharacter) {
    this.anchor = pos(anchorLine, anchorCharacter);
    this.active = pos(activeLine, activeCharacter);
    this.isEmpty = anchorLine === activeLine && anchorCharacter === activeCharacter;
  }
}

function makeDoc(uriString, lines) {
  return {
    uri: { toString: () => uriString },
    lineCount: lines.length,
    lineAt(line) {
      return { text: lines[line] };
    },
  };
}

function createHarness(options = {}) {
  const listeners = new Set();
  const docUri = options.docUri ?? "file:///repo/c50000.txt";
  const initialSelection = options.selection ?? new FakeSelection(7, 4, 7, 4);
  const editor = {
    document: makeDoc(docUri, options.lines ?? []),
    selection: initialSelection,
    selections: options.selections ?? [initialSelection],
  };
  let disposedCount = 0;

  const api = {
    Selection: FakeSelection,
    workspace: {
      onDidChangeTextDocument(listener) {
        listeners.add(listener);
        return {
          dispose() {
            if (listeners.delete(listener)) {
              disposedCount++;
            }
          },
        };
      },
    },
    window: {
      activeTextEditor: options.activeTextEditor === undefined ? editor : options.activeTextEditor,
    },
  };

  const controller = createOnTypeCursorMiddleware(api, options.timeoutMs ?? 250);
  return {
    api,
    editor,
    controller,
    listenerCount: () => listeners.size,
    disposedCount: () => disposedCount,
    emitChange(event) {
      for (const listener of [...listeners]) {
        listener(event);
      }
    },
  };
}

test("findInsertedProcVarCursor matches single-line VAR insert immediately above BEGIN", () => {
  const crlfEdit = [{ range: range(5, 0, 5, 4), newText: "    VAR\r\n      " }];
  assert.deepEqual(findInsertedProcVarCursor(crlfEdit, pos(6, 4), "\n"), {
    varLine: 5,
    targetLine: 6,
    targetChar: 6,
    expectedVarLine: "    VAR",
    expectedDeclLine: "      ",
  });

  const lfCustomIndent = [{ range: range(10, 0, 10, 0), newText: "      VAR\n          " }];
  assert.deepEqual(findInsertedProcVarCursor(lfCustomIndent, pos(11, 0), "\n"), {
    varLine: 10,
    targetLine: 11,
    targetChar: 10,
    expectedVarLine: "      VAR",
    expectedDeclLine: "          ",
  });
});

test("findInsertedProcVarCursor ignores Enter on blank line below header and other edits", () => {
  const edit = [{ range: range(5, 0, 5, 4), newText: "    VAR\r\n      " }];
  // Enter after PROCEDURE X(); puts cursor on the edited line itself.
  assert.equal(findInsertedProcVarCursor(edit, pos(5, 4), "\n"), undefined);
  // Non-newline trigger.
  assert.equal(findInsertedProcVarCursor(edit, pos(6, 4), ";"), undefined);
  // Multiple edits or missing edits.
  assert.equal(findInsertedProcVarCursor([edit[0], edit[0]], pos(6, 4), "\n"), undefined);
  assert.equal(findInsertedProcVarCursor([], pos(6, 4), "\n"), undefined);
  assert.equal(findInsertedProcVarCursor(undefined, pos(6, 4), "\n"), undefined);
  // Multi-line range.
  assert.equal(
    findInsertedProcVarCursor([{ range: range(4, 0, 5, 4), newText: "    VAR\r\n      " }], pos(6, 4), "\n"),
    undefined,
  );
  // Non-VAR edit text.
  assert.equal(
    findInsertedProcVarCursor([{ range: range(5, 0, 5, 4), newText: "    BEGIN\r\n      " }], pos(6, 4), "\n"),
    undefined,
  );
});

test("middleware moves cursor into blank line under VAR when BEGIN shifts down", async () => {
  const postLines = [
    "OBJECT Codeunit 50000 Test",
    "{",
    "  CODE",
    "  {",
    "    PROCEDURE Foo();",
    "    VAR",
    "      ",
    "    BEGIN",
  ];
  const harness = createHarness({ selection: new FakeSelection(7, 4, 7, 4) });
  const doc = makeDoc("file:///repo/c50000.txt", postLines);
  const edit = [{ range: range(5, 0, 5, 4), newText: "    VAR\r\n      " }];

  const result = await harness.controller.middleware.provideOnTypeFormattingEdits(
    doc,
    pos(6, 4),
    "\n",
    { tabSize: 2, insertSpaces: true },
    { isCancellationRequested: false },
    async () => edit,
  );

  assert.deepEqual(result, edit);
  assert.equal(harness.listenerCount(), 1);

  // Unrelated document change and empty metadata change must be ignored without disposing.
  harness.emitChange({
    document: makeDoc("file:///repo/other.txt", postLines),
    contentChanges: [{ range: range(5, 0, 5, 4), text: "    VAR\r\n      " }],
  });
  harness.emitChange({ document: doc, contentChanges: [] });
  assert.equal(harness.listenerCount(), 1);
  assert.deepEqual(harness.editor.selection.active, pos(7, 4));

  // Real onTypeFormatting edit lands.
  harness.emitChange({
    document: doc,
    contentChanges: [{ range: range(5, 0, 5, 4), text: "    VAR\r\n      " }],
  });

  assert.equal(harness.listenerCount(), 0);
  assert.equal(harness.disposedCount(), 1);
  assert.deepEqual(harness.editor.selection.anchor, pos(6, 6));
  assert.deepEqual(harness.editor.selection.active, pos(6, 6));
});

test("middleware tolerates pre-edit ExtHost selection and minimized whitespace contentChanges", async () => {
  const postLines = [
    "OBJECT Codeunit 50000 Test",
    "{",
    "  CODE",
    "  {",
    "    PROCEDURE Foo();",
    "    VAR",
    "      ",
    "    BEGIN",
  ];
  // Selection still at pre-edit BEGIN line (6) when onDidChangeTextDocument fires.
  const harness = createHarness({ selection: new FakeSelection(6, 4, 6, 4) });
  const doc = makeDoc("file:///repo/c50000.txt", postLines);
  const edit = [{ range: range(5, 0, 5, 4), newText: "    VAR\r\n      " }];

  await harness.controller.middleware.provideOnTypeFormattingEdits(
    doc,
    pos(6, 4),
    "\n",
    { tabSize: 2, insertSpaces: true },
    { isCancellationRequested: false },
    async () => edit,
  );

  // VS Code minimized the common 4-space prefix in contentChanges.
  harness.emitChange({
    document: doc,
    contentChanges: [{ range: range(5, 4, 5, 4), text: "VAR\r\n      " }],
  });

  assert.deepEqual(harness.editor.selection.active, pos(6, 6));
});

test("middleware does not subscribe on cancelled token or non-BEGIN VAR insert", async () => {
  const harness = createHarness();
  const doc = makeDoc("file:///repo/c50000.txt", []);
  const edit = [{ range: range(5, 0, 5, 4), newText: "    VAR\r\n      " }];

  await harness.controller.middleware.provideOnTypeFormattingEdits(
    doc,
    pos(6, 4),
    "\n",
    { tabSize: 2, insertSpaces: true },
    { isCancellationRequested: true },
    async () => edit,
  );
  assert.equal(harness.listenerCount(), 0);

  await harness.controller.middleware.provideOnTypeFormattingEdits(
    doc,
    pos(5, 4),
    "\n",
    { tabSize: 2, insertSpaces: true },
    { isCancellationRequested: false },
    async () => edit,
  );
  assert.equal(harness.listenerCount(), 0);
});

test("middleware leaves selection untouched on multi-cursor, range selection, wrong line, or mismatched text", async () => {
  const postLines = ["", "", "", "", "    PROCEDURE Foo();", "    VAR", "      ", "    BEGIN"];
  const edit = [{ range: range(5, 0, 5, 4), newText: "    VAR\r\n      " }];

  const cases = [
    {
      name: "multi-cursor",
      options: {
        selection: new FakeSelection(7, 4, 7, 4),
        selections: [new FakeSelection(7, 4, 7, 4), new FakeSelection(8, 4, 8, 4)],
      },
      lines: postLines,
      change: { range: range(5, 0, 5, 4), text: "    VAR\r\n      " },
    },
    {
      name: "non-empty selection",
      options: {
        selection: new FakeSelection(7, 4, 7, 9),
      },
      lines: postLines,
      change: { range: range(5, 0, 5, 4), text: "    VAR\r\n      " },
    },
    {
      name: "cursor on unrelated line",
      options: {
        selection: new FakeSelection(2, 0, 2, 0),
      },
      lines: postLines,
      change: { range: range(5, 0, 5, 4), text: "    VAR\r\n      " },
    },
    {
      name: "different active editor",
      options: {
        activeTextEditor: {
          document: makeDoc("file:///repo/other.txt", postLines),
          selection: new FakeSelection(7, 4, 7, 4),
          selections: [new FakeSelection(7, 4, 7, 4)],
        },
      },
      lines: postLines,
      change: { range: range(5, 0, 5, 4), text: "    VAR\r\n      " },
    },
    {
      name: "mismatched document lines",
      options: {
        selection: new FakeSelection(7, 4, 7, 4),
      },
      lines: ["", "", "", "", "    PROCEDURE Foo();", "    // user typed", "      ", "    BEGIN"],
      change: { range: range(5, 0, 5, 4), text: "    VAR\r\n      " },
    },
    {
      name: "edit on different line",
      options: {
        selection: new FakeSelection(7, 4, 7, 4),
      },
      lines: postLines,
      change: { range: range(7, 4, 7, 4), text: "x" },
    },
  ];

  for (const tc of cases) {
    const harness = createHarness(tc.options);
    const before = harness.api.window.activeTextEditor.selection;
    const doc = makeDoc("file:///repo/c50000.txt", tc.lines);

    await harness.controller.middleware.provideOnTypeFormattingEdits(
      doc,
      pos(6, 4),
      "\n",
      { tabSize: 2, insertSpaces: true },
      { isCancellationRequested: false },
      async () => edit,
    );
    harness.emitChange({ document: doc, contentChanges: [tc.change] });

    assert.equal(harness.listenerCount(), 0, tc.name);
    assert.strictEqual(harness.api.window.activeTextEditor.selection, before, tc.name);
  }
});

test("middleware auto-disposes pending listener on timeout and explicit dispose", async () => {
  const edit = [{ range: range(5, 0, 5, 4), newText: "    VAR\r\n      " }];
  const doc = makeDoc("file:///repo/c50000.txt", []);

  const timeoutHarness = createHarness({ timeoutMs: 20 });
  await timeoutHarness.controller.middleware.provideOnTypeFormattingEdits(
    doc,
    pos(6, 4),
    "\n",
    { tabSize: 2, insertSpaces: true },
    { isCancellationRequested: false },
    async () => edit,
  );
  assert.equal(timeoutHarness.listenerCount(), 1);
  await new Promise(resolve => setTimeout(resolve, 60));
  assert.equal(timeoutHarness.listenerCount(), 0);
  assert.equal(timeoutHarness.disposedCount(), 1);

  const disposeHarness = createHarness({ timeoutMs: 5000 });
  await disposeHarness.controller.middleware.provideOnTypeFormattingEdits(
    doc,
    pos(6, 4),
    "\n",
    { tabSize: 2, insertSpaces: true },
    { isCancellationRequested: false },
    async () => edit,
  );
  assert.equal(disposeHarness.listenerCount(), 1);
  disposeHarness.controller.dispose();
  assert.equal(disposeHarness.listenerCount(), 0);
  assert.equal(disposeHarness.disposedCount(), 1);
});
