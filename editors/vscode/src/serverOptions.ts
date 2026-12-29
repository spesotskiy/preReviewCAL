import * as fs from "node:fs";
import * as path from "node:path";
import type { Executable } from "vscode-languageclient/node";

export const defaultServerCommand = "rs";

// An empty ripside.serverPath falls back to rs, which Windows resolves through PATH.
export function serverCommandFromSettings(serverPath: string | undefined): string {
  return (serverPath ?? "").trim() || defaultServerCommand;
}

interface ServerSettings {
  serverCommand: string;
  logPath: string;
  cwd: string;
  allowCreateDirectories?: boolean;
}

export function prepareServerOptions(settings: ServerSettings): {
  serverOptions: Executable;
  warning?: string;
} {
  // Explicit TransportKind.stdio adds --stdio, which rs 0.2.0 rejects.
  // Executable already uses stdio when transport is omitted.
  const args = ["lsp"];
  const serverOptions = { command: settings.serverCommand, args };
  const logPath = settings.logPath.trim();
  if (!logPath) {
    return { serverOptions };
  }

  try {
    const target = path.resolve(settings.cwd, logPath);
    const existing = fs.statSync(target, { throwIfNoEntry: false });
    if (existing) {
      if (!existing.isFile()) {
        throw new Error("expected a regular file");
      }
      fs.accessSync(target, fs.constants.W_OK);
    } else {
      const parent = path.dirname(target);
      if (settings.allowCreateDirectories) {
        fs.mkdirSync(parent, { recursive: true });
      }
      if (!fs.statSync(parent).isDirectory()) {
        throw new Error("parent path is not a directory");
      }
      fs.accessSync(parent, fs.constants.W_OK);
    }
    args.push("--log", logPath);
    return { serverOptions };
  } catch (error) {
    const reason = error instanceof Error ? error.message : String(error);
    return {
      serverOptions,
      warning: `ripSide: cannot use log path "${logPath}" (${reason}). Starting the language server without --log.`,
    };
  }
}
