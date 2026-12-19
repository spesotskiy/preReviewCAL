import * as path from "node:path";
import type { TextDocument } from "vscode";
import { loadNaming } from "./projectNaming";

const header = /^OBJECT\s+(Table|Form|Report|Dataport|Codeunit|XMLport|MenuSuite|Page|Query)\s+\d+\s+\S/;

// Static manifest associations would bypass the project's extension filter.
export function createDocumentHandler(
  vscode: typeof import("vscode"),
  onCal: () => void,
): (doc: TextDocument) => Promise<void> {
  // Changing the language reopens the same document. Respect later manual choices.
  const seen = new WeakSet<TextDocument>();
  return async (doc: TextDocument) => {
    if (doc.languageId === "cal" && (doc.uri.scheme === "file" || doc.uri.scheme === "untitled")) {
      seen.add(doc);
      onCal();
      return;
    }
    if (doc.uri.scheme !== "file" || seen.has(doc)) {
      return;
    }
    seen.add(doc);
    if (doc.languageId !== "plaintext") {
      return;
    }
    const associations = vscode.workspace.getConfiguration("files")
      .get<Record<string, string>>("associations", {});
    const pinnedToText = Object.entries(associations).some(([glob, language]) => {
      const pattern = glob.includes("/") ? glob : "**/" + glob;
      return language === "plaintext" && vscode.languages.match({ pattern }, doc) > 0;
    });
    if (pinnedToText) {
      return;
    }
    const folder = vscode.workspace.getWorkspaceFolder(doc.uri)?.uri.fsPath;
    const filename = path.basename(doc.uri.fsPath);
    const naming = await loadNaming(folder, path.dirname(doc.uri.fsPath));
    if (doc.isClosed || doc.languageId !== "plaintext" ||
        path.extname(filename).toLowerCase() !== naming.extension) {
      return;
    }
    if (!naming.matches(filename) && !header.test(doc.lineAt(0).text)) {
      return;
    }
    // The language change fires another open event with languageId "cal".
    try {
      await vscode.languages.setTextDocumentLanguage(doc, "cal");
    } catch (error) {
      if (!doc.isClosed) {
        console.warn("PreReviewCAL: cannot select C/AL", error);
      }
    }
  };
}
