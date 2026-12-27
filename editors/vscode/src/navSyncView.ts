import {
  formatActionDescription,
  formatActionLabel,
  formatError,
  isConflictAction,
  listParams,
  statusParams,
  type NavSyncCancellationToken,
} from "./navSync";
import {
  formatNavSyncBaseName,
  type NavSyncBaseOverride,
} from "./navSyncBase";
import {
  NavSyncModes,
  navSyncCommands,
  navSyncMethods,
  type NavObjectKey,
  type NavSyncAction,
  type NavSyncPlan,
  type NavSyncRequestParams,
  type NavSyncStatus,
} from "./navSyncTypes";

export type NavSyncGroupId = "branchChanges" | "modified" | "conflicts" | "uncompiled";

export interface NavSyncGroupDefinition {
  id: NavSyncGroupId;
  label: string;
  mode?: string;
}

export const navSyncViewGroups: readonly NavSyncGroupDefinition[] = [
  { id: "branchChanges", label: "Branch Changes", mode: NavSyncModes.Import },
  { id: "modified", label: "Modified in NAV", mode: NavSyncModes.Export },
  { id: "conflicts", label: "Conflicts" },
  { id: "uncompiled", label: "Uncompiled", mode: NavSyncModes.Compile },
];

export interface NavSyncTreeNode {
  kind: "group" | "action" | "placeholder";
  id: string;
  label: string;
  group?: NavSyncGroupId;
  action?: NavSyncAction;
  workspaceUri?: string;
  description?: string;
  tooltip?: string;
  contextValue?: string;
}

export interface NavSyncTreeItem {
  id: string;
  label: string;
  description?: string;
  tooltip?: string;
  contextValue?: string;
  collapsibleState: number;
  command?: {
    command: string;
    title: string;
    arguments: unknown[];
  };
}

export interface NavSyncViewDeps {
  sendRequest<T>(
    method: string,
    params: NavSyncRequestParams,
    token?: NavSyncCancellationToken,
  ): Promise<T>;
  getWorkspaceUri(): string | undefined;
  getDirtyUris(): string[];
  getBaseParams?(workspaceUri: string): NavSyncBaseOverride;
  onStatusChange?(status: NavSyncStatus | undefined, header: string): void;
}

export type NavSyncTreeDataEvent = (
  listener: (node: NavSyncTreeNode | undefined) => unknown,
  thisArgs?: unknown,
  disposables?: { dispose(): unknown }[],
) => { dispose(): void };

export interface NavSyncViewProvider {
  readonly onDidChangeTreeData: NavSyncTreeDataEvent;
  getChildren(element?: NavSyncTreeNode): Promise<NavSyncTreeNode[]>;
  getTreeItem(node: NavSyncTreeNode): NavSyncTreeItem;
  refresh(): void;
  invalidateForBaseChange(): void;
  refreshStatus(): Promise<NavSyncStatus | undefined>;
  setStatus(status: NavSyncStatus | undefined): void;
  setWorkspaceUri(uri: string | undefined): void;
  setLastPlan(plan: NavSyncPlan, workspaceUri?: string): void;
  getStatus(): NavSyncStatus | undefined;
  getHeader(): string;
  handleSelectionChange(nodes: readonly NavSyncTreeNode[]): void;
  getSelectionKeys(): NavObjectKey[];
  dispose(): void;
}

interface LoadResult {
  actions?: NavSyncAction[];
  error?: string;
}

export function formatNavSyncHeader(status?: NavSyncStatus): string {
  if (!status) {
    return "NAV Sync";
  }
  const database = status.database || "unknown";
  const loaded = status.dbBranch || "unknown";
  const base = formatNavSyncBaseName(status.baseRef) || "unknown";
  return `DB: ${database} · DB branch: ${loaded} · Base: ${base}`;
}

export function createNavSyncViewProvider(deps: NavSyncViewDeps): NavSyncViewProvider {
  const listeners = new Set<(node: NavSyncTreeNode | undefined) => unknown>();
  const cache = new Map<NavSyncGroupId, LoadResult>();
  const inflight = new Map<NavSyncGroupId, Promise<LoadResult>>();
  let generation = 0;
  let statusEpoch = 0;
  let workspaceUri: string | undefined;
  let status: NavSyncStatus | undefined;
  let lastPlan: NavSyncPlan | undefined;
  let lastPlanWorkspaceUri: string | undefined;
  let selectionKeys: NavObjectKey[] = [];

  const fire = (node?: NavSyncTreeNode): void => {
    for (const listener of [...listeners]) {
      listener(node);
    }
  };

  const resolveWorkspace = (): string | undefined => workspaceUri ?? deps.getWorkspaceUri();

  const groupDefinition = (id: NavSyncGroupId): NavSyncGroupDefinition => {
    const found = navSyncViewGroups.find((group) => group.id === id);
    if (!found) {
      throw new Error(`Unknown NAV Sync group: ${id}`);
    }
    return found;
  };

  const actionNodes = (
    group: NavSyncGroupId,
    actions: readonly NavSyncAction[],
    sourceWorkspace: string | undefined,
  ): NavSyncTreeNode[] =>
    actions.map((action) => ({
      kind: "action",
      id: `action:${group}:${action.key.type}:${action.key.id}`,
      label: formatActionLabel(action),
      group,
      action,
      workspaceUri: sourceWorkspace,
      description: formatActionDescription(action),
      tooltip: [formatActionLabel(action), action.path, action.message].filter(Boolean).join("\n"),
      contextValue: `navSyncAction.${group}`,
    }));

  const placeholder = (group: NavSyncGroupId, label: string): NavSyncTreeNode => ({
    kind: "placeholder",
    id: `placeholder:${group}:${label}`,
    label,
    group,
    contextValue: "navSyncPlaceholder",
  });

  const conflictActions = (plan: NavSyncPlan): NavSyncAction[] => {
    const compare = plan.request?.mode === NavSyncModes.Compare;
    return plan.actions.filter((action) => {
      if (
        compare &&
        (action.code === "FILE_CHANGED" || action.code === "DB_CHANGED") &&
        !action.resolvable
      ) {
        return false;
      }
      return isConflictAction(action);
    });
  };

  const loadGroup = async (
    id: NavSyncGroupId,
    node?: NavSyncTreeNode,
  ): Promise<LoadResult> => {
    const cached = cache.get(id);
    if (cached) {
      return cached;
    }
    const existing = inflight.get(id);
    if (existing) {
      return existing;
    }
    const sourceWorkspace = resolveWorkspace();
    if (!sourceWorkspace) {
      return { error: "Open a workspace folder to load NAV Sync." };
    }
    const group = groupDefinition(id);
    const mode = group.mode;
    if (!mode) {
      return { actions: [] };
    }
    const epoch = generation;
    const promise = (async (): Promise<LoadResult> => {
      let result: LoadResult;
      try {
        const plan = await deps.sendRequest<NavSyncPlan>(
          navSyncMethods.list,
          listParams(
            sourceWorkspace,
            { mode },
            deps.getDirtyUris(),
            deps.getBaseParams?.(sourceWorkspace),
          ),
        );
        result = { actions: plan.actions };
      } catch (error) {
        result = { error: formatError(error) };
      }
      if (epoch !== generation) {
        return {};
      }
      cache.set(id, result);
      if (node) {
        fire(node);
      }
      return result;
    })().finally(() => {
      if (epoch === generation) {
        inflight.delete(id);
      }
    });
    inflight.set(id, promise);
    return promise;
  };

  const conflictNodes = (): NavSyncTreeNode[] => {
    if (!lastPlan) {
      return [placeholder("conflicts", "Run Compare Branch with DB or a plan to see conflicts")];
    }
    const actions = conflictActions(lastPlan);
    if (actions.length === 0) {
      return [placeholder("conflicts", "No conflicts in the last comparison/plan")];
    }
    return actionNodes("conflicts", actions, resolveWorkspace() ?? lastPlanWorkspaceUri);
  };

  return {
    onDidChangeTreeData(listener, thisArgs, disposables) {
      const wrapped = (node: NavSyncTreeNode | undefined): unknown =>
        listener.call(thisArgs, node);
      listeners.add(wrapped);
      const disposable = {
        dispose: () => {
          listeners.delete(wrapped);
        },
      };
      if (disposables) {
        disposables.push(disposable);
      }
      return disposable;
    },

    async getChildren(element) {
      if (!element) {
        return navSyncViewGroups.map((group) => ({
          kind: "group" as const,
          id: `group:${group.id}`,
          label: group.label,
          group: group.id,
          contextValue: "navSyncGroup",
        }));
      }
      if (element.kind !== "group" || !element.group) {
        return [];
      }
      if (element.group === "conflicts") {
        return conflictNodes();
      }
      const loaded = await loadGroup(element.group, element);
      if (loaded.error) {
        return [placeholder(element.group, `Error: ${loaded.error}`)];
      }
      const actions = loaded.actions ?? [];
      if (actions.length === 0) {
        return [placeholder(element.group, "No objects")];
      }
      return actionNodes(element.group, actions, resolveWorkspace());
    },

    getTreeItem(node) {
      if (node.kind === "group" && node.group) {
        let description: string | undefined;
        if (node.group === "conflicts") {
          if (lastPlan) {
            description = `${conflictActions(lastPlan).length}`;
          }
        } else {
          const loaded = cache.get(node.group);
          if (loaded?.actions) {
            description = `${loaded.actions.length}`;
          } else if (loaded?.error) {
            description = "error";
          }
        }
        return {
          id: node.id,
          label: node.label,
          description,
          collapsibleState: 1,
          contextValue: "navSyncGroup",
        };
      }
      if (node.kind === "action" && node.action && node.workspaceUri) {
        return {
          id: node.id,
          label: node.label,
          description: node.description,
          tooltip: node.tooltip,
          contextValue: node.contextValue ?? `navSyncAction.${node.group}`,
          collapsibleState: 0,
          command: {
            command: navSyncCommands.diff,
            title: "Show Diff",
            arguments: [{
              workspaceUri: node.workspaceUri,
              key: node.action.key,
              action: node.action.action,
            }],
          },
        };
      }
      return {
        id: node.id,
        label: node.label,
        description: node.description,
        tooltip: node.tooltip,
        contextValue: node.contextValue ?? "navSyncPlaceholder",
        collapsibleState: 0,
      };
    },

    refresh() {
      generation++;
      cache.clear();
      inflight.clear();
      fire(undefined);
    },

    invalidateForBaseChange() {
      generation++;
      statusEpoch++;
      cache.clear();
      inflight.clear();
      status = undefined;
      lastPlan = undefined;
      lastPlanWorkspaceUri = undefined;
      selectionKeys = [];
      deps.onStatusChange?.(undefined, formatNavSyncHeader(undefined));
      fire(undefined);
    },

    async refreshStatus() {
      const target = resolveWorkspace();
      if (!target) {
        return undefined;
      }
      const epoch = ++statusEpoch;
      try {
        const next = await deps.sendRequest<NavSyncStatus>(
          navSyncMethods.status,
          statusParams(target, deps.getBaseParams?.(target)),
        );
        if (epoch !== statusEpoch || target !== resolveWorkspace()) {
          return undefined;
        }
        status = next;
        deps.onStatusChange?.(next, formatNavSyncHeader(next));
        return next;
      } catch {
        if (epoch !== statusEpoch || target !== resolveWorkspace()) {
          return undefined;
        }
        status = undefined;
        deps.onStatusChange?.(undefined, formatNavSyncHeader(undefined));
        return undefined;
      }
    },

    setStatus(next) {
      status = next;
      deps.onStatusChange?.(next, formatNavSyncHeader(next));
    },

    setWorkspaceUri(uri) {
      if (workspaceUri === uri) {
        return;
      }
      workspaceUri = uri;
      statusEpoch++;
      status = undefined;
      lastPlan = undefined;
      lastPlanWorkspaceUri = undefined;
      selectionKeys = [];
      generation++;
      cache.clear();
      inflight.clear();
      deps.onStatusChange?.(undefined, formatNavSyncHeader(undefined));
      fire(undefined);
    },

    setLastPlan(plan, sourceWorkspaceUri) {
      lastPlan = plan;
      lastPlanWorkspaceUri = sourceWorkspaceUri;
      fire(undefined);
    },

    getStatus() {
      return status;
    },

    getHeader() {
      return formatNavSyncHeader(status);
    },

    handleSelectionChange(nodes) {
      const seen = new Set<string>();
      const keys: NavObjectKey[] = [];
      for (const node of nodes) {
        if (node.kind !== "action" || !node.action) {
          continue;
        }
        const key = node.action.key;
        const id = `${key.type}:${key.id}`;
        if (!seen.has(id)) {
          seen.add(id);
          keys.push({ type: key.type, id: key.id });
        }
      }
      selectionKeys = keys;
    },

    getSelectionKeys() {
      return selectionKeys.map((key) => ({ type: key.type, id: key.id }));
    },

    dispose() {
      listeners.clear();
      generation++;
      statusEpoch++;
      cache.clear();
      inflight.clear();
      lastPlan = undefined;
      lastPlanWorkspaceUri = undefined;
      selectionKeys = [];
    },
  };
}
