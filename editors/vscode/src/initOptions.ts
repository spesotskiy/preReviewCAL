// Builds LSP initializationOptions from explicitly set VS Code settings.
// The package.json default must not mask .prereviewcal.json values, so only
// settings the user actually set are forwarded to the language server.

export function inspectExplicitSetting<T>(
  inspected: { globalValue?: T; workspaceValue?: T; workspaceFolderValue?: T } | undefined,
): T | undefined {
  return inspected?.workspaceFolderValue ?? inspected?.workspaceValue ?? inspected?.globalValue;
}

export function buildInitializationOptions(settings: {
  showFormatDiagnostics?: boolean;
  formatGroupThreshold?: number;
}): Record<string, unknown> {
  const options: Record<string, unknown> = {};
  if (settings.showFormatDiagnostics !== undefined) {
    options.showFormatDiagnostics = settings.showFormatDiagnostics;
  }
  const threshold = settings.formatGroupThreshold;
  if (
    typeof threshold === "number" &&
    Number.isInteger(threshold) &&
    threshold >= 0
  ) {
    options.formatGroupThreshold = threshold;
  }
  return options;
}
