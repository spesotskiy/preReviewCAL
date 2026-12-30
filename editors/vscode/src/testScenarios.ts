// Pure test-scenario client logic for the VS Code Webview and QuickPick.
// Kept free of vscode runtime imports so everything can be tested in Node.

export const testScenariosMethod = "ripside/testScenarios";
export const testRunMethod = "ripside/testRun";

export interface TestScenariosRequestParams {
  workspaceUri?: string;
  baseRef?: string;
  autoBase?: boolean;
  selectedTags?: string[];
  codeunitFilter?: string;
  textQuery?: string;
  changedOnly?: boolean;
  format?: string;
  includeUntagged?: boolean;
}

export interface TestScenarioStep {
  text: string;
  line: number;
}

export interface TestScenarioGWTBlock {
  kind: string;
  line: number;
  steps: TestScenarioStep[];
}

export interface TestScenarioItem {
  codeunitId: number;
  codeunitName: string;
  methodName: string;
  methodLine: number;
  path: string;
  uri: string;
  format?: string;
  documented: boolean;
  features?: string[];
  scenarioId?: string;
  scenarioTitle?: string;
  scenarioLine?: number;
  blocks?: TestScenarioGWTBlock[];
  changedInBranch?: boolean;
}

export interface TestScenarioTagCount {
  tag: string;
  count: number;
  selected?: boolean;
}

export interface TestScenarioStats {
  totalCodeunits: number;
  totalTests: number;
  taggedTests: number;
  documentedTests: number;
  untaggedTests: number;
  matchedTests: number;
  changedTests: number;
}

export interface TestScenariosResponse {
  workspace: string;
  workspaceUri: string;
  branch?: string;
  baseRef?: string;
  tests: TestScenarioItem[];
  tagCloud: TestScenarioTagCount[];
  formats: string[];
  stats: TestScenarioStats;
}

// --- Real NAV test run (ripside/testRun, mirrors internal/lsp/test_run.go) ---

export interface TestRunTarget {
  codeunitId: number;
  codeunitName?: string;
  methodName: string;
  path?: string;
  methodLine?: number;
  scenarioId?: string;
  scenarioTitle?: string;
}

export interface TestRunRequestParams {
  workspaceUri?: string;
  targets: TestRunTarget[];
  timeoutSeconds?: number;
}

export interface TestRunCallStackFrame {
  objectType?: string;
  objectId?: number;
  objectName?: string;
  procedure?: string;
  line?: number;
  uri?: string;
  path?: string;
  raw: string;
}

export interface TestRunOutcome {
  codeunitId: number;
  codeunitName: string;
  methodName: string;
  status: "passed" | "failed" | "inconclusive" | "incomplete" | "not_run";
  requested: boolean;
  durationMs: number;
  errorCode?: string;
  errorMessage?: string;
  callStack?: string;
  callStackFrames?: TestRunCallStackFrame[];
  startTime?: string;
  finishTime?: string;
  path?: string;
  uri?: string;
  methodLine?: number;
  scenarioId?: string;
  scenarioTitle?: string;
}

export interface TestRunSummary {
  total: number;
  passed: number;
  failed: number;
  inconclusive: number;
  incomplete: number;
  notRun: number;
  extraExecuted: number;
  extraFailed: number;
  durationMs: number;
}

export interface TestRunResponse {
  ok: boolean;
  testRunNo?: number;
  company: string;
  database: string;
  serverInstance: string;
  runnerCodeunit: number;
  codeunitIds: number[];
  codeunitFilter: string;
  summary: TestRunSummary;
  results: TestRunOutcome[];
  extraResults?: TestRunOutcome[];
  clientExitCode: number;
  clientOutput?: string;
  error?: string;
  workspace: string;
  workspaceUri: string;
}

export function buildTestRunParams(
  items: readonly TestScenarioItem[],
  workspaceUri?: string,
  timeoutSeconds?: number,
): TestRunRequestParams {
  const targets: TestRunTarget[] = [];
  const seen = new Set<string>();
  for (const item of items) {
    if (!item || !item.methodName || !item.methodName.trim() || !item.codeunitId) {
      continue;
    }
    const key = testScenarioKey(item);
    if (seen.has(key)) {
      continue;
    }
    seen.add(key);
    const target: TestRunTarget = {
      codeunitId: item.codeunitId,
      methodName: item.methodName,
    };
    if (item.codeunitName) {
      target.codeunitName = item.codeunitName;
    }
    if (item.path) {
      target.path = item.path;
    }
    if (item.methodLine !== undefined) {
      target.methodLine = item.methodLine;
    }
    if (item.scenarioId !== undefined) {
      target.scenarioId = item.scenarioId;
    }
    if (item.scenarioTitle !== undefined) {
      target.scenarioTitle = item.scenarioTitle;
    }
    targets.push(target);
  }
  const params: TestRunRequestParams = { targets };
  if (workspaceUri) {
    params.workspaceUri = workspaceUri;
  }
  if (timeoutSeconds !== undefined) {
    params.timeoutSeconds = timeoutSeconds;
  }
  return params;
}

export function indexRunOutcomes(run?: TestRunResponse): Record<string, TestRunOutcome> {
  const index: Record<string, TestRunOutcome> = {};
  if (!run || !run.results) {
    return index;
  }
  for (const outcome of run.results) {
    if (outcome && outcome.methodName) {
      index[testScenarioKey(outcome)] = outcome;
    }
  }
  return index;
}

export function selectFailedPackItems(
  state: TestPackState,
  run?: TestRunResponse,
): TestScenarioItem[] {
  if (!run) {
    return [];
  }
  const index = indexRunOutcomes(run);
  const retryStatuses = new Set(["failed", "incomplete", "not_run"]);
  return state.entries
    .filter((entry) => {
      const outcome = index[entry.key];
      return outcome !== undefined && retryStatuses.has(outcome.status);
    })
    .map((entry) => entry.item);
}

export function formatDurationMs(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) {
    return "0 ms";
  }
  if (ms < 1000) {
    return `${Math.floor(ms)} ms`;
  }
  if (ms < 60000) {
    const seconds = (ms / 1000).toFixed(1).replace(/\.0$/, "");
    return `${seconds} s`;
  }
  const totalSeconds = Math.round(ms / 1000);
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `${minutes}m ${seconds}s`;
}

// --- Test pack (run selection accumulated across several filter passes) ---

export interface TestPackEntry {
  key: string;
  item: TestScenarioItem;
  checked: boolean;
}

export interface TestPackState {
  entries: TestPackEntry[];
}

export function testScenarioKey(item: { codeunitId: number; methodName: string }): string {
  return `${item.codeunitId}|${item.methodName.toLowerCase()}`;
}

export function createTestPackState(): TestPackState {
  return { entries: [] };
}

export function addToTestPack(
  state: TestPackState,
  items: readonly TestScenarioItem[],
): { state: TestPackState; added: number; skipped: number } {
  const entries = [...state.entries];
  const seen = new Set(entries.map((entry) => entry.key));
  let added = 0;
  let skipped = 0;
  for (const item of items) {
    const key = testScenarioKey(item);
    if (seen.has(key)) {
      skipped++;
      continue;
    }
    seen.add(key);
    entries.push({ key, item, checked: true });
    added++;
  }
  return { state: { entries }, added, skipped };
}

export function removeFromTestPack(state: TestPackState, key: string): TestPackState {
  return { entries: state.entries.filter((entry) => entry.key !== key) };
}

export function clearTestPack(): TestPackState {
  return { entries: [] };
}

export function togglePackEntryChecked(
  state: TestPackState,
  key: string,
  checked?: boolean,
): TestPackState {
  return {
    entries: state.entries.map((entry) =>
      entry.key === key
        ? { ...entry, checked: checked !== undefined ? checked : !entry.checked }
        : entry,
    ),
  };
}

export function setAllPackChecked(state: TestPackState, checked: boolean): TestPackState {
  return { entries: state.entries.map((entry) => ({ ...entry, checked })) };
}

export type TestPackRunScope = "all" | "selected" | "single";

export function selectPackItemsForRun(
  state: TestPackState,
  scope: TestPackRunScope,
  singleKey?: string,
): TestScenarioItem[] {
  if (scope === "all") {
    return state.entries.map((entry) => entry.item);
  }
  if (scope === "selected") {
    return state.entries.filter((entry) => entry.checked).map((entry) => entry.item);
  }
  if (!singleKey) {
    return [];
  }
  const entry = state.entries.find((candidate) => candidate.key === singleKey);
  return entry ? [entry.item] : [];
}

export function formatPackCodeunitFilter(items: readonly TestScenarioItem[]): string {
  const ids = [...new Set(items.map((item) => item.codeunitId))].sort((a, b) => a - b);
  return ids.join("|");
}

export interface TestRunPlanMethod {
  methodName: string;
  methodLine: number;
  path: string;
  scenarioId?: string;
  scenarioTitle?: string;
}

export interface TestRunPlanCodeunit {
  codeunitId: number;
  codeunitName: string;
  methods: TestRunPlanMethod[];
}

export interface TestRunPlan {
  workspace?: string;
  branch?: string;
  baseRef?: string;
  codeunitFilter: string;
  totalMethods: number;
  codeunits: TestRunPlanCodeunit[];
}

export function buildTestRunPlan(
  items: readonly TestScenarioItem[],
  meta?: { workspace?: string; branch?: string; baseRef?: string },
): TestRunPlan {
  const byId = new Map<number, TestRunPlanCodeunit>();
  const seenMethods = new Set<string>();
  for (const item of items) {
    const key = testScenarioKey(item);
    if (seenMethods.has(key)) {
      continue;
    }
    seenMethods.add(key);
    let group = byId.get(item.codeunitId);
    if (!group) {
      group = { codeunitId: item.codeunitId, codeunitName: item.codeunitName, methods: [] };
      byId.set(item.codeunitId, group);
    }
    const method: TestRunPlanMethod = {
      methodName: item.methodName,
      methodLine: item.methodLine,
      path: item.path,
    };
    if (item.scenarioId !== undefined) {
      method.scenarioId = item.scenarioId;
    }
    if (item.scenarioTitle !== undefined) {
      method.scenarioTitle = item.scenarioTitle;
    }
    group.methods.push(method);
  }
  const codeunits = [...byId.values()].sort((a, b) => a.codeunitId - b.codeunitId);
  const plan: TestRunPlan = {
    codeunitFilter: formatPackCodeunitFilter(items),
    totalMethods: codeunits.reduce((sum, group) => sum + group.methods.length, 0),
    codeunits,
  };
  if (meta?.workspace !== undefined) {
    plan.workspace = meta.workspace;
  }
  if (meta?.branch !== undefined) {
    plan.branch = meta.branch;
  }
  if (meta?.baseRef !== undefined) {
    plan.baseRef = meta.baseRef;
  }
  return plan;
}

// --- Filter state ---

export interface TestFilterState {
  selectedTags: string[];
  codeunitFilter?: string;
  textQuery?: string;
  changedOnly?: boolean;
  format?: string;
  includeUntagged?: boolean;
}

export function createEmptyTestFilter(): TestFilterState {
  return { selectedTags: [], format: "all", includeUntagged: false };
}

export function toggleFilterTag(selectedTags: readonly string[], tag: string): string[] {
  const wanted = tag.trim();
  if (!wanted) {
    return [...selectedTags];
  }
  const lower = wanted.toLowerCase();
  const existing = selectedTags.findIndex((candidate) => candidate.toLowerCase() === lower);
  if (existing >= 0) {
    return selectedTags.filter((_, index) => index !== existing);
  }
  return [...selectedTags, wanted];
}

export function buildQueryParams(
  filter: TestFilterState,
  ctx: { workspaceUri?: string; baseRef?: string; autoBase?: boolean },
): TestScenariosRequestParams {
  const params: TestScenariosRequestParams = {};
  if (ctx.workspaceUri) {
    params.workspaceUri = ctx.workspaceUri;
  }
  if (ctx.baseRef) {
    params.baseRef = ctx.baseRef;
  }
  if (ctx.autoBase) {
    params.autoBase = true;
  }
  if (filter.selectedTags && filter.selectedTags.length > 0) {
    params.selectedTags = [...filter.selectedTags];
  }
  const codeunitFilter = (filter.codeunitFilter ?? "").trim();
  if (codeunitFilter) {
    params.codeunitFilter = codeunitFilter;
  }
  const textQuery = (filter.textQuery ?? "").trim();
  if (textQuery) {
    params.textQuery = textQuery;
  }
  if (filter.changedOnly) {
    params.changedOnly = true;
  }
  const format = (filter.format ?? "").trim();
  if (format && format.toLowerCase() !== "all") {
    params.format = format;
  }
  if (filter.includeUntagged) {
    params.includeUntagged = true;
  }
  return params;
}

// --- QuickPick helpers ---

export interface TestScenarioQuickPickItem {
  label: string;
  description: string;
  detail: string;
  item: TestScenarioItem;
}

export function buildScenarioQuickPickItems(
  tests: readonly TestScenarioItem[],
): TestScenarioQuickPickItem[] {
  return tests.map((item) => {
    const headId = item.scenarioId ? item.scenarioId : String(item.codeunitId);
    const title = item.scenarioTitle || item.methodName;
    const features = (item.features ?? []).filter(Boolean);
    const codunitPart = "COD" + item.codeunitId + (item.codeunitName ? " " + item.codeunitName : "");
    const description = features.length > 0
      ? features.join(" · ") + " · " + codunitPart
      : codunitPart;
    let detail: string;
    if (item.blocks && item.blocks.length > 0) {
      const parts: string[] = [];
      for (const block of item.blocks) {
        const first = block.steps && block.steps.length > 0 ? block.steps[0].text : "";
        parts.push(first ? block.kind.toUpperCase() + " " + first : block.kind.toUpperCase());
      }
      detail = parts.join(" | ");
    } else {
      detail = item.path + ":" + item.methodLine;
    }
    return {
      label: "[" + headId + "] " + title,
      description,
      detail,
      item,
    };
  });
}

// --- Webview messages (host <-> client) ---

export type TestScenariosHostMessage =
  | { type: "ready" }
  | { type: "query"; filter: TestFilterState }
  | { type: "addToPack" }
  | { type: "addSingleToPack"; key: string }
  | { type: "removeFromPack"; key: string }
  | { type: "clearPack" }
  | { type: "togglePackItem"; key: string; checked?: boolean }
  | { type: "setAllPackChecked"; checked: boolean }
  | { type: "openLocation"; uri: string; line: number }
  | { type: "copyFilter"; scope?: TestPackRunScope; singleKey?: string }
  | { type: "copyPlan"; scope?: TestPackRunScope; singleKey?: string }
  | { type: "runPack"; scope?: TestPackRunScope; singleKey?: string }
  | { type: "retryFailed" }
  | { type: "clearRunResult" };

export interface TestScenariosStateMessage {
  type: "state";
  response?: TestScenariosResponse;
  pack: TestPackEntry[];
  filter: TestFilterState;
  error?: string;
  runResult?: TestRunResponse;
  runRunning?: boolean;
  runError?: string;
}

// --- HTML rendering ---

export function escapeHtml(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

const clientScriptLines: string[] = [
  "const vscode = acquireVsCodeApi();",
  "let state = { response: null, pack: [], filter: { selectedTags: [], format: 'all', includeUntagged: false }, error: '', runResult: null, runRunning: false, runError: '' };",
  "let onlyFailed = false;",
  "const PAGE_SIZE = 200;",
  "let visibleLimit = PAGE_SIZE;",
  "function el(tag, cls, text) { const n = document.createElement(tag); if (cls) n.className = cls; if (text !== undefined) n.textContent = text; return n; }",
  "function post(msg) { vscode.postMessage(msg); }",
  "function currentFilter() {",
  "  return {",
  "    selectedTags: (state.filter && state.filter.selectedTags) || [],",
  "    codeunitFilter: document.getElementById('codeunitFilter').value,",
  "    textQuery: document.getElementById('textQuery').value,",
  "    changedOnly: document.getElementById('changedOnly').checked,",
  "    format: document.getElementById('formatFilter').value,",
  "    includeUntagged: false",
  "  };",
  "}",
  "function query() { visibleLimit = PAGE_SIZE; post({ type: 'query', filter: currentFilter() }); }",
  "let debounceTimer = null;",
  "function querySoon() { if (debounceTimer) clearTimeout(debounceTimer); debounceTimer = setTimeout(query, 300); }",
  "function testKey(item) { return item.codeunitId + '|' + item.methodName.toLowerCase(); }",
  "function packKeys() { const s = {}; state.pack.forEach(function (e) { s[e.key] = true; }); return s; }",
  "function openLocation(uri, line) { post({ type: 'openLocation', uri: uri, line: line }); }",
  "function formatDurationMs(ms) {",
  "  if (!ms || !(ms > 0)) return '0 ms';",
  "  if (ms < 1000) return Math.floor(ms) + ' ms';",
  "  if (ms < 60000) return (ms / 1000).toFixed(1).replace(/\\.0$/, '') + ' s';",
  "  const total = Math.round(ms / 1000); return Math.floor(total / 60) + 'm ' + (total % 60) + 's';",
  "}",
  "function statusLabel(status) {",
  "  if (status === 'passed') return 'PASS';",
  "  if (status === 'failed') return 'FAIL';",
  "  if (status === 'inconclusive') return 'INCONCL';",
  "  if (status === 'incomplete') return 'INCOMP';",
  "  if (status === 'not_run') return 'NOT RUN';",
  "  return String(status || '').toUpperCase();",
  "}",
  "function statusBadge(status) { return el('span', 'status-badge status-' + String(status || ''), statusLabel(status)); }",
  "function runOutcomeIndex() {",
  "  const idx = {}; const run = state.runResult;",
  "  if (run && run.results) run.results.forEach(function (o) { if (o && o.methodName) idx[testKey(o)] = o; });",
  "  return idx;",
  "}",
  "function retryCount() {",
  "  const idx = runOutcomeIndex(); let n = 0;",
  "  (state.pack || []).forEach(function (e) { const o = idx[e.key]; if (o && (o.status === 'failed' || o.status === 'incomplete' || o.status === 'not_run')) n++; });",
  "  return n;",
  "}",
  "function renderHeader() {",
  "  const r = state.response; const box = document.getElementById('stats'); box.textContent = '';",
  "  const err = document.getElementById('errorBox');",
  "  if (state.error) { err.textContent = state.error; err.style.display = 'block'; } else { err.textContent = ''; err.style.display = 'none'; }",
  "  if (!r) { box.textContent = state.error ? '' : 'Загрузка…'; return; }",
  "  const s = r.stats || {};",
  "  const parts = [];",
  "  if (r.workspace) parts.push(r.workspace);",
  "  if (r.branch) parts.push('Ветка: ' + r.branch);",
  "  if (r.baseRef) parts.push('База: ' + r.baseRef);",
  "  const head = el('div', 'head-line', parts.join(' · ')); box.appendChild(head);",
  "  const stats = el('div', 'stats-line');",
  "  stats.textContent = 'Всего тестов: ' + (s.totalTests || 0) + ' · Размеченных: ' + (s.taggedTests || 0) + ' · Без разметки: ' + (s.untaggedTests || 0) + ' · Найдено: ' + (s.matchedTests || 0) + ' · Изменённых: ' + (s.changedTests || 0);",
  "  box.appendChild(stats);",
  "}",
  "function renderTagCloud() {",
  "  const cloud = document.getElementById('tagCloud'); cloud.textContent = '';",
  "  const r = state.response; if (!r || !r.tagCloud) return;",
  "  r.tagCloud.forEach(function (tc) {",
  "    const selected = !!tc.selected;",
  "    const btn = el('button', selected ? 'tag selected' : 'tag');",
  "    btn.textContent = tc.tag + ' (' + tc.count + ')' + (selected ? ' ×' : '');",
  "    btn.addEventListener('click', function () {",
  "      const tags = (state.filter.selectedTags || []).slice();",
  "      const idx = tags.findIndex(function (t) { return t.toLowerCase() === tc.tag.toLowerCase(); });",
  "      if (idx >= 0) tags.splice(idx, 1); else tags.push(tc.tag);",
  "      visibleLimit = PAGE_SIZE;",
  "      const f = currentFilter(); f.selectedTags = tags; post({ type: 'query', filter: f });",
  "    });",
  "    cloud.appendChild(btn);",
  "  });",
  "  if (r.tagCloud.length === 0) cloud.appendChild(el('span', 'muted', 'Нет тегов в текущей выборке.'));",
  "}",
  "function renderFormats() {",
  "  const sel = document.getElementById('formatFilter');",
  "  const wanted = (state.filter && state.filter.format) || 'all';",
  "  const formats = (state.response && state.response.formats) || [];",
  "  const current = sel.value || wanted;",
  "  sel.textContent = '';",
  "  const all = el('option', null, 'Все'); all.value = 'all'; sel.appendChild(all);",
  "  formats.forEach(function (f) { const o = el('option', null, f); o.value = f; sel.appendChild(o); });",
  "  sel.value = formats.indexOf(current) >= 0 ? current : 'all';",
  "}",
  "function renderTests() {",
  "  const list = document.getElementById('testList'); list.textContent = '';",
  "  const r = state.response;",
  "  const addBtn = document.getElementById('addAllToPack');",
  "  const count = r && r.tests ? r.tests.length : 0;",
  "  addBtn.textContent = 'Добавить все найденные в пакет (+' + count + ')';",
  "  if (!r || !r.tests || r.tests.length === 0) { list.appendChild(el('div', 'muted', 'Ничего не найдено по текущим фильтрам.')); return; }",
  "  const inPack = packKeys();",
  "  const visible = r.tests.slice(0, visibleLimit);",
  "  visible.forEach(function (item) {",
  "    const key = testKey(item);",
  "    const row = el('div', 'test-row');",
  "    const add = el('button', 'small', inPack[key] ? '✓' : '+');",
  "    add.title = 'Добавить в пакет';",
  "    add.addEventListener('click', function () { post({ type: 'addSingleToPack', key: key }); });",
  "    row.appendChild(add);",
  "    const head = el('div', 'test-head');",
  "    const link = el('button', 'link');",
  "    link.textContent = 'COD' + item.codeunitId + ' · ' + item.methodName;",
  "    link.addEventListener('click', function () { openLocation(item.uri, item.scenarioLine || item.methodLine); });",
  "    head.appendChild(link);",
  "    if (item.scenarioTitle) head.appendChild(el('span', 'scenario-title', ' — ' + item.scenarioTitle));",
  "    if (item.scenarioId) head.appendChild(el('span', 'badge', '[' + item.scenarioId + ']'));",
  "    if (item.changedInBranch) head.appendChild(el('span', 'badge changed', 'изменён'));",
  "    row.appendChild(head);",
  "    if (item.features && item.features.length) {",
  "      const feats = el('div', 'features');",
  "      item.features.forEach(function (f) { feats.appendChild(el('span', 'badge feature', f)); });",
  "      row.appendChild(feats);",
  "    }",
  "    if (item.blocks && item.blocks.length) {",
  "      const details = document.createElement('details'); details.className = 'gwt';",
  "      const summary = el('summary', null, 'GIVEN / WHEN / THEN'); details.appendChild(summary);",
  "      item.blocks.forEach(function (block) {",
  "        const blockHead = el('button', 'link block-head', block.kind.toUpperCase());",
  "        blockHead.addEventListener('click', function () { openLocation(item.uri, block.line); });",
  "        details.appendChild(blockHead);",
  "        (block.steps || []).forEach(function (step) {",
  "          const stepBtn = el('button', 'link step', step.text);",
  "          stepBtn.addEventListener('click', function () { openLocation(item.uri, step.line); });",
  "          details.appendChild(stepBtn);",
  "        });",
  "      });",
  "      row.appendChild(details);",
  "    }",
  "    list.appendChild(row);",
  "  });",
  "  if (r.tests.length > visible.length) {",
  "    const moreBox = el('div', 'actions');",
  "    moreBox.appendChild(el('span', 'muted', 'Показано ' + visible.length + ' из ' + r.tests.length + ' (кнопка «Добавить все» добавит все ' + r.tests.length + ').'));",
  "    const moreBtn = el('button', 'small', 'Показать ещё');",
  "    moreBtn.addEventListener('click', function () { visibleLimit += PAGE_SIZE; renderTests(); });",
  "    moreBox.appendChild(moreBtn);",
  "    list.appendChild(moreBox);",
  "  }",
  "}",
  "function renderPack() {",
  "  const list = document.getElementById('packList'); list.textContent = '';",
  "  const entries = state.pack || [];",
  "  const ids = {}; entries.forEach(function (e) { ids[e.item.codeunitId] = true; });",
  "  const idList = Object.keys(ids).map(function (v) { return parseInt(v, 10); }).sort(function (a, b) { return a - b; });",
  "  document.getElementById('packSummary').textContent = 'Методов: ' + entries.length + ' · Codeunit-ов: ' + idList.length + (idList.length ? ' · Фильтр: ' + idList.join('|') : '');",
  "  document.getElementById('packFilterPreview').textContent = idList.join('|');",
  "  const checkedCount = entries.filter(function (e) { return e.checked; }).length;",
  "  document.getElementById('runAllBtn').textContent = 'Запустить все (' + entries.length + ')';",
  "  document.getElementById('runSelectedBtn').textContent = 'Запустить выбранные (' + checkedCount + ')';",
  "  const running = !!state.runRunning;",
  "  document.getElementById('runAllBtn').disabled = running;",
  "  document.getElementById('runSelectedBtn').disabled = running;",
  "  const runStatus = document.getElementById('runStatus'); if (runStatus) runStatus.textContent = running ? 'Выполняется прогон тестов в NAV…' : '';",
  "  const allChecked = document.getElementById('selectAllPack');",
  "  allChecked.checked = entries.length > 0 && checkedCount === entries.length;",
  "  if (entries.length === 0) { list.appendChild(el('div', 'muted', 'Пакет пуст. Добавляйте тесты кнопками «+» или «Добавить все найденные в пакет».')); return; }",
  "  const outcomeIdx = runOutcomeIndex();",
  "  entries.forEach(function (entry) {",
  "    const item = entry.item;",
  "    const row = el('div', 'pack-row');",
  "    const cb = document.createElement('input'); cb.type = 'checkbox'; cb.checked = !!entry.checked;",
  "    cb.addEventListener('change', function () { post({ type: 'togglePackItem', key: entry.key, checked: cb.checked }); });",
  "    row.appendChild(cb);",
  "    const link = el('button', 'link');",
  "    link.textContent = 'COD' + item.codeunitId + ' ' + item.codeunitName + ' · ' + item.methodName;",
  "    link.addEventListener('click', function () { openLocation(item.uri, item.scenarioLine || item.methodLine); });",
  "    row.appendChild(link);",
  "    if (item.scenarioTitle) row.appendChild(el('span', 'muted', item.scenarioTitle));",
  "    const outcome = outcomeIdx[entry.key];",
  "    if (outcome) { row.appendChild(statusBadge(outcome.status)); row.appendChild(el('span', 'muted', formatDurationMs(outcome.durationMs))); }",
  "    const run = el('button', 'small', '▶'); run.title = 'Запустить один'; run.disabled = running;",
  "    run.addEventListener('click', function () { post({ type: 'runPack', scope: 'single', singleKey: entry.key }); });",
  "    row.appendChild(run);",
  "    const remove = el('button', 'small', '×'); remove.title = 'Убрать из пакета';",
  "    remove.addEventListener('click', function () { post({ type: 'removeFromPack', key: entry.key }); });",
  "    row.appendChild(remove);",
  "    list.appendChild(row);",
  "  });",
  "}",
  "function renderOutcomeFrames(box, outcome) {",
  "  const frames = outcome.callStackFrames || [];",
  "  if (frames.length > 0) {",
  "    box.appendChild(el('div', 'run-detail-head', 'Call Stack'));",
  "    frames.forEach(function (frame) {",
  "      const text = frame.raw || String(frame.objectName || frame.procedure || frame.path || '');",
  "      if (frame.uri) {",
  "        const btn = el('button', 'link mono', text);",
  "        btn.addEventListener('click', function () { openLocation(frame.uri, frame.line || 1); });",
  "        box.appendChild(btn);",
  "      } else { box.appendChild(el('div', 'mono', text)); }",
  "    });",
  "  } else if (outcome.callStack) { box.appendChild(el('pre', 'run-callstack', outcome.callStack)); }",
  "}",
  "function renderOutcomeRow(outcome) {",
  "  const row = el('div', 'run-row');",
  "  const head = el('div', 'run-head');",
  "  const name = 'COD' + outcome.codeunitId + ' ' + (outcome.codeunitName || '') + ' · ' + outcome.methodName;",
  "  if (outcome.uri) {",
  "    const link = el('button', 'link', name);",
  "    link.addEventListener('click', function () { openLocation(outcome.uri, outcome.methodLine || 1); });",
  "    head.appendChild(link);",
  "  } else { head.appendChild(el('span', null, name)); }",
  "  head.appendChild(statusBadge(outcome.status));",
  "  head.appendChild(el('span', 'muted', formatDurationMs(outcome.durationMs)));",
  "  row.appendChild(head);",
  "  if (outcome.scenarioTitle) row.appendChild(el('span', 'muted', outcome.scenarioTitle));",
  "  const hasDetail = outcome.errorCode || outcome.errorMessage || (outcome.callStackFrames && outcome.callStackFrames.length > 0) || outcome.callStack;",
  "  if (hasDetail) {",
  "    const details = document.createElement('details'); details.open = true; details.className = 'run-detail';",
  "    details.appendChild(el('summary', null, 'Ошибка и Call Stack'));",
  "    const errText = [outcome.errorCode, outcome.errorMessage].filter(Boolean).join(' — ');",
  "    if (errText) details.appendChild(el('div', 'run-error-text', errText));",
  "    renderOutcomeFrames(details, outcome);",
  "    row.appendChild(details);",
  "  }",
  "  return row;",
  "}",
  "function resultRank(o) { if (o.status === 'failed') return 0; if (o.status === 'incomplete' || o.status === 'not_run') return 1; return 2; }",
  "function isRetryStatus(o) { return o.status === 'failed' || o.status === 'incomplete' || o.status === 'not_run'; }",
  "function renderRunResults() {",
  "  const box = document.getElementById('runResults'); if (!box) return; box.textContent = '';",
  "  const run = state.runResult; const running = !!state.runRunning;",
  "  const runErrorText = state.runError || (run && run.error) || '';",
  "  if (running) box.appendChild(el('div', 'run-running', 'Выполняется прогон тестов в NAV…'));",
  "  if (runErrorText) box.appendChild(el('div', 'run-error', runErrorText));",
  "  if (!run) return;",
  "  const summary = run.summary || {};",
  "  const headText = 'Прогон #' + (run.testRunNo || 0) + ' · ' + (run.database || '') + ' / ' + (run.company || '') + ' · ' + (run.serverInstance || '') + ' · Codeunit-ы: ' + (((run.codeunitIds || []).join('|')) || run.codeunitFilter || '');",
  "  box.appendChild(el('div', 'run-headline', headText));",
  "  const chips = el('div', 'run-chips');",
  "  chips.appendChild(el('span', 'chip', 'Всего: ' + (summary.total || 0)));",
  "  chips.appendChild(el('span', 'chip chip-passed', 'Passed: ' + (summary.passed || 0)));",
  "  chips.appendChild(el('span', 'chip chip-failed', 'Failed: ' + (summary.failed || 0)));",
  "  chips.appendChild(el('span', 'chip', 'Inconclusive: ' + (summary.inconclusive || 0)));",
  "  chips.appendChild(el('span', 'chip', 'Not Run: ' + (summary.notRun || 0)));",
  "  chips.appendChild(el('span', 'chip', 'Время: ' + formatDurationMs(summary.durationMs || 0)));",
  "  if ((summary.extraExecuted || 0) > 0) chips.appendChild(el('span', 'chip', 'Попутно в codeunit: ' + summary.extraExecuted + ' (упало: ' + (summary.extraFailed || 0) + ')'));",
  "  box.appendChild(chips);",
  "  if ((summary.extraExecuted || 0) > 0) box.appendChild(el('div', 'muted', 'Стандартный раннер 130402 выполняет codeunit целиком, поэтому могли выполниться дополнительные методы.'));",
  "  const actions = el('div', 'actions');",
  "  const failedN = retryCount();",
  "  if (failedN > 0) {",
  "    const retry = el('button', null, 'Повторить упавшие (' + failedN + ')'); retry.disabled = running;",
  "    retry.addEventListener('click', function () { post({ type: 'retryFailed' }); });",
  "    actions.appendChild(retry);",
  "  }",
  "  const clearBtn = el('button', null, 'Скрыть результаты');",
  "  clearBtn.addEventListener('click', function () { post({ type: 'clearRunResult' }); });",
  "  actions.appendChild(clearBtn);",
  "  const onlyLabel = document.createElement('label');",
  "  const onlyCb = document.createElement('input'); onlyCb.type = 'checkbox'; onlyCb.checked = onlyFailed;",
  "  onlyCb.addEventListener('change', function () { onlyFailed = onlyCb.checked; renderRunResults(); });",
  "  onlyLabel.appendChild(onlyCb); onlyLabel.appendChild(el('span', null, 'Только упавшие'));",
  "  actions.appendChild(onlyLabel);",
  "  box.appendChild(actions);",
  "  const results = (run.results || []).slice();",
  "  results.sort(function (a, b) { return resultRank(a) - resultRank(b); });",
  "  const visibleResults = onlyFailed ? results.filter(isRetryStatus) : results;",
  "  if (visibleResults.length === 0) { box.appendChild(el('div', 'muted', 'Нет результатов, подходящих под текущий фильтр.')); }",
  "  visibleResults.forEach(function (o) { box.appendChild(renderOutcomeRow(o)); });",
  "  if (run.extraResults && run.extraResults.length > 0) {",
  "    const extra = document.createElement('details'); extra.className = 'run-extra'; extra.open = (summary.extraFailed || 0) > 0;",
  "    extra.appendChild(el('summary', null, 'Попутно выполненные методы в тех же codeunit-ах (' + run.extraResults.length + ')'));",
  "    run.extraResults.forEach(function (o) { extra.appendChild(renderOutcomeRow(o)); });",
  "    box.appendChild(extra);",
  "  }",
  "  if (run.clientOutput) {",
  "    const log = document.createElement('details'); log.className = 'run-log';",
  "    log.appendChild(el('summary', null, 'Лог NAV Client'));",
  "    log.appendChild(el('pre', 'run-client-output', run.clientOutput));",
  "    box.appendChild(log);",
  "  }",
  "}",
  "function render() { renderHeader(); renderTagCloud(); renderFormats(); renderTests(); renderPack(); renderRunResults(); }",
  "window.addEventListener('message', function (event) {",
  "  const msg = event.data;",
  "  if (msg && msg.type === 'state') {",
  "    state = msg;",
  "    const f = msg.filter || {};",
  "    const cf = document.getElementById('codeunitFilter'); if (document.activeElement !== cf) cf.value = f.codeunitFilter || '';",
  "    const tf = document.getElementById('textQuery'); if (document.activeElement !== tf) tf.value = f.textQuery || '';",
  "    document.getElementById('changedOnly').checked = !!f.changedOnly;",
  "    render();",
  "  }",
  "});",
  "document.getElementById('codeunitFilter').addEventListener('input', querySoon);",
  "document.getElementById('textQuery').addEventListener('input', querySoon);",
  "document.getElementById('changedOnly').addEventListener('change', query);",
  "document.getElementById('formatFilter').addEventListener('change', query);",
  "document.getElementById('refreshBtn').addEventListener('click', query);",
  "document.getElementById('resetTagsBtn').addEventListener('click', function () { visibleLimit = PAGE_SIZE; const f = currentFilter(); f.selectedTags = []; post({ type: 'query', filter: f }); });",
  "document.getElementById('resetFiltersBtn').addEventListener('click', function () {",
  "  visibleLimit = PAGE_SIZE;",
  "  document.getElementById('codeunitFilter').value = '';",
  "  document.getElementById('textQuery').value = '';",
  "  document.getElementById('changedOnly').checked = false;",
  "  document.getElementById('formatFilter').value = 'all';",
  "  post({ type: 'query', filter: { selectedTags: [], codeunitFilter: '', textQuery: '', changedOnly: false, format: 'all', includeUntagged: false } });",
  "});",
  "document.getElementById('addAllToPack').addEventListener('click', function () { post({ type: 'addToPack' }); });",
  "document.getElementById('clearPackBtn').addEventListener('click', function () { post({ type: 'clearPack' }); });",
  "document.getElementById('selectAllPack').addEventListener('change', function (e) { post({ type: 'setAllPackChecked', checked: e.target.checked }); });",
  "document.getElementById('runAllBtn').addEventListener('click', function () { post({ type: 'runPack', scope: 'all' }); });",
  "document.getElementById('runSelectedBtn').addEventListener('click', function () { post({ type: 'runPack', scope: 'selected' }); });",
  "document.getElementById('copyFilterBtn').addEventListener('click', function () { post({ type: 'copyFilter', scope: 'all' }); });",
  "document.getElementById('copyPlanBtn').addEventListener('click', function () { post({ type: 'copyPlan', scope: 'all' }); });",
  "post({ type: 'ready' });",
];

export function renderTestScenariosHtml(nonce: string, cspSource: string): string {
  const safeNonce = escapeHtml(nonce);
  const safeCsp = escapeHtml(cspSource);
  const csp = "default-src 'none'; style-src " + safeCsp + " 'unsafe-inline'; script-src 'nonce-" + safeNonce + "';";
  const script = clientScriptLines.join("\n");
  return [
    "<!DOCTYPE html>",
    '<html lang="ru">',
    "<head>",
    '<meta charset="utf-8">',
    '<meta name="viewport" content="width=device-width, initial-scale=1">',
    '<meta http-equiv="Content-Security-Policy" content="' + csp + '">',
    "<title>ripSide: Test Scenarios</title>",
    "<style>",
    ":root { color-scheme: light-dark; }",
    "body { margin: 0; padding: 12px; background: var(--vscode-editor-background); color: var(--vscode-foreground); font-family: var(--vscode-font-family); font-size: var(--vscode-font-size); }",
    "h1 { font-size: 15px; margin: 0 0 8px; } h2 { font-size: 13px; margin: 16px 0 6px; }",
    ".layout { display: grid; grid-template-columns: minmax(320px, 1fr) minmax(320px, 1fr); gap: 16px; align-items: start; }",
    "@media (max-width: 900px) { .layout { grid-template-columns: 1fr; } }",
    ".muted { color: var(--vscode-descriptionForeground); }",
    "button { background: var(--vscode-button-background); color: var(--vscode-button-foreground); border: 1px solid var(--vscode-panel-border); border-radius: 3px; padding: 4px 10px; cursor: pointer; }",
    "button:hover { background: var(--vscode-button-hoverBackground); }",
    "button.small { padding: 1px 7px; }",
    "button.link { background: none; border: none; color: var(--vscode-textLink-foreground); padding: 0 2px; text-align: left; }",
    "button.link:hover { background: none; text-decoration: underline; }",
    "input, select { background: var(--vscode-input-background); color: var(--vscode-input-foreground); border: 1px solid var(--vscode-input-border, var(--vscode-panel-border)); padding: 4px 6px; margin: 2px 0; width: 100%; box-sizing: border-box; }",
    ".tag { background: var(--vscode-badge-background); color: var(--vscode-badge-foreground); border-radius: 10px; margin: 2px; }",
    ".tag.selected { outline: 2px solid var(--vscode-focusBorder); font-weight: bold; }",
    ".badge { background: var(--vscode-badge-background); color: var(--vscode-badge-foreground); border-radius: 8px; padding: 0 6px; margin-left: 6px; font-size: 11px; }",
    ".badge.changed { background: var(--vscode-button-background); color: var(--vscode-button-foreground); }",
    ".badge.feature { background: transparent; border: 1px solid var(--vscode-panel-border); margin-left: 0; margin-right: 4px; }",
    ".test-row, .pack-row { border-bottom: 1px solid var(--vscode-panel-border); padding: 6px 0; display: flex; flex-wrap: wrap; gap: 6px; align-items: baseline; }",
    ".test-head { flex: 1; min-width: 200px; }",
    ".step { display: block; margin-left: 14px; white-space: pre-wrap; font-family: var(--vscode-editor-font-family, monospace); }",
    ".block-head { display: block; font-weight: bold; margin-top: 4px; }",
    ".controls label { display: block; margin-top: 8px; }",
    "#errorBox { color: var(--vscode-errorForeground); border: 1px solid var(--vscode-panel-border); padding: 6px; margin-top: 8px; display: none; }",
    "#packFilterPreview { font-family: monospace; word-break: break-all; }",
    ".actions { display: flex; flex-wrap: wrap; gap: 6px; margin: 8px 0; }",
    "button:disabled { opacity: 0.5; cursor: default; }",
    ".status-badge { border: 1px solid var(--vscode-panel-border); border-radius: 8px; padding: 0 6px; font-size: 11px; font-weight: bold; }",
    ".status-passed { color: var(--vscode-testing-iconPassed, #2ea043); }",
    ".status-failed { color: var(--vscode-testing-iconFailed, #f85149); }",
    ".status-inconclusive { color: var(--vscode-testing-iconQueued, #d29922); }",
    ".status-incomplete { color: var(--vscode-testing-iconQueued, #d29922); }",
    ".status-not_run { color: var(--vscode-descriptionForeground); }",
    ".chip { background: var(--vscode-badge-background); color: var(--vscode-badge-foreground); border-radius: 10px; padding: 2px 8px; margin-right: 4px; }",
    ".chip-passed { color: var(--vscode-testing-iconPassed, #2ea043); }",
    ".chip-failed { color: var(--vscode-testing-iconFailed, #f85149); }",
    ".run-chips { display: flex; flex-wrap: wrap; gap: 4px; margin: 6px 0; }",
    ".run-running { border: 1px solid var(--vscode-panel-border); padding: 6px; margin: 8px 0; }",
    ".run-error { color: var(--vscode-errorForeground); border: 1px solid var(--vscode-errorForeground, var(--vscode-panel-border)); padding: 6px; margin: 8px 0; white-space: pre-wrap; }",
    ".run-error-text { color: var(--vscode-errorForeground); white-space: pre-wrap; }",
    ".run-headline { font-weight: bold; margin: 6px 0; }",
    ".run-row { border-bottom: 1px solid var(--vscode-panel-border); padding: 6px 0; }",
    ".run-head { display: flex; flex-wrap: wrap; gap: 6px; align-items: baseline; }",
    ".run-detail { margin-left: 14px; }",
    ".mono { font-family: var(--vscode-editor-font-family, monospace); white-space: pre-wrap; display: block; margin-left: 14px; }",
    "pre.run-callstack, pre.run-client-output { white-space: pre-wrap; font-family: var(--vscode-editor-font-family, monospace); }",
    "#runStatus { min-height: 1em; }",
    "</style>",
    "</head>",
    "<body>",
    "<h1>ripSide: Test Scenarios</h1>",
    '<div id="stats" class="muted">Загрузка…</div>',
    '<div id="errorBox"></div>',
    '<div class="layout">',
    "<section>",
    "<h2>Отбор тестов</h2>",
    '<div id="tagCloud" aria-label="Облако тегов"></div>',
    '<div class="actions"><button id="resetTagsBtn">Сбросить теги</button><button id="refreshBtn">Обновить</button></div>',
    '<div class="controls">',
    '<label>Codeunit ID <input id="codeunitFilter" placeholder="134000, 134000..134999, 134000|137082 — также для неразмеченных" /></label>',
    '<label>Поиск по сценариям <input id="textQuery" placeholder="Текст: заголовок, шаг GIVEN/WHEN/THEN, тег…" /></label>',
    '<label>Формат <select id="formatFilter"><option value="all">Все</option></select></label>',
    '<label><input type="checkbox" id="changedOnly" style="width:auto"> Только изменённые в ветке</label>',
    "</div>",
    '<div class="actions"><button id="addAllToPack">Добавить все найденные в пакет (+0)</button><button id="resetFiltersBtn">Сбросить фильтры</button></div>',
    '<div id="testList"></div>',
    "</section>",
    "<section>",
    "<h2>Пакет запуска</h2>",
    '<div id="packSummary" class="muted">Методов: 0 · Codeunit-ов: 0</div>',
    '<div>NAV ID-фильтр: <span id="packFilterPreview"></span></div>',
    '<div class="actions">',
    '<label><input type="checkbox" id="selectAllPack" style="width:auto"> Выбрать все / Снять все</label>',
    '<button id="clearPackBtn">Очистить пакет</button>',
    "</div>",
    '<div class="actions">',
    '<button id="runAllBtn">Запустить все (0)</button>',
    '<button id="runSelectedBtn">Запустить выбранные (0)</button>',
    '<button id="copyFilterBtn">Копировать ID-фильтр</button>',
    '<button id="copyPlanBtn">Копировать JSON-план</button>',
    "</div>",
    '<div id="runStatus" class="muted"></div>',
    '<div id="packList"></div>',
    "<h2>Результаты запуска</h2>",
    '<div id="runResults"></div>',
    "</section>",
    "</div>",
    '<script nonce="' + escapeHtml(nonce) + '">',
    script,
    "</script>",
    "</body>",
    "</html>",
  ].join("\n");
}
