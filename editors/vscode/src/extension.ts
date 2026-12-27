import * as fs from "node:fs";
import * as path from "node:path";
import * as vscode from "vscode";
import type { LanguageClient, LanguageClientOptions } from "vscode-languageclient/node";
import { createDocumentHandler } from "./documents";
import {
  createNavDbContentProvider,
  handleNavDbDocumentClosed,
  type NavDbContentProvider,
} from "./navDbContentProvider";
import {
  createNavStatusController,
  isCalFileEditor,
  navCompileCommand,
  navDbScheme,
  navExportObjectRequestMethod,
  navExportToFileCommand,
  navFocusNotificationMethod,
  navRefreshCommand,
  navStatusMenuCommand,
  navStatusNotificationMethod,
  runDiffWithNav,
  runExportFromNav,
  type NavExportObjectResult,
  type NavObjectStatusNotification,
  type NavStatusController,
} from "./navStatusBar";
import {
  collectDirtyUris,
  createNavSyncController,
  formatNavSyncStatusBar,
  formatNavSyncTooltip,
  sendNavSyncRequest as forwardNavSyncRequest,
  type NavSyncController,
  type NavSyncProgress,
  type NavSyncQuickPickItem,
  type NavSyncUi,
} from "./navSync";
import {
  NavSyncModes,
  navSyncCommands,
  type NavObjectKey,
  type NavSyncRequestParams,
} from "./navSyncTypes";
import {
  baseSelectionToParams,
  createWorkspaceStateBaseStore,
} from "./navSyncBase";
import {
  createNavSyncViewProvider,
  type NavSyncTreeNode,
  type NavSyncViewProvider,
} from "./navSyncView";
import { buildInitializationOptions, inspectExplicitSetting } from "./initOptions";
import {
  createOnTypeCursorMiddleware,
  type OnTypeCursorMiddleware,
} from "./onTypeCursor";
import { createStartupSaveHandler } from "./startupSave";
import { configName, loadNaming } from "./projectNaming";
import { prepareServerOptions } from "./serverOptions";
import { resolveWindowsServerCommand } from "./windowsServer";

const configSection = "prereviewcal";
const defaultServerCommand = "prereviewcal";

let client: LanguageClient | undefined;
let clientQueue: Promise<void> = Promise.resolve();
let deactivating = false;
let fileWatchers: vscode.FileSystemWatcher[] = [];
let sourceWatchers: vscode.FileSystemWatcher[] = [];
let watchedExtensions: string[] = [];
let navStatus: NavStatusController | undefined;
let navDbProvider: NavDbContentProvider<vscode.Uri> | undefined;
let navSyncController: NavSyncController | undefined;
let navSyncView: NavSyncViewProvider | undefined;
let navSyncTreeView: vscode.TreeView<NavSyncTreeNode> | undefined;
let navSyncStatusItem: vscode.StatusBarItem | undefined;
let onTypeCursor: OnTypeCursorMiddleware | undefined;

export function activate(context: vscode.ExtensionContext): void {
  let started = false;
  const ensureStarted = () => {
    if (!started) {
      started = true;
      registerServer(context);
      navSyncStatusItem?.show();
      return restartClient();
    }
    return clientQueue;
  };
  const onOpen = createDocumentHandler(vscode, ensureStarted);
  const dbContentProvider = createNavDbContentProvider<vscode.Uri>(
    () => new vscode.EventEmitter<vscode.Uri>(),
  );
  navDbProvider = dbContentProvider;
  const runServerCommand = async (command: string, args: unknown[]): Promise<void> => {
    if (!client?.isRunning()) {
      return;
    }
    await client.sendRequest("workspace/executeCommand", { command, arguments: args });
  };
  const findCalEditor = (uri: string): vscode.TextEditor | undefined => {
    const active = vscode.window.activeTextEditor;
    if (isCalFileEditor(active) && active.document.uri.toString() === uri) {
      return active;
    }
    return undefined;
  };
  const diffWithNav = async (editor: vscode.TextEditor): Promise<void> => {
    if (!client?.isRunning()) {
      return;
    }
    const activeClient = client;
    const uri = editor.document.uri.toString();
    const fileName = path.basename(editor.document.uri.fsPath || editor.document.fileName || uri);
    await runDiffWithNav({
      uri,
      rightUri: editor.document.uri,
      fileName,
      uriBuilder: (components) => vscode.Uri.from(components),
      contentProvider: dbContentProvider,
      exportObject: (targetUri) =>
        vscode.window.withProgress(
          {
            location: vscode.ProgressLocation.Window,
            title: "PreReviewCAL: Exporting from NAV DB...",
          },
          () => activeClient.sendRequest<NavExportObjectResult>(
            navExportObjectRequestMethod,
            { uri: targetUri },
          ),
        ),
      executeCommand: (command, ...args) => vscode.commands.executeCommand(command, ...args),
      showErrorMessage: (message) => vscode.window.showErrorMessage(message),
    });
  };
  const exportFromNav = async (editor: vscode.TextEditor): Promise<void> => {
    if (!client?.isRunning()) {
      return;
    }
    const activeClient = client;
    const uri = editor.document.uri.toString();
    const fileName = path.basename(editor.document.uri.fsPath || editor.document.fileName || uri);
    const cached = statusController.getStatus(uri);
    await runExportFromNav({
      uri,
      fileName,
      isDirty: editor.document.isDirty,
      objectType: cached?.objectType,
      objectId: cached?.objectId,
      exportToFile: (targetUri) =>
        vscode.window.withProgress(
          {
            location: vscode.ProgressLocation.Window,
            title: "PreReviewCAL: Exporting from NAV DB...",
          },
          () => activeClient.sendRequest<NavExportObjectResult>("workspace/executeCommand", {
            command: navExportToFileCommand,
            arguments: [targetUri],
          }),
        ),
      executeCommand: (command, ...args) => vscode.commands.executeCommand(command, ...args),
      showWarningMessage: (message, options, ...items) =>
        vscode.window.showWarningMessage(message, options, ...items),
      showInformationMessage: (message) => vscode.window.showInformationMessage(message),
      showErrorMessage: (message) => vscode.window.showErrorMessage(message),
    });
  };
  const statusController = createNavStatusController(vscode, {
    sendFocus: (uri) => {
      if (client?.isRunning()) {
        void client.sendNotification(navFocusNotificationMethod, { uri });
      }
    },
    compile: (uri) => runServerCommand(navCompileCommand, [uri]),
    diffWithNav: (uri) => {
      const editor = findCalEditor(uri);
      return editor ? diffWithNav(editor) : undefined;
    },
    exportFromNav: (uri) => {
      const editor = findCalEditor(uri);
      return editor ? exportFromNav(editor) : undefined;
    },
    refreshStatus: (uri) => runServerCommand(navRefreshCommand, uri ? [uri] : []),
    navSync: {
      entries: [
        { label: "$(git-branch) NAV: Select Base Branch…", command: navSyncCommands.selectBase },
        { label: "$(cloud-download) NAV: Import Branch Changes…", command: navSyncCommands.importBranch },
        { label: "$(history) NAV: Restore from Base Branch…", command: navSyncCommands.restoreBase },
        { label: "$(cloud-upload) NAV: Export Modified Objects…", command: navSyncCommands.exportModified },
        { label: "$(check) NAV: Clear Modified for Matching Objects…", command: navSyncCommands.clearModified },
        { label: "$(diff) NAV: Compare Branch with DB", command: navSyncCommands.compareBranch },
        { label: "$(git-branch) NAV: Switch DB to Current Branch…", command: navSyncCommands.switchBranch },
        { label: "$(list-ordered) NAV: Export Changed Since Last Sync…", command: navSyncCommands.exportChanged },
        { label: "$(refresh) NAV Sync: Refresh", command: navSyncCommands.refresh },
      ],
      run: (command) => Promise.resolve(vscode.commands.executeCommand(command)),
    },
  });
  navStatus = statusController;

  const selectNavSyncWorkspace = (preferred?: string): string | undefined => {
    const folders = (vscode.workspace.workspaceFolders ?? []).filter(
      (folder) => folder.uri.scheme === "file",
    );
    const kept = preferred
      ? folders.find((folder) => folder.uri.toString() === preferred)
      : undefined;
    return (kept ?? folders[0])?.uri.toString();
  };
  let currentNavSyncWorkspace = selectNavSyncWorkspace();
  const ensureNavSyncClient = async (): Promise<LanguageClient> => {
    await ensureStarted();
    if (!client?.isRunning()) {
      throw new Error("PreReviewCAL language server is not running.");
    }
    return client;
  };
  const sendNavSyncRequest = async <T>(
    method: string,
    params: NavSyncRequestParams,
    token?: vscode.CancellationToken,
  ): Promise<T> => {
    const active = await ensureNavSyncClient();
    return forwardNavSyncRequest<T>(active, method, params, token);
  };
  const baseStore = createWorkspaceStateBaseStore(context.workspaceState);
  const navSyncViewProvider = createNavSyncViewProvider({
    sendRequest: <T>(method: string, params: NavSyncRequestParams, token?: vscode.CancellationToken) =>
      sendNavSyncRequest<T>(method, params, token),
    getWorkspaceUri: () => currentNavSyncWorkspace,
    getDirtyUris: () =>
      collectDirtyUris(
        vscode.workspace.textDocuments.map((document) => ({
          uri: document.uri,
          isDirty: document.isDirty,
        })),
      ),
    getBaseParams: (workspaceUri) => baseSelectionToParams(baseStore.get(workspaceUri)),
    onStatusChange: (_status, header) => {
      if (navSyncTreeView) {
        navSyncTreeView.description = header;
      }
    },
  });
  navSyncView = navSyncViewProvider;
  navSyncViewProvider.setWorkspaceUri(currentNavSyncWorkspace);

  const statusItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Right, 99);
  statusItem.command = navSyncCommands.menu;
  statusItem.text = formatNavSyncStatusBar(undefined);
  statusItem.tooltip = formatNavSyncTooltip(undefined);
  navSyncStatusItem = statusItem;

  const makeDiffButton = (workspaceUri: string, key: NavObjectKey, action?: string): unknown => ({
    iconPath: new vscode.ThemeIcon("diff"),
    tooltip: "Show Diff",
    command: {
      command: navSyncCommands.diff,
      title: "Show Diff",
      arguments: [{ workspaceUri, key, action }],
    },
  });
  const navSyncUi: NavSyncUi = {
    get workspaceFolders() {
      return (vscode.workspace.workspaceFolders ?? []).map((folder) => ({
        name: folder.name,
        uri: folder.uri,
      }));
    },
    get textDocuments() {
      return vscode.workspace.textDocuments.map((document) => ({
        uri: document.uri,
        isDirty: document.isDirty,
      }));
    },
    showQuickPick: <T extends NavSyncQuickPickItem>(items: readonly T[], options?: vscode.QuickPickOptions) =>
      new Promise<T | T[] | undefined>((resolve) => {
        // Item buttons require createQuickPick and an explicit event handler.
        const picker = vscode.window.createQuickPick<T & vscode.QuickPickItem>();
        picker.canSelectMany = Boolean(options?.canPickMany);
        picker.ignoreFocusOut = Boolean(
          options?.canPickMany || items.some(item => item.buttons && item.buttons.length > 0),
        );
        picker.placeholder = options?.placeHolder;
        picker.matchOnDescription = Boolean(options?.matchOnDescription);
        picker.matchOnDetail = Boolean(options?.matchOnDetail);
        picker.items = items as readonly (T & vscode.QuickPickItem)[];
        if (picker.canSelectMany) {
          picker.selectedItems = picker.items.filter(item => item.picked);
        } else {
          const active = picker.items.find(item => item.picked);
          if (active) {
            picker.activeItems = [active];
          }
        }
        let settled = false;
        const finish = (value: T | T[] | undefined): void => {
          if (settled) {
            return;
          }
          settled = true;
          resolve(value);
        };
        picker.onDidTriggerItemButton(({ button }) => {
          const command = (button as vscode.QuickInputButton & { command?: vscode.Command }).command;
          if (command) {
            void vscode.commands.executeCommand(command.command, ...(command.arguments ?? []));
          }
        });
        picker.onDidAccept(() => {
          const single = picker.activeItems[0] ?? picker.selectedItems[0];
          finish(picker.canSelectMany ? [...picker.selectedItems] : single);
          picker.hide();
        });
        picker.onDidHide(() => {
          finish(undefined);
          picker.dispose();
        });
        picker.show();
      }),
    showInputBox: (options) => Promise.resolve(vscode.window.showInputBox(options)),
    showWarningMessage: (message, options, ...items) =>
      Promise.resolve(
        vscode.window.showWarningMessage(message, options as vscode.MessageOptions, ...items),
      ),
    showInformationMessage: (message, ...items) =>
      Promise.resolve(vscode.window.showInformationMessage(message, ...items)),
    showErrorMessage: (message, ...items) =>
      Promise.resolve(vscode.window.showErrorMessage(message, ...items)),
    withProgress: (title, task) =>
      Promise.resolve(
        vscode.window.withProgress(
          { location: vscode.ProgressLocation.Notification, title, cancellable: true },
          (progress, token) =>
            task(
              { report: (message) => progress.report({ message }) } as NavSyncProgress,
              token,
            ),
        ),
      ),
    makeDiffButton,
    executeCommand: (command, ...args) =>
      Promise.resolve(vscode.commands.executeCommand(command, ...args)),
    writeClipboard: (text) => Promise.resolve(vscode.env.clipboard.writeText(text)),
    createFileUri: (workspaceUri, relativePath) =>
      vscode.Uri.joinPath(vscode.Uri.parse(workspaceUri), ...relativePath.split("/")),
    uriBuilder: (components) => vscode.Uri.from(components),
    contentProvider: dbContentProvider,
  };
  const syncController = createNavSyncController({
    ui: navSyncUi,
    sendRequest: sendNavSyncRequest,
    initialWorkspaceUri: currentNavSyncWorkspace,
    baseStore,
    getSelectionKeys: () => navSyncViewProvider.getSelectionKeys(),
    onWorkspaceChange: (uri) => {
      currentNavSyncWorkspace = uri;
      navSyncViewProvider.setWorkspaceUri(uri);
    },
    onPlan: (plan, workspaceUri) => navSyncViewProvider.setLastPlan(plan, workspaceUri),
    onStatus: (status) => {
      navSyncViewProvider.setStatus(status);
      if (navSyncStatusItem) {
        navSyncStatusItem.text = formatNavSyncStatusBar(status);
        navSyncStatusItem.tooltip = formatNavSyncTooltip(status);
      }
    },
    onRefresh: (options) => {
      navSyncViewProvider.refresh();
      if (options?.refreshStatus !== false) {
        void navSyncController?.refreshStatus(undefined, true);
      }
    },
    onBaseChange: () => {
      navSyncViewProvider.invalidateForBaseChange();
    },
  });
  navSyncController = syncController;

  const treeDataProvider: vscode.TreeDataProvider<NavSyncTreeNode> = {
    onDidChangeTreeData: navSyncViewProvider.onDidChangeTreeData as vscode.Event<NavSyncTreeNode | undefined>,
    getChildren: (element) => navSyncViewProvider.getChildren(element),
    getTreeItem: (node) => {
      const item = navSyncViewProvider.getTreeItem(node);
      const treeItem = new vscode.TreeItem(
        item.label,
        item.collapsibleState as vscode.TreeItemCollapsibleState,
      );
      treeItem.id = item.id;
      treeItem.description = item.description;
      treeItem.tooltip = item.tooltip;
      treeItem.contextValue = item.contextValue;
      if (item.command) {
        treeItem.command = {
          command: item.command.command,
          title: item.command.title,
          arguments: item.command.arguments,
        };
      }
      return treeItem;
    },
  };
  const treeView = vscode.window.createTreeView("prereviewcal.navSync", {
    treeDataProvider,
    canSelectMany: true,
    showCollapseAll: true,
  });
  navSyncTreeView = treeView;
  treeView.description = navSyncViewProvider.getHeader();
  context.subscriptions.push(
    treeView.onDidChangeSelection((event) => navSyncViewProvider.handleSelectionChange(event.selection)),
  );

  const selectedKeysFromArg = (arg: unknown): { keys?: NavObjectKey[]; workspaceUri?: string } => {
    if (Array.isArray(arg)) {
      const keys: NavObjectKey[] = [];
      let workspaceUri: string | undefined;
      for (const entry of arg) {
        const context = selectedKeysFromArg(entry);
        workspaceUri ??= context.workspaceUri;
        if (context.keys) {
          keys.push(...context.keys);
        }
      }
      return keys.length > 0 ? { keys, workspaceUri } : {};
    }
    if (arg && typeof arg === "object") {
      const value = arg as {
        workspaceUri?: string;
        key?: NavObjectKey;
        keys?: NavObjectKey[];
        kind?: string;
        action?: { key?: NavObjectKey };
      };
      if (value.key) {
        return { keys: [value.key], workspaceUri: value.workspaceUri };
      }
      if (Array.isArray(value.keys)) {
        return { keys: value.keys, workspaceUri: value.workspaceUri };
      }
      if (value.kind === "action" && value.action?.key) {
        const clicked = value.action.key;
        const selected = navSyncViewProvider.getSelectionKeys();
        const inSelection = selected.some(
          (key) => key.type === clicked.type && key.id === clicked.id,
        );
        return {
          keys: inSelection && selected.length > 0 ? selected : [clicked],
          workspaceUri: value.workspaceUri,
        };
      }
    }
    return {};
  };
  const runNavSyncMode = async (mode: string, arg?: unknown): Promise<void> => {
    const context = arg ? selectedKeysFromArg(arg) : {};
    if (context.keys && context.keys.length > 0) {
      const workspaceUri = context.workspaceUri ?? currentNavSyncWorkspace;
      if (workspaceUri) {
        await syncController.runCommand(mode, {
          workspaceUri,
          preset: { workspaceUri, keys: context.keys },
        });
        return;
      }
    }
    await syncController.runCommand(mode);
  };

  context.subscriptions.push(
    statusController,
    dbContentProvider,
    statusItem,
    treeView,
    vscode.workspace.registerTextDocumentContentProvider(navDbScheme, dbContentProvider),
    vscode.commands.registerCommand("prereviewcal.restartServer", () =>
      started ? restartClient() : ensureStarted()),
    vscode.commands.registerCommand(navStatusMenuCommand, () => statusController.openMenu()),
    vscode.commands.registerCommand("prereviewcal.refreshNavStatus", () => {
      const active = vscode.window.activeTextEditor;
      const uri = isCalFileEditor(active) ? active.document.uri.toString() : undefined;
      return runServerCommand(navRefreshCommand, uri ? [uri] : []);
    }),
    vscode.commands.registerCommand("prereviewcal.compileInNav", () => {
      const active = vscode.window.activeTextEditor;
      if (!isCalFileEditor(active)) {
        return undefined;
      }
      return runServerCommand(navCompileCommand, [active.document.uri.toString()]);
    }),
    vscode.commands.registerCommand("prereviewcal.diffWithNav", () => {
      const active = vscode.window.activeTextEditor;
      if (!isCalFileEditor(active)) {
        return undefined;
      }
      return diffWithNav(active);
    }),
    vscode.commands.registerCommand("prereviewcal.exportFromNav", () => {
      const active = vscode.window.activeTextEditor;
      if (!isCalFileEditor(active)) {
        return undefined;
      }
      return exportFromNav(active);
    }),
    vscode.commands.registerCommand(navSyncCommands.importBranch, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Import, arg)),
    vscode.commands.registerCommand(navSyncCommands.restoreBase, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Restore, arg)),
    vscode.commands.registerCommand(navSyncCommands.exportModified, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Export, arg)),
    vscode.commands.registerCommand(navSyncCommands.clearModified, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.ClearModified, arg)),
    vscode.commands.registerCommand(navSyncCommands.compareBranch, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Compare, arg)),
    vscode.commands.registerCommand(navSyncCommands.switchBranch, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Switch, arg)),
    vscode.commands.registerCommand(navSyncCommands.exportChanged, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Changed, arg)),
    vscode.commands.registerCommand(navSyncCommands.exportById, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.ExportByID, arg)),
    vscode.commands.registerCommand(navSyncCommands.compileExisting, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Compile, arg)),
    vscode.commands.registerCommand(navSyncCommands.restoreBackup, (arg?: unknown) =>
      runNavSyncMode(NavSyncModes.Backup, arg)),
    vscode.commands.registerCommand(navSyncCommands.history, () => syncController.history()),
    vscode.commands.registerCommand(navSyncCommands.copyFilter, (arg?: unknown) => {
      const context = selectedKeysFromArg(arg);
      const keys = context.keys ?? navSyncViewProvider.getSelectionKeys();
      return syncController.copyFilter(
        keys.length > 0 ? keys : undefined,
        context.workspaceUri ?? currentNavSyncWorkspace,
      );
    }),
  );
  const hasWorkspaceProjectConfig = (): boolean =>
    (vscode.workspace.workspaceFolders ?? []).some(
      (folder) =>
        folder.uri.scheme === "file" &&
        fs.existsSync(path.join(folder.uri.fsPath, configName)),
    );
  context.subscriptions.push(
    vscode.commands.registerCommand(navSyncCommands.refresh, () => syncController.refreshAll()),
    vscode.commands.registerCommand(navSyncCommands.selectBase, (arg?: unknown) =>
      syncController.selectBase(typeof arg === "string" ? arg : undefined)),
    vscode.commands.registerCommand(navSyncCommands.menu, () => syncController.openMenu()),
    vscode.commands.registerCommand(navSyncCommands.diff, (arg?: unknown) => {
      const target = diffTargetFromArg(arg);
      const workspaceUri = target.workspaceUri ?? currentNavSyncWorkspace;
      if (!target.key || !workspaceUri) {
        return undefined;
      }
      return syncController.showDiff(workspaceUri, target.key, { action: target.action });
    }),
    vscode.workspace.onDidChangeWorkspaceFolders(() => {
      currentNavSyncWorkspace = selectNavSyncWorkspace(currentNavSyncWorkspace);
      navSyncViewProvider.setWorkspaceUri(currentNavSyncWorkspace);
      syncController.setWorkspaceUri(currentNavSyncWorkspace);
      navSyncViewProvider.refresh();
      if (started || hasWorkspaceProjectConfig()) {
        navSyncStatusItem?.show();
        void syncController.refreshStatus(undefined, true);
      }
    }),
    vscode.workspace.onDidCloseTextDocument((document) => {
      handleNavDbDocumentClosed(dbContentProvider, document);
    }),
    vscode.window.onDidChangeActiveTextEditor((editor) => {
      statusController.handleActiveEditorChange(editor);
    }),
    vscode.window.onDidChangeWindowState((state) => {
      statusController.handleWindowStateChange(state);
      if (state.focused && (treeView.visible || navSyncViewProvider.getStatus())) {
        navSyncViewProvider.refresh();
        void syncController.refreshStatus(undefined, true);
      }
    }),
    vscode.workspace.onDidOpenTextDocument(onOpen),
    vscode.workspace.onWillSaveTextDocument(
      createStartupSaveHandler(vscode, () => client?.isRunning() === true),
    ),
  );
  vscode.workspace.textDocuments.forEach(onOpen);
  if (hasWorkspaceProjectConfig()) {
    navSyncStatusItem?.show();
    void ensureStarted()
      .then(() => navSyncController?.refreshStatus(undefined, true))
      .catch(() => undefined);
  }
}

function registerServer(context: vscode.ExtensionContext): void {
  const configs = vscode.workspace.createFileSystemWatcher("**/" + configName);
  fileWatchers = [
    configs,
    vscode.workspace.createFileSystemWatcher("**/.prereviewcal/compile/*.json"),
  ];

  // Ordinary config edits are already forwarded by the language client.
  // Reconnect only when the source glob itself has to change.
  const refreshSources = async () => {
    const extensions = await sourceExtensions();
    if (extensions.join("/") !== watchedExtensions.join("/")) {
      await restartClient();
    }
  };
  context.subscriptions.push(
    ...fileWatchers,
    configs.onDidCreate(refreshSources),
    configs.onDidChange(refreshSources),
    configs.onDidDelete(refreshSources),
    vscode.workspace.onDidChangeWorkspaceFolders(refreshSources),
    new vscode.Disposable(() => sourceWatchers.forEach(watcher => watcher.dispose())),
    vscode.workspace.onDidChangeConfiguration((event) => {
      if (event.affectsConfiguration(configSection)) {
        void restartClient().then(() => {
          navSyncView?.refresh();
          void navSyncController?.refreshStatus(undefined, true);
        });
      }
    }),
  );
}

async function sourceExtensions(): Promise<string[]> {
  const roots = new Map<string, string | undefined>();
  for (const { uri } of vscode.workspace.workspaceFolders ?? []) {
    if (uri.scheme === "file") {
      roots.set(uri.fsPath, uri.fsPath);
    }
  }
  for (const doc of vscode.workspace.textDocuments) {
    if (doc.uri.scheme === "file" && doc.languageId === "cal") {
      roots.set(path.dirname(doc.uri.fsPath), vscode.workspace.getWorkspaceFolder(doc.uri)?.uri.fsPath);
    }
  }
  const settings = await Promise.all([...roots].map(([dir, folder]) => loadNaming(folder, dir)));
  return [...new Set(settings.map(naming => naming.extension))].sort();
}

export async function deactivate(): Promise<void> {
  deactivating = true;
  navStatus?.reset();
  navDbProvider?.clear();
  navSyncView?.dispose();
  navSyncView = undefined;
  navSyncController = undefined;
  navSyncTreeView = undefined;
  navSyncStatusItem?.dispose();
  navSyncStatusItem = undefined;
  onTypeCursor?.dispose();
  onTypeCursor = undefined;
  await clientQueue;
  const current = client;
  client = undefined;
  if (current?.isRunning()) {
    await current.stop();
  }
}

function restartClient(): Promise<void> {
  clientQueue = clientQueue.then(() => startClient());
  return clientQueue;
}

async function startClient(): Promise<void> {
  if (deactivating) {
    return;
  }

  const previous = client;
  client = undefined;
  navStatus?.reset();
  navDbProvider?.clear();
  onTypeCursor?.dispose();
  onTypeCursor = undefined;
  if (previous) {
    try {
      await previous.stop();
    } catch {
      // The previous client may have failed to start; a fresh client replaces it either way.
    }
  }

  try {
    const nextClient = await createClient();
    client = nextClient;
    nextClient.onNotification(
      navStatusNotificationMethod,
      (status: NavObjectStatusNotification) => navStatus?.handleStatus(status),
    );
    await nextClient.start();
    navStatus?.notifyCurrentFocus();
  } catch (error) {
    client = undefined;
    navStatus?.reset();
    void vscode.window.showErrorMessage(
      `PreReviewCAL: failed to start the language server: ${errorMessage(error)}`,
    );
  }
}

async function createClient(): Promise<LanguageClient> {
  const { LanguageClient } = await import("vscode-languageclient/node");
  const config = vscode.workspace.getConfiguration(configSection);
  const command = (config.get<string>("serverPath") ?? "").trim() || defaultServerCommand;
  const serverCommand = process.platform === "win32" ? await resolveWindowsServerCommand(command) : command;
  const logPath = config.get<string>("logPath") ?? "";
  // The extension's default must not mask changes to .prereviewcal.json.
  // An explicit false (or 0) is still an override.
  const showFormatDiagnostics = inspectExplicitSetting(config.inspect<boolean>("showFormatDiagnostics"));
  const formatGroupThreshold = inspectExplicitSetting(config.inspect<number>("formatGroupThreshold"));

  const prepared = prepareServerOptions({
    serverCommand,
    logPath,
    cwd: serverWorkingDirectory(),
    // Workspace settings are not trusted to create arbitrary directories.
    allowCreateDirectories: isLogPathFromUserSettings(config),
  });
  if (prepared.warning !== undefined) {
    void vscode.window.showWarningMessage(prepared.warning);
  }

  watchedExtensions = await sourceExtensions();
  sourceWatchers.forEach(watcher => watcher.dispose());
  sourceWatchers = watchedExtensions.map(extension => {
    const suffix = extension.replace(/[a-z]/g, c => "[" + c + c.toUpperCase() + "]");
    return vscode.workspace.createFileSystemWatcher("**/*" + suffix);
  });

  onTypeCursor?.dispose();
  onTypeCursor = createOnTypeCursorMiddleware(vscode);

  const clientOptions: LanguageClientOptions = {
    documentSelector: [
      { scheme: "file", language: "cal" },
      { scheme: "untitled", language: "cal" },
    ],
    initializationOptions: buildInitializationOptions({ showFormatDiagnostics, formatGroupThreshold }),
    synchronize: {
      fileEvents: [...fileWatchers, ...sourceWatchers],
    },
    middleware: onTypeCursor.middleware,
  };

  return new LanguageClient("prereviewcal", "PreReviewCAL", prepared.serverOptions, clientOptions);
}

function isLogPathFromUserSettings(config: vscode.WorkspaceConfiguration): boolean {
  const inspected = config.inspect<string>("logPath");
  return (
    inspected !== undefined &&
    inspected.workspaceValue === undefined &&
    inspected.workspaceFolderValue === undefined
  );
}

function serverWorkingDirectory(): string {
  const firstFolder = vscode.workspace.workspaceFolders?.[0];
  if (firstFolder?.uri.scheme === "file") {
    return firstFolder.uri.fsPath;
  }
  return process.cwd();
}

function diffTargetFromArg(arg: unknown): {
  workspaceUri?: string;
  key?: NavObjectKey;
  action?: string;
} {
  if (!arg || typeof arg !== "object" || Array.isArray(arg)) {
    return {};
  }
  const value = arg as {
    workspaceUri?: string;
    key?: NavObjectKey;
    action?: { key?: NavObjectKey; action?: string } | string;
  };
  if (value.key) {
    return {
      workspaceUri: value.workspaceUri,
      key: value.key,
      action: typeof value.action === "string" ? value.action : undefined,
    };
  }
  if (value.action && typeof value.action === "object" && value.action.key) {
    return {
      workspaceUri: value.workspaceUri,
      key: value.action.key,
      action: value.action.action,
    };
  }
  return {};
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
