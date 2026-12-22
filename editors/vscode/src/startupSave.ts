import type { TextDocumentWillSaveEvent, TextEdit } from "vscode";

// During startup VS Code can fire onWillSaveTextDocument before its built-in
// format-on-save participant is registered. Use the normal formatting provider
// for the first manual C/AL save only. Never edit a buffer after didSave.
export function createStartupSaveHandler(vscode: typeof import("vscode"), ready: () => boolean) {
  let firstSave = true;
  return (event: TextDocumentWillSaveEvent): void => {
    const doc = event.document;
    if (!firstSave || doc.languageId !== "cal" || doc.uri.scheme !== "file" ||
        event.reason !== vscode.TextDocumentSaveReason.Manual || !doc.isDirty || !ready()) {
      return;
    }
    firstSave = false;
    const editor = vscode.workspace.getConfiguration("editor", doc);
    const formatter = editor.get<string | null>("defaultFormatter");
    if (!editor.get<boolean>("formatOnSave") || editor.get("formatOnSaveMode", "file") !== "file" ||
        (formatter && formatter !== "spesotskiy.prereviewcal")) {
      return;
    }
    const version = doc.version;
    const edits = vscode.commands.executeCommand<TextEdit[] | undefined>(
      "vscode.executeFormatDocumentProvider", doc.uri, { tabSize: 2, insertSpaces: true },
    );
    event.waitUntil(edits.then(
      result => !doc.isClosed && doc.version === version ? result ?? [] : [],
      () => [],
    ));
  };
}
