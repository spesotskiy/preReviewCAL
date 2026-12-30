// Pure test-scenario client logic for the VS Code Webview and QuickPick.
// Kept free of vscode runtime imports so everything can be tested in Node.

export const testScenariosMethod = "ripside/testScenarios";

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
  | { type: "runPack"; scope?: TestPackRunScope; singleKey?: string };

export interface TestScenariosStateMessage {
  type: "state";
  response?: TestScenariosResponse;
  pack: TestPackEntry[];
  filter: TestFilterState;
  error?: string;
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
  "let state = { response: null, pack: [], filter: { selectedTags: [], format: 'all', includeUntagged: false }, error: '' };",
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
  "  const allChecked = document.getElementById('selectAllPack');",
  "  allChecked.checked = entries.length > 0 && checkedCount === entries.length;",
  "  if (entries.length === 0) { list.appendChild(el('div', 'muted', 'Пакет пуст. Добавляйте тесты кнопками «+» или «Добавить все найденные в пакет».')); return; }",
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
  "    const run = el('button', 'small', '▶'); run.title = 'Запустить один';",
  "    run.addEventListener('click', function () { post({ type: 'runPack', scope: 'single', singleKey: entry.key }); });",
  "    row.appendChild(run);",
  "    const remove = el('button', 'small', '×'); remove.title = 'Убрать из пакета';",
  "    remove.addEventListener('click', function () { post({ type: 'removeFromPack', key: entry.key }); });",
  "    row.appendChild(remove);",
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
  "function render() { renderHeader(); renderTagCloud(); renderFormats(); renderTests(); renderPack(); }",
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
    '<div id="packList"></div>',
    "</section>",
    "</div>",
    '<script nonce="' + escapeHtml(nonce) + '">',
    script,
    "</script>",
    "</body>",
    "</html>",
  ].join("\n");
}
