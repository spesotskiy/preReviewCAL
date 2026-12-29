const assert = require("node:assert/strict");
const { test } = require("node:test");
const { createGitLabMrController, gitlabMrMethods } = require("../out/gitlabMr.js");

function makeBaseStore(selection) {
  return {
    get: () => selection,
    set: async () => {},
  };
}

test("Create GitLab MR immediately sends previewed title and description and opens URL", async () => {
  const requests = [];
  let openedUrl = "";
  const controller = createGitLabMrController({
    getWorkspaceUri: () => "file:///repo",
    baseStore: makeBaseStore({ kind: "ref", ref: "origin/master" }),
    sendRequest: async (method, params) => {
      requests.push({ method, params });
      if (method === gitlabMrMethods.preview) {
        return {
          sourceBranch: "feature/NAV-45678",
          targetBranch: "master",
          baseRef: "origin/master",
          title: "[NAV_DEV] NAV-45678 : Credit check",
          description: "## Затронутые объекты (1)\n",
          issueKey: "NAV-45678",
          titleFromJira: true,
          objectCount: 1,
          otherFileCount: 0,
          publicChangeCount: 1,
        };
      }
      if (method === gitlabMrMethods.create) {
        return {
          iid: 12,
          title: params.title,
          webUrl: "http://localhost:8080/team/nav/-/merge_requests/12",
          updated: false,
        };
      }
      throw new Error(`unexpected method ${method}`);
    },
    ui: {
      showInputBox: async (opts) => opts.value,
      showQuickPick: async (items) => items.find(i => i.action === "create"),
      openMarkdownPreview: async () => { throw new Error("should not open preview"); },
      showInformationMessage: async (_msg, ...btns) => btns[0],
      showWarningMessage: async () => undefined,
      showErrorMessage: async (msg) => { throw new Error(`unexpected error: ${msg}`); },
      withProgress: async (_title, task) => task(),
      openExternal: async (url) => { openedUrl = url; },
      writeClipboard: async () => {},
    },
  });

  const result = await controller.createMergeRequest();
  assert.equal(result.iid, 12);
  assert.equal(openedUrl, "http://localhost:8080/team/nav/-/merge_requests/12");
  assert.equal(requests.length, 2);
  assert.equal(requests[1].method, gitlabMrMethods.create);
  assert.equal(requests[1].params.title, "[NAV_DEV] NAV-45678 : Credit check");
  assert.equal(requests[1].params.draft, false);
});

test("Preview & Edit mode sends edited Markdown and supports Draft creation", async () => {
  const requests = [];
  const warnings = [];
  let previewText = "";
  const controller = createGitLabMrController({
    getWorkspaceUri: () => "file:///repo",
    baseStore: makeBaseStore({ kind: "default" }),
    sendRequest: async (method, params) => {
      requests.push({ method, params });
      if (method === gitlabMrMethods.preview) {
        return {
          sourceBranch: "feature/NAV-45678",
          targetBranch: "master",
          baseRef: "master",
          title: "feature/NAV-45678",
          description: "## Затронутые объекты (1)\n",
          titleFromJira: false,
          objectCount: 1,
          otherFileCount: 0,
          publicChangeCount: 0,
          warnings: ["JIRA_TOKEN is not set"],
        };
      }
      return {
        iid: 15,
        title: `Draft: ${params.title}`,
        webUrl: "http://localhost:8080/team/nav/-/merge_requests/15",
        updated: false,
      };
    },
    ui: {
      showInputBox: async () => "NAV-45678 : Manual title",
      showQuickPick: async (items) => items.find(i => i.action === "preview"),
      openMarkdownPreview: async (content) => {
        previewText = content + "\nExtra context.\n";
        return { getText: () => previewText };
      },
      showInformationMessage: async (_msg, ...btns) =>
        btns.includes("Create Draft MR") ? "Create Draft MR" : undefined,
      showWarningMessage: async (msg) => { warnings.push(msg); return undefined; },
      showErrorMessage: async (msg) => { throw new Error(`unexpected error: ${msg}`); },
      withProgress: async (_title, task) => task(),
      openExternal: async () => {},
      writeClipboard: async () => {},
    },
  });

  const result = await controller.createMergeRequest();
  assert.equal(result.iid, 15);
  assert.equal(warnings.length, 1);
  assert.equal(requests[1].params.draft, true);
  assert.equal(requests[1].params.title, "NAV-45678 : Manual title");
  assert.match(requests[1].params.description, /Extra context\./);
});
