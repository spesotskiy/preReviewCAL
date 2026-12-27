// Base branch selection helpers for NAV Sync.
// They are kept free of vscode and Git dependencies so the behavior can be
// exercised directly from Node tests.

export interface NavSyncBaseBranch {
  ref: string;
  name: string;
  remote: boolean;
}

export interface NavSyncBaseRefs {
  configuredRef: string;
  autoRef: string;
  branches: NavSyncBaseBranch[];
}

export type NavSyncBaseSelection =
  | { kind: "project" }
  | { kind: "auto" }
  | { kind: "ref"; ref: string };

export interface NavSyncBaseOverride {
  baseRef?: string;
  autoBase?: boolean;
}

export interface NavSyncBaseQuickPickItem {
  label: string;
  description?: string;
  detail?: string;
  picked?: boolean;
  baseSelection?: NavSyncBaseSelection;
}

export interface NavSyncKeyValueStorage {
  get(key: string): unknown;
  update(key: string, value: string | undefined): unknown;
}

export interface NavSyncBaseStore {
  get(workspaceUri: string): NavSyncBaseSelection;
  set(workspaceUri: string, selection: NavSyncBaseSelection): Promise<void>;
}

export const navSyncBaseStoragePrefix = "prereviewcal.navSync.baseSelection:";

export function navSyncBaseStorageKey(workspaceUri: string): string {
  return `${navSyncBaseStoragePrefix}${workspaceUri}`;
}

export function projectBaseSelection(): NavSyncBaseSelection {
  return { kind: "project" };
}

export function sameNavSyncBaseSelection(
  a: NavSyncBaseSelection,
  b: NavSyncBaseSelection,
): boolean {
  if (a.kind !== b.kind) {
    return false;
  }
  return a.kind !== "ref" || b.kind !== "ref" || a.ref === b.ref;
}

export function parseNavSyncBaseSelection(raw: unknown): NavSyncBaseSelection {
  if (typeof raw !== "string" || raw.length === 0) {
    return projectBaseSelection();
  }
  try {
    const value = JSON.parse(raw) as { kind?: unknown; ref?: unknown } | null;
    if (value && typeof value === "object") {
      if (value.kind === "project") {
        return projectBaseSelection();
      }
      if (value.kind === "auto") {
        return { kind: "auto" };
      }
      if (value.kind === "ref" && typeof value.ref === "string" && value.ref.length > 0) {
        return { kind: "ref", ref: value.ref };
      }
    }
  } catch {
    // Fall through to the default project selection.
  }
  return projectBaseSelection();
}

export function serializeNavSyncBaseSelection(
  selection: NavSyncBaseSelection,
): string | undefined {
  if (selection.kind === "project") {
    return undefined;
  }
  if (selection.kind === "auto") {
    return JSON.stringify({ kind: "auto" });
  }
  return JSON.stringify({ kind: "ref", ref: selection.ref });
}

export function createWorkspaceStateBaseStore(
  storage: NavSyncKeyValueStorage,
): NavSyncBaseStore {
  return {
    get(workspaceUri) {
      return parseNavSyncBaseSelection(storage.get(navSyncBaseStorageKey(workspaceUri)));
    },
    async set(workspaceUri, selection) {
      const key = navSyncBaseStorageKey(workspaceUri);
      const value = serializeNavSyncBaseSelection(selection);
      await storage.update(key, value);
    },
  };
}

export function createMemoryBaseStore(
  initial?: Readonly<Record<string, unknown>>,
): NavSyncBaseStore {
  const values = new Map<string, unknown>();
  for (const [key, value] of Object.entries(initial ?? {})) {
    values.set(navSyncBaseStorageKey(key), value);
  }
  const storage: NavSyncKeyValueStorage = {
    get(key) {
      return values.get(key);
    },
    update(key, value) {
      if (value === undefined) {
        values.delete(key);
      } else {
        values.set(key, value);
      }
    },
  };
  return createWorkspaceStateBaseStore(storage);
}

export function baseSelectionToParams(
  selection: NavSyncBaseSelection,
): NavSyncBaseOverride {
  switch (selection.kind) {
    case "auto":
      return { autoBase: true };
    case "ref":
      return { baseRef: selection.ref };
    default:
      return {};
  }
}

export function formatNavSyncBaseName(ref: string | undefined): string {
  if (!ref) {
    return "";
  }
  if (ref.startsWith("refs/remotes/")) {
    return ref.slice("refs/remotes/".length);
  }
  if (ref.startsWith("refs/heads/")) {
    return ref.slice("refs/heads/".length);
  }
  return ref;
}

export function buildNavSyncBaseQuickPickItems(
  refs: NavSyncBaseRefs,
  current: NavSyncBaseSelection,
): NavSyncBaseQuickPickItem[] {
  const configuredRef = refs.configuredRef || "";
  const autoRef = refs.autoRef || "";
  const branches = Array.isArray(refs.branches) ? refs.branches : [];
  const items: NavSyncBaseQuickPickItem[] = [];

  const autoName = formatNavSyncBaseName(autoRef) || "unavailable";
  const autoSelection: NavSyncBaseSelection = configuredRef
    ? { kind: "auto" }
    : projectBaseSelection();
  const autoCurrent = configuredRef
    ? current.kind === "auto"
    : current.kind === "project" || current.kind === "auto";
  items.push({
    label: `Auto (${autoName})`,
    description: autoCurrent ? "Current · repository default branch" : "Repository default branch",
    detail: !autoRef
      ? "No unambiguous default branch. Select a branch below."
      : configuredRef
        ? "Use the repository default branch even when the project configures a base"
        : "Clear the explicit base selection",
    picked: autoCurrent,
    baseSelection: autoSelection,
  });

  if (configuredRef) {
    const configuredName = formatNavSyncBaseName(configuredRef);
    const projectCurrent = current.kind === "project";
    items.push({
      label: `Project setting (${configuredName})`,
      description: projectCurrent ? "Current · project configuration" : "Project configuration",
      detail: configuredRef,
      picked: projectCurrent,
      baseSelection: projectBaseSelection(),
    });
  }

  const currentRefAvailable =
    current.kind === "ref" && branches.some((branch) => branch.ref === current.ref);
  if (current.kind === "ref" && !currentRefAvailable) {
    items.push({
      label: formatNavSyncBaseName(current.ref),
      description: "Current · unavailable",
      detail: current.ref,
      picked: true,
      baseSelection: current,
    });
  }

  for (const branch of branches) {
    const isCurrent = current.kind === "ref" && branch.ref === current.ref;
    const scope = branch.remote ? "remote" : "local";
    items.push({
      label: branch.name,
      description: isCurrent ? `Current · ${scope}` : scope,
      detail: branch.ref,
      picked: isCurrent,
      baseSelection: { kind: "ref", ref: branch.ref },
    });
  }

  return items;
}
