// SCM TreeView model for NAV Sync. Pure data + request logic, no vscode runtime
// imports, so it can be tested directly under Node.
import {
  formatNavSyncError, formatNavSyncItemDescription, formatNavSyncItemLabel,
  navSyncChangedLines, navSyncErrorCode, navSyncMethods,
  type NavSyncItem, type NavSyncStatus, type NavSyncSummaryResult,
} from "./navSync";
import { formatNavSyncBaseName, type NavSyncBaseOverride } from "./navSyncBase";
export type NavSyncGroupId = "branchChanges" | "modified" | "uncompiled";
export interface NavSyncGroupDefinition { id: NavSyncGroupId; label: string; contextValue: string; }
export const navSyncGroups: readonly NavSyncGroupDefinition[] = [
  { id: "branchChanges", label: "Branch Changes", contextValue: "navSyncGroup.branchChanges" },
  { id: "modified", label: "Modified in NAV", contextValue: "navSyncGroup.modified" },
  { id: "uncompiled", label: "Uncompiled", contextValue: "navSyncGroup.uncompiled" },
];
export interface NavSyncTreeCommand { command: string; title: string; arguments?: unknown[]; }
interface NavSyncTreeNodeBase {
  id: string; label: string; description?: string; tooltip?: string;
  contextValue: string; command?: NavSyncTreeCommand; icon?: string;
}
export interface NavSyncWorkspaceInfo {
  name: string;
  path?: string;
  multiRoot: boolean;
}
export interface NavSyncWorkspaceNode extends NavSyncTreeNodeBase {
  kind: "workspace"; workspaceUri: string; status?: NavSyncStatus;
}
export interface NavSyncHeaderNode extends NavSyncTreeNodeBase { kind: "header"; status?: NavSyncStatus; errorCode?: string; }
export interface NavSyncInfoNode extends NavSyncTreeNodeBase { kind: "info"; errorCode?: string; }
export interface NavSyncGroupNode extends NavSyncTreeNodeBase {
  kind: "group"; group: NavSyncGroupId; items: NavSyncItem[]; workspaceUri: string;
}
export interface NavSyncItemNode extends NavSyncTreeNodeBase {
  kind: "item"; group: NavSyncGroupId; item: NavSyncItem; workspaceUri: string;
}
export type NavSyncTreeNode = NavSyncWorkspaceNode | NavSyncHeaderNode | NavSyncInfoNode | NavSyncGroupNode | NavSyncItemNode;
export interface NavSyncTreeItem {
  id: string; label: string; description?: string; tooltip?: string; contextValue: string;
  collapsibleState: number; command?: NavSyncTreeCommand; icon?: string;
}
export interface NavSyncViewDeps {
  sendRequest<T>(method: string, params: Record<string, unknown>): Promise<T>;
  getWorkspaceUri(): string | undefined;
  getWorkspaceInfo?(): NavSyncWorkspaceInfo | undefined;
  getBaseParams?(workspaceUri: string): NavSyncBaseOverride;
  onError?(error: unknown): void;
}
export interface NavSyncViewProvider {
  onDidChangeTreeData(
    listener: (node?: NavSyncTreeNode) => unknown,
    thisArgs?: unknown,
    disposables?: { dispose(): unknown }[],
  ): { dispose(): void };
  getChildren(element?: NavSyncTreeNode): Promise<NavSyncTreeNode[]>;
  getTreeItem(node: NavSyncTreeNode): NavSyncTreeItem;
  refresh(): void;
  dispose(): void;
}
export function formatNavSyncHeader(status?: NavSyncStatus): string {
  if (!status) return "NAV Sync";
  const branch = status.branch || "unknown";
  const base = formatNavSyncBaseName(status.baseRef) || status.baseRef || "unknown";
  return `Branch: ${branch} → Base: ${base}`;
}
export function formatNavSyncHeaderTooltip(status: NavSyncStatus): string {
  return [
    `Workspace: ${status.workspace || "unknown"}`, `Server: ${status.server || "unknown"}`,
    `Database: ${status.database || "unknown"}`, `Branch: ${status.branch || "unknown"}`,
    `Base: ${status.baseRef || "unknown"}`, status.baseTipSHA ? `Base tip: ${status.baseTipSHA}` : "",
    status.headSHA ? `HEAD: ${status.headSHA}` : "",
  ].filter(Boolean).join("\n");
}
export function formatNavSyncWorkspaceTooltip(folder: NavSyncWorkspaceInfo, status?: NavSyncStatus): string {
  return [
    `Folder: ${folder.name}`, folder.path ? `Path: ${folder.path}` : "",
    status?.server ? `Server: ${status.server}` : "",
    status?.database ? `Database: ${status.database}` : "",
    "Click to switch workspace folder / NAV database",
  ].filter(Boolean).join("\n");
}
export function formatNavSyncItemTooltip(item: NavSyncItem): string {
  const lines = [formatNavSyncItemLabel(item)];
  if (item.path) lines.push(`Path: ${item.path}`);
  lines.push(`Exists in DB: ${item.existsInDB ? "Yes" : "No"}`);
  lines.push(`Compiled: ${item.compiled ? "Yes" : "No"}`);
  lines.push(`Modified in DB: ${item.dbModified ? "Yes" : "No"}`);
  lines.push(`Locked: ${item.locked ? (item.lockedBy ? `Yes (${item.lockedBy})` : "Yes") : "No"}`);
  const changed = navSyncChangedLines(item);
  if (changed !== undefined) {
    lines.push(changed === 0 && item.dbModified
      ? "Changed lines: 0 (Modified=Yes in NAV only)"
      : `Changed lines: ${changed}`);
  }
  if (item.message) lines.push(item.message);
  return lines.join("\n");
}
export interface NavSyncErrorPresentation { label: string; description: string; command?: string; }
export function describeNavSyncError(error: unknown): NavSyncErrorPresentation {
  const code = navSyncErrorCode(error);
  const detail = formatNavSyncError(error);
  switch (code) {
    case "BASE_REF_UNAVAILABLE":
      return {
        label: "Select a base branch to continue", command: "prereviewcal.navSync.selectBase",
        description: `Base branch unavailable — ${detail}`,
      };
    case "INVALID_CONFIG":
      return {
        label: "NAV database is not configured",
        description: `Set finsql.servername and finsql.database in .prereviewcal.local.json — ${detail}`,
      };
    case "INVALID_GIT":
      return { label: "Git repository is required for NAV Sync", description: detail };
    case "DB_UNAVAILABLE": case "DB_BUSY":
      return { label: "NAV database is unavailable", description: detail };
    default:
      return { label: "NAV Sync unavailable", description: detail };
  }
}
function selectBaseCommand(): NavSyncTreeCommand {
  return { command: "prereviewcal.navSync.selectBase", title: "Select Base Branch", arguments: [] };
}
function selectWorkspaceCommand(): NavSyncTreeCommand {
  return { command: "prereviewcal.navSync.selectWorkspace", title: "Select Workspace Folder", arguments: [] };
}
export function createNavSyncViewProvider(deps: NavSyncViewDeps): NavSyncViewProvider {
  const listeners = new Set<{ listener: (node?: NavSyncTreeNode) => unknown; thisArgs?: unknown }>();
  let rootPromise: Promise<NavSyncTreeNode[]> | undefined;
  const infoNode = (
    id: string,
    presentation: NavSyncErrorPresentation,
    errorCode?: string,
    command?: NavSyncTreeCommand,
  ): NavSyncInfoNode => ({
    kind: "info", id, label: presentation.label, description: presentation.description,
    tooltip: presentation.description, contextValue: "navSyncInfo", errorCode, command,
  });
  const headerNode = (
    status: NavSyncStatus | undefined,
    extra: { label?: string; description?: string; tooltip?: string; errorCode?: string } = {},
  ): NavSyncHeaderNode => ({
    kind: "header", id: "header",
    label: extra.label ?? formatNavSyncHeader(status),
    description: extra.description ?? (status?.database ? `DB: ${status.database}` : undefined),
    tooltip: extra.tooltip ?? (status ? formatNavSyncHeaderTooltip(status) : undefined),
    contextValue: "navSyncHeader", status, errorCode: extra.errorCode, icon: "git-branch",
    command: status || extra.errorCode === "BASE_REF_UNAVAILABLE" ? selectBaseCommand() : undefined,
  });
  const workspaceNode = (
    workspaceUri: string,
    folder: NavSyncWorkspaceInfo,
    status: NavSyncStatus | undefined,
    description: string,
  ): NavSyncWorkspaceNode => ({
    kind: "workspace", id: "workspace",
    label: folder.name ? `Folder: ${folder.name}` : "Folder",
    description, tooltip: formatNavSyncWorkspaceTooltip(folder, status),
    contextValue: "navSyncWorkspace", icon: "folder-opened", workspaceUri, status,
    command: selectWorkspaceCommand(),
  });
  const errorRoot = (error: unknown, workspace?: NavSyncWorkspaceNode): NavSyncTreeNode[] => {
    deps.onError?.(error);
    const presentation = describeNavSyncError(error);
    const code = navSyncErrorCode(error);
    const command = presentation.command ? selectBaseCommand() : undefined;
    const header = code === "BASE_REF_UNAVAILABLE"
      ? headerNode(undefined, {
        label: "Base branch unavailable", description: "Click to select a base branch",
        tooltip: presentation.description, errorCode: code,
      })
      : headerNode(undefined, { description: "unavailable", errorCode: code });
    const info = infoNode(`info:error:${code ?? "unknown"}`, presentation, code, command);
    return workspace ? [workspace, header, info] : [header, info];
  };
  const buildRoot = async (): Promise<NavSyncTreeNode[]> => {
    const workspaceUri = deps.getWorkspaceUri();
    if (!workspaceUri) {
      return [
        headerNode(undefined, { label: "NAV Sync", description: "No workspace folder" }),
        infoNode("info:workspace", { label: "Open a workspace folder to use NAV Sync", description: "" }),
      ];
    }
    // A folder node is shown only in multi-root workspaces; single-root keeps the one-row header.
    const wsInfo = deps.getWorkspaceInfo?.();
    const folder = wsInfo?.multiRoot ? wsInfo : undefined;
    const params: Record<string, unknown> = {
      workspaceUri, ...(deps.getBaseParams?.(workspaceUri) ?? {}),
    };
    try {
      const summary = await deps.sendRequest<NavSyncSummaryResult>(navSyncMethods.summary, params);
      const groups = navSyncGroups.map((group): NavSyncGroupNode => {
        const items = summary[group.id] ?? [];
        return {
          kind: "group", id: `group:${group.id}`, label: group.label,
          description: String(items.length), tooltip: `${group.label}: ${items.length}`,
          contextValue: group.contextValue, group: group.id, items, workspaceUri,
        };
      });
      if (folder) {
        return [
          workspaceNode(
            workspaceUri, folder, summary.status,
            summary.status?.database ? `DB: ${summary.status.database}` : "Switch folder",
          ),
          // The database is already shown on the folder row; repeating it here would be misleading.
          { ...headerNode(summary.status), description: undefined },
          ...groups,
        ];
      }
      return [headerNode(summary.status), ...groups];
    } catch (error) {
      return errorRoot(
        error,
        folder ? workspaceNode(workspaceUri, folder, undefined, "Click to switch folder") : undefined,
      );
    }
  };
  const itemNodes = (group: NavSyncGroupNode): NavSyncItemNode[] =>
    group.items.map(item => ({
      kind: "item", id: `item:${group.group}:${item.key.type}:${item.key.id}`,
      label: formatNavSyncItemLabel(item), description: formatNavSyncItemDescription(item),
      tooltip: formatNavSyncItemTooltip(item), contextValue: `navSyncItem.${group.group}`,
      group: group.group, item, workspaceUri: group.workspaceUri,
      command: {
        command: "prereviewcal.navSync.diff", title: "Show Diff",
        arguments: [{ ...item, workspaceUri: group.workspaceUri }],
      },
    }));
  return {
    onDidChangeTreeData(listener, thisArgs, disposables) {
      const entry = { listener, thisArgs };
      listeners.add(entry);
      const disposable = { dispose: () => { listeners.delete(entry); } };
      if (disposables) disposables.push(disposable);
      return disposable;
    },
    async getChildren(element) {
      if (!element) {
        if (!rootPromise) {
          rootPromise = buildRoot().catch(error => {
            deps.onError?.(error);
            return [infoNode("info:unexpected", describeNavSyncError(error))];
          });
        }
        // A refresh may have replaced the request while the previous folder was loading.
        while (rootPromise) {
          const pending: Promise<NavSyncTreeNode[]> = rootPromise;
          const nodes = await pending;
          if (pending === rootPromise) return nodes;
        }
        return [];
      }
      return element.kind === "group" && element.workspaceUri === deps.getWorkspaceUri()
        ? itemNodes(element) : [];
    },
    getTreeItem(node) {
      return {
        id: node.id, label: node.label, description: node.description, tooltip: node.tooltip,
        contextValue: node.contextValue, collapsibleState: node.kind === "group" ? 1 : 0,
        command: node.command, icon: node.icon,
      };
    },
    refresh() {
      rootPromise = undefined;
      for (const entry of [...listeners]) entry.listener.call(entry.thisArgs, undefined);
    },
    dispose() {
      rootPromise = undefined;
      listeners.clear();
    },
  };
}
