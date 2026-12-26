export const navDbScheme = "prereviewcal-navdb";

export interface NavDbUriLike {
  readonly scheme: string;
  readonly path: string;
  readonly query: string;
  toString(): string;
}

export interface NavDbUriComponents {
  scheme: string;
  path: string;
  query: string;
}

export type NavDbUriBuilder<T extends NavDbUriLike = NavDbUriLike> = (
  components: NavDbUriComponents,
) => T;

export interface NavDbDisposable {
  dispose(): unknown;
}

export type NavDbEvent<T> = (
  listener: (e: T) => unknown,
  thisArgs?: unknown,
  disposables?: NavDbDisposable[],
) => NavDbDisposable;

export interface NavDbEventEmitter<T> {
  readonly event: NavDbEvent<T>;
  fire(data: T): void;
  dispose?(): unknown;
}

export interface NavDbContentProvider<T extends NavDbUriLike = NavDbUriLike> {
  readonly onDidChange: NavDbEvent<T>;
  setContent(uri: T, text: string): void;
  deleteUri(uri: NavDbUriLike): void;
  provideTextDocumentContent(uri: NavDbUriLike): string;
  clear(): void;
  dispose(): void;
}

// Drop cached virtual document text when the editor closes its tab.
export function handleNavDbDocumentClosed(
  provider: Pick<NavDbContentProvider, "deleteUri">,
  document: { uri: NavDbUriLike },
): void {
  if (document.uri.scheme !== navDbScheme) {
    return;
  }
  provider.deleteUri(document.uri);
}

function createDefaultEmitter<T>(): NavDbEventEmitter<T> {
  const listeners = new Set<(e: T) => unknown>();
  return {
    event: (listener) => {
      listeners.add(listener);
      return {
        dispose: () => {
          listeners.delete(listener);
        },
      };
    },
    fire: (data) => {
      for (const listener of [...listeners]) {
        listener(data);
      }
    },
    dispose: () => {
      listeners.clear();
    },
  };
}

export function buildNavDbUri<T extends NavDbUriLike = NavDbUriLike>(
  uriBuilder: NavDbUriBuilder<T>,
  objectType: string,
  objectId: number,
  sourceUri: string,
): T {
  return uriBuilder({
    scheme: navDbScheme,
    path: `/${objectType} ${objectId} (NAV DB).txt`,
    query: `src=${encodeURIComponent(sourceUri)}`,
  });
}

// Virtual document for NAV Sync diff sides (NAV DB, base, or empty file).
export function buildNavSyncUri<T extends NavDbUriLike = NavDbUriLike>(
  uriBuilder: NavDbUriBuilder<T>,
  label: string,
  objectType: string,
  objectId: number,
  sourceUri: string,
): T {
  return uriBuilder({
    scheme: navDbScheme,
    path: `/${objectType} ${objectId} (${label}).txt`,
    query: `src=${encodeURIComponent(sourceUri)}&navSync=1`,
  });
}

export function createNavDbContentProvider<T extends NavDbUriLike = NavDbUriLike>(
  eventEmitterFactory?: () => NavDbEventEmitter<T>,
): NavDbContentProvider<T> {
  const contents = new Map<string, string>();
  const emitter = eventEmitterFactory ? eventEmitterFactory() : createDefaultEmitter<T>();

  return {
    onDidChange: emitter.event,

    setContent(uri: T, text: string): void {
      contents.set(uri.toString(), text);
      emitter.fire(uri);
    },

    deleteUri(uri: NavDbUriLike): void {
      contents.delete(uri.toString());
    },

    provideTextDocumentContent(uri: NavDbUriLike): string {
      return contents.get(uri.toString()) ?? "";
    },

    clear(): void {
      contents.clear();
    },

    dispose(): void {
      contents.clear();
      emitter.dispose?.();
    },
  };
}
