import { lstat, writeFile } from "node:fs/promises";
import * as path from "node:path";
import { readProjectConfig } from "./projectNaming";

// esbuild embeds the repository template in the VSIX.
const template = require("../../../.prereviewcal.local.example.json");
export const localConfigName = ".prereviewcal.local.json";

export async function localConfigState(workspace: string | undefined) {
  if (!workspace) return;
  const project = await readProjectConfig(workspace);
  if (!project) return;
  const target = path.join(project.dir, localConfigName);
  try {
    // Even a broken symlink occupies the name.
    await lstat(target);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return { target, missing: true };
    throw error;
  }
  return { target, missing: false };
}

export async function createLocalConfig(workspace: string | undefined): Promise<string | undefined> {
  const state = await localConfigState(workspace);
  if (!state?.missing) return;
  const { target } = state;
  try {
    // Another editor may have created the file since the last check.
    await writeFile(target, JSON.stringify(template, null, 2) + "\n", { flag: "wx", mode: 0o600 });
    return target;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
  }
}
