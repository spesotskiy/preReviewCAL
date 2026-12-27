// Types mirror internal/navsync without importing Go or vscode at runtime.

export interface NavObjectKey {
  type: string;
  id: number;
}

export interface NavSyncRequest {
  mode: string;
  baseRef?: string;
  autoBase?: boolean;
  keys?: NavObjectKey[];
  allEligible?: boolean;
  modified?: boolean;
  restoreModified?: boolean;
  resolve?: NavObjectKey[];
  backupId?: string;
}

export interface NavSyncStatus {
  schemaVersion: number;
  workspace: string;
  server: string;
  database: string;
  branch: string;
  dbBranch: string;
  baseRef: string;
  baseTipSHA: string;
  headSHA: string;
  revision: number;
}

export interface NavSyncAction {
  key: NavObjectKey;
  name: string;
  path?: string;
  action: string;
  code: string;
  message: string;
  selected: boolean;
  resolvable?: boolean;
  compiled: boolean;
  dbModified: boolean;
  lockedBy?: string;
  modified?: boolean;
  compile: boolean;
  schemaSync?: string;
  rowVersion?: string;
  fileHash?: string;
  indexDiff?: boolean;
  outsideBranch?: boolean;
  dbHash?: string;
  sourceHash?: string;
}

export interface NavSyncPlan extends NavSyncStatus {
  baseFullRef?: string;
  planId: string;
  expires: string;
  request: NavSyncRequest;
  actions: NavSyncAction[];
  canApply: boolean;
}

export interface NavSyncDiff {
  key: NavObjectKey;
  path: string;
  file: string;
  db: string;
  base: string;
}

export interface NavSyncDiagnostic {
  message: string;
  severity?: string;
  line?: number;
  start?: number;
  end?: number;
  procedure?: string;
  trigger?: string;
  raw?: string;
}

export interface NavSyncStep {
  key: NavObjectKey;
  path?: string;
  action: string;
  import?: string;
  compile?: string;
  schemaSync?: string;
  export?: string;
  verify?: string;
  code?: string;
  message?: string;
  diagnostics?: NavSyncDiagnostic[];
  backedUp?: boolean;
}

export interface NavSyncResult {
  schemaVersion: number;
  operationId: string;
  planId: string;
  started: string;
  finished?: string;
  status: string;
  owner: string;
  branch: string;
  mode: string;
  succeeded: number;
  failed: number;
  steps: NavSyncStep[];
}

export interface NavSyncRequestParams {
  workspaceUri: string;
  request?: NavSyncRequest;
  key?: NavObjectKey;
  planId?: string;
  baseRef?: string;
  autoBase?: boolean;
  limit?: number;
  dirtyUris?: string[];
}

export const NavSyncModes = {
  Import: "importBranch",
  Restore: "restoreBase",
  Export: "exportModified",
  ClearModified: "clearModified",
  Compare: "compareBranch",
  Switch: "switchBranch",
  Changed: "exportChanged",
  ExportByID: "exportById",
  Compile: "compileExisting",
  Backup: "restoreBackup",
  History: "history",
} as const;

export const navSyncMethods = {
  status: "prereviewcal/navSync/status",
  list: "prereviewcal/navSync/list",
  diff: "prereviewcal/navSync/diff",
  plan: "prereviewcal/navSync/plan",
  apply: "prereviewcal/navSync/apply",
  operation: "prereviewcal/navSync/operation",
  history: "prereviewcal/navSync/history",
  baseRefs: "prereviewcal/navSync/baseRefs",
} as const;

export const navSyncCommands = {
  importBranch: "prereviewcal.navSync.importBranch",
  restoreBase: "prereviewcal.navSync.restoreBase",
  exportModified: "prereviewcal.navSync.exportModified",
  clearModified: "prereviewcal.navSync.clearModified",
  compareBranch: "prereviewcal.navSync.compareBranch",
  switchBranch: "prereviewcal.navSync.switchBranch",
  exportChanged: "prereviewcal.navSync.exportChanged",
  exportById: "prereviewcal.navSync.exportById",
  compileExisting: "prereviewcal.navSync.compileExisting",
  restoreBackup: "prereviewcal.navSync.restoreBackup",
  history: "prereviewcal.navSync.history",
  copyFilter: "prereviewcal.navSync.copyFilter",
  refresh: "prereviewcal.navSync.refresh",
  diff: "prereviewcal.navSync.diff",
  selectBase: "prereviewcal.navSync.selectBase",
  menu: "prereviewcal.navSync.menu",
} as const;
