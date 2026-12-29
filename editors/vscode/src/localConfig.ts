import { lstat, writeFile } from "node:fs/promises";
import * as path from "node:path";
import { readProjectConfig } from "./projectNaming";

// esbuild embeds the repository template in the VSIX.
const template = require("../../../.ripside.local.example.json");
export const localConfigName = ".ripside.local.json";
export const legacyLocalConfigName = ".prereviewcal.local.json";

async function occupied(file: string): Promise<boolean> {
  try {
    // Even a broken symlink occupies the name.
    await lstat(file);
    return true;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return false;
    throw error;
  }
}

export async function localConfigState(workspace: string | undefined) {
  if (!workspace) return;
  const project = await readProjectConfig(workspace);
  if (!project) return;
  const target = path.join(project.dir, localConfigName);
  if (await occupied(target)) return { target, missing: false };
  // A new file would shadow the existing legacy one, so keep it as the local config.
  const legacy = path.join(project.dir, legacyLocalConfigName);
  if (await occupied(legacy)) return { target: legacy, missing: false };
  return { target, missing: true };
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
