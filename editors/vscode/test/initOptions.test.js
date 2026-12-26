const { test } = require("node:test");
const assert = require("node:assert/strict");
const { buildInitializationOptions, inspectExplicitSetting } = require("../out/initOptions.js");

test("empty input returns empty initializationOptions", () => {
  assert.deepEqual(buildInitializationOptions({}), {});
});

test("showFormatDiagnostics true and explicit false are preserved", () => {
  assert.deepEqual(buildInitializationOptions({ showFormatDiagnostics: true }), {
    showFormatDiagnostics: true,
  });
  assert.deepEqual(buildInitializationOptions({ showFormatDiagnostics: false }), {
    showFormatDiagnostics: false,
  });
});

test("formatGroupThreshold 0, 5 and 12 are preserved", () => {
  for (const value of [0, 5, 12]) {
    assert.deepEqual(buildInitializationOptions({ formatGroupThreshold: value }), {
      formatGroupThreshold: value,
    });
  }
});

test("both fields together are preserved", () => {
  assert.deepEqual(
    buildInitializationOptions({ showFormatDiagnostics: true, formatGroupThreshold: 5 }),
    { showFormatDiagnostics: true, formatGroupThreshold: 5 },
  );
  assert.deepEqual(
    buildInitializationOptions({ showFormatDiagnostics: false, formatGroupThreshold: 0 }),
    { showFormatDiagnostics: false, formatGroupThreshold: 0 },
  );
});

test("invalid formatGroupThreshold values are excluded", () => {
  for (const value of [-1, 2.5, Number.NaN, undefined]) {
    assert.deepEqual(buildInitializationOptions({ formatGroupThreshold: value }), {});
    assert.deepEqual(
      buildInitializationOptions({ showFormatDiagnostics: true, formatGroupThreshold: value }),
      { showFormatDiagnostics: true },
    );
  }
});

test("inspectExplicitSetting prefers workspaceFolderValue over workspaceValue over globalValue", () => {
  assert.equal(
    inspectExplicitSetting({ workspaceFolderValue: 1, workspaceValue: 2, globalValue: 3 }),
    1,
  );
  assert.equal(inspectExplicitSetting({ workspaceValue: 2, globalValue: 3 }), 2);
  assert.equal(inspectExplicitSetting({ globalValue: 3 }), 3);
});

test("inspectExplicitSetting ignores defaultValue", () => {
  assert.equal(inspectExplicitSetting({ defaultValue: 5 }), undefined);
  assert.equal(inspectExplicitSetting(undefined), undefined);
  assert.equal(inspectExplicitSetting({}), undefined);
});

test("inspectExplicitSetting preserves falsy false and 0", () => {
  assert.equal(
    inspectExplicitSetting({ workspaceFolderValue: false, workspaceValue: true, globalValue: true }),
    false,
  );
  assert.equal(
    inspectExplicitSetting({ workspaceValue: 0, globalValue: 5 }),
    0,
  );
  assert.equal(
    inspectExplicitSetting({ workspaceFolderValue: 0, workspaceValue: 12, globalValue: 5 }),
    0,
  );
  assert.equal(inspectExplicitSetting({ globalValue: false }), false);
  assert.equal(inspectExplicitSetting({ globalValue: 0 }), 0);
});
