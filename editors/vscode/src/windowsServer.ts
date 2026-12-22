import { execFile } from "node:child_process";
import { stat } from "node:fs/promises";
import { win32 as path } from "node:path";
import { promisify } from "node:util";

// A running VS Code can predate the installation of prereviewcal. Read the
// persisted PATH only on a miss, without changing the extension host's env.
async function savedWindowsPath(): Promise<string> {
  const systemRoot = process.env.SystemRoot;
  if (!systemRoot) return "";
  const exe = path.join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe");
  const script = [
    "[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)",
    "[Environment]::GetEnvironmentVariable('Path', 'Machine') + ';' + [Environment]::GetEnvironmentVariable('Path', 'User')",
  ].join("; ");
  const { stdout } = await promisify(execFile)(
    exe, ["-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script],
    { windowsHide: true, timeout: 5000, cwd: path.dirname(exe) },
  );
  return stdout.trim();
}

async function isFile(filename: string): Promise<boolean> {
  try {
    return (await stat(filename)).isFile();
  } catch {
    return false;
  }
}

export async function resolveWindowsServerCommand(
  command: string,
  processPath = process.env.PATH ?? process.env.Path ?? "",
  readSavedPath = savedWindowsPath,
  exists = isFile,
): Promise<string> {
  // An explicit executable path or custom command takes precedence.
  if (!/^prereviewcal(?:\.exe)?$/i.test(command)) return command;

  const seen = new Set<string>();
  async function find(searchPath: string): Promise<string | undefined> {
    for (const entry of searchPath.split(";")) {
      const dir = entry.trim().replace(/^"(.*)"$/, "$1");
      // Never resolve an empty, relative or drive-relative entry against the workspace.
      if (!path.isAbsolute(dir) || path.parse(dir).root.length === 1) continue;
      const candidate = path.join(dir, "prereviewcal.exe");
      const key = candidate.toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      if (await exists(candidate)) return candidate;
    }
  }

  const current = await find(processPath);
  if (current) return current;
  const saved = await readSavedPath().catch(() => "");
  const fallback = await find(saved);
  if (fallback) return fallback;
  throw new Error(
    "Cannot find prereviewcal.exe on PATH. Set prereviewcal.serverPath in User Settings " +
    "to the full path of prereviewcal.exe or fully restart VS Code after updating PATH.",
  );
}
