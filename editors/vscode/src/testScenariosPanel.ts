// VS Code WebviewPanel + QuickPick controller for ripside/testScenarios.
// Pure logic lives in testScenarios.ts; this file wires it to the vscode API.
import * as crypto from "node:crypto";
import * as vscode from "vscode";
import { baseSelectionToParams, type NavSyncBaseStore } from "./navSyncBase";
import {
  addToTestPack,
  buildQueryParams,
  buildScenarioQuickPickItems,
  buildTestRunPlan,
  clearTestPack,
  createEmptyTestFilter,
  createTestPackState,
  formatPackCodeunitFilter,
  removeFromTestPack,
  renderTestScenariosHtml,
  selectPackItemsForRun,
  setAllPackChecked,
  testScenarioKey,
  testScenariosMethod,
  togglePackEntryChecked,
  type TestFilterState,
  type TestPackRunScope,
  type TestPackState,
  type TestScenariosHostMessage,
  type TestScenariosResponse,
} from "./testScenarios";

export const testScenariosViewType = "ripside.testScenarios";
export const testScenariosOpenCommand = "ripside.testScenarios.open";
export const testScenariosQuickPickCommand = "ripside.testScenarios.quickPick";

export interface TestScenariosControllerDeps {
  sendRequest<T>(method: string, params: unknown): Promise<T>;
  getWorkspaceUri(): string | undefined;
  baseStore?: NavSyncBaseStore;
}

export interface TestScenariosController {
  openPanel(): Promise<void>;
  quickPick(): Promise<void>;
  openLocation(uri: string, line: number): Promise<void>;
  dispose(): void;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function makeNonce(): string {
  return crypto.randomBytes(16).toString("hex");
}

export function createTestScenariosController(
  deps: TestScenariosControllerDeps,
): TestScenariosController {
  let panel: vscode.WebviewPanel | undefined;
  let filter: TestFilterState = createEmptyTestFilter();
  let pack: TestPackState = createTestPackState();
  let response: TestScenariosResponse | undefined;
  let lastError: string | undefined;
  let requestSeq = 0;

  function baseParams(workspaceUri: string | undefined) {
    if (!workspaceUri || !deps.baseStore) {
      return {};
    }
    return baseSelectionToParams(deps.baseStore.get(workspaceUri));
  }

  function postState(): void {
    if (!panel) {
      return;
    }
    void panel.webview.postMessage({
      type: "state",
      response,
      pack: pack.entries,
      filter,
      error: lastError,
    });
  }

  async function fetchState(requestFilter: TestFilterState): Promise<void> {
    const seq = ++requestSeq;
    filter = requestFilter;
    const workspaceUri = deps.getWorkspaceUri();
    if (!workspaceUri) {
      lastError = "Откройте рабочую папку, чтобы загрузить тестовые сценарии.";
      postState();
      return;
    }
    try {
      const params = buildQueryParams(filter, {
        workspaceUri,
        ...baseParams(workspaceUri),
      });
      const next = await deps.sendRequest<TestScenariosResponse>(testScenariosMethod, params);
      if (seq !== requestSeq) {
        return;
      }
      response = next;
      lastError = undefined;
    } catch (error) {
      if (seq !== requestSeq) {
        return;
      }
      lastError = errorMessage(error);
    }
    postState();
  }

  async function openLocation(uri: string, line: number): Promise<void> {
    try {
      const document = await vscode.workspace.openTextDocument(vscode.Uri.parse(uri));
      const safeLine = Math.max(0, Math.floor(line || 1) - 1);
      const position = new vscode.Position(safeLine, 0);
      const editor = await vscode.window.showTextDocument(document, { preview: false });
      editor.selection = new vscode.Selection(position, position);
      editor.revealRange(
        new vscode.Range(position, position),
        vscode.TextEditorRevealType.InCenterIfOutsideViewport,
      );
    } catch (error) {
      void vscode.window.showErrorMessage(`ripSide: Не удалось открыть файл: ${errorMessage(error)}`);
    }
  }

  function itemsForScope(scope: TestPackRunScope | undefined, singleKey?: string) {
    return selectPackItemsForRun(pack, scope ?? "all", singleKey);
  }

  async function copyFilter(scope?: TestPackRunScope, singleKey?: string): Promise<void> {
    const items = itemsForScope(scope, singleKey);
    const text = formatPackCodeunitFilter(items);
    await vscode.env.clipboard.writeText(text);
    void vscode.window.showInformationMessage(
      items.length > 0
        ? `ripSide: ID-фильтр скопирован: ${text}`
        : "ripSide: Пакет пуст — нечего копировать.",
    );
  }

  async function copyPlan(scope?: TestPackRunScope, singleKey?: string): Promise<void> {
    const items = itemsForScope(scope, singleKey);
    const plan = buildTestRunPlan(items, {
      workspace: response?.workspace,
      branch: response?.branch,
      baseRef: response?.baseRef,
    });
    await vscode.env.clipboard.writeText(JSON.stringify(plan, null, 2));
    void vscode.window.showInformationMessage(
      `ripSide: JSON-план запуска скопирован (${plan.totalMethods} метод(ов)).`,
    );
  }

  async function runPack(scope?: TestPackRunScope, singleKey?: string): Promise<void> {
    const items = itemsForScope(scope, singleKey);
    if (items.length === 0) {
      void vscode.window.showInformationMessage("ripSide: Нет тестов для запуска в пакете.");
      return;
    }
    const plan = buildTestRunPlan(items, {
      workspace: response?.workspace,
      branch: response?.branch,
      baseRef: response?.baseRef,
    });
    const codeunitCount = plan.codeunits.length;
    const chosen = await vscode.window.showInformationMessage(
      `ripSide: Пакет запуска: ${plan.totalMethods} метод(ов) в ${codeunitCount} codeunit-ах ` +
        `(ID-фильтр: ${plan.codeunitFilter}). Выполнение в БД NAV подключается на Этапе 2 — ` +
        "пока скопируйте фильтр или JSON-план.",
      "Копировать ID-фильтр",
      "Копировать JSON-план",
    );
    if (chosen === "Копировать ID-фильтр") {
      await vscode.env.clipboard.writeText(plan.codeunitFilter);
    } else if (chosen === "Копировать JSON-план") {
      await vscode.env.clipboard.writeText(JSON.stringify(plan, null, 2));
    }
  }

  async function handleMessage(message: TestScenariosHostMessage): Promise<void> {
    switch (message.type) {
      case "ready": {
        if (response || lastError) {
          postState();
        } else {
          await fetchState(filter);
        }
        return;
      }
      case "query": {
        await fetchState({ ...createEmptyTestFilter(), ...message.filter });
        return;
      }
      case "addToPack": {
        if (response) {
          pack = addToTestPack(pack, response.tests).state;
        }
        postState();
        return;
      }
      case "addSingleToPack": {
        const item = response?.tests.find((candidate) => testScenarioKey(candidate) === message.key);
        if (item) {
          pack = addToTestPack(pack, [item]).state;
        }
        postState();
        return;
      }
      case "removeFromPack": {
        pack = removeFromTestPack(pack, message.key);
        postState();
        return;
      }
      case "clearPack": {
        pack = clearTestPack();
        postState();
        return;
      }
      case "togglePackItem": {
        pack = togglePackEntryChecked(pack, message.key, message.checked);
        postState();
        return;
      }
      case "setAllPackChecked": {
        pack = setAllPackChecked(pack, !!message.checked);
        postState();
        return;
      }
      case "openLocation": {
        await openLocation(message.uri, message.line);
        return;
      }
      case "copyFilter": {
        await copyFilter(message.scope, message.singleKey);
        return;
      }
      case "copyPlan": {
        await copyPlan(message.scope, message.singleKey);
        return;
      }
      case "runPack": {
        await runPack(message.scope, message.singleKey);
        return;
      }
      default:
        return;
    }
  }

  async function openPanel(): Promise<void> {
    if (panel) {
      panel.reveal(vscode.ViewColumn.Active);
      postState();
      await fetchState(filter);
      return;
    }
    panel = vscode.window.createWebviewPanel(
      testScenariosViewType,
      "ripSide: Test Scenarios",
      vscode.ViewColumn.Active,
      {
        enableScripts: true,
        retainContextWhenHidden: true,
      },
    );
    const nonce = makeNonce();
    panel.webview.html = renderTestScenariosHtml(nonce, panel.webview.cspSource);
    panel.onDidDispose(() => {
      panel = undefined;
    });
    panel.webview.onDidReceiveMessage((message: TestScenariosHostMessage) => {
      void handleMessage(message).catch((error: unknown) => {
        lastError = errorMessage(error);
        postState();
      });
    });
    await fetchState(filter);
  }

  async function quickPick(): Promise<void> {
    const workspaceUri = deps.getWorkspaceUri();
    if (!workspaceUri) {
      void vscode.window.showInformationMessage(
        "ripSide: Open a workspace folder to go to a test scenario.",
      );
      return;
    }
    let result: TestScenariosResponse;
    try {
      result = await vscode.window.withProgress(
        {
          location: vscode.ProgressLocation.Notification,
          title: "ripSide: Loading test scenarios…",
          cancellable: false,
        },
        () =>
          deps.sendRequest<TestScenariosResponse>(testScenariosMethod, {
            workspaceUri,
            ...baseParams(workspaceUri),
            includeUntagged: true,
          }),
      );
    } catch (error) {
      void vscode.window.showErrorMessage(
        `ripSide: Failed to load test scenarios: ${errorMessage(error)}`,
      );
      return;
    }
    const items = buildScenarioQuickPickItems(result.tests ?? []);
    if (items.length === 0) {
      void vscode.window.showInformationMessage("ripSide: No test scenarios found.");
      return;
    }
    const picked = await vscode.window.showQuickPick(items, {
      title: "ripSide: Go to Test Scenario",
      placeHolder: "Search by scenario ID, title, FEATURE tags, codeunit or method",
      matchOnDescription: true,
      matchOnDetail: true,
    });
    if (!picked) {
      return;
    }
    const item = picked.item;
    await openLocation(item.uri, item.scenarioLine || item.methodLine);
  }

  return {
    openPanel,
    quickPick,
    openLocation,
    dispose(): void {
      panel?.dispose();
      panel = undefined;
    },
  };
}
