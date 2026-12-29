// Workspace state key that stores the URI of the folder selected for NAV Sync.
export const NAV_SYNC_WORKSPACE_URI_KEY = "prereviewcal.navSync.workspaceUri";

// The caller passes only local (file:) workspace folders.
export interface NavSyncFolder {
  uri: string;
  name: string;
  path: string;
}

export interface NavSyncFolderPick {
  label: string;
  description: string;
  uri: string;
  detail?: string;
}

export interface NavSyncWorkspaceDeps {
  getFolders(): readonly NavSyncFolder[];
  state: {
    get<T>(key: string): T | undefined;
    update(key: string, value: string | undefined): PromiseLike<void>;
  };
  pick(items: readonly NavSyncFolderPick[]): PromiseLike<NavSyncFolderPick | undefined>;
  onChange(): void;
  onError?(error: unknown): void;
}

export interface NavSyncWorkspaceSelector {
  current(): NavSyncFolder | undefined;
  generation(): number;
  select(): Promise<void>;
  sync(): void;
}

const CURRENT_MARK = "$(check) ";
const CURRENT_DETAIL = "Current NAV Sync folder";

function toPick(folder: NavSyncFolder, isCurrent: boolean): NavSyncFolderPick {
  return isCurrent
    ? { label: CURRENT_MARK + folder.name, description: folder.path, uri: folder.uri, detail: CURRENT_DETAIL }
    : { label: folder.name, description: folder.path, uri: folder.uri };
}

// LSP FileChangeType values for workspace/didChangeWatchedFiles.
export const localConfigFileChangeTypes = { created: 1, changed: 2, deleted: 3 } as const;
export type LocalConfigFileChangeType =
  (typeof localConfigFileChangeTypes)[keyof typeof localConfigFileChangeTypes];

function normalizePathForCompare(filePath: string): string {
  const slashed = filePath.replace(/\\/g, "/");
  const isWindowsPath = /^[a-zA-Z]:\//.test(slashed) || filePath.includes("\\");
  const stripped = slashed.length > 1 ? slashed.replace(/\/+$/, "") : slashed;
  return isWindowsPath ? stripped.toLowerCase() : stripped;
}

export function isPathInsideWorkspaceFolders(
  filePath: string,
  folderPaths: readonly string[],
): boolean {
  const file = normalizePathForCompare(filePath);
  return folderPaths.some(folderPath => {
    const folder = normalizePathForCompare(folderPath);
    if (!folder) return false;
    if (file === folder) return true;
    // Require a separator boundary so C:\repo\STR2 is not inside C:\repo\STR.
    const prefix = folder.endsWith("/") ? folder : folder + "/";
    return file.startsWith(prefix);
  });
}

export function isPathOutsideWorkspaceFolders(
  filePath: string,
  folderPaths: readonly string[],
): boolean {
  return !isPathInsideWorkspaceFolders(filePath, folderPaths);
}

export interface DidChangeWatchedFilesParams {
  changes: Array<{ uri: string; type: LocalConfigFileChangeType }>;
}

export function buildDidChangeWatchedFilesParams(
  uri: string,
  filePath: string,
  type: LocalConfigFileChangeType,
  folderPaths: readonly string[],
): DidChangeWatchedFilesParams | undefined {
  if (!isPathOutsideWorkspaceFolders(filePath, folderPaths)) return undefined;
  return { changes: [{ uri, type }] };
}

export interface ForwardLocalConfigFileEventDeps {
  uri: string;
  filePath: string;
  folderPaths: readonly string[];
  type: LocalConfigFileChangeType;
  isRunning(): boolean;
  sendNotification(method: string, params: DidChangeWatchedFilesParams): void;
  refresh(): void;
}

// Always refreshes the view; forwards to the LSP server only for files outside
// every workspace folder, where the client's **/.prereviewcal.local.json glob
// watcher does not already deliver the event (avoiding duplicates inside).
export function forwardLocalConfigFileEvent(deps: ForwardLocalConfigFileEventDeps): boolean {
  deps.refresh();
  if (!deps.isRunning()) return false;
  const params = buildDidChangeWatchedFilesParams(deps.uri, deps.filePath, deps.type, deps.folderPaths);
  if (!params) return false;
  deps.sendNotification("workspace/didChangeWatchedFiles", params);
  return true;
}

export function createNavSyncWorkspaceSelector(deps: NavSyncWorkspaceDeps): NavSyncWorkspaceSelector {
  const initial = deps.getFolders();
  const saved = deps.state.get<unknown>(NAV_SYNC_WORKSPACE_URI_KEY);
  let current: NavSyncFolder | undefined = initial.find(folder => folder.uri === saved) ?? initial[0];
  let generation = 0;
  // Writes are chained so that the last change always reaches the state last.
  let writes: Promise<void> = Promise.resolve();

  const reportError = (error: unknown): void => {
    try {
      deps.onError?.(error);
    } catch {
      // A failing error handler must not turn into an unhandled rejection.
    }
  };

  const persist = (uri: string | undefined): void => {
    writes = writes
      .then(() => deps.state.update(NAV_SYNC_WORKSPACE_URI_KEY, uri))
      .catch(reportError);
  };

  const change = (next: NavSyncFolder | undefined): void => {
    current = next;
    generation += 1;
    persist(next?.uri);
    deps.onChange();
  };

  const select = async (): Promise<void> => {
    const folders = deps.getFolders();
    if (folders.length === 0) {
      return;
    }
    const asked = generation;
    const selectedUri = current?.uri;
    const picked = await deps.pick(folders.map(folder => toPick(folder, folder.uri === selectedUri)));
    // A stale answer must not override a newer selection made while the picker was open.
    if (!picked || asked !== generation) {
      return;
    }
    const folder = deps.getFolders().find(item => item.uri === picked.uri);
    if (!folder || folder.uri === current?.uri) {
      return;
    }
    change(folder);
  };

  const sync = (): void => {
    const folders = deps.getFolders();
    const previous = current;
    const kept = previous && folders.find(folder => folder.uri === previous.uri);
    if (kept) {
      current = kept;
      return;
    }
    const next: NavSyncFolder | undefined = folders.length > 0 ? folders[0] : undefined;
    if (next?.uri === previous?.uri) {
      return;
    }
    change(next);
  };

  return {
    current: () => current,
    generation: () => generation,
    select,
    sync,
  };
}
