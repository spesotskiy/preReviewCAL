import * as vscode from "vscode";
import {
  LanguageClient,
  type LanguageClientOptions,
  type ServerOptions,
  TransportKind,
} from "vscode-languageclient/node";

const configSection = "prereviewcal";
const defaultServerCommand = "prereviewcal";

let client: LanguageClient | undefined;
let clientQueue: Promise<void> = Promise.resolve();
let deactivating = false;
let fileWatchers: vscode.FileSystemWatcher[] = [];

export function activate(context: vscode.ExtensionContext): void {
  fileWatchers = [
    vscode.workspace.createFileSystemWatcher("**/.prereviewcal.json"),
    vscode.workspace.createFileSystemWatcher("**/*.txt"),
    vscode.workspace.createFileSystemWatcher("**/*.cal"),
    vscode.workspace.createFileSystemWatcher("**/.prereviewcal/compile/*.json"),
  ];

  context.subscriptions.push(
    ...fileWatchers,
    vscode.commands.registerCommand("prereviewcal.restartServer", () => restartClient()),
    vscode.workspace.onDidChangeConfiguration((event) => {
      if (event.affectsConfiguration(configSection)) {
        void restartClient();
      }
    }),
  );

  void restartClient();
}

export async function deactivate(): Promise<void> {
  deactivating = true;
  await clientQueue;
  const current = client;
  client = undefined;
  await current?.stop();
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
  if (previous) {
    try {
      await previous.stop();
    } catch {
      // The previous client may have failed to start; a fresh client replaces it either way.
    }
  }

  const next = createClient();
  client = next;
  try {
    await next.start();
  } catch (error) {
    void vscode.window.showErrorMessage(
      `PreReviewCAL: failed to start the language server: ${errorMessage(error)}`,
    );
  }
}

function createClient(): LanguageClient {
  const config = vscode.workspace.getConfiguration(configSection);
  const serverCommand = (config.get<string>("serverPath") ?? "").trim() || defaultServerCommand;
  const logPath = (config.get<string>("logPath") ?? "").trim();
  // The extension's default must not mask changes to .prereviewcal.json.
  // An explicit false is still an override.
  const format = config.inspect<boolean>("showFormatDiagnostics");
  const showFormatDiagnostics =
    format?.workspaceFolderValue ?? format?.workspaceValue ?? format?.globalValue;

  const args = ["lsp"];
  if (logPath !== "") {
    args.push("--log", logPath);
  }

  const serverOptions: ServerOptions = {
    command: serverCommand,
    args,
    transport: TransportKind.stdio,
  };

  const clientOptions: LanguageClientOptions = {
    documentSelector: [
      { scheme: "file", language: "cal" },
      { scheme: "untitled", language: "cal" },
    ],
    initializationOptions: showFormatDiagnostics === undefined ? {} : { showFormatDiagnostics },
    synchronize: {
      fileEvents: fileWatchers,
    },
  };

  return new LanguageClient("prereviewcal", "PreReviewCAL", serverOptions, clientOptions);
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
