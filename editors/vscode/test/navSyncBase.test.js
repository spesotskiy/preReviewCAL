const assert = require("node:assert/strict");
const { test } = require("node:test");
const {
  baseSelectionToParams,
  buildNavSyncBaseQuickPickItems,
  createMemoryBaseStore,
  createWorkspaceStateBaseStore,
  formatNavSyncBaseName,
  navSyncBaseStorageKey,
  parseNavSyncBaseSelection,
  sameNavSyncBaseSelection,
  serializeNavSyncBaseSelection,
} = require("../out/navSyncBase.js");

const branch = (name, ref, remote = false) => ({ ref, name, remote });
const refs = (over = {}) => ({
  configuredRef: "refs/heads/main",
  autoRef: "main",
  branches: [
    branch("main", "refs/heads/main"),
    branch("A", "refs/heads/A"),
    branch("feature/slash", "refs/heads/feature/slash"),
    branch("origin/main", "refs/remotes/origin/main", true),
  ],
  ...over,
});

const project = { kind: "project" };
const auto = { kind: "auto" };
const refSelection = (ref) => ({ kind: "ref", ref });

test("base names and selection params use full refs and explicit auto mode", () => {
  assert.equal(formatNavSyncBaseName("refs/heads/main"), "main");
  assert.equal(formatNavSyncBaseName("refs/heads/feature/slash"), "feature/slash");
  assert.equal(formatNavSyncBaseName("refs/remotes/origin/release/stable"), "origin/release/stable");
  assert.equal(formatNavSyncBaseName("main"), "main");
  assert.equal(formatNavSyncBaseName(""), "");
  assert.equal(formatNavSyncBaseName(undefined), "");

  assert.deepEqual(baseSelectionToParams(project), {});
  assert.deepEqual(baseSelectionToParams(auto), { autoBase: true });
  assert.deepEqual(baseSelectionToParams(refSelection("refs/heads/A")), {
    baseRef: "refs/heads/A",
  });

  assert.equal(sameNavSyncBaseSelection(project, { kind: "project" }), true);
  assert.equal(sameNavSyncBaseSelection(auto, project), false);
  assert.equal(sameNavSyncBaseSelection(refSelection("refs/heads/A"), refSelection("refs/heads/A")), true);
  assert.equal(sameNavSyncBaseSelection(refSelection("refs/heads/A"), refSelection("refs/heads/main")), false);
});

test("base selection serialization and storage persist per workspace URI", async () => {
  const values = new Map();
  const storage = {
    get: (key) => values.get(key),
    update: (key, value) => {
      if (value === undefined) {
        values.delete(key);
      } else {
        values.set(key, value);
      }
    },
  };
  const store = createWorkspaceStateBaseStore(storage);
  const worktreeA = "file:///C:/work/main-a";
  const worktreeB = "file:///C:/work/main-b";

  assert.equal(store.get(worktreeA).kind, "project");
  await store.set(worktreeA, refSelection("refs/heads/A"));
  await store.set(worktreeB, auto);

  // A fresh store over the same VS Code workspaceState simulates a reload.
  const reloaded = createWorkspaceStateBaseStore(storage);
  assert.deepEqual(reloaded.get(worktreeA), refSelection("refs/heads/A"));
  assert.deepEqual(reloaded.get(worktreeB), auto);
  assert.deepEqual(reloaded.get("file:///C:/work/other"), project);
  assert.equal(navSyncBaseStorageKey(worktreeA).includes(worktreeA), true);
  assert.notEqual(navSyncBaseStorageKey(worktreeA), navSyncBaseStorageKey(worktreeB));

  // Returning to the project setting removes the override instead of leaving stale state.
  await reloaded.set(worktreeA, project);
  assert.equal(values.has(navSyncBaseStorageKey(worktreeA)), false);
  assert.deepEqual(reloaded.get(worktreeA), project);
  assert.deepEqual(reloaded.get(worktreeB), auto);

  const memory = createMemoryBaseStore({ [worktreeA]: JSON.stringify({ kind: "auto" }) });
  assert.deepEqual(memory.get(worktreeA), auto);
  assert.deepEqual(memory.get(worktreeB), project);
});

test("negative: missing or damaged persisted selection falls back only to project default", () => {
  assert.deepEqual(parseNavSyncBaseSelection(undefined), project);
  assert.deepEqual(parseNavSyncBaseSelection(""), project);
  assert.deepEqual(parseNavSyncBaseSelection("{broken"), project);
  assert.deepEqual(parseNavSyncBaseSelection("42"), project);
  assert.deepEqual(parseNavSyncBaseSelection(JSON.stringify({ kind: "ref", ref: "" })), project);
  assert.deepEqual(parseNavSyncBaseSelection(JSON.stringify({ kind: "ref", ref: 7 })), project);
  assert.deepEqual(parseNavSyncBaseSelection(JSON.stringify({ kind: "unknown" })), project);
  assert.equal(serializeNavSyncBaseSelection(project), undefined);
});

test("quick pick exposes Auto, project setting, local/remote branches and current selection", () => {
  const items = buildNavSyncBaseQuickPickItems(refs(), project);
  const labels = items.map((item) => item.label);
  assert.deepEqual(labels, [
    "Auto (main)",
    "Project setting (main)",
    "main",
    "A",
    "feature/slash",
    "origin/main",
  ]);
  assert.equal(items[0].description, "Repository default branch");
  assert.equal(items[1].picked, true);
  assert.match(items[1].description, /Current/);
  assert.equal(items[2].picked, false);
  assert.equal(items[2].description, "local");
  assert.equal(items[2].detail, "refs/heads/main");
  assert.equal(items[4].label, "feature/slash");
  assert.equal(items[5].description, "remote");
  assert.equal(items[5].detail, "refs/remotes/origin/main");
  assert.equal(items.filter((item) => item.picked).length, 1);

  const currentRef = buildNavSyncBaseQuickPickItems(refs({ configuredRef: "" }), refSelection("refs/heads/feature/slash"));
  assert.equal(currentRef.some((item) => item.label.startsWith("Project setting")), false);
  const selected = currentRef.filter((item) => item.picked);
  assert.equal(selected.length, 1);
  assert.equal(selected[0].label, "feature/slash");
  assert.equal(selected[0].description, "Current · local");
  assert.deepEqual(currentRef[0].baseSelection, project);

  const autoItems = buildNavSyncBaseQuickPickItems(refs(), auto);
  const unresolved = buildNavSyncBaseQuickPickItems(refs({ autoRef: "" }), project);
  assert.equal(unresolved[0].label, "Auto (unavailable)");
  assert.ok(unresolved.some(item => item.label === "A"));
  assert.equal(autoItems.find((item) => item.label.startsWith("Auto")).picked, true);
  assert.deepEqual(autoItems.find((item) => item.label.startsWith("Auto")).baseSelection, auto);

  for (const item of items) {
    assert.ok(item.baseSelection);
    if (item.baseSelection.kind === "ref") {
      assert.equal(typeof item.baseSelection.ref, "string");
      assert.equal(item.baseSelection.ref.startsWith("refs/"), true);
    }
  }
});

test("negative: a missing selected branch stays visible and is never silently replaced", () => {
  const items = buildNavSyncBaseQuickPickItems(
    refs(),
    refSelection("refs/heads/deleted"),
  );
  const missing = items.find((item) => item.label === "deleted");
  assert.ok(missing);
  assert.equal(missing.description, "Current · unavailable");
  assert.equal(missing.detail, "refs/heads/deleted");
  assert.equal(missing.picked, true);
  assert.equal(items.filter((item) => item.picked).length, 1);
  assert.equal(
    items.some((item) => item.label === "main" && item.picked),
    false,
  );
});
