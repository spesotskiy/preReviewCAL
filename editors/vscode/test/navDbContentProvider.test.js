const assert = require("node:assert/strict");
const { test } = require("node:test");
const {
  buildNavSyncUri,
  createNavDbContentProvider,
  handleNavDbDocumentClosed,
  navDbScheme,
} = require("../out/navDbContentProvider.js");

function uriBuilder(components) {
  return {
    ...components,
    toString: () => `${components.scheme}:${components.path}?${components.query}`,
  };
}

test("closing a prereviewcal-navdb document clears cached content and ignores other schemes", () => {
  const provider = createNavDbContentProvider();
  const virtualUri = buildNavSyncUri(
    uriBuilder,
    "NAV DB",
    "Codeunit",
    1,
    "file:///C:/work/orders",
  );
  assert.equal(virtualUri.scheme, navDbScheme);
  provider.setContent(virtualUri, "DB TEXT");
  assert.equal(provider.provideTextDocumentContent(virtualUri), "DB TEXT");

  const deleted = [];
  const spyProvider = {
    deleteUri: (uri) => deleted.push(uri),
  };
  const unrelated = {
    scheme: "file",
    path: "/C:/work/orders/src/codeunit1.txt",
    query: "",
    toString: () => "file:///C:/work/orders/src/codeunit1.txt",
  };
  handleNavDbDocumentClosed(spyProvider, { uri: unrelated });
  assert.equal(deleted.length, 0);
  handleNavDbDocumentClosed(provider, { uri: unrelated });
  assert.equal(provider.provideTextDocumentContent(virtualUri), "DB TEXT");

  handleNavDbDocumentClosed(spyProvider, { uri: virtualUri });
  assert.deepEqual(deleted, [virtualUri]);
  handleNavDbDocumentClosed(provider, { uri: virtualUri });
  assert.equal(provider.provideTextDocumentContent(virtualUri), "");
});
