import { readFile } from "node:fs/promises";
import * as path from "node:path";
import { parseFileNaming, type FileNaming } from "./fileNaming";

export const configName = ".prereviewcal.json";
const defaults = parseFileNaming(undefined);

// Follow the server's LoadConfigFile search order, including workspaces opened
// inside a NAV project. A broken config must not prevent opening an export.
export async function loadNaming(folder: string | undefined, directory: string): Promise<FileNaming> {
  const visited = new Set<string>();
  for (const start of [folder, directory]) {
    if (!start) {
      continue;
    }
    for (let dir = start; !visited.has(dir); dir = path.dirname(dir)) {
      visited.add(dir);
      try {
        const json = await readFile(path.join(dir, configName), "utf8");
        return parseFileNaming(JSON.parse(json.replace(/^\uFEFF/, ""))?.fileNaming);
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") {
          return defaults;
        }
      }
    }
  }
  return defaults;
}
