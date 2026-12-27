import {
  buildNavSyncUri,
  type NavDbContentProvider,
  type NavDbUriBuilder,
  type NavDbUriLike,
} from "./navDbContentProvider";
import {
  baseSelectionToParams,
  buildNavSyncBaseQuickPickItems,
  createMemoryBaseStore,
  sameNavSyncBaseSelection,
  type NavSyncBaseOverride,
  type NavSyncBaseRefs,
  type NavSyncBaseSelection,
  type NavSyncBaseStore,
} from "./navSyncBase";
import {
  NavSyncModes,
  navSyncCommands,
  navSyncMethods,
  type NavObjectKey,
  type NavSyncAction,
  type NavSyncDiff,
  type NavSyncPlan,
  type NavSyncRequest,
  type NavSyncRequestParams,
  type NavSyncResult,
  type NavSyncStatus,
  type NavSyncStep,
} from "./navSyncTypes";

export const navSyncObjectTypes = [
  "Table",
  "Form",
  "Report",
  "Dataport",
  "Codeunit",
  "XMLport",
  "MenuSuite",
  "Page",
  "Query",
] as const;

const modeLabels: Record<string, string> = {
  [NavSyncModes.Import]: "Import Branch Changes",
  [NavSyncModes.Restore]: "Restore from Base Branch",
  [NavSyncModes.Export]: "Export Modified Objects",
  [NavSyncModes.ClearModified]: "Clear Modified for Matching Objects",
  [NavSyncModes.Compare]: "Compare Branch with DB",
  [NavSyncModes.Switch]: "Switch DB to Current Branch",
  [NavSyncModes.Changed]: "Export Changed Since Last Sync",
  [NavSyncModes.ExportByID]: "Export Object by Type + ID",
  [NavSyncModes.Compile]: "Compile Uncompiled Objects",
  [NavSyncModes.Backup]: "Restore from Backup",
};

export function modeLabel(mode: string): string {
  return modeLabels[mode] ?? mode;
}

const conflictCodes = new Set([
  "CONFLICT",
  "UNKNOWN_HISTORY",
  "NEEDS_REVIEW",
  "DB_CHANGED",
  "FILE_CHANGED",
  "OBJECT_LOCKED",
  "NO_BASE_OBJECT",
  "UNSAVED_DOCUMENT",
]);

const blockedCodes = new Set([
  "OBJECT_LOCKED",
  "NO_BASE_OBJECT",
  "DELETED",
  "ACCESS_DENIED",
  "UNSAVED_DOCUMENT",
  "CONFLICT",
  "UNKNOWN_HISTORY",
  "NEEDS_REVIEW",
  "MATCH",
]);

export function isBlockedCode(code: string | undefined): boolean {
  return Boolean(code && blockedCodes.has(code));
}

export function isInitialPick(action: NavSyncAction): boolean {
  return action.selected && !isBlockedCode(action.code);
}

export function isConflictAction(action: NavSyncAction): boolean {
  return Boolean(
    (action.resolvable && action.code !== "MATCH") ||
      (!action.selected && conflictCodes.has(action.code)),
  );
}

export function isUnresolvedConflict(action: NavSyncAction): boolean {
  return Boolean(action.resolvable && !action.selected);
}

export interface NavSyncWorkspaceFolder {
  name: string;
  uri: {
    scheme?: string;
    fsPath?: string;
    toString(): string;
  };
}

export interface NavSyncDocument {
  uri: {
    scheme: string;
    toString(): string;
  };
  isDirty: boolean;
}

export interface NavSyncQuickPickOptions {
  placeHolder?: string;
  canPickMany?: boolean;
  matchOnDescription?: boolean;
  matchOnDetail?: boolean;
}

export interface NavSyncQuickPickItem {
  label: string;
  description?: string;
  detail?: string;
  picked?: boolean;
  key?: NavObjectKey;
  action?: string;
  flag?: "modified" | "restoreModified";
  value?: boolean;
  workspaceUri?: string;
  result?: NavSyncResult;
  buttons?: unknown[];
  baseSelection?: NavSyncBaseSelection;
}

export interface NavSyncProgress {
  report(message: string): void;
}

export interface NavSyncCancellationToken {
  readonly isCancellationRequested: boolean;
  onCancellationRequested?(listener: () => void): { dispose(): void };
}

export interface NavSyncRequestClient {
  sendRequest<T>(
    method: string,
    params: NavSyncRequestParams,
    token?: NavSyncCancellationToken,
  ): Promise<T>;
}

// vscode-languageclient expects a missing token to be absent from the argument
// list: forwarding `undefined` as a third argument makes vscode-jsonrpc treat
// params as a positional parameter array instead of the params object.
export function sendNavSyncRequest<T>(
  client: NavSyncRequestClient,
  method: string,
  params: NavSyncRequestParams,
  token?: NavSyncCancellationToken,
): Promise<T> {
  return token
    ? client.sendRequest<T>(method, params, token)
    : client.sendRequest<T>(method, params);
}

export interface NavSyncUi {
  readonly workspaceFolders: readonly NavSyncWorkspaceFolder[];
  readonly textDocuments: readonly NavSyncDocument[];
  showQuickPick<T extends NavSyncQuickPickItem>(
    items: readonly T[],
    options?: NavSyncQuickPickOptions,
  ): Promise<T | T[] | undefined>;
  showInputBox(options: {
    prompt?: string;
    placeHolder?: string;
    validateInput?: (value: string) => string | undefined | null;
  }): Promise<string | undefined>;
  showWarningMessage(
    message: string,
    options: { modal?: boolean; detail?: string },
    ...items: string[]
  ): Promise<string | undefined>;
  showInformationMessage(message: string, ...items: string[]): Promise<string | undefined>;
  showErrorMessage(message: string, ...items: string[]): Promise<string | undefined>;
  withProgress<T>(
    title: string,
    task: (progress: NavSyncProgress, token: NavSyncCancellationToken) => Promise<T>,
  ): Promise<T>;
  makeDiffButton(workspaceUri: string, key: NavObjectKey, action?: string): unknown;
  executeCommand(command: string, ...args: unknown[]): Promise<unknown>;
  writeClipboard(text: string): Promise<void> | void;
  createFileUri(workspaceUri: string, relativePath: string): unknown;
  uriBuilder: NavDbUriBuilder<NavDbUriLike>;
  contentProvider: Pick<NavDbContentProvider<NavDbUriLike>, "setContent">;
}

export interface NavSyncControllerDeps {
  ui: NavSyncUi;
  sendRequest<T>(
    method: string,
    params: NavSyncRequestParams,
    token?: NavSyncCancellationToken,
  ): Promise<T>;
  initialWorkspaceUri?: string;
  getSelectionKeys?(): NavObjectKey[];
  onWorkspaceChange?(workspaceUri: string | undefined): void;
  onPlan?(plan: NavSyncPlan, workspaceUri?: string): void;
  onStatus?(status: NavSyncStatus | undefined): void;
  onRefresh?(options?: { refreshStatus?: boolean }): void | Promise<void>;
  onBaseChange?(workspaceUri: string): void | Promise<void>;
  baseStore?: NavSyncBaseStore;
}

export interface NavSyncPreset {
  workspaceUri?: string;
  keys?: NavObjectKey[];
  allEligible?: boolean;
  backupId?: string;
  modified?: boolean;
  restoreModified?: boolean;
  resolve?: NavObjectKey[];
}

export interface RunModeOptions {
  workspaceUri?: string;
  preset?: NavSyncPreset;
}

export interface NavSyncDiffOptions {
  action?: string;
  mode?: string;
}

export interface NavSyncController {
  runCommand(mode: string, options?: RunModeOptions): Promise<void>;
  history(): Promise<void>;
  copyFilter(keys?: readonly NavObjectKey[], workspaceUri?: string): Promise<void>;
  showDiff(
    workspaceUri: string,
    key: NavObjectKey,
    options?: NavSyncDiffOptions | string,
  ): Promise<boolean>;
  refreshStatus(workspaceUri?: string, silent?: boolean): Promise<NavSyncStatus | undefined>;
  refreshAll(): Promise<void>;
  openMenu(): Promise<void>;
  selectBase(workspaceUri?: string): Promise<void>;
  getBaseSelection(workspaceUri?: string): NavSyncBaseSelection;
  getBaseOverride(workspaceUri?: string): NavSyncBaseOverride;
  setWorkspaceUri(uri: string | undefined): void;
  getStatus(): NavSyncStatus | undefined;
  getOperation(workspaceUri: string, planId: string): Promise<NavSyncResult | undefined>;
}

export function normalizeKeys(keys: readonly NavObjectKey[]): NavObjectKey[] {
  const seen = new Set<string>();
  const out: NavObjectKey[] = [];
  for (const key of keys) {
    const id = `${key.type}:${key.id}`;
    if (seen.has(id)) {
      continue;
    }
    seen.add(id);
    out.push({ type: key.type, id: key.id });
  }
  return out;
}

export function collectDirtyUris(documents: readonly NavSyncDocument[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const document of documents) {
    if (!document.isDirty || document.uri.scheme !== "file") {
      continue;
    }
    const uri = document.uri.toString();
    if (!seen.has(uri)) {
      seen.add(uri);
      out.push(uri);
    }
  }
  return out;
}

export function planFlags(
  mode: string,
  modified: boolean,
  restoreModified: boolean,
): { modified?: boolean; restoreModified?: boolean } {
  switch (mode) {
    case NavSyncModes.Import:
      return { modified };
    case NavSyncModes.Restore:
    case NavSyncModes.Backup:
      return { restoreModified };
    case NavSyncModes.Switch:
      return { modified, restoreModified };
    default:
      return {};
  }
}

export function buildListRequest(mode: string, keys?: readonly NavObjectKey[]): NavSyncRequest {
  const request: NavSyncRequest = { mode };
  const normalized = keys ? normalizeKeys(keys) : [];
  if (normalized.length > 0) {
    request.keys = normalized;
  }
  return request;
}

export function buildSelectionRequest(
  mode: string,
  selection: { keys?: readonly NavObjectKey[]; allEligible?: boolean },
  flags: { modified?: boolean; restoreModified?: boolean } = {},
  extras: { resolve?: readonly NavObjectKey[]; backupId?: string } = {},
): NavSyncRequest {
  const keys = selection.keys ? normalizeKeys(selection.keys) : [];
  const request: NavSyncRequest = { mode };
  if (selection.allEligible) {
    if (keys.length > 0) {
      throw new Error("keys and allEligible are mutually exclusive");
    }
    request.allEligible = true;
  } else {
    if (keys.length === 0) {
      throw new Error("empty selection");
    }
    request.keys = keys;
  }
  if (flags.modified !== undefined) {
    request.modified = flags.modified;
  }
  if (flags.restoreModified !== undefined) {
    request.restoreModified = flags.restoreModified;
  }
  const resolve = extras.resolve ? normalizeKeys(extras.resolve) : [];
  if (resolve.length > 0) {
    request.resolve = resolve;
  }
  if (extras.backupId) {
    request.backupId = extras.backupId;
  }
  return request;
}

function withBaseParams(
  params: NavSyncRequestParams,
  base?: NavSyncBaseOverride,
): NavSyncRequestParams {
  if (base?.baseRef) {
    params.baseRef = base.baseRef;
  } else if (base?.autoBase) {
    params.autoBase = true;
  }
  return params;
}

export function statusParams(
  workspaceUri: string,
  base?: NavSyncBaseOverride,
): NavSyncRequestParams {
  return withBaseParams({ workspaceUri }, base);
}

export function listParams(
  workspaceUri: string,
  request: NavSyncRequest,
  dirtyUris: string[],
  base?: NavSyncBaseOverride,
): NavSyncRequestParams {
  return withBaseParams({ workspaceUri, request, dirtyUris }, base);
}

export function diffParams(
  workspaceUri: string,
  key: NavObjectKey,
  base?: string | NavSyncBaseOverride,
): NavSyncRequestParams {
  const params: NavSyncRequestParams = { workspaceUri, key };
  if (typeof base === "string") {
    if (base) {
      params.baseRef = base;
    }
    return params;
  }
  return withBaseParams(params, base);
}

export function planParams(
  workspaceUri: string,
  request: NavSyncRequest,
  dirtyUris: string[],
  base?: NavSyncBaseOverride,
): NavSyncRequestParams {
  return withBaseParams({ workspaceUri, request, dirtyUris }, base);
}

export function baseRefsParams(workspaceUri: string): NavSyncRequestParams {
  return { workspaceUri };
}

export function applyParams(
  workspaceUri: string,
  planId: string,
  dirtyUris: string[],
): NavSyncRequestParams {
  return { workspaceUri, planId, dirtyUris };
}

export function operationParams(workspaceUri: string, planId: string): NavSyncRequestParams {
  return { workspaceUri, planId };
}

export function historyParams(workspaceUri: string, limit?: number): NavSyncRequestParams {
  const params: NavSyncRequestParams = { workspaceUri };
  if (limit !== undefined) {
    params.limit = limit;
  }
  return params;
}

export function formatNavSyncStatusBar(status: NavSyncStatus | undefined): string {
  if (!status) {
    return "$(database) NAV Sync";
  }
  const database = status.database || "unknown";
  const dbBranch = status.dbBranch || "unknown";
  return `$(database) ${database}: ${dbBranch}`;
}

export function formatNavSyncTooltip(status: NavSyncStatus | undefined): string {
  if (!status) {
    return "NAV Sync";
  }
  return [
    `Database: ${status.database || "unknown"}`,
    `DB branch: ${status.dbBranch || "unknown"}`,
    `Workspace branch: ${status.branch || "unknown"}`,
    `Workspace: ${status.workspace || "unknown"}`,
    `Base: ${status.baseRef || "unknown"} @ ${status.baseTipSHA || "unknown"}`,
    `Server: ${status.server || "unknown"}`,
  ].join("\n");
}

export function formatObjectKey(key: NavObjectKey): string {
  return `${key.type} ${key.id}`;
}

export function formatActionLabel(action: NavSyncAction): string {
  const name = action.name ? ` ${action.name}` : "";
  return `${formatObjectKey(action.key)}${name}`;
}

export function formatActionDescription(action: NavSyncAction): string {
  const parts: string[] = [];
  if (action.indexDiff) {
    parts.push("Using saved file (differs from Git index)");
  }
  if (action.outsideBranch) {
    parts.push("Outside branch changes");
  }
  if (action.action) {
    parts.push(action.action);
  }
  if (action.code) {
    parts.push(`[${action.code}]`);
  }
  if (action.message) {
    parts.push(action.message);
  }
  return parts.join(" ");
}

export function formatObjectFilter(keys: readonly NavObjectKey[]): string {
  const grouped = new Map<string, Set<number>>();
  for (const key of keys) {
    let ids = grouped.get(key.type);
    if (!ids) {
      ids = new Set<number>();
      grouped.set(key.type, ids);
    }
    ids.add(key.id);
  }
  return [...grouped.keys()]
    .sort()
    .map((type) => `${type}: ${[...(grouped.get(type) as Set<number>)].sort((a, b) => a - b).join(", ")}`)
    .join("\n");
}

function serverErrorCode(error: unknown): string | undefined {
  if (!error || typeof error !== "object") {
    return undefined;
  }
  const value = error as { code?: unknown; data?: unknown };
  if (value.data && typeof value.data === "object") {
    const dataCode = (value.data as { code?: unknown }).code;
    if (typeof dataCode === "string" && dataCode.length > 0) {
      return dataCode;
    }
  }
  return typeof value.code === "string" ? value.code : undefined;
}

export function formatError(error: unknown): string {
  if (error && typeof error === "object") {
    const value = error as { code?: unknown; message?: unknown };
    const message = typeof value.message === "string" ? value.message : String(error);
    const code = serverErrorCode(error);
    return code ? `${code}: ${message}` : message;
  }
  return String(error);
}

function isNotFoundError(error: unknown): boolean {
  return serverErrorCode(error) === "NOT_FOUND";
}

function isCancellationError(error: unknown): boolean {
  if (!error || typeof error !== "object") {
    return false;
  }
  const value = error as { code?: unknown; name?: unknown };
  return value.code === -32800 || value.name === "CancellationError";
}

function directionForMode(mode: string, plan: NavSyncPlan): string {
  const workspace = plan.workspace || "workspace";
  const branch = plan.branch ? ` (${plan.branch})` : "";
  const database = plan.database || "NAV DB";
  switch (mode) {
    case NavSyncModes.Export:
    case NavSyncModes.Changed:
    case NavSyncModes.ExportByID:
      return `${database} → ${workspace}${branch}`;
    case NavSyncModes.Compare:
      return `${workspace}${branch} ↔ ${database}`;
    case NavSyncModes.Compile:
      return `${database}`;
    case NavSyncModes.ClearModified:
      return `Reimport matching objects in ${database}`;
    case NavSyncModes.Restore:
      return `${plan.baseRef} @ ${plan.baseTipSHA} → ${database}`;
    case NavSyncModes.Backup:
      return plan.actions.some(a => a.action === "export")
        ? `backup → ${workspace}` : `backup → ${database}`;
    default:
      return `${workspace}${branch} → ${database}`;
  }
}

function modifiedLine(mode: string, modified: boolean, restoreModified: boolean): string {
  switch (mode) {
    case NavSyncModes.ClearModified:
      return "Modified: No (Date and Time will be updated)";
    case NavSyncModes.Import:
      return `Modified: ${modified ? "Yes" : "No"}`;
    case NavSyncModes.Restore:
    case NavSyncModes.Backup:
      return `Restore Modified: ${restoreModified ? "Yes" : "No"}`;
    case NavSyncModes.Switch:
      return `Modified (import): ${modified ? "Yes" : "No"}; Restore Modified: ${restoreModified ? "Yes" : "No"}`;
    default:
      return "Modified: unchanged";
  }
}

function requiresCompile(mode: string): boolean {
  return mode !== NavSyncModes.Export && mode !== NavSyncModes.Changed && mode !== NavSyncModes.ExportByID && mode !== NavSyncModes.Compare;
}

export interface PlanConfirmation {
  message: string;
  detail: string;
  buttons: string[];
  replaces: number;
  creates: number;
  compiles: number;
}

export function buildPlanConfirmation(
  plan: NavSyncPlan,
  state: { mode: string; modified: boolean; restoreModified: boolean },
): PlanConfirmation {
  const selected = plan.actions.filter((action) => action.selected);
  const creates = selected.filter((action) => action.code === "NEW_OBJECT").length;
  const tracks = selected.filter(a => a.action === "track" || a.action === "trackBase");
  const compiles = selected.filter((action) => action.compile || action.action === "compile").length;
  const replaces = selected.filter(
    (action) => !tracks.includes(action) && action.action !== "compile" && action.code !== "NEW_OBJECT",
  ).length;
  const unresolved = plan.actions.filter(isUnresolvedConflict);
  const buttons: string[] = [];
  if (plan.canApply && plan.planId) {
    buttons.push("Apply");
  }
  if (unresolved.length > 0) {
    buttons.push("Resolve Conflicts");
  }
  if (!plan.canApply) {
    buttons.push("Replan");
  }
  const unsaved = plan.actions.filter(a => a.code === "UNSAVED_DOCUMENT");
  const excludable = plan.actions.filter(
    (a) => a.code !== "UNSAVED_DOCUMENT" && (a.selected || a.resolvable),
  );
  if (unsaved.length && excludable.length > 0 && state.mode !== NavSyncModes.Switch) {
    buttons.push("Exclude Unsaved");
  }
  if (state.mode === NavSyncModes.Import || state.mode === NavSyncModes.Restore || state.mode === NavSyncModes.Switch || state.mode === NavSyncModes.Backup) {
    buttons.push("Change Modified");
  }
  buttons.push("Cancel");
  const compileRequired = requiresCompile(state.mode) && compiles > 0;
  const lines = [
    `Workspace: ${plan.workspace || "unknown"}`,
    `Branch: ${plan.branch || "unknown"} (HEAD ${plan.headSHA || "unknown"})`,
    `Base: ${plan.baseRef || "unknown"} @ ${plan.baseTipSHA || "unknown"}`,
    `Server: ${plan.server || "unknown"}`,
    `Database: ${plan.database || "unknown"} (DB branch: ${plan.dbBranch || "unknown"})`,
    `Direction: ${directionForMode(state.mode, plan)}`,
    `Actions: ${replaces} replace, ${creates} create, ${compiles} compile`,
    modifiedLine(state.mode, state.modified, state.restoreModified),
    `Compile: ${compileRequired ? "required" : "not required"}`,
    `Schema sync: ${compileRequired ? "required" : "not required"}`,
  ];
  if (tracks.length) {
    lines.push(`Already matching, update history only: ${tracks.length}`);
  }
  if (unsaved.length) {
    lines.push("Save affected documents manually and replan. Check compileOnSave before saving.");
  }
  for (const a of selected.slice(0, 10)) {
    lines.push(`  ${a.action} ${formatActionLabel(a)} ${a.path ?? ""}`);
  }
  if (selected.length > 10) {
    lines.push(`  … and ${selected.length - 10} more selected objects`);
  }
  const skipped = plan.actions.filter(a => !a.selected && !a.resolvable);
  if (skipped.length) {
    lines.push(`Skipped: ${skipped.length}`);
    for (const a of skipped.slice(0, 10)) {
      lines.push(`  ${formatObjectKey(a.key)}: ${a.code} ${a.message}`);
    }
  }
  if (selected.some(a => a.indexDiff)) {
    lines.push("Using saved files, including unstaged changes.");
  }
  if (unresolved.length > 0) {
    lines.push(`Conflicts: ${unresolved.length}`);
    for (const action of unresolved.slice(0, 10)) {
      lines.push(`  ${formatObjectKey(action.key)}: ${action.code}${action.message ? ` — ${action.message}` : ""}`);
    }
  }
  const detail = lines.join("\n");
  const message = plan.canApply
    ? `PreReviewCAL: Apply NAV Sync plan? (${replaces} replace, ${creates} create)`
    : "PreReviewCAL: NAV Sync plan cannot be applied";
  return { message, detail, buttons, replaces, creates, compiles };
}

export function formatOperationReport(result: NavSyncResult): string {
  const summary = `PreReviewCAL: NAV Sync ${result.status}: ${result.succeeded} succeeded, ${result.failed} failed.`;
  const errors = (result.steps ?? [])
    .filter((step) => step.code)
    .map((step) => `${formatObjectKey(step.key)} ${step.action}: ${step.code}${step.message ? ` — ${step.message}` : ""}`);
  return errors.length > 0 ? `${summary}\n${errors.join("\n")}` : summary;
}

export function buildActionQuickPickItems(
  actions: readonly NavSyncAction[],
  workspaceUri: string,
  ui: Pick<NavSyncUi, "makeDiffButton">,
): NavSyncQuickPickItem[] {
  return actions.map((action) => ({
    label: formatActionLabel(action),
    description: formatActionDescription(action),
    detail: action.path || undefined,
    picked: isInitialPick(action),
    key: action.key,
    buttons: [ui.makeDiffButton(workspaceUri, action.key, action.action)],
  }));
}

export function formatOperationStep(step: NavSyncStep): { label: string; description: string; detail?: string } {
  const parts = [
    step.import ? `import ${step.import}` : "",
    step.compile ? `compile ${step.compile}` : "",
    step.schemaSync ? `schema ${step.schemaSync}` : "",
    step.export ? `export ${step.export}` : "",
    step.verify ? `verify ${step.verify}` : "",
    step.code || "",
  ].filter(Boolean);
  return {
    label: `${formatObjectKey(step.key)} ${step.action}`,
    description: parts.join(" · "),
    detail: [step.message, step.path].filter(Boolean).join(" — ") || undefined,
  };
}

type Picked<T> = T | T[] | undefined;

async function pickOne<T extends NavSyncQuickPickItem>(
  ui: Pick<NavSyncUi, "showQuickPick">,
  items: readonly T[],
  options?: NavSyncQuickPickOptions,
): Promise<T | undefined> {
  const result: Picked<T> = await ui.showQuickPick(items, options);
  if (result === undefined) {
    return undefined;
  }
  return Array.isArray(result) ? result[0] : result;
}

async function pickMany<T extends NavSyncQuickPickItem>(
  ui: Pick<NavSyncUi, "showQuickPick">,
  items: readonly T[],
  options?: NavSyncQuickPickOptions,
): Promise<T[] | undefined> {
  const result: Picked<T> = await ui.showQuickPick(items, { ...options, canPickMany: true });
  if (result === undefined) {
    return undefined;
  }
  return Array.isArray(result) ? result : [result];
}

interface WorkspaceChoice {
  name: string;
  uri: string;
}

async function selectWorkspace(ui: NavSyncUi): Promise<WorkspaceChoice | undefined> {
  const folders = ui.workspaceFolders;
  if (folders.length === 0) {
    await ui.showErrorMessage("PreReviewCAL: Open a workspace folder to use NAV Sync.");
    return undefined;
  }
  if (folders.length === 1) {
    const folder = folders[0];
    return { name: folder.name, uri: folder.uri.toString() };
  }
  const items = folders.map((folder) => ({
    label: folder.name,
    description: folder.uri.fsPath ?? folder.uri.toString(),
    workspaceUri: folder.uri.toString(),
  }));
  const picked = await pickOne(ui, items, { placeHolder: "Select a workspace folder for NAV Sync" });
  return picked?.workspaceUri ? { name: picked.label, uri: picked.workspaceUri } : undefined;
}

interface FlowState {
  mode: string;
  workspaceUri: string;
  selection: { keys?: NavObjectKey[]; allEligible?: boolean };
  backupId?: string;
  modified: boolean;
  restoreModified: boolean;
  resolve: NavObjectKey[];
}

export function createNavSyncController(deps: NavSyncControllerDeps): NavSyncController {
  const { ui } = deps;
  const baseStore = deps.baseStore ?? createMemoryBaseStore();
  let currentWorkspaceUri: string | undefined = deps.initialWorkspaceUri;
  let status: NavSyncStatus | undefined;
  let statusEpoch = 0;
  let workspaceEpoch = 0;
  const baseEpochs = new Map<string, number>();

  interface WorkspaceContext {
    workspaceUri: string;
    workspaceEpoch: number;
    baseEpoch: number;
    baseSelection: NavSyncBaseSelection;
  }

  const getBaseSelection = (workspaceUri?: string): NavSyncBaseSelection => {
    const target = workspaceUri ?? currentWorkspaceUri;
    return target ? baseStore.get(target) : { kind: "project" };
  };

  const getBaseOverride = (workspaceUri?: string): NavSyncBaseOverride =>
    baseSelectionToParams(getBaseSelection(workspaceUri));

  const baseEpochFor = (workspaceUri: string): number => baseEpochs.get(workspaceUri) ?? 0;

  const captureContext = (workspaceUri: string): WorkspaceContext => ({
    workspaceUri,
    workspaceEpoch,
    baseEpoch: baseEpochFor(workspaceUri),
    baseSelection: baseStore.get(workspaceUri),
  });

  const isContextUnchanged = (context: WorkspaceContext): boolean =>
    context.workspaceEpoch === workspaceEpoch &&
    context.baseEpoch === baseEpochFor(context.workspaceUri) &&
    sameNavSyncBaseSelection(context.baseSelection, baseStore.get(context.workspaceUri));

  const isContextValid = (context: WorkspaceContext): boolean =>
    context.workspaceUri === currentWorkspaceUri && isContextUnchanged(context);

  const clearStatus = (): void => {
    statusEpoch++;
    if (status !== undefined) {
      status = undefined;
    }
    deps.onStatus?.(undefined);
  };

  const setCurrentWorkspace = (uri: string | undefined): void => {
    if (currentWorkspaceUri !== uri) {
      currentWorkspaceUri = uri;
      workspaceEpoch++;
      clearStatus();
      deps.onWorkspaceChange?.(uri);
    }
  };

  const refreshStatus = async (
    workspaceUri?: string,
    silent = true,
  ): Promise<NavSyncStatus | undefined> => {
    const target = workspaceUri ?? currentWorkspaceUri;
    if (!target) {
      return undefined;
    }
    const epoch = ++statusEpoch;
    const context = captureContext(target);
    const isCurrent = (): boolean =>
      epoch === statusEpoch &&
      target === currentWorkspaceUri &&
      isContextValid(context);
    try {
      const params = statusParams(target, baseSelectionToParams(context.baseSelection));
      const next = silent ? await deps.sendRequest<NavSyncStatus>(navSyncMethods.status, params)
        : await ui.withProgress("NAV Sync: Reading status...", (progress, token) => {
        progress.report("Reading status...");
        return deps.sendRequest<NavSyncStatus>(navSyncMethods.status, params, token);
      });
      if (!isCurrent()) {
        return undefined;
      }
      status = next;
      deps.onStatus?.(next);
      return next;
    } catch (error) {
      if (!isCurrent()) {
        return undefined;
      }
      if (status && serverErrorCode(error) === "BASE_REF_UNAVAILABLE") {
        clearStatus();
        await deps.onBaseChange?.(target);
      }
      if (!silent && !isCancellationError(error)) {
        await ui.showErrorMessage(`PreReviewCAL: NAV Sync status failed: ${formatError(error)}`);
      }
      return undefined;
    }
  };

  const requestWithProgress = async <T>(
    title: string,
    method: string,
    params: NavSyncRequestParams,
  ): Promise<{ ok: true; value: T } | { ok: false; cancelled: boolean; error: unknown }> => {
    let cancelled = false;
    try {
      const value = await ui.withProgress(title, async (progress, token) => {
        progress.report("Running...");
        try {
          return await deps.sendRequest<T>(method, params, token);
        } catch (error) {
          if (token.isCancellationRequested) {
            cancelled = true;
          }
          throw error;
        }
      });
      return { ok: true, value };
    } catch (error) {
      return { ok: false, cancelled: cancelled || isCancellationError(error), error };
    }
  };

  const showRetryableError = async (message: string, retry: () => Promise<void>): Promise<void> => {
    const choice = await ui.showErrorMessage(message, "Retry");
    if (choice === "Retry") {
      await retry();
    }
  };

  const normalizeDiffOptions = (
    input?: NavSyncDiffOptions | string,
  ): NavSyncDiffOptions => {
    if (typeof input === "string") {
      if (input === NavSyncModes.Restore || input === NavSyncModes.Switch) {
        return { mode: input };
      }
      return { action: input };
    }
    return input ?? {};
  };

  const showDiff = async (
    workspaceUri: string,
    key: NavObjectKey,
    options?: NavSyncDiffOptions | string,
  ): Promise<boolean> => {
    const context = captureContext(workspaceUri);
    const response = await requestWithProgress<NavSyncDiff>(
      "NAV Sync: Loading diff...",
      navSyncMethods.diff,
      diffParams(workspaceUri, key, baseSelectionToParams(context.baseSelection)),
    );
    if (!response.ok) {
      if (!isContextValid(context)) {
        return false;
      }
      if (response.cancelled) {
        await ui.showInformationMessage("PreReviewCAL: NAV Sync cancelled.");
      } else {
        await ui.showErrorMessage(`PreReviewCAL: Diff failed: ${formatError(response.error)}`);
      }
      return false;
    }
    if (!isContextValid(context)) {
      return false;
    }
    const diff = response.value;
    try {
      const label = formatObjectKey(key);
      const dbUri = buildNavSyncUri(ui.uriBuilder, "NAV DB", key.type, key.id, workspaceUri);
      const diffOptions = normalizeDiffOptions(options);
      const isRestore =
        diffOptions.action === "restore" ||
        (diffOptions.action === undefined &&
          (diffOptions.mode === NavSyncModes.Restore || diffOptions.mode === NavSyncModes.Switch));
      if (isRestore && diff.base !== "") {
        const baseUri = buildNavSyncUri(ui.uriBuilder, "Base", key.type, key.id, workspaceUri);
        ui.contentProvider.setContent(dbUri, diff.db);
        ui.contentProvider.setContent(baseUri, diff.base);
        await ui.executeCommand("vscode.diff", dbUri, baseUri, `${label} (NAV DB) ↔ Base`);
        return true;
      }
      if (diff.db === "" && diff.file === "" && diff.base !== "") {
        const baseUri = buildNavSyncUri(ui.uriBuilder, "Base", key.type, key.id, workspaceUri);
        const fileUri = buildNavSyncUri(ui.uriBuilder, "File", key.type, key.id, workspaceUri);
        ui.contentProvider.setContent(baseUri, diff.base);
        ui.contentProvider.setContent(fileUri, "");
        await ui.executeCommand("vscode.diff", baseUri, fileUri, `${label} (Base) ↔ File`);
        return true;
      }
      ui.contentProvider.setContent(dbUri, diff.db);
      let rightUri: unknown;
      if (diff.path && diff.file !== "") {
        rightUri = ui.createFileUri(workspaceUri, diff.path);
      } else {
        rightUri = buildNavSyncUri(ui.uriBuilder, "File", key.type, key.id, workspaceUri);
        ui.contentProvider.setContent(rightUri as NavDbUriLike, diff.file);
      }
      const title = `${label} (NAV DB) ↔ ${diff.path || label}`;
      await ui.executeCommand("vscode.diff", dbUri, rightUri, title);
      return true;
    } catch (error) {
      await ui.showErrorMessage(`PreReviewCAL: Diff failed: ${formatError(error)}`);
      return false;
    }
  };

  const showReportDetails = async (result: NavSyncResult, workspaceUri: string): Promise<void> => {
    const steps = result.steps ?? [];
    if (steps.length === 0) {
      await ui.showInformationMessage("PreReviewCAL: The NAV Sync operation recorded no steps.");
      return;
    }
    const items = steps.map((step) => ({
      ...formatOperationStep(step),
      key: step.key,
      action: step.action,
      buttons: [ui.makeDiffButton(workspaceUri, step.key, step.action)],
    }));
    const picked = await pickOne(ui, items, {
      placeHolder: `NAV Sync ${result.status} details`,
    });
    if (picked?.key) {
      await showDiff(workspaceUri, picked.key, { action: picked.action });
    }
  };

  const getOperation = async (
    workspaceUri: string,
    planId: string,
    options?: { ignoreNotFound?: boolean },
  ): Promise<NavSyncResult | undefined> => {
    const response = await requestWithProgress<NavSyncResult>(
      "NAV Sync: Loading operation...",
      navSyncMethods.operation,
      operationParams(workspaceUri, planId),
    );
    if (!response.ok) {
      if (!response.cancelled) {
        if (options?.ignoreNotFound && isNotFoundError(response.error)) {
          return undefined;
        }
        await ui.showErrorMessage(`PreReviewCAL: Failed to load NAV Sync operation: ${formatError(response.error)}`);
      }
      return undefined;
    }
    return response.value;
  };

  const showOperationReport = async (
    result: NavSyncResult,
    retry: (() => Promise<void>) | undefined,
    workspaceUri: string,
  ): Promise<void> => {
    const message = formatOperationReport(result);
    const buttons = ["Show Details", "Open Problems"];
    if (result.planId) {
      buttons.push("Refresh");
    }
    if (retry && result.status !== "succeeded") {
      buttons.push("Retry");
    }
    let choice: string | undefined;
    if (result.status === "succeeded") {
      choice = await ui.showInformationMessage(message, ...buttons);
    } else {
      choice = await ui.showWarningMessage(message, {}, ...buttons);
    }
    if (choice === "Show Details") {
      await showReportDetails(result, workspaceUri);
    } else if (choice === "Open Problems") {
      await ui.executeCommand("workbench.actions.view.problems");
    } else if (choice === "Refresh" && result.planId) {
      const fresh = await getOperation(workspaceUri, result.planId);
      if (fresh) {
        await showOperationReport(fresh, retry, workspaceUri);
      }
    } else if (choice === "Retry" && retry) {
      await retry();
    }
  };

  const loadList = async (
    workspaceUri: string,
    mode: string,
    request: NavSyncRequest,
    base?: NavSyncBaseOverride,
  ): Promise<NavSyncPlan | undefined> => {
    const dirtyUris = collectDirtyUris(ui.textDocuments);
    const response = await requestWithProgress<NavSyncPlan>(
      `NAV Sync: Loading ${modeLabel(mode)}...`,
      navSyncMethods.list,
      listParams(workspaceUri, request, dirtyUris, base),
    );
    if (!response.ok) {
      if (response.cancelled) {
        await ui.showInformationMessage("PreReviewCAL: NAV Sync cancelled.");
      } else {
        await ui.showErrorMessage(`PreReviewCAL: NAV Sync list failed: ${formatError(response.error)}`);
      }
      return undefined;
    }
    return response.value;
  };

  const pickActions = async (
    actions: readonly NavSyncAction[],
    workspaceUri: string,
    mode: string,
  ): Promise<NavObjectKey[] | undefined> => {
    const available = actions.filter(isInitialPick).length;
    const blocked = actions.length - available;
    const items = buildActionQuickPickItems(actions, workspaceUri, ui);
    const picked = await pickMany(ui, items, {
      placeHolder: `${modeLabel(mode)}: ${available} available, ${blocked} blocked`,
      matchOnDescription: true,
      matchOnDetail: true,
    });
    if (picked === undefined) {
      return undefined;
    }
    return normalizeKeys(picked.filter((item) => item.key).map((item) => item.key as NavObjectKey));
  };

  const pickConflicts = async (
    actions: readonly NavSyncAction[],
    workspaceUri: string,
  ): Promise<NavObjectKey[] | undefined> => {
    const unresolved = actions.filter(isUnresolvedConflict);
    if (unresolved.length === 0) {
      return [];
    }
    const items = unresolved.map((action) => ({
      label: formatActionLabel(action),
      description: formatActionDescription(action),
      detail: action.path || undefined,
      picked: false,
      key: action.key,
      buttons: [ui.makeDiffButton(workspaceUri, action.key, action.action)],
    }));
    const picked = await pickMany(ui, items, {
      placeHolder: "Select conflicts to resolve explicitly",
      matchOnDescription: true,
      matchOnDetail: true,
    });
    if (picked === undefined) {
      return undefined;
    }
    return normalizeKeys(picked.filter((item) => item.key).map((item) => item.key as NavObjectKey));
  };

  const pickModifiedFlags = async (state: FlowState): Promise<boolean> => {
    const items: NavSyncQuickPickItem[] = [];
    if (state.mode === NavSyncModes.Import || state.mode === NavSyncModes.Switch) {
      const prefix = state.mode === NavSyncModes.Switch ? "Import Modified" : "Modified";
      items.push(
        { label: `${prefix}: Yes`, picked: state.modified, flag: "modified", value: true },
        { label: `${prefix}: No`, picked: !state.modified, flag: "modified", value: false },
      );
    }
    if (state.mode === NavSyncModes.Restore || state.mode === NavSyncModes.Switch || state.mode === NavSyncModes.Backup) {
      const prefix = "Restore Modified";
      items.push(
        { label: `${prefix}: Yes`, picked: state.restoreModified, flag: "restoreModified", value: true },
        { label: `${prefix}: No`, picked: !state.restoreModified, flag: "restoreModified", value: false },
      );
    }
    if (items.length === 0) {
      return false;
    }
    const picked = await pickOne(ui, items, { placeHolder: "Modified flag" });
    if (!picked || !picked.flag || picked.value === undefined) {
      return false;
    }
    if (picked.flag === "modified") {
      if (state.modified === picked.value) {
        return false;
      }
      state.modified = picked.value;
      return true;
    }
    if (state.restoreModified === picked.value) {
      return false;
    }
    state.restoreModified = picked.value;
    return true;
  };

  const promptObjectKey = async (): Promise<NavObjectKey | undefined> => {
    const type = await pickOne(
      ui,
      navSyncObjectTypes.map((value) => ({ label: value })),
      { placeHolder: "Select NAV object type" },
    );
    if (!type) {
      return undefined;
    }
    const raw = await ui.showInputBox({
      prompt: `NAV object ID (${type.label})`,
      placeHolder: "Positive integer",
      validateInput: (value) => (/^[1-9]\d*$/.test(value.trim()) ? undefined : "Enter a positive integer ID"),
    });
    if (raw === undefined) {
      return undefined;
    }
    const id = Number(raw.trim());
    if (!Number.isSafeInteger(id) || id <= 0) {
      await ui.showErrorMessage("PreReviewCAL: Invalid NAV object ID.");
      return undefined;
    }
    return { type: type.label, id };
  };

  const fetchHistory = async (
    workspaceUri: string,
    limit = 50,
  ): Promise<NavSyncResult[] | undefined> => {
    const response = await requestWithProgress<NavSyncResult[]>(
      "NAV Sync: Loading history...",
      navSyncMethods.history,
      historyParams(workspaceUri, limit),
    );
    if (!response.ok) {
      if (response.cancelled) {
        await ui.showInformationMessage("PreReviewCAL: NAV Sync cancelled.");
      } else {
        await ui.showErrorMessage(`PreReviewCAL: NAV Sync history failed: ${formatError(response.error)}`);
      }
      return undefined;
    }
    return response.value;
  };

  const pickBackup = async (
    workspaceUri: string,
  ): Promise<{ backupId: string; keys: NavObjectKey[] } | undefined> => {
    const history = await fetchHistory(workspaceUri);
    if (!history) {
      return undefined;
    }
    const candidates = history.filter((result) => (result.steps ?? []).some((step) => step.backedUp));
    if (candidates.length === 0) {
      await ui.showInformationMessage("PreReviewCAL: No backed-up NAV Sync operations found.");
      return undefined;
    }
    const operation = await pickOne(
      ui,
      candidates.map((result) => ({
        label: `${modeLabel(result.mode)} — ${result.status}`,
        description: `${result.succeeded} succeeded, ${result.failed} failed`,
        detail: [result.started, result.operationId].filter(Boolean).join(" · "),
        result,
      })),
      { placeHolder: "Select a NAV Sync operation backup" },
    );
    if (!operation?.result) {
      return undefined;
    }
    const result = operation.result;
    const steps = (result.steps ?? []).filter((step) => step.backedUp);
    const picked = await pickMany(
      ui,
      steps.map((step) => ({
        label: `${formatObjectKey(step.key)} ${step.action}`,
        description: step.path,
        picked: true,
        key: step.key,
      })),
      { placeHolder: "Select backed-up objects to restore", matchOnDescription: true },
    );
    if (picked === undefined) {
      return undefined;
    }
    const keys = normalizeKeys(picked.filter((item) => item.key).map((item) => item.key as NavObjectKey));
    if (keys.length === 0) {
      await ui.showInformationMessage("PreReviewCAL: No objects selected.");
      return undefined;
    }
    const backupId = result.operationId || result.planId;
    if (!backupId) {
      await ui.showErrorMessage("PreReviewCAL: The selected operation has no backup ID.");
      return undefined;
    }
    return { backupId, keys };
  };

  const runHistory = async (): Promise<void> => {
    const workspace = await selectWorkspace(ui);
    if (!workspace) {
      return;
    }
    setCurrentWorkspace(workspace.uri);
    const results = await fetchHistory(workspace.uri);
    if (!results) {
      return;
    }
    if (results.length === 0) {
      await ui.showInformationMessage("PreReviewCAL: No NAV Sync history found.");
      return;
    }
    const picked = await pickOne(
      ui,
      results.map((result) => ({
        label: `${modeLabel(result.mode)} — ${result.status}`,
        description: `${result.succeeded} succeeded, ${result.failed} failed`,
        detail: [result.started, result.operationId].filter(Boolean).join(" · "),
        result,
      })),
      { placeHolder: "NAV Sync History" },
    );
    if (picked?.result) {
      await showOperationReport(picked.result, undefined, workspace.uri);
    }
  };

  const applyPlan = async (
    state: FlowState,
    plan: NavSyncPlan,
    retry: () => Promise<void>,
    context: WorkspaceContext,
  ): Promise<void> => {
    if (!isContextValid(context)) {
      return;
    }
    if (!plan.canApply || !plan.planId) {
      await ui.showWarningMessage("PreReviewCAL: This NAV Sync plan cannot be applied.", {});
      return;
    }
    // Collect dirty buffers again immediately before the write request.
    const dirtyUris = collectDirtyUris(ui.textDocuments);
    let cancelled = false;
    try {
      const result = await ui.withProgress(
        `NAV Sync: Applying ${modeLabel(state.mode)}...`,
        async (progress, token) => {
          progress.report("Applying plan...");
          try {
            return await deps.sendRequest<NavSyncResult>(
              navSyncMethods.apply,
              applyParams(state.workspaceUri, plan.planId, dirtyUris),
              token,
            );
          } catch (error) {
            if (token.isCancellationRequested) {
              cancelled = true;
            }
            throw error;
          }
        },
      );
      await deps.onRefresh?.();
      await showOperationReport(result, retry, state.workspaceUri);
    } catch (error) {
      if (cancelled || isCancellationError(error)) {
        await deps.onRefresh?.();
        const operation = await getOperation(state.workspaceUri, plan.planId, {
          ignoreNotFound: true,
        });
        if (operation) {
          await showOperationReport(operation, retry, state.workspaceUri);
          return;
        }
        await ui.showInformationMessage("PreReviewCAL: NAV Sync cancelled.");
        return;
      }
      const message = `PreReviewCAL: NAV Sync failed: ${formatError(error)}`;
      const choice = await ui.showErrorMessage(message, "Retry");
      if (choice === "Retry") {
        await retry();
      }
    }
  };

  const showCompare = async (plan: NavSyncPlan, workspaceUri: string): Promise<void> => {
    if (plan.actions.length === 0) {
      await ui.showInformationMessage("PreReviewCAL: No branch changes to compare.");
      return;
    }
    const items = plan.actions.map((action) => ({
      label: formatActionLabel(action),
      description: formatActionDescription(action),
      detail: action.path || undefined,
      key: action.key,
      action: action.action,
      buttons: [ui.makeDiffButton(workspaceUri, action.key, action.action)],
    }));
    const picked = await pickOne(ui, items, {
      placeHolder: "Compare Branch with DB — select an object to open Diff",
      matchOnDescription: true,
      matchOnDetail: true,
    });
    if (picked?.key) {
      await showDiff(workspaceUri, picked.key, { action: picked.action });
    }
  };

  const runPlanFlow = async (state: FlowState, context: WorkspaceContext): Promise<void> => {
    if (!isContextValid(context)) {
      return;
    }
    const retry = async (): Promise<void> => {
      await runPlanFlow({
        ...state,
        selection: {
          keys: state.selection.keys ? normalizeKeys(state.selection.keys) : undefined,
          allEligible: state.selection.allEligible,
        },
        resolve: normalizeKeys(state.resolve),
      }, context);
    };

    const callPlan = async (): Promise<NavSyncPlan | undefined> => {
      if (!isContextValid(context)) {
        return undefined;
      }
      let request: NavSyncRequest;
      try {
        request = buildSelectionRequest(
          state.mode,
          state.selection,
          planFlags(state.mode, state.modified, state.restoreModified),
          { resolve: state.resolve, backupId: state.backupId },
        );
      } catch (error) {
        await ui.showErrorMessage(`PreReviewCAL: NAV Sync plan failed: ${formatError(error)}`);
        return undefined;
      }
      const dirtyUris = collectDirtyUris(ui.textDocuments);
      const response = await requestWithProgress<NavSyncPlan>(
        `NAV Sync: Planning ${modeLabel(state.mode)}...`,
        navSyncMethods.plan,
        planParams(state.workspaceUri, request, dirtyUris, baseSelectionToParams(context.baseSelection)),
      );
      if (!response.ok) {
        if (!isContextValid(context)) {
          return undefined;
        }
        if (response.cancelled) {
          await ui.showInformationMessage("PreReviewCAL: NAV Sync cancelled.");
        } else {
          await showRetryableError(
            `PreReviewCAL: NAV Sync plan failed: ${formatError(response.error)}`,
            async () => {
              await runPlanFlow(state, context);
            },
          );
        }
        return undefined;
      }
      if (!isContextValid(context)) {
        return undefined;
      }
      deps.onPlan?.(response.value, state.workspaceUri);
      return response.value;
    };

    let plan = await callPlan();
    if (!plan) {
      return;
    }
    if (state.mode === NavSyncModes.Compare) {
      if (isContextValid(context)) {
        await showCompare(plan, state.workspaceUri);
      }
      return;
    }
    while (true) {
      if (!isContextValid(context)) {
        return;
      }
      const confirmation = buildPlanConfirmation(plan, state);
      const hasUnsaved = plan.actions.some((a) => a.code === "UNSAVED_DOCUMENT");
      const choice = await ui.showWarningMessage(
        confirmation.message,
        { modal: !hasUnsaved, detail: confirmation.detail },
        ...confirmation.buttons,
      );
      if (!choice || choice === "Cancel") {
        return;
      }
      if (!isContextValid(context)) {
        return;
      }
      if (choice === "Apply") {
        await applyPlan(state, plan, retry, context);
        return;
      }
      if (choice === "Exclude Unsaved") {
        const keys = plan.actions
          .filter(a => a.code !== "UNSAVED_DOCUMENT" && (a.selected || a.resolvable))
          .map(a => a.key);
        if (!keys.length || state.mode === NavSyncModes.Switch) {
          return;
        }
        state.selection = { keys };
        state.resolve = state.resolve.filter(k => keys.some(v => v.type === k.type && v.id === k.id));
      }
      if (choice === "Replan" || choice === "Exclude Unsaved") {
        plan = await callPlan();
        if (!plan) {
          return;
        }
        continue;
      }
      if (choice === "Change Modified") {
        const changed = await pickModifiedFlags(state);
        if (!isContextValid(context)) {
          return;
        }
        if (changed) {
          plan = await callPlan();
          if (!plan) {
            return;
          }
        }
        continue;
      }
      if (choice === "Resolve Conflicts") {
        const keys = await pickConflicts(plan.actions, state.workspaceUri);
        if (!isContextValid(context)) {
          return;
        }
        if (keys && keys.length > 0) {
          state.resolve = normalizeKeys([...state.resolve, ...keys]);
          plan = await callPlan();
          if (!plan) {
            return;
          }
        }
        continue;
      }
    }
  };

  const runMode = async (mode: string, options: RunModeOptions = {}): Promise<void> => {
    if (mode === NavSyncModes.History) {
      await runHistory();
      return;
    }
    const preset = options.preset;
    let workspaceUri = preset?.workspaceUri ?? options.workspaceUri;
    if (!workspaceUri) {
      const workspace = await selectWorkspace(ui);
      if (!workspace) {
        return;
      }
      workspaceUri = workspace.uri;
    }
    setCurrentWorkspace(workspaceUri);
    const context = captureContext(workspaceUri);
    const base = (): NavSyncBaseOverride => baseSelectionToParams(context.baseSelection);

    let state: FlowState;
    if (preset) {
      const keys = preset.keys ? normalizeKeys(preset.keys) : [];
      if (keys.length === 0 && !preset.allEligible) {
        await ui.showInformationMessage("PreReviewCAL: No objects selected.");
        return;
      }
      state = {
        mode,
        workspaceUri,
        selection: preset.allEligible && keys.length === 0 ? { allEligible: true } : { keys },
        backupId: preset.backupId,
        modified: preset.modified ?? true,
        restoreModified: preset.restoreModified ?? false,
        resolve: preset.resolve ? normalizeKeys(preset.resolve) : [],
      };
    } else if (mode === NavSyncModes.Backup) {
      const picked = await pickBackup(workspaceUri);
      if (!picked || !isContextValid(context)) {
        return;
      }
      state = {
        mode,
        workspaceUri,
        selection: { keys: picked.keys },
        backupId: picked.backupId,
        modified: true,
        restoreModified: false,
        resolve: [],
      };
    } else if (mode === NavSyncModes.ExportByID) {
      const key = await promptObjectKey();
      if (!key || !isContextValid(context)) {
        return;
      }
      const listed = await loadList(workspaceUri, mode, buildListRequest(mode, [key]), base());
      if (!listed || !isContextValid(context)) {
        return;
      }
      if (listed.actions.length === 0) {
        await ui.showInformationMessage(`PreReviewCAL: Object ${formatObjectKey(key)} was not found in NAV DB.`);
        return;
      }
      const picked = await pickActions(listed.actions, workspaceUri, mode);
      if (picked === undefined || !isContextValid(context)) {
        return;
      }
      if (picked.length === 0) {
        await ui.showInformationMessage("PreReviewCAL: No objects selected.");
        return;
      }
      state = {
        mode,
        workspaceUri,
        selection: { keys: picked },
        modified: true,
        restoreModified: false,
        resolve: [],
      };
    } else {
      const listed = await loadList(workspaceUri, mode, buildListRequest(mode), base());
      if (!listed || !isContextValid(context)) {
        return;
      }
      if (listed.actions.length === 0) {
        await ui.showInformationMessage(`PreReviewCAL: No objects found for ${modeLabel(mode)}.`);
        return;
      }
      const picked = await pickActions(listed.actions, workspaceUri, mode);
      if (picked === undefined || !isContextValid(context)) {
        return;
      }
      if (picked.length === 0) {
        await ui.showInformationMessage("PreReviewCAL: No objects selected.");
        return;
      }
      const allEligible =
        mode !== NavSyncModes.ExportByID &&
        picked.length === listed.actions.length &&
        listed.actions.every(isInitialPick);
      state = {
        mode,
        workspaceUri,
        selection: allEligible ? { allEligible: true } : { keys: picked },
        modified: true,
        restoreModified: false,
        resolve: [],
      };
    }
    await runPlanFlow(state, context);
  };

  const copyFilter = async (
    keys?: readonly NavObjectKey[],
    workspaceUri?: string,
  ): Promise<void> => {
    let targetKeys = keys && keys.length > 0 ? normalizeKeys(keys) : deps.getSelectionKeys?.() ?? [];
    let targetWorkspace = workspaceUri ?? currentWorkspaceUri;
    if (targetKeys.length === 0) {
      const workspace = await selectWorkspace(ui);
      if (!workspace) {
        return;
      }
      targetWorkspace = workspace.uri;
      setCurrentWorkspace(targetWorkspace);
      const context = captureContext(targetWorkspace);
      const listed = await loadList(
        targetWorkspace,
        NavSyncModes.Compare,
        buildListRequest(NavSyncModes.Compare),
        baseSelectionToParams(context.baseSelection),
      );
      if (!listed || !isContextValid(context)) {
        return;
      }
      if (listed.actions.length === 0) {
        await ui.showInformationMessage("PreReviewCAL: No NAV Sync objects to copy.");
        return;
      }
      const picked = await pickActions(listed.actions, targetWorkspace, NavSyncModes.Compare);
      if (picked === undefined || !isContextValid(context)) {
        return;
      }
      if (picked.length === 0) {
        await ui.showInformationMessage("PreReviewCAL: No objects selected.");
        return;
      }
      targetKeys = picked;
    }
    const text = formatObjectFilter(targetKeys);
    await ui.writeClipboard(text);
    await ui.showInformationMessage(`PreReviewCAL: Copied NAV filter for ${targetKeys.length} object(s).`);
  };

  const selectBase = async (workspaceUri?: string): Promise<void> => {
    let target = workspaceUri;
    if (!target) {
      const workspace = await selectWorkspace(ui);
      if (!workspace) {
        return;
      }
      target = workspace.uri;
    }
    // Keep the current panel intact until the picker commits the new choice.
    const context = captureContext(target);
    const response = await requestWithProgress<NavSyncBaseRefs>(
      "NAV Sync: Loading base branches...",
      navSyncMethods.baseRefs,
      baseRefsParams(target),
    );
    if (!response.ok) {
      if (!isContextUnchanged(context)) {
        return;
      }
      if (response.cancelled) {
        await ui.showInformationMessage("PreReviewCAL: NAV Sync cancelled.");
      } else {
        await ui.showErrorMessage(
          `PreReviewCAL: NAV Sync base branches failed: ${formatError(response.error)}`,
        );
      }
      return;
    }
    if (!isContextUnchanged(context)) {
      return;
    }
    const current = baseStore.get(target);
    const items = buildNavSyncBaseQuickPickItems(response.value, current);
    const picked = await pickOne(ui, items, {
      placeHolder: "Select the NAV Sync base branch",
      matchOnDescription: true,
      matchOnDetail: true,
    });
    if (!picked?.baseSelection) {
      return;
    }
    if (!isContextUnchanged(context)) {
      return;
    }
    if (sameNavSyncBaseSelection(current, picked.baseSelection)) {
      return;
    }
    try {
      await baseStore.set(target, picked.baseSelection);
    } catch (error) {
      await ui.showErrorMessage(
        `PreReviewCAL: Failed to save NAV Sync base branch: ${formatError(error)}`,
      );
      return;
    }
    baseEpochs.set(target, baseEpochFor(target) + 1);
    if (workspaceEpoch !== context.workspaceEpoch) {
      return;
    }
    if (currentWorkspaceUri === target) {
      clearStatus();
      await deps.onBaseChange?.(target);
    } else {
      setCurrentWorkspace(target);
    }
    await refreshStatus(target, false);
  };

  const openMenu = async (): Promise<void> => {
    const entries: { label: string; command: string }[] = [
      { label: "$(git-branch) Select Base Branch…", command: navSyncCommands.selectBase },
      { label: "$(cloud-download) Import Branch Changes…", command: navSyncCommands.importBranch },
      { label: "$(history) Restore from Base Branch…", command: navSyncCommands.restoreBase },
      { label: "$(cloud-upload) Export Modified Objects…", command: navSyncCommands.exportModified },
      { label: "$(check) Clear Modified for Matching Objects…", command: navSyncCommands.clearModified },
      { label: "$(diff) Compare Branch with DB", command: navSyncCommands.compareBranch },
      { label: "$(git-branch) Switch DB to Current Branch…", command: navSyncCommands.switchBranch },
      { label: "$(list-ordered) Export Changed Since Last Sync…", command: navSyncCommands.exportChanged },
      { label: "$(symbol-method) Export Object by Type + ID…", command: navSyncCommands.exportById },
      { label: "$(checklist) Compile Uncompiled Objects…", command: navSyncCommands.compileExisting },
      { label: "$(discard) Restore from Backup…", command: navSyncCommands.restoreBackup },
      { label: "$(history) History…", command: navSyncCommands.history },
      { label: "$(copy) Copy ID Filter…", command: navSyncCommands.copyFilter },
      { label: "$(refresh) Refresh NAV Sync", command: navSyncCommands.refresh },
    ];
    const picked = await pickOne(
      ui,
      entries.map((entry) => ({ label: entry.label, action: entry.command })),
      { placeHolder: `NAV Sync${status ? ` — ${formatNavSyncStatusBar(status)}` : ""}` },
    );
    if (picked?.action) {
      await ui.executeCommand(picked.action);
    }
  };

  const refreshAll = async (): Promise<void> => {
    await deps.onRefresh?.({ refreshStatus: false });
    await refreshStatus(undefined, false);
  };

  return {
    async runCommand(mode, options) {
      await runMode(mode, options);
    },
    async history() {
      await runHistory();
    },
    copyFilter,
    showDiff,
    refreshStatus,
    refreshAll,
    openMenu,
    selectBase,
    getBaseSelection,
    getBaseOverride,
    setWorkspaceUri(uri) {
      if (currentWorkspaceUri !== uri) {
        currentWorkspaceUri = uri;
        workspaceEpoch++;
        clearStatus();
      }
    },
    getStatus() {
      return status;
    },
    getOperation,
  };
}
