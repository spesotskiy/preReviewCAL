// Stateless GitLab Merge Request workflow for VS Code. Kept free of vscode
// runtime imports so all paths can be verified directly in Node tests.
import { baseSelectionToParams, type NavSyncBaseOverride, type NavSyncBaseStore } from "./navSyncBase";

export const gitlabMrMethods = {
  preview: "prereviewcal/gitlabMrPreview",
  create: "prereviewcal/gitlabMrCreate",
} as const;

export interface GitLabMrPreviewResult {
  sourceBranch: string;
  targetBranch: string;
  baseRef: string;
  title: string;
  description: string;
  issueKey?: string;
  titleFromJira: boolean;
  objectCount: number;
  otherFileCount: number;
  publicChangeCount: number;
  gitlabUrl?: string;
  projectId?: string;
  warnings?: string[];
}

export interface GitLabMrCreateResult {
  iid: number;
  title: string;
  webUrl: string;
  updated: boolean;
}

export interface GitLabMrQuickPickItem {
  label: string;
  description?: string;
  detail?: string;
  action: "create" | "draft" | "preview" | "update";
}

export interface GitLabMrPreviewEditor {
  getText(): string;
}

export interface GitLabMrUi {
  showInputBox(options: {
    title?: string;
    prompt?: string;
    placeHolder?: string;
    value?: string;
    validateInput?: (value: string) => string | undefined;
  }): Promise<string | undefined> | Thenable<string | undefined>;
  showQuickPick<T extends GitLabMrQuickPickItem>(
    items: readonly T[],
    options: { title?: string; placeHolder?: string; matchOnDescription?: boolean; matchOnDetail?: boolean },
  ): Promise<T | undefined> | Thenable<T | undefined>;
  openMarkdownPreview(content: string): Promise<GitLabMrPreviewEditor> | Thenable<GitLabMrPreviewEditor>;
  showInformationMessage(message: string, ...items: string[]): Promise<string | undefined> | Thenable<string | undefined>;
  showWarningMessage(message: string, ...items: string[]): Promise<string | undefined> | Thenable<string | undefined>;
  showErrorMessage(message: string): Promise<string | undefined> | Thenable<string | undefined>;
  withProgress<T>(title: string, task: () => Promise<T>): Promise<T> | Thenable<T>;
  openExternal(url: string): Promise<unknown> | Thenable<unknown>;
  writeClipboard(text: string): Promise<void> | Thenable<void>;
}

export interface GitLabMrControllerDeps {
  sendRequest<T>(method: string, params: unknown): Promise<T>;
  getWorkspaceUri(): string | undefined;
  baseStore: NavSyncBaseStore;
  ui: GitLabMrUi;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

export function createGitLabMrController(deps: GitLabMrControllerDeps) {
  async function publish(
    workspaceUri: string,
    baseParams: NavSyncBaseOverride,
    preview: GitLabMrPreviewResult,
    title: string,
    description: string,
    opts: { draft?: boolean; updateExisting?: boolean },
  ): Promise<GitLabMrCreateResult | undefined> {
    try {
      const result = await deps.ui.withProgress(
        opts.updateExisting
          ? "PreReviewCAL: Updating GitLab Merge Request…"
          : "PreReviewCAL: Creating GitLab Merge Request…",
        () => deps.sendRequest<GitLabMrCreateResult>(gitlabMrMethods.create, {
          workspaceUri,
          ...baseParams,
          targetBranch: preview.targetBranch,
          title,
          description,
          draft: !!opts.draft,
          updateExisting: !!opts.updateExisting,
        }),
      );
      const verb = result.updated ? "Updated" : "Created";
      const buttons = result.webUrl ? ["Open in GitLab", "Copy URL"] : [];
      const chosen = await deps.ui.showInformationMessage(
        `PreReviewCAL: ${verb} MR !${result.iid}: ${result.title}`,
        ...buttons,
      );
      if (chosen === "Open in GitLab" && result.webUrl) {
        await deps.ui.openExternal(result.webUrl);
      } else if (chosen === "Copy URL" && result.webUrl) {
        await deps.ui.writeClipboard(result.webUrl);
      }
      return result;
    } catch (error) {
      await deps.ui.showErrorMessage(`PreReviewCAL: GitLab MR failed: ${errorMessage(error)}`);
      return undefined;
    }
  }

  return {
    async createMergeRequest(): Promise<GitLabMrCreateResult | undefined> {
      const workspaceUri = deps.getWorkspaceUri();
      if (!workspaceUri) {
        await deps.ui.showInformationMessage("PreReviewCAL: Open a local workspace folder to create a GitLab Merge Request.");
        return undefined;
      }
      const baseParams = baseSelectionToParams(deps.baseStore.get(workspaceUri));

      let preview: GitLabMrPreviewResult;
      try {
        preview = await deps.ui.withProgress(
          "PreReviewCAL: Preparing GitLab Merge Request summary…",
          () => deps.sendRequest<GitLabMrPreviewResult>(gitlabMrMethods.preview, {
            workspaceUri,
            ...baseParams,
          }),
        );
      } catch (error) {
        await deps.ui.showErrorMessage(`PreReviewCAL: Failed to prepare MR: ${errorMessage(error)}`);
        return undefined;
      }

      if (preview.warnings && preview.warnings.length > 0) {
        void deps.ui.showWarningMessage(`PreReviewCAL: ${preview.warnings.join(" · ")}`);
      }

      const title = await deps.ui.showInputBox({
        title: `Create GitLab MR (${preview.sourceBranch} → ${preview.targetBranch})`,
        prompt: preview.titleFromJira
          ? `MR title resolved from Jira (${preview.issueKey ?? ""}). Edit if needed.`
          : "MR title (fallback from branch name). Edit if needed.",
        value: preview.title,
        validateInput: (val) => val.trim() ? undefined : "MR title must not be empty.",
      });
      if (!title || !title.trim()) {
        return undefined;
      }
      const cleanTitle = title.trim();

      const summaryInfo = `${preview.objectCount} C/AL object(s)` +
        (preview.publicChangeCount > 0 ? `, ${preview.publicChangeCount} public interface change(s)` : "") +
        (preview.otherFileCount > 0 ? `, ${preview.otherFileCount} other file(s)` : "");

      const picked = await deps.ui.showQuickPick<GitLabMrQuickPickItem>([
        {
          label: "Create Merge Request",
          description: `${preview.sourceBranch} → ${preview.targetBranch}`,
          detail: summaryInfo,
          action: "create",
        },
        {
          label: "Create Draft Merge Request",
          description: "Prefix title with Draft:",
          detail: summaryInfo,
          action: "draft",
        },
        {
          label: "Preview & Edit Description…",
          description: "Open generated Markdown before creating MR",
          detail: summaryInfo,
          action: "preview",
        },
        {
          label: "Update Existing Open MR",
          description: `${preview.sourceBranch} → ${preview.targetBranch}`,
          detail: "Updates title and description of an open MR if present, or creates a new one",
          action: "update",
        },
      ], {
        title: "GitLab Merge Request Action",
        placeHolder: `Choose how to create MR for ${preview.sourceBranch} → ${preview.targetBranch}`,
        matchOnDescription: true,
        matchOnDetail: true,
      });

      if (!picked) {
        return undefined;
      }

      if (picked.action === "preview") {
        const editor = await deps.ui.openMarkdownPreview(preview.description);
        const confirm = await deps.ui.showInformationMessage(
          `PreReviewCAL: Review or edit the MR description for ${preview.sourceBranch} → ${preview.targetBranch}, then publish.`,
          "Create MR",
          "Create Draft MR",
          "Update Existing MR",
        );
        if (!confirm) {
          return undefined;
        }
        const editedDesc = editor.getText();
        return publish(workspaceUri, baseParams, preview, cleanTitle, editedDesc, {
          draft: confirm === "Create Draft MR",
          updateExisting: confirm === "Update Existing MR",
        });
      }

      return publish(workspaceUri, baseParams, preview, cleanTitle, preview.description, {
        draft: picked.action === "draft",
        updateExisting: picked.action === "update",
      });
    },
  };
}
