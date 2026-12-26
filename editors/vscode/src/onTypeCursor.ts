import type * as vscode from "vscode";
import type { FormattingMiddleware } from "vscode-languageclient/node";

export interface InsertedProcVarCursor {
  varLine: number;
  targetLine: number;
  targetChar: number;
  expectedVarLine: string;
  expectedDeclLine: string;
}

export interface OnTypeCursorApi {
  Selection: new (
    anchorLine: number,
    anchorCharacter: number,
    activeLine: number,
    activeCharacter: number,
  ) => vscode.Selection;
  workspace: Pick<typeof vscode.workspace, "onDidChangeTextDocument">;
  window: Pick<typeof vscode.window, "activeTextEditor">;
}

export interface OnTypeCursorMiddleware {
  middleware: FormattingMiddleware;
  dispose(): void;
}

const defaultPendingTimeoutMs = 250;
const procVarInsertPattern = /^([ \t]*VAR)\r?\n([ \t]+)$/;

// Detects the on-type edit returned by formatNewlineInsertProcVar when Enter
// was pressed on the BEGIN line: a single-line replacement immediately above
// the cursor that inserts "VAR" followed by an indented blank declaration line.
// Pure LSP onTypeFormatting edits cannot reposition a cursor located below the
// edited line, so VS Code leaves it on BEGIN unless the client moves it up.
export function findInsertedProcVarCursor(
  edits: readonly vscode.TextEdit[] | null | undefined,
  position: vscode.Position,
  ch: string,
): InsertedProcVarCursor | undefined {
  if (ch !== "\n" || !edits || edits.length !== 1) {
    return undefined;
  }
  const edit = edits[0];
  if (
    edit.range.start.line !== edit.range.end.line ||
    edit.range.end.line + 1 !== position.line
  ) {
    return undefined;
  }
  const match = procVarInsertPattern.exec(edit.newText);
  if (!match) {
    return undefined;
  }
  return {
    varLine: edit.range.start.line,
    targetLine: edit.range.start.line + 1,
    targetChar: match[2].length,
    expectedVarLine: match[1],
    expectedDeclLine: match[2],
  };
}

function matchesInsertedProcVarChange(
  event: vscode.TextDocumentChangeEvent,
  target: InsertedProcVarCursor,
): boolean {
  if (event.contentChanges.length !== 1) {
    return false;
  }
  const change = event.contentChanges[0];
  if (
    change.range.start.line !== target.varLine ||
    change.range.end.line !== target.varLine
  ) {
    return false;
  }
  const lineBreaks = change.text.match(/\r?\n/g);
  if (!lineBreaks || lineBreaks.length !== 1) {
    return false;
  }
  if (event.document.lineCount <= target.targetLine) {
    return false;
  }
  return (
    event.document.lineAt(target.varLine).text === target.expectedVarLine &&
    event.document.lineAt(target.targetLine).text === target.expectedDeclLine
  );
}

export function createOnTypeCursorMiddleware(
  api: OnTypeCursorApi,
  timeoutMs: number = defaultPendingTimeoutMs,
): OnTypeCursorMiddleware {
  let clearPending: (() => void) | undefined;

  const disposePending = (): void => {
    const clear = clearPending;
    clearPending = undefined;
    clear?.();
  };

  const middleware: FormattingMiddleware = {
    async provideOnTypeFormattingEdits(document, position, ch, options, token, next) {
      const edits = await next(document, position, ch, options, token);
      if (token.isCancellationRequested) {
        return edits;
      }
      const target = findInsertedProcVarCursor(edits, position, ch);
      if (!target) {
        return edits;
      }

      disposePending();
      const docUri = document.uri.toString();
      let timer: ReturnType<typeof setTimeout> | undefined;
      const subscription = api.workspace.onDidChangeTextDocument((event) => {
        if (event.document.uri.toString() !== docUri || event.contentChanges.length === 0) {
          return;
        }
        disposePending();
        if (!matchesInsertedProcVarChange(event, target)) {
          return;
        }
        const activeEditor = api.window.activeTextEditor;
        if (!activeEditor || activeEditor.document.uri.toString() !== docUri) {
          return;
        }
        if (activeEditor.selections.length !== 1 || !activeEditor.selection.isEmpty) {
          return;
        }
        // Depending on Extension Host event ordering, activeEditor.selection may
        // still report the pre-edit BEGIN line (targetLine) or already report
        // the shifted post-edit BEGIN line (targetLine + 1).
        const activeLine = activeEditor.selection.active.line;
        if (activeLine !== target.targetLine && activeLine !== target.targetLine + 1) {
          return;
        }
        activeEditor.selection = new api.Selection(
          target.targetLine,
          target.targetChar,
          target.targetLine,
          target.targetChar,
        );
      });

      clearPending = () => {
        if (timer !== undefined) {
          clearTimeout(timer);
          timer = undefined;
        }
        subscription.dispose();
      };
      timer = setTimeout(disposePending, timeoutMs);

      return edits;
    },
  };

  return {
    middleware,
    dispose: disposePending,
  };
}
