import type { StatusBarAlignment } from "vscode";
import {
  buildNavDbUri,
  navDbScheme,
  type NavDbContentProvider,
  type NavDbUriBuilder,
  type NavDbUriLike,
} from "./navDbContentProvider";

export { navDbScheme };

export const navStatusNotificationMethod = "prereviewcal/navObjectStatus";
export const navFocusNotificationMethod = "prereviewcal/navFocus";
export const navExportObjectRequestMethod = "prereviewcal/navExportObject";
export const navCompileCommand = "prereviewcal.finsql.compile";
export const navRefreshCommand = "prereviewcal.nav.refreshStatus";
export const navExportToFileCommand = "prereviewcal.nav.exportToFile";
export const navStatusMenuCommand = "prereviewcal.navStatusMenu";

export interface NavExportObjectResult {
  uri: string;
  objectType: string;
  objectId: number;
  text: string;
  hash: string;
  rowVersion?: string;
  written?: boolean;
}

export type NavStatusState = "ok" | "uncompiled" | "not_in_db" | "offline" | "loading";
export type NavSyncState = "match" | "diff" | "checking" | "unknown";

export interface NavObjectStatusNotification {
  uri: string;
  configured: boolean;
  state: NavStatusState;
  objectType?: string;
  objectId?: number;
  compiled?: boolean;
  modified?: boolean;
  locked?: boolean;
  lockedBy?: string;
  versionList?: string;
  dbDate?: string;
  dbTime?: string;
  syncState?: NavSyncState;
  error?: string;
  checkedAt?: string;
}

export interface NavEditorLike {
  document: {
    uri: {
      scheme: string;
      toString(): string;
    };
    languageId: string;
  };
}

export interface NavStatusBarItem {
  text: string;
  color: unknown;
  backgroundColor: unknown;
  tooltip: unknown;
  command: unknown;
  show(): void;
  hide(): void;
  dispose(): void;
}

export interface NavQuickPickItem {
  label: string;
  action: string;
}

export interface NavSyncMenuEntry {
  label: string;
  command: string;
}

export interface NavSyncMenuCallbacks {
  entries: readonly NavSyncMenuEntry[];
  run(command: string): void | Promise<unknown>;
}

export interface NavStatusVscodeApi {
  StatusBarAlignment: { readonly Right: StatusBarAlignment };
  ThemeColor: new (id: string) => unknown;
  MarkdownString?: new (value?: string) => unknown;
  window: {
    createStatusBarItem(alignment?: StatusBarAlignment, priority?: number): NavStatusBarItem;
    readonly activeTextEditor: NavEditorLike | undefined;
    showQuickPick<T extends NavQuickPickItem>(
      items: readonly T[],
      options?: { placeHolder?: string },
    ): Thenable<T | undefined> | Promise<T | undefined>;
  };
}

export interface NavStatusCallbacks {
  sendFocus(uri: string): void;
  compile(uri: string): void | Promise<unknown>;
  diffWithNav(uri: string): void | Promise<unknown>;
  exportFromNav(uri: string): void | Promise<unknown>;
  refreshStatus(uri?: string): void | Promise<unknown>;
  navSync?: NavSyncMenuCallbacks;
  platform?: NodeJS.Platform;
}

export interface FormattedNavStatusBar {
  text: string;
  color: unknown;
  backgroundColor: undefined;
  tooltip: unknown;
}

export interface NavStatusController {
  handleStatus(notification: NavObjectStatusNotification): void;
  handleActiveEditorChange(editor: NavEditorLike | undefined): void;
  handleWindowStateChange(state: { focused: boolean }): void;
  notifyCurrentFocus(): void;
  getStatus(uri: string): NavObjectStatusNotification | undefined;
  openMenu(): Promise<void>;
  reset(): void;
  dispose(): void;
}

export function isCalFileEditor(editor: NavEditorLike | undefined): editor is NavEditorLike {
  return Boolean(
    editor &&
    editor.document.uri.scheme === "file" &&
    editor.document.languageId === "cal",
  );
}

export function canonicalUriKey(uri: string, platform: NodeJS.Platform = process.platform): string {
  let decoded = uri;
  try {
    decoded = decodeURIComponent(uri);
  } catch {
    // Keep the original string when a URI contains malformed percent escapes.
  }
  if (platform === "win32") {
    return decoded.toLowerCase();
  }
  return decoded;
}

function formatSyncState(syncState: NavSyncState | undefined): string {
  switch (syncState) {
    case "match":
      return "Matches";
    case "diff":
      return "Differs";
    case "checking":
      return "Checking...";
    default:
      return "Not checked";
  }
}

export function formatNavStatusBar(
  status: NavObjectStatusNotification,
  vscodeApi: Pick<NavStatusVscodeApi, "ThemeColor" | "MarkdownString">,
): FormattedNavStatusBar {
  const lockSuffix = status.locked ? " $(lock)" : "";
  let text: string;
  let color: unknown = undefined;

  switch (status.state) {
    case "loading":
      text = "$(sync~spin) NAV";
      break;
    case "offline":
      text = "$(cloud-offline) NAV";
      break;
    case "not_in_db":
      text = "$(circle-slash) NAV: Not in DB";
      break;
    case "uncompiled": {
      const diffSuffix = status.syncState === "diff" ? " · Diff" : "";
      text = `$(warning) NAV: Uncompiled${diffSuffix}${lockSuffix}`;
      color = new vscodeApi.ThemeColor("editorWarning.foreground");
      break;
    }
    case "ok":
    default:
      if (status.syncState === "diff") {
        text = `$(git-compare) NAV: Diff${lockSuffix}`;
      } else if (status.syncState === "checking") {
        text = "$(check) NAV $(sync~spin)";
      } else {
        text = `$(check) NAV${lockSuffix}`;
      }
      break;
  }

  const lines: string[] = [];
  if (status.objectType && status.objectId !== undefined) {
    lines.push(`${status.objectType} ${status.objectId}`);
  } else {
    lines.push("NAV DB Status");
  }
  if (status.compiled !== undefined) {
    lines.push(`Compiled: ${status.compiled ? "Yes" : "No"}`);
  }
  if (status.syncState !== undefined || status.state === "ok" || status.state === "uncompiled") {
    lines.push(`Code vs DB: ${formatSyncState(status.syncState)}`);
  }
  if (status.modified !== undefined) {
    lines.push(`Modified in DB: ${status.modified ? "Yes" : "No"}`);
  }
  if (status.locked !== undefined) {
    const lockedLabel = status.locked
      ? status.lockedBy
        ? `Yes (${status.lockedBy})`
        : "Yes"
      : "No";
    lines.push(`Locked: ${lockedLabel}`);
  }
  if (status.versionList) {
    lines.push(`Version List: ${status.versionList}`);
  }
  if (status.dbDate || status.dbTime) {
    lines.push(`DB Date/Time: ${[status.dbDate, status.dbTime].filter(Boolean).join(" ")}`);
  }
  if (status.error) {
    lines.push(`Error: ${status.error}`);
  }
  if (status.checkedAt) {
    lines.push(`Checked: ${status.checkedAt}`);
  }
  lines.push("Click for NAV actions");

  const tooltip = typeof vscodeApi.MarkdownString === "function"
    ? new vscodeApi.MarkdownString(lines.join("  \n"))
    : lines.join("\n");

  return {
    text,
    color,
    backgroundColor: undefined,
    tooltip,
  };
}

export function createNavStatusController(
  vscodeApi: NavStatusVscodeApi,
  callbacks: NavStatusCallbacks,
): NavStatusController {
  const platform = callbacks.platform ?? process.platform;
  const statuses = new Map<string, NavObjectStatusNotification>();
  const item = vscodeApi.window.createStatusBarItem(vscodeApi.StatusBarAlignment.Right, 100);
  item.command = navStatusMenuCommand;
  item.hide();

  const renderForEditor = (editor: NavEditorLike | undefined): void => {
    if (!isCalFileEditor(editor)) {
      item.hide();
      return;
    }
    const key = canonicalUriKey(editor.document.uri.toString(), platform);
    const status = statuses.get(key);
    if (!status || !status.configured) {
      item.hide();
      return;
    }
    const formatted = formatNavStatusBar(status, vscodeApi);
    item.text = formatted.text;
    item.color = formatted.color;
    item.backgroundColor = formatted.backgroundColor;
    item.tooltip = formatted.tooltip;
    item.show();
  };

  const notifyFocusForEditor = (editor: NavEditorLike | undefined): void => {
    if (isCalFileEditor(editor)) {
      callbacks.sendFocus(editor.document.uri.toString());
    }
  };

  return {
    handleStatus(notification: NavObjectStatusNotification): void {
      const key = canonicalUriKey(notification.uri, platform);
      statuses.set(key, notification);
      const active = vscodeApi.window.activeTextEditor;
      if (isCalFileEditor(active) && canonicalUriKey(active.document.uri.toString(), platform) === key) {
        renderForEditor(active);
      }
    },

    handleActiveEditorChange(editor: NavEditorLike | undefined): void {
      renderForEditor(editor);
      notifyFocusForEditor(editor);
    },

    handleWindowStateChange(state: { focused: boolean }): void {
      if (!state.focused) {
        return;
      }
      notifyFocusForEditor(vscodeApi.window.activeTextEditor);
    },

    notifyCurrentFocus(): void {
      notifyFocusForEditor(vscodeApi.window.activeTextEditor);
    },

    getStatus(uri: string): NavObjectStatusNotification | undefined {
      return statuses.get(canonicalUriKey(uri, platform));
    },

    async openMenu(): Promise<void> {
      const active = vscodeApi.window.activeTextEditor;
      if (!isCalFileEditor(active)) {
        return;
      }
      const uri = active.document.uri.toString();
      const status = statuses.get(canonicalUriKey(uri, platform));
      let items: NavQuickPickItem[];
      if (status?.state === "offline") {
        items = [
          { label: "$(refresh) Refresh NAV DB Status (Retry)", action: "refresh" },
          { label: "$(play) Compile in NAV", action: "compile" },
          { label: "$(diff) Diff with NAV DB", action: "diff" },
          { label: "$(cloud-download) Export from NAV to repo", action: "export" },
        ];
      } else if (status?.syncState === "diff") {
        items = [
          { label: "$(diff) Diff with NAV DB", action: "diff" },
          { label: "$(play) Compile in NAV", action: "compile" },
          { label: "$(cloud-download) Export from NAV to repo", action: "export" },
          { label: "$(refresh) Refresh NAV DB Status", action: "refresh" },
        ];
      } else if (status?.syncState === "match" || status?.state === "not_in_db") {
        items = [
          { label: "$(play) Compile in NAV", action: "compile" },
          { label: "$(cloud-download) Export from NAV to repo", action: "export" },
          { label: "$(refresh) Refresh NAV DB Status", action: "refresh" },
        ];
      } else {
        items = [
          { label: "$(play) Compile in NAV", action: "compile" },
          { label: "$(diff) Diff with NAV DB", action: "diff" },
          { label: "$(cloud-download) Export from NAV to repo", action: "export" },
          { label: "$(refresh) Refresh NAV DB Status", action: "refresh" },
        ];
      }
      if (callbacks.navSync) {
        items = [
          ...items,
          ...callbacks.navSync.entries.map((entry) => ({
            label: entry.label,
            action: entry.command,
          })),
        ];
      }
      const selected = await vscodeApi.window.showQuickPick(items, {
        placeHolder: "NAV Object Actions",
      });
      if (!selected) {
        return;
      }
      if (selected.action === "compile") {
        await callbacks.compile(uri);
      } else if (selected.action === "diff") {
        await callbacks.diffWithNav(uri);
      } else if (selected.action === "export") {
        await callbacks.exportFromNav(uri);
      } else if (selected.action === "refresh") {
        await callbacks.refreshStatus(uri);
      } else if (callbacks.navSync) {
        await callbacks.navSync.run(selected.action);
      }
    },

    reset(): void {
      statuses.clear();
      item.hide();
    },

    dispose(): void {
      statuses.clear();
      item.dispose();
    },
  };
}

export interface RunDiffWithNavOptions<TUri extends NavDbUriLike = NavDbUriLike> {
  uri: string;
  rightUri: TUri;
  fileName: string;
  uriBuilder: NavDbUriBuilder<TUri>;
  contentProvider: Pick<NavDbContentProvider<TUri>, "setContent">;
  exportObject(uri: string): Promise<NavExportObjectResult> | Thenable<NavExportObjectResult>;
  executeCommand(command: string, ...args: unknown[]): Promise<unknown> | Thenable<unknown>;
  showErrorMessage(message: string): unknown;
}

export async function runDiffWithNav<TUri extends NavDbUriLike = NavDbUriLike>(
  options: RunDiffWithNavOptions<TUri>,
): Promise<boolean> {
  try {
    const result = await options.exportObject(options.uri);
    const leftUri = buildNavDbUri(
      options.uriBuilder,
      result.objectType,
      result.objectId,
      options.uri,
    );
    options.contentProvider.setContent(leftUri, result.text);
    const title = `${result.objectType} ${result.objectId} (NAV DB) ↔ ${options.fileName}`;
    await options.executeCommand("vscode.diff", leftUri, options.rightUri, title);
    return true;
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    options.showErrorMessage(`PreReviewCAL: Diff with NAV DB failed: ${message}`);
    return false;
  }
}

export interface RunExportFromNavOptions {
  uri: string;
  fileName: string;
  isDirty: boolean;
  objectType?: string;
  objectId?: number;
  exportToFile(uri: string): Promise<NavExportObjectResult> | Thenable<NavExportObjectResult>;
  executeCommand(command: string, ...args: unknown[]): Promise<unknown> | Thenable<unknown>;
  showWarningMessage(
    message: string,
    options: { modal: true },
    ...items: string[]
  ): Promise<string | undefined> | Thenable<string | undefined>;
  showInformationMessage(message: string): unknown;
  showErrorMessage(message: string): unknown;
}

export async function runExportFromNav(options: RunExportFromNavOptions): Promise<boolean> {
  const label = options.objectType && options.objectId !== undefined
    ? `${options.objectType} ${options.objectId}`
    : "the object";
  const confirmMessage = options.isDirty
    ? `${options.fileName} has unsaved changes. Discard local changes and overwrite it with ${label} from NAV DB?`
    : `Overwrite ${options.fileName} with ${label} from NAV DB?`;

  const choice = await options.showWarningMessage(
    confirmMessage,
    { modal: true },
    "Overwrite",
  );
  if (choice !== "Overwrite") {
    return false;
  }

  try {
    const result = await options.exportToFile(options.uri);
    if (options.isDirty) {
      await options.executeCommand("workbench.action.files.revert");
    }
    options.showInformationMessage(
      `PreReviewCAL: Exported ${result.objectType} ${result.objectId} from NAV DB.`,
    );
    return true;
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    options.showErrorMessage(`PreReviewCAL: Export from NAV failed: ${message}`);
    return false;
  }
}
