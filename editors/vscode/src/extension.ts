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
let onTypeCursor: OnTypeCursorMiddleware | undefined;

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
  });
  navStatus = statusController;
  context.subscriptions.push(
    statusController,
    dbContentProvider,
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
  vscode.workspace.textDocuments.forEach(onOpen);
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

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
