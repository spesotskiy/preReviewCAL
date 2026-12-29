// Stateless NAV Sync v2 client logic. Kept free of vscode runtime imports so
// the full workflows can be exercised directly from Node tests.
import { buildNavSyncUri, type NavDbUriBuilder, type NavDbUriLike } from "./navDbContentProvider";
import {
  baseSelectionToParams, buildNavSyncBaseQuickPickItems, sameNavSyncBaseSelection,
  type NavSyncBaseOverride, type NavSyncBaseRefs, type NavSyncBaseSelection, type NavSyncBaseStore,
} from "./navSyncBase";
export const navSyncMethods = {
  status: "prereviewcal/navSyncStatus",
  baseRefs: "prereviewcal/navSyncBaseRefs",
  summary: "prereviewcal/navSyncSummary",
  list: "prereviewcal/navSyncList",
  run: "prereviewcal/navSyncRun",
  diff: "prereviewcal/navSyncDiff",
  check: "prereviewcal/navSyncCheck",
} as const;
export const navSyncUpdatedNotificationMethod = "prereviewcal/navSyncUpdated";
export interface NavSyncUpdatedNotification { workspaceUri?: string; }
export interface NavSyncObjectKey { type: string; id: number; }
export interface NavSyncStatus {
  workspace: string; server: string; database: string; branch: string;
  baseRef: string; baseTipSHA: string; headSHA: string;
}
export interface NavSyncItem {
  key: NavSyncObjectKey; name: string; path?: string; action: string;
  existsInDB: boolean; compiled: boolean; dbModified: boolean;
  locked?: boolean; lockedBy?: string; warning?: string; message?: string; selectable: boolean;
  changedLines?: number;
}
export interface NavSyncListResult { status: NavSyncStatus; mode: string; items: NavSyncItem[]; }
export interface NavSyncSummaryResult {
  status: NavSyncStatus; branchChanges: NavSyncItem[]; modified: NavSyncItem[]; uncompiled: NavSyncItem[];
}
export interface NavSyncStep { key: NavSyncObjectKey; path?: string; action: string; ok: boolean; code?: string; message?: string; }
export interface NavSyncRunResult { status: string; mode: string; branch: string; succeeded: number; failed: number; steps: NavSyncStep[]; }
export interface NavSyncDiff { key: NavSyncObjectKey; path?: string; file: string; db: string; base: string; }
export interface NavSyncCheckResult {
  changed?: number;
  elements?: number;
  dependents?: number;
  checked: number;
  diagnostics: number;
  errors: number;
  message: string;
}
export interface NavSyncQuickPickItem {
  label: string; description?: string; detail?: string; picked?: boolean;
  baseSelection?: NavSyncBaseSelection; key?: NavSyncObjectKey; item?: NavSyncItem;
}
export interface NavSyncQuickPickOptions {
  placeHolder?: string; canPickMany?: boolean; matchOnDescription?: boolean; matchOnDetail?: boolean;
}
export interface NavSyncUi {
  showQuickPick<T extends NavSyncQuickPickItem>(items: readonly T[], options: NavSyncQuickPickOptions): Promise<T | T[] | undefined> | Thenable<T | T[] | undefined>;
  showInputBox(options: { prompt?: string; placeHolder?: string; value?: string; validateInput?: (value: string) => string | undefined }): Promise<string | undefined> | Thenable<string | undefined>;
  showInformationMessage(message: string, ...items: string[]): Promise<string | undefined> | Thenable<string | undefined> | string | undefined;
  showWarningMessage(message: string, options?: { modal?: boolean }, ...items: string[]): Promise<string | undefined> | Thenable<string | undefined> | string | undefined;
  showErrorMessage(message: string): Promise<string | undefined> | Thenable<string | undefined> | string | undefined;
  withProgress<T>(title: string, task: () => Promise<T>): Promise<T> | Thenable<T>;
  writeClipboard(text: string): Promise<void> | Thenable<void>;
  executeCommand(command: string, ...args: unknown[]): Promise<unknown> | Thenable<unknown>;
  createFileUri(workspaceUri: string, relativePath: string): unknown;
  setContent(uri: NavDbUriLike, text: string): void;
  uriBuilder: NavDbUriBuilder<NavDbUriLike>;
}
export interface NavSyncControllerDeps {
  sendRequest<T>(method: string, params: unknown): Promise<T>; getWorkspaceUri(): string | undefined;
  getWorkspaceGeneration?(): number;
  baseStore: NavSyncBaseStore; ui: NavSyncUi; onDidChange?: () => void;
}
export interface NavSyncController {
  importBranch(target?: unknown): Promise<void>; restoreBase(target?: unknown): Promise<void>;
  exportModified(target?: unknown): Promise<void>; exportById(): Promise<void>;
  compileExisting(target?: unknown): Promise<void>; selectBase(): Promise<void>;
  refresh(): Promise<void>; showDiff(target?: unknown): Promise<boolean>;
  copyFilter(keys?: readonly NavSyncObjectKey[]): Promise<void>;
  checkChanges(): Promise<void>;
}
const canonicalTypes = new Map<string, string>([
  ["table", "Table"], ["form", "Form"], ["report", "Report"], ["dataport", "Dataport"],
  ["codeunit", "Codeunit"], ["xmlport", "XMLport"], ["menusuite", "MenuSuite"],
  ["page", "Page"], ["query", "Query"],
]);
export const navSyncObjectTypes = [...canonicalTypes.values()];
export function formatObjectKey(key: NavSyncObjectKey): string {
  return `${key.type} ${key.id}`;
}
export function navSyncChangedLines(item: NavSyncItem): number | undefined {
  const value = item.changedLines;
  return typeof value === "number" && Number.isInteger(value) && value >= 0 ? value : undefined;
}
export function formatNavSyncItemLabel(item: NavSyncItem): string {
  const base = `${item.key.type} ${item.key.id}${item.name ? ` ${item.name}` : ""}`;
  const changed = navSyncChangedLines(item);
  return changed === undefined ? base : `${base} (${changed})`;
}
const warningBadges: Record<string, string> = {
  DB_MODIFIED: "Modified in DB", NEW_OBJECT: "New", DELETED: "Deleted",
  UNSAVED_DOCUMENT: "Unsaved", UNCOMPILED: "Uncompiled",
};
export function navSyncItemBadges(item: NavSyncItem): string[] {
  const badges: string[] = [];
  if (item.locked) badges.push(item.lockedBy ? `Locked by ${item.lockedBy}` : "Locked");
  const warning = item.warning ? warningBadges[item.warning] : undefined;
  if (warning) badges.push(warning);
  return badges;
}
export function formatNavSyncItemDescription(item: NavSyncItem): string {
  return navSyncItemBadges(item).join(" · ");
}
export function parseNavSyncObjectKeys(input: string): { keys: NavSyncObjectKey[]; error?: string } {
  const parts = (input ?? "").trim().split(/[,\n;]+/).map(part => part.trim()).filter(Boolean);
  if (parts.length === 0) {
    return { keys: [], error: "Enter at least one NAV object (for example: Codeunit 50000, Table 50001)." };
  }
  const keys: NavSyncObjectKey[] = [];
  const seen = new Set<string>();
  for (const part of parts) {
    const match = /^([A-Za-z]+)(?:\s*:\s*|\s+)(\d+)$/.exec(part);
    if (!match) {
      return { keys: [], error: `Invalid NAV object: "${part}". Use "<Type> <ID>" or "<Type>:<ID>".` };
    }
    const type = canonicalTypes.get(match[1].toLowerCase());
    if (!type) return { keys: [], error: `Unknown NAV object type: "${match[1]}".` };
    const id = Number(match[2]);
    if (!Number.isSafeInteger(id) || id <= 0) {
      return { keys: [], error: `Invalid NAV object ID in "${part}". ID must be a positive integer.` };
    }
    const idKey = `${type}:${id}`;
    if (!seen.has(idKey)) {
      seen.add(idKey);
      keys.push({ type, id });
    }
  }
  return { keys };
}
export function normalizeNavSyncKeys(keys: readonly NavSyncObjectKey[]): NavSyncObjectKey[] {
  const seen = new Set<string>();
  const out: NavSyncObjectKey[] = [];
  for (const key of keys) {
    if (!key || typeof key.type !== "string" || !Number.isInteger(key.id) || key.id <= 0) continue;
    const idKey = `${key.type}:${key.id}`;
    if (!seen.has(idKey)) {
      seen.add(idKey);
      out.push({ type: key.type, id: key.id });
    }
  }
  return out;
}
export function collectNavSyncKeys(arg: unknown): NavSyncObjectKey[] {
  if (!arg) return [];
  if (Array.isArray(arg)) return normalizeNavSyncKeys(arg.flatMap(collectNavSyncKeys));
  if (typeof arg !== "object") return [];
  const value = arg as { kind?: unknown; key?: unknown; type?: unknown; id?: unknown; items?: unknown; item?: unknown };
  if (value.kind === "item" && value.item) return collectNavSyncKeys(value.item);
  if (value.kind === "group" && Array.isArray(value.items)) return collectNavSyncKeys(value.items);
  if (value.item && typeof value.item === "object") return collectNavSyncKeys(value.item);
  if (value.key && typeof value.key === "object") return collectNavSyncKeys(value.key);
  if (typeof value.type === "string" && typeof value.id === "number" && Number.isInteger(value.id) && value.id > 0) {
    return [{ type: value.type, id: value.id }];
  }
  return [];
}
export function isSingleNavSyncItemTarget(target: unknown): boolean {
  if (!target || typeof target !== "object" || Array.isArray(target)) return false;
  const value = target as { kind?: unknown; key?: unknown; type?: unknown; id?: unknown; items?: unknown };
  const isItem = value.kind === "item"
    || (!Array.isArray(value.items) && Boolean(value.key || (value.type && value.id)));
  return isItem && collectNavSyncKeys(target).length === 1;
}
function normalizeWorkspaceUri(uri: string): string {
  let decoded = uri;
  try {
    decoded = decodeURIComponent(uri);
  } catch {
    // Keep the raw URI when it is not valid percent-encoding.
  }
  return decoded.replace(/^(file:\/\/\/)?([A-Za-z]):/, (_match, prefix: string | undefined, drive: string) =>
    `${prefix ?? ""}${drive.toLowerCase()}:`);
}
export function shouldRefreshNavSyncForUpdate(
  currentWorkspaceUri: string | undefined, notifiedWorkspaceUri?: string,
): boolean {
  if (!notifiedWorkspaceUri) return true;
  if (!currentWorkspaceUri) return false;
  return normalizeWorkspaceUri(currentWorkspaceUri) === normalizeWorkspaceUri(notifiedWorkspaceUri);
}
export function formatNavSyncFilter(keys: readonly NavSyncObjectKey[]): string {
  const grouped = new Map<string, Set<number>>();
  for (const key of normalizeNavSyncKeys(keys)) {
    let ids = grouped.get(key.type);
    if (!ids) grouped.set(key.type, ids = new Set<number>());
    ids.add(key.id);
  }
  return [...grouped.keys()].sort().map(type => {
    const ids = [...(grouped.get(type) as Set<number>)].sort((a, b) => a - b).join("|");
    return `Type=${type};ID=${ids}`;
  }).join("\n");
}
export function navSyncErrorCode(error: unknown): string | undefined {
  if (error && typeof error === "object") {
    const value = error as { data?: unknown; code?: unknown };
    if (value.data && typeof value.data === "object") {
      const code = (value.data as { code?: unknown }).code;
      if (typeof code === "string" && code.length > 0) return code;
    }
    if (typeof value.code === "string" && /^[A-Z][A-Z0-9_]*$/.test(value.code)) return value.code;
  }
  const message = error instanceof Error ? error.message : typeof error === "string" ? error : String(error ?? "");
  return /\b([A-Z][A-Z0-9_]{2,})\b/.exec(message)?.[1];
}
export function formatNavSyncError(error: unknown): string {
  if (error && typeof error === "object") {
    const value = error as { message?: unknown };
    const message = typeof value.message === "string" ? value.message : String(error);
    const code = navSyncErrorCode(error);
    return code && !message.includes(code) ? `${code}: ${message}` : message;
  }
  return String(error);
}
const runVerbs: Record<string, string> = {
  importBranch: "Imported", restoreBase: "Restored", exportModified: "Exported",
  exportById: "Exported", compileExisting: "Compiled",
};
export function formatNavSyncRunSummary(mode: string, result: NavSyncRunResult): string {
  const verb = runVerbs[mode] ?? "Processed";
  const succeeded = result.succeeded ?? 0;
  const total = succeeded + (result.failed ?? 0);
  const head = `${verb} ${succeeded}/${total} objects`;
  const failures = (result.steps ?? []).filter(step => !step.ok);
  if (failures.length === 0) return head;
  const details = failures.slice(0, 5).map(step => {
    const code = step.code ? ` [${step.code}]` : "";
    const message = step.message ? `: ${step.message}` : "";
    return `${formatObjectKey(step.key)}${code}${message}`;
  }).join("; ");
  const more = failures.length > 5 ? `; +${failures.length - 5} more` : "";
  return `${head} — ${result.failed} failed: ${details}${more}`;
}
const hardBlockedWarnings = new Set(["OBJECT_LOCKED", "DELETED", "NO_BASE_OBJECT", "UNSAVED_DOCUMENT", "ACCESS_DENIED", "NOT_FOUND"]);
export function isNavSyncItemSelectable(item: NavSyncItem): boolean {
  return Boolean(item.selectable) && !(item.warning && hardBlockedWarnings.has(item.warning));
}
async function pickOne<T extends NavSyncQuickPickItem>(
  ui: NavSyncUi, items: readonly T[], placeHolder: string,
): Promise<T | undefined> {
  const picked = await ui.showQuickPick(items, { placeHolder, matchOnDescription: true, matchOnDetail: true });
  return Array.isArray(picked) ? picked[0] : picked;
}
async function pickMany<T extends NavSyncQuickPickItem>(
  ui: NavSyncUi, items: readonly T[], placeHolder: string,
): Promise<T[] | undefined> {
  const picked = await ui.showQuickPick(items, {
    placeHolder, canPickMany: true, matchOnDescription: true, matchOnDetail: true,
  });
  if (picked === undefined) return undefined;
  return Array.isArray(picked) ? picked : [picked];
}
export function createNavSyncController(deps: NavSyncControllerDeps): NavSyncController {
  const { ui } = deps;
  const keyId = (key: NavSyncObjectKey): string => `${key.type}:${key.id}`;
  const snapshotWorkspace = () => ({
    workspaceUri: deps.getWorkspaceUri(),
    generation: deps.getWorkspaceGeneration?.(),
  });
  type WorkspaceSnapshot = ReturnType<typeof snapshotWorkspace>;
  const isWorkspaceCurrent = (snapshot: WorkspaceSnapshot): boolean =>
    deps.getWorkspaceUri() === snapshot.workspaceUri &&
    deps.getWorkspaceGeneration?.() === snapshot.generation;
  const requireWorkspace = () => {
    const { workspaceUri, generation } = snapshotWorkspace();
    if (!workspaceUri) {
      void ui.showInformationMessage("PreReviewCAL: Open a workspace folder to use NAV Sync.");
      return undefined;
    }
    return { workspaceUri, generation };
  };
  const executeRun = async (
    mode: string, params: Record<string, unknown>, progressTitle: string, snapshot: WorkspaceSnapshot,
  ): Promise<void> => {
    if (!isWorkspaceCurrent(snapshot)) return;
    let result: NavSyncRunResult | null;
    try {
      result = await ui.withProgress<NavSyncRunResult | null>(progressTitle, () => {
        if (!isWorkspaceCurrent(snapshot)) return Promise.resolve(null);
        return deps.sendRequest<NavSyncRunResult>(navSyncMethods.run, params);
      });
    } catch (error) {
      await ui.showErrorMessage(`PreReviewCAL: NAV Sync failed: ${formatNavSyncError(error)}`);
      return;
    }
    if (result === null) return;
    // Refresh the tree immediately: VS Code notifications resolve only when dismissed.
    deps.onDidChange?.();
    const message = `PreReviewCAL: ${formatNavSyncRunSummary(mode, result)}`;
    if (result.status === "succeeded" && (result.failed ?? 0) === 0 || result.status === "cancelled") {
      void ui.showInformationMessage(message);
    } else {
      void ui.showWarningMessage(message);
    }
  };
  const runListMode = async (options: {
    mode: string; label: string; emptyMessage: string; warningUnpicked?: boolean; modified?: boolean;
  }, target?: unknown): Promise<void> => {
    const snapshot = requireWorkspace();
    if (!snapshot) return;
    const { workspaceUri } = snapshot;
    const base = baseSelectionToParams(deps.baseStore.get(workspaceUri));
    const targetKeys = collectNavSyncKeys(target);
    const listParams: Record<string, unknown> = { workspaceUri, ...base, mode: options.mode };
    if (targetKeys.length > 0) listParams.keys = targetKeys;
    let listed: NavSyncListResult;
    try {
      listed = await deps.sendRequest<NavSyncListResult>(navSyncMethods.list, listParams);
    } catch (error) {
      if (!isWorkspaceCurrent(snapshot)) return;
      await ui.showErrorMessage(`PreReviewCAL: NAV Sync list failed: ${formatNavSyncError(error)}`);
      return;
    }
    if (!isWorkspaceCurrent(snapshot)) return;
    const items = listed.items ?? [];
    if (items.length === 0) { await ui.showInformationMessage(`PreReviewCAL: ${options.emptyMessage}`); return; }
    if (isSingleNavSyncItemTarget(target)) {
      const single = items[0];
      if (!isNavSyncItemSelectable(single)) {
        await ui.showWarningMessage(
          `PreReviewCAL: ${formatObjectKey(single.key)}: ${single.message || single.warning || "not selectable"}`,
        );
        return;
      }
      if (options.warningUnpicked && single.warning === "DB_MODIFIED") {
        const choice = await ui.showWarningMessage(
          `${formatObjectKey(single.key)} is Modified in NAV DB. Overwrite?`,
          { modal: true },
          "Overwrite",
        );
        if (choice !== "Overwrite" || !isWorkspaceCurrent(snapshot)) return;
      }
      const singleParams: Record<string, unknown> = {
        workspaceUri, ...base, mode: options.mode, keys: [single.key],
      };
      if (options.modified !== undefined) singleParams.modified = options.modified;
      await executeRun(options.mode, singleParams, `${options.label}...`, snapshot);
      return;
    }
    const selectable = items.filter(isNavSyncItemSelectable);
    const excluded = items.length - selectable.length;
    if (selectable.length === 0) {
      const suffix = excluded ? ` (${excluded} excluded)` : "";
      await ui.showInformationMessage(`PreReviewCAL: No selectable objects${suffix}.`);
      return;
    }
    const byKey = new Map(selectable.map(item => [keyId(item.key), item]));
    const quickItems = selectable.map(item => ({
      label: formatNavSyncItemLabel(item),
      description: formatNavSyncItemDescription(item),
      detail: item.path,
      picked: options.warningUnpicked ? item.warning !== "DB_MODIFIED" : true,
      key: item.key,
      item,
    }));
    const preselected = quickItems.filter(item => item.picked).length;
    const placeholder = `${options.label}: ${preselected} preselected${excluded ? `, ${excluded} excluded` : ""}`;
    const picked = await pickMany(ui, quickItems, placeholder);
    if (picked === undefined || !isWorkspaceCurrent(snapshot)) return;
    const keys = normalizeNavSyncKeys(
      picked.map(item => item.key ?? item.item?.key).filter((key): key is NavSyncObjectKey => Boolean(key)),
    ).filter(key => byKey.has(keyId(key)));
    if (keys.length === 0) { await ui.showInformationMessage("PreReviewCAL: No objects selected."); return; }
    if (options.warningUnpicked) {
      const dbModified = keys.filter(key => byKey.get(keyId(key))?.warning === "DB_MODIFIED").length;
      if (dbModified > 0) {
        const choice = await ui.showWarningMessage(
          `${dbModified} selected object(s) are Modified in NAV DB. Overwrite?`,
          { modal: true },
          "Overwrite",
        );
        if (choice !== "Overwrite" || !isWorkspaceCurrent(snapshot)) return;
      }
    }
    const params: Record<string, unknown> = { workspaceUri, ...base, mode: options.mode, keys };
    if (options.modified !== undefined) params.modified = options.modified;
    await executeRun(options.mode, params, `${options.label}...`, snapshot);
  };
  const exportById = async (): Promise<void> => {
    const snapshot = requireWorkspace();
    if (!snapshot) return;
    const { workspaceUri } = snapshot;
    const raw = await ui.showInputBox({
      prompt: "NAV object(s): Type ID or Type:ID, comma-separated",
      placeHolder: "e.g. Codeunit 50000, Table 50001",
      validateInput: value => parseNavSyncObjectKeys(value).error,
    });
    if (raw === undefined || !isWorkspaceCurrent(snapshot)) return;
    const parsed = parseNavSyncObjectKeys(raw);
    if (parsed.error) { await ui.showErrorMessage(`PreReviewCAL: ${parsed.error}`); return; }
    const base = baseSelectionToParams(deps.baseStore.get(workspaceUri));
    await executeRun(
      "exportById",
      { workspaceUri, ...base, mode: "exportById", keys: parsed.keys },
      "Export Object by Type + ID...",
      snapshot,
    );
  };
  const selectBase = async (): Promise<void> => {
    const snapshot = requireWorkspace();
    if (!snapshot) return;
    const { workspaceUri } = snapshot;
    const current = deps.baseStore.get(workspaceUri);
    let refs: NavSyncBaseRefs;
    try {
      refs = await deps.sendRequest<NavSyncBaseRefs>(navSyncMethods.baseRefs, {
        workspaceUri,
      });
    } catch (error) {
      if (!isWorkspaceCurrent(snapshot)) return;
      await ui.showErrorMessage(`PreReviewCAL: NAV Sync base branches failed: ${formatNavSyncError(error)}`);
      return;
    }
    if (!isWorkspaceCurrent(snapshot)) return;
    const picked = await pickOne(
      ui, buildNavSyncBaseQuickPickItems(refs, current), "Select the NAV Sync base branch");
    if (!picked?.baseSelection || !isWorkspaceCurrent(snapshot)) return;
    if (sameNavSyncBaseSelection(current, picked.baseSelection)) return;
    try {
      await deps.baseStore.set(workspaceUri, picked.baseSelection);
    } catch (error) {
      if (!isWorkspaceCurrent(snapshot)) return;
      await ui.showErrorMessage(`PreReviewCAL: Failed to save NAV Sync base branch: ${formatNavSyncError(error)}`);
      return;
    }
    if (!isWorkspaceCurrent(snapshot)) return;
    deps.onDidChange?.();
  };
  const showDiff = async (target?: unknown): Promise<boolean> => {
    const snapshot = snapshotWorkspace();
    const key = collectNavSyncKeys(target)[0];
    const targetWorkspace = target && typeof target === "object"
      && typeof (target as { workspaceUri?: unknown }).workspaceUri === "string"
      ? (target as { workspaceUri: string }).workspaceUri
      : undefined;
    const workspaceUri = targetWorkspace ?? snapshot.workspaceUri;
    if (!key || !workspaceUri) {
      await ui.showInformationMessage("PreReviewCAL: Select a NAV Sync object to show its diff.");
      return false;
    }
    const base = baseSelectionToParams(deps.baseStore.get(workspaceUri));
    let diff: NavSyncDiff;
    try {
      diff = await deps.sendRequest<NavSyncDiff>(navSyncMethods.diff, { workspaceUri, ...base, key });
    } catch (error) {
      if (!isWorkspaceCurrent(snapshot)) return false;
      await ui.showErrorMessage(`PreReviewCAL: NAV Sync diff failed: ${formatNavSyncError(error)}`);
      return false;
    }
    if (!isWorkspaceCurrent(snapshot)) return false;
    try {
      const diffKey = diff.key ?? key;
      const label = formatObjectKey(diffKey);
      const hasFile = Boolean(diff.file);
      const hasDB = Boolean(diff.db);
      const hasBase = Boolean(diff.base);
      const virtual = (sideLabel: string, text: string): NavDbUriLike => {
        const uri = buildNavSyncUri(ui.uriBuilder, sideLabel, diffKey.type, diffKey.id, workspaceUri);
        ui.setContent(uri, text);
        return uri;
      };
      const fileUri = diff.path ? ui.createFileUri(workspaceUri, diff.path) : undefined;
      if (hasDB && hasFile) {
        const left = virtual("NAV DB", diff.db);
        const right = fileUri ?? virtual("File", diff.file);
        await ui.executeCommand("vscode.diff", left, right, `${label} (NAV DB) ↔ ${diff.path || label}`);
        if (diff.db.replace(/\r\n?/g, "\n") === diff.file.replace(/\r\n?/g, "\n")) {
          void ui.showInformationMessage(`PreReviewCAL: ${label} matches the worktree file (no text differences).`);
        }
      } else if (hasBase && hasDB) {
        const left = virtual("Base", diff.base);
        const right = virtual("NAV DB", diff.db);
        await ui.executeCommand("vscode.diff", left, right, `${label} (Base) ↔ (NAV DB)`);
      } else if (hasBase && hasFile) {
        const left = virtual("Base", diff.base);
        const right = fileUri ?? virtual("File", diff.file);
        await ui.executeCommand("vscode.diff", left, right, `${label} (Base) ↔ ${diff.path || label}`);
      } else if (hasDB) {
        await ui.executeCommand("vscode.open", virtual("NAV DB", diff.db));
      } else if (hasBase) {
        await ui.executeCommand("vscode.open", virtual("Base", diff.base));
      } else if (hasFile) {
        await ui.executeCommand("vscode.open", fileUri ?? virtual("File", diff.file));
      } else {
        await ui.showInformationMessage(`PreReviewCAL: No diff content for ${label}.`);
        return false;
      }
      return true;
    } catch (error) {
      await ui.showErrorMessage(`PreReviewCAL: Diff failed: ${formatNavSyncError(error)}`);
      return false;
    }
  };
  const copyFilter = async (keys?: readonly NavSyncObjectKey[]): Promise<void> => {
    const normalized = normalizeNavSyncKeys(keys ?? []);
    if (normalized.length === 0) {
      await ui.showInformationMessage("PreReviewCAL: Select a NAV Sync group or object to copy its ID filter.");
      return;
    }
    try {
      await ui.writeClipboard(formatNavSyncFilter(normalized));
    } catch (error) {
      await ui.showErrorMessage(`PreReviewCAL: Copy ID filter failed: ${formatNavSyncError(error)}`);
      return;
    }
    await ui.showInformationMessage(`PreReviewCAL: Copied NAV ID filter for ${normalized.length} object(s).`);
  };
  const runningChecks = new Set<string>();
  const checkChanges = async (): Promise<void> => {
    const snapshot = requireWorkspace();
    if (!snapshot || runningChecks.has(snapshot.workspaceUri)) return;
    const { workspaceUri } = snapshot;
    runningChecks.add(workspaceUri);
    try {
      const base = baseSelectionToParams(deps.baseStore.get(workspaceUri));
      const result = await ui.withProgress<NavSyncCheckResult | null>("Checking changes…", () => {
        if (!isWorkspaceCurrent(snapshot)) return Promise.resolve(null);
        return deps.sendRequest<NavSyncCheckResult>(navSyncMethods.check, { workspaceUri, ...base });
      });
      if (!isWorkspaceCurrent(snapshot)) return;
      if (typeof result?.message !== "string") {
        void ui.showErrorMessage("PreReviewCAL: Invalid server response while checking changes.");
        return;
      }
      if (result.diagnostics > 0) await ui.executeCommand("workbench.actions.view.problems");
      if (!isWorkspaceCurrent(snapshot)) return;
      if (result.errors > 0) {
        void ui.showWarningMessage(result.message);
      } else {
        void ui.showInformationMessage(result.message);
      }
    } catch (error) {
      if (!isWorkspaceCurrent(snapshot)) return;
      void ui.showErrorMessage(`PreReviewCAL: ${formatNavSyncError(error)}`);
    } finally {
      runningChecks.delete(workspaceUri);
    }
  };
  return {
    importBranch: target => runListMode({
      mode: "importBranch", label: "Import Branch Changes",
      emptyMessage: "No branch changes to import.", warningUnpicked: true, modified: true,
    }, target),
    restoreBase: target => runListMode({
      mode: "restoreBase", label: "Restore from Base Branch",
      emptyMessage: "No objects to restore from the base branch.", warningUnpicked: true, modified: false,
    }, target),
    exportModified: target => runListMode({
      mode: "exportModified", label: "Export Modified Objects",
      emptyMessage: "No modified objects in NAV DB to export.",
    }, target),
    compileExisting: target => runListMode({
      mode: "compileExisting", label: "Compile Uncompiled Objects",
      emptyMessage: "No uncompiled objects in NAV DB.",
    }, target),
    exportById,
    selectBase,
    refresh: async () => { deps.onDidChange?.(); },
    showDiff,
    copyFilter,
    checkChanges,
  };
}
