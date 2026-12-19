import * as path from "node:path";

export interface FileNaming {
  extension: string;
  matches(filename: string): boolean;
}

// Mirror config.Default().FileNaming so detection works before the LSP starts.
const defaultStem = "{prefix}{id} - {name}";
const defaultExtension = ".txt";
const defaultPrefixes = {
  Table: "t", Page: "p", Report: "r", Codeunit: "c", XMLport: "x",
  Query: "q", MenuSuite: "m", Form: "f", Dataport: "d",
};
const types = Object.keys(defaultPrefixes).map(type => type.toLowerCase());

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function parseFileNaming(value: unknown): FileNaming {
  const raw = isRecord(value) ? value : {};
  const byType = new Map(Object.entries(defaultPrefixes).map(([key, prefix]) => [key.toLowerCase(), prefix]));
  if (isRecord(raw.typePrefixes)) {
    for (const [type, prefix] of Object.entries(raw.typePrefixes)) {
      if (type && typeof prefix === "string") {
        byType.set(type.toLowerCase(), prefix.toLowerCase());
      }
    }
  }
  const prefixes = [...new Set(byType.values())].filter(Boolean);

  const template = typeof raw.template === "string" ? raw.template : "";
  const suffix = path.extname(template).toLowerCase();
  const usable = /^\.[\p{L}\p{N}][\p{L}\p{N}_-]*$/u.test(suffix);
  const extension = usable ? suffix : defaultExtension;
  const hasIdentity = template.includes("{id}") && (template.includes("{prefix}") || template.includes("{type}"));
  const pattern = usable && hasIdentity ? template : defaultStem + extension;
  const parts = pattern.split(/(\{(?:prefix|type|id|name)\})/).filter(Boolean);

  return {
    extension,
    matches(filename) {
      const base = path.win32.basename(filename).toLowerCase();
      return base.endsWith(extension) && matchParts(parts, prefixes, base);
    },
  };
}

// Track reachable positions after each part. Literal text never becomes regex,
// and repeated variable-length placeholders cannot cause exponential backtracking.
function matchParts(parts: string[], prefixes: string[], input: string): boolean {
  let positions = new Set([0]);
  for (const part of parts) {
    const next = new Set<number>();
    if (part === "{name}" || part === "{id}") {
      // Consume at least one character, then keep extending the current match.
      for (let i = 0; i < input.length; i++) {
        if ((positions.has(i) || next.has(i)) && (part === "{name}" || /[0-9]/.test(input[i]))) {
          next.add(i + 1);
        }
      }
    } else {
      const choices = part === "{prefix}" ? prefixes : part === "{type}" ? types : [part.toLowerCase()];
      for (const pos of positions) {
        for (const literal of choices) {
          if (input.startsWith(literal, pos)) {
            next.add(pos + literal.length);
          }
        }
      }
    }
    if (next.size === 0) {
      return false;
    }
    positions = next;
  }
  return positions.has(input.length);
}
