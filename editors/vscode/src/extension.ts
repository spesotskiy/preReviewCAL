import * as path from "node:path";
import * as vscode from "vscode";
import type { LanguageClient, LanguageClientOptions } from "vscode-languageclient/node";
import { createDocumentHandler } from "./documents";
import {
  createNavDbContentProvider,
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
import { buildInitializationOptions, inspectExplicitSetting } from "./initOptions";
import {
  collectNavSyncKeys,
  createNavSyncController,
  navSyncUpdatedNotificationMethod,
  shouldRefreshNavSyncForUpdate,
  type NavSyncQuickPickItem,
  type NavSyncQuickPickOptions,
  type NavSyncUi,
  type NavSyncUpdatedNotification,
} from "./navSync";
import { createGitLabMrController } from "./gitlabMr";
import { createTestScenariosController } from "./testScenariosPanel";
import {
  baseSelectionToParams,
  createWorkspaceStateBaseStore,
} from "./navSyncBase";
import {
  createNavSyncViewProvider,
  type NavSyncTreeNode,
  type NavSyncViewProvider,
} from "./navSyncView";
import {
  createNavSyncWorkspaceSelector,
  forwardLocalConfigFileEvent,
  localConfigFileChangeTypes,
  type LocalConfigFileChangeType,
} from "./navSyncWorkspace";
import {
  createOnTypeCursorMiddleware,
  type OnTypeCursorMiddleware,
} from "./onTypeCursor";
import { createStartupSaveHandler } from "./startupSave";
import { configName, legacyConfigName, loadNaming } from "./projectNaming";
import {
  createLocalConfig,
  legacyLocalConfigName,
  localConfigName,
  localConfigState,
} from "./localConfig";
import { prepareServerOptions, serverCommandFromSettings } from "./serverOptions";
import { resolveWindowsServerCommand } from "./windowsServer";

const configSection = "ripside";

let client: LanguageClient | undefined;
let clientQueue: Promise<void> = Promise.resolve();
let deactivating = false;
let fileWatchers: vscode.FileSystemWatcher[] = [];
let sourceWatchers: vscode.FileSystemWatcher[] = [];
let watchedExtensions: string[] = [];
let navStatus: NavStatusController | undefined;
let navDbProvider: NavDbContentProvider<vscode.Uri> | undefined;
let onTypeCursor: OnTypeCursorMiddleware | undefined;
let navSyncView: NavSyncViewProvider | undefined;
let currentNavSyncWorkspaceUri: (() => string | undefined) | undefined;

export function activate(context: vscode.ExtensionContext): void {
  let started = false;
  const ensureStarted = () => {
    if (!started) {
      started = true;
      registerServer(context);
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
            title: "ripSide: Exporting from NAV DB...",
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
            title: "ripSide: Exporting from NAV DB...",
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
  });
  navStatus = statusController;
  context.subscriptions.push(
    statusController,
    dbContentProvider,
    vscode.workspace.registerTextDocumentContentProvider(navDbScheme, dbContentProvider),
    vscode.commands.registerCommand("ripside.restartServer", () =>
      started ? restartClient() : ensureStarted()),
    vscode.commands.registerCommand(navStatusMenuCommand, () => statusController.openMenu()),
    vscode.commands.registerCommand("ripside.refreshNavStatus", () => {
      const active = vscode.window.activeTextEditor;
      const uri = isCalFileEditor(active) ? active.document.uri.toString() : undefined;
      return runServerCommand(navRefreshCommand, uri ? [uri] : []);
    }),
    vscode.commands.registerCommand("ripside.compileInNav", () => {
      const active = vscode.window.activeTextEditor;
      if (!isCalFileEditor(active)) {
        return undefined;
      }
      return runServerCommand(navCompileCommand, [active.document.uri.toString()]);
    }),
    vscode.commands.registerCommand("ripside.diffWithNav", () => {
      const active = vscode.window.activeTextEditor;
      if (!isCalFileEditor(active)) {
        return undefined;
      }
      return diffWithNav(active);
    }),
    vscode.commands.registerCommand("ripside.exportFromNav", () => {
      const active = vscode.window.activeTextEditor;
      if (!isCalFileEditor(active)) {
        return undefined;
      }
      return exportFromNav(active);
    }),
    vscode.window.onDidChangeActiveTextEditor((editor) => {
      statusController.handleActiveEditorChange(editor);
    }),
    vscode.window.onDidChangeWindowState((state) => {
      statusController.handleWindowStateChange(state);
    }),
    vscode.workspace.onDidOpenTextDocument(onOpen),
    vscode.workspace.onWillSaveTextDocument(
      createStartupSaveHandler(vscode, () => client?.isRunning() === true),
    ),
  );
  const navFolders = () => (vscode.workspace.workspaceFolders ?? [])
    .filter(folder => folder.uri.scheme === "file")
    .map(folder => ({ name: folder.name, uri: folder.uri.toString(), path: folder.uri.fsPath }));
  const navWorkspace = createNavSyncWorkspaceSelector({
    state: context.workspaceState,
    getFolders: navFolders,
    pick: items => vscode.window.showQuickPick(items, {
      title: "NAV Sync · Select Workspace Folder",
      placeHolder: "Select the workspace folder for NAV Sync check and synchronization",
      matchOnDescription: true, matchOnDetail: true,
    }),
    onChange: () => {
      updateNavTitle();
      navSyncViewProvider.refresh();
    },
    onError: (error: unknown) => {
      void vscode.window.showErrorMessage(`ripSide: Failed to save NAV Sync workspace folder: ${errorMessage(error)}`);
    },
  });
  const getWorkspaceUri = () => navWorkspace.current()?.uri;
  currentNavSyncWorkspaceUri = getWorkspaceUri;
  const sendNavSyncRequest = async <T>(method: string, params: unknown): Promise<T> => {
    const generation = navWorkspace.generation();
    await ensureStarted();
    if (generation !== navWorkspace.generation()) {
      throw new Error("NAV Sync workspace folder changed. Retry the command.");
    }
    const active = client;
    if (!active?.isRunning()) {
      throw new Error("ripSide language server is not running.");
    }
    return active.sendRequest<T>(method, params);
  };
  const baseStore = createWorkspaceStateBaseStore(context.workspaceState);
  const navSyncViewProvider = createNavSyncViewProvider({
    sendRequest: sendNavSyncRequest,
    getWorkspaceUri,
    getWorkspaceInfo: () => {
      const folder = navWorkspace.current();
      if (!folder) return undefined;
      return { name: folder.name, path: folder.path, multiRoot: navFolders().length > 1 };
    },
    getBaseParams: (workspaceUri) => baseSelectionToParams(baseStore.get(workspaceUri)),
  });
  navSyncView = navSyncViewProvider;
  const navSyncUi: NavSyncUi = {
    showQuickPick: <T extends NavSyncQuickPickItem>(
      items: readonly T[],
      options: NavSyncQuickPickOptions,
    ) =>
      vscode.window.showQuickPick(
        items as (T & vscode.QuickPickItem)[],
        options as vscode.QuickPickOptions,
      ) as unknown as Thenable<T | T[] | undefined>,
    showInputBox: (options) => vscode.window.showInputBox(options),
    showInformationMessage: (message, ...items) =>
      vscode.window.showInformationMessage(message, ...items),
    showWarningMessage: (message, options, ...items) =>
      options?.modal
        ? vscode.window.showWarningMessage(message, { modal: true }, ...items)
        : vscode.window.showWarningMessage(message, ...items),
    showErrorMessage: (message) => vscode.window.showErrorMessage(message),
    withProgress: <T>(title: string, task: () => Promise<T>) =>
      vscode.window.withProgress(
        { location: vscode.ProgressLocation.Notification, title, cancellable: false },
        () => task(),
      ),
    writeClipboard: (text) => Promise.resolve(vscode.env.clipboard.writeText(text)),
    executeCommand: (command, ...args) =>
      Promise.resolve(vscode.commands.executeCommand(command, ...args)),
    createFileUri: (workspaceUri, relativePath) =>
      vscode.Uri.joinPath(
        vscode.Uri.parse(workspaceUri),
        ...relativePath.split("/").filter(Boolean),
      ),
    setContent: (uri, text) => dbContentProvider.setContent(uri as vscode.Uri, text),
    uriBuilder: (components) => vscode.Uri.from(components),
  };
  const navSyncController = createNavSyncController({
    sendRequest: sendNavSyncRequest,
    getWorkspaceUri,
    getWorkspaceGeneration: () => navWorkspace.generation(),
    baseStore,
    ui: navSyncUi,
    onDidChange: () => navSyncViewProvider.refresh(),
  });
  const gitlabMrController = createGitLabMrController({
    sendRequest: sendNavSyncRequest,
    getWorkspaceUri,
    baseStore,
    ui: {
      showInputBox: (options) => vscode.window.showInputBox(options),
      showQuickPick: (items, options) =>
        vscode.window.showQuickPick(items, options),
      openMarkdownPreview: async (content) => {
        const doc = await vscode.workspace.openTextDocument({
          language: "markdown",
          content,
        });
        await vscode.window.showTextDocument(doc, { preview: false });
        return { getText: () => doc.getText() };
      },
      showInformationMessage: (message, ...items) =>
        vscode.window.showInformationMessage(message, ...items),
      showWarningMessage: (message, ...items) =>
        vscode.window.showWarningMessage(message, ...items),
      showErrorMessage: (message) => vscode.window.showErrorMessage(message),
      withProgress: (title, task) =>
        vscode.window.withProgress(
          { location: vscode.ProgressLocation.Notification, title, cancellable: false },
          () => task(),
        ),
      openExternal: (url) => vscode.env.openExternal(vscode.Uri.parse(url)),
      writeClipboard: (text) => vscode.env.clipboard.writeText(text),
    },
  });
  const testScenariosController = createTestScenariosController({
    sendRequest: sendNavSyncRequest,
    getWorkspaceUri,
    baseStore,
  });
  const navSyncTreeDataProvider: vscode.TreeDataProvider<NavSyncTreeNode> = {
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
        treeItem.command = item.command as vscode.Command;
      }
      if (item.icon) {
        treeItem.iconPath = new vscode.ThemeIcon(item.icon);
      }
      return treeItem;
    },
  };
  const navSyncTreeView = vscode.window.createTreeView("ripside.navSync", {
    treeDataProvider: navSyncTreeDataProvider,
    showCollapseAll: true,
  });
  function updateNavTitle(): void {
    const folder = navWorkspace.current();
    navSyncTreeView.title = folder ? `NAV Sync · ${folder.name}` : "NAV Sync";
    navSyncTreeView.description = folder && navFolders().some(f => f.name === folder.name && f.uri !== folder.uri)
      ? folder.path : undefined;
  }
  updateNavTitle();
  const navWorkspacePath = () => navWorkspace.current()?.path;
  // VS Code can still deliver a click on an old row while refreshing the tree.
  const forCurrentFolder = (action: (arg?: unknown) => Promise<unknown>) => (arg?: unknown) => {
    if (arg && typeof arg === "object" && "workspaceUri" in arg && arg.workspaceUri !== getWorkspaceUri()) {
      return;
    }
    return action(arg);
  };
  let localWatcher: vscode.FileSystemWatcher | undefined;
  let watchedLocalFile: string | undefined;
  let configCheck = 0;
  const updateCreateButton = async () => {
    const check = ++configCheck;
    const state = await localConfigState(navWorkspacePath()).catch(() => undefined);
    if (check !== configCheck || deactivating) return;
    // The project can be above the open workspace, outside its glob watchers.
    if (watchedLocalFile !== state?.target) {
      localWatcher?.dispose();
      localWatcher = undefined;
      watchedLocalFile = state?.target;
      if (watchedLocalFile) {
        localWatcher = vscode.workspace.createFileSystemWatcher(
          new vscode.RelativePattern(path.dirname(watchedLocalFile), path.basename(watchedLocalFile)),
        );
        const onEvent = (type: LocalConfigFileChangeType) => (uri: vscode.Uri) => {
          forwardLocalConfigFileEvent({
            uri: uri.toString(),
            filePath: uri.fsPath,
            folderPaths: navFolders().map(folder => folder.path),
            type,
            isRunning: () => client?.isRunning() === true,
            sendNotification: (method, params) => {
              void client?.sendNotification(method, params);
            },
            refresh: () => navSyncViewProvider.refresh(),
          });
        };
        localWatcher.onDidCreate(onEvent(localConfigFileChangeTypes.created));
        localWatcher.onDidChange(onEvent(localConfigFileChangeTypes.changed));
        localWatcher.onDidDelete(onEvent(localConfigFileChangeTypes.deleted));
      }
    }
    await vscode.commands.executeCommand("setContext", "ripside.navSync.localConfigMissing", !!state?.missing);
  };
  void updateCreateButton();
  context.subscriptions.push(
    navSyncTreeView,
    new vscode.Disposable(() => localWatcher?.dispose()),
    navSyncViewProvider.onDidChangeTreeData(updateCreateButton),
    navSyncTreeView.onDidChangeVisibility(({ visible }) => {
      if (visible) void updateCreateButton();
    }),
    vscode.commands.registerCommand("ripside.navSync.createLocalConfig", async () => {
      try {
        const target = await createLocalConfig(navWorkspacePath());
        navSyncViewProvider.refresh();
        if (target) await vscode.window.showTextDocument(vscode.Uri.file(target), { preview: false });
      } catch (error) {
        void vscode.window.showErrorMessage(`ripSide: ${localConfigName}: ${errorMessage(error)}`);
      }
    }),
    new vscode.Disposable(() => navSyncViewProvider.dispose()),
    vscode.commands.registerCommand("ripside.navSync.selectWorkspace", async () => {
      if (!navWorkspace.current()) {
        void vscode.window.showInformationMessage("ripSide: Open a local workspace folder to use NAV Sync.");
        return;
      }
      await navWorkspace.select();
    }),
    vscode.commands.registerCommand("ripside.navSync.importBranch", forCurrentFolder(navSyncController.importBranch)),
    vscode.commands.registerCommand("ripside.navSync.restoreBase", forCurrentFolder(navSyncController.restoreBase)),
    vscode.commands.registerCommand("ripside.navSync.exportModified", forCurrentFolder(navSyncController.exportModified)),
    vscode.commands.registerCommand("ripside.navSync.exportById", () =>
      navSyncController.exportById()),
    vscode.commands.registerCommand("ripside.navSync.compileExisting", forCurrentFolder(navSyncController.compileExisting)),
    vscode.commands.registerCommand("ripside.navSync.selectBase", () =>
      navSyncController.selectBase()),
    vscode.commands.registerCommand("ripside.navSync.checkChanges", () =>
      navSyncController.checkChanges()),
    vscode.commands.registerCommand("ripside.gitlab.createMr", () =>
      gitlabMrController.createMergeRequest()),
    vscode.commands.registerCommand("ripside.testScenarios.open", () =>
      testScenariosController.openPanel()),
    vscode.commands.registerCommand("ripside.testScenarios.quickPick", () =>
      testScenariosController.quickPick()),
    new vscode.Disposable(() => testScenariosController.dispose()),
    vscode.commands.registerCommand("ripside.navSync.refresh", () =>
      navSyncController.refresh()),
    vscode.commands.registerCommand("ripside.navSync.diff", forCurrentFolder(navSyncController.showDiff)),
    vscode.commands.registerCommand("ripside.navSync.copyFilter", forCurrentFolder(arg =>
      navSyncController.copyFilter(collectNavSyncKeys(arg)))),
    vscode.workspace.onDidChangeWorkspaceFolders(() => {
      navWorkspace.sync();
      updateNavTitle();
      // sync() does not fire onChange when the current folder stays the same, but the folder count may change.
      navSyncViewProvider.refresh();
    }),
    vscode.workspace.onDidChangeConfiguration((event) => {
      if (event.affectsConfiguration(configSection)) {
        navSyncViewProvider.refresh();
      }
    }),
  );
  vscode.workspace.textDocuments.forEach(onOpen);
}

function registerServer(context: vscode.ExtensionContext): void {
  const configs = [configName, legacyConfigName].map(name => vscode.workspace.createFileSystemWatcher("**/" + name));
  const refreshNavSync = () => navSyncView?.refresh();
  fileWatchers = [
    ...configs,
    ...[localConfigName, legacyLocalConfigName].map(name => vscode.workspace.createFileSystemWatcher("**/" + name)),
    vscode.workspace.createFileSystemWatcher("**/.ripside/compile/*.json"),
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
    ...configs.flatMap(watcher => [
      watcher.onDidCreate(refreshNavSync),
      watcher.onDidDelete(refreshNavSync),
      watcher.onDidCreate(refreshSources),
      watcher.onDidChange(refreshSources),
      watcher.onDidDelete(refreshSources),
    ]),
    vscode.workspace.onDidChangeWorkspaceFolders(refreshSources),
    new vscode.Disposable(() => sourceWatchers.forEach(watcher => watcher.dispose())),
    vscode.workspace.onDidChangeConfiguration((event) => {
      if (event.affectsConfiguration(configSection)) {
        void restartClient();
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
    nextClient.onNotification(
      navSyncUpdatedNotificationMethod,
      (payload: NavSyncUpdatedNotification | undefined) => {
        if (shouldRefreshNavSyncForUpdate(currentNavSyncWorkspaceUri?.(), payload?.workspaceUri)) {
          navSyncView?.refresh();
        }
      },
    );
    await nextClient.start();
    navStatus?.notifyCurrentFocus();
    navSyncView?.refresh();
  } catch (error) {
    client = undefined;
    navStatus?.reset();
    navSyncView?.refresh();
    void vscode.window.showErrorMessage(
      `ripSide: failed to start the language server: ${errorMessage(error)}`,
    );
  }
}

async function createClient(): Promise<LanguageClient> {
  const { LanguageClient } = await import("vscode-languageclient/node");
  const config = vscode.workspace.getConfiguration(configSection);
  const command = serverCommandFromSettings(config.get<string>("serverPath"));
  const serverCommand = process.platform === "win32" ? await resolveWindowsServerCommand(command) : command;
  const logPath = config.get<string>("logPath") ?? "";
  // The extension's default must not mask changes to .ripside.json.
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

  return new LanguageClient("ripside", "ripSide", prepared.serverOptions, clientOptions);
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

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
