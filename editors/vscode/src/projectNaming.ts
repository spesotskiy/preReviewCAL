import { readFile } from "node:fs/promises";
import * as path from "node:path";
import { parseFileNaming, type FileNaming } from "./fileNaming";

export const configName = ".prereviewcal.json";
const defaults = parseFileNaming(undefined);

// A workspace can be opened inside a NAV project. Keep the path even when
// the project JSON is malformed so the local file stays beside that project.
export async function readProjectConfig(...starts: (string | undefined)[]) {
  const visited = new Set<string>();
  for (const start of starts) {
    if (!start) {
      continue;
    }
    for (let dir = start; !visited.has(dir); dir = path.dirname(dir)) {
      visited.add(dir);
      try {
        const json = await readFile(path.join(dir, configName), "utf8");
        return { dir, json };
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") {
          throw error;
        }
      }
    }
  }
}

export async function loadNaming(folder: string | undefined, directory: string): Promise<FileNaming> {
  try {
    const config = await readProjectConfig(folder, directory);
    if (config) return parseFileNaming(JSON.parse(config.json.replace(/^\uFEFF/, ""))?.fileNaming);
  } catch {
    // A broken config must not prevent opening an export.
  }
  return defaults;
}
