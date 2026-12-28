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
const CURRENT_DETAIL = "Текущая папка NAV Sync";

function toPick(folder: NavSyncFolder, isCurrent: boolean): NavSyncFolderPick {
  return isCurrent
    ? { label: CURRENT_MARK + folder.name, description: folder.path, uri: folder.uri, detail: CURRENT_DETAIL }
    : { label: folder.name, description: folder.path, uri: folder.uri };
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
