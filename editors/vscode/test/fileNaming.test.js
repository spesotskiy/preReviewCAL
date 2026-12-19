const test = require("node:test");
const assert = require("node:assert/strict");

const { parseFileNaming } = require("../out/fileNaming.js");

test("defaults match standard exported NAV names", () => {
  const naming = parseFileNaming(undefined);

  assert.equal(naming.extension, ".txt");
  assert.equal(naming.matches("t32 - Item Ledger Entry.txt"), true);
  assert.equal(naming.matches("p38 - Item Ledger Entries.txt"), true);
  assert.equal(naming.matches("r50020 - Inventory Valuation.txt"), true);
  assert.equal(naming.matches("c50010 - Sales Helper.txt"), true);
  assert.equal(naming.matches("x50000 - Export Items.txt"), true);
  assert.equal(naming.matches("q50030 - Open Entries.txt"), true);
  assert.equal(naming.matches("m1090 - Company.txt"), true);
  assert.equal(naming.matches("f18 - Customer Card.txt"), true);
  assert.equal(naming.matches("d18 - Customer Data.txt"), true);
  assert.equal(naming.matches("dir/sub/t32 - Item Ledger Entry.txt"), true);
  assert.equal(naming.matches("dir\\sub\\t32 - Item Ledger Entry.txt"), true);
  assert.equal(naming.matches("t001 - Leading Zeroes.txt"), true);
});

test("matching is case-insensitive", () => {
  const naming = parseFileNaming({});

  assert.equal(naming.matches("T32 - ITEM LEDGER ENTRY.TXT"), true);
  assert.equal(naming.matches("P38 - Item Ledger Entries.TxT"), true);
});

test("defaults reject wrong ids, prefixes, names and other extensions", () => {
  const naming = parseFileNaming({});

  assert.equal(naming.matches("t - Missing Id.txt"), false);
  assert.equal(naming.matches("tX2 - Non Numeric Id.txt"), false);
  assert.equal(naming.matches("z32 - Unknown Prefix.txt"), false);
  assert.equal(naming.matches("t32 - .txt"), false);
  assert.equal(naming.matches("t32 - No Extension"), false);
  assert.equal(naming.matches("t32 - Customer.txt.bak"), false);
  assert.equal(naming.matches("t32 - Customer.cal"), false);
  assert.equal(naming.matches("t32 - Customer.CAL"), false);
  assert.equal(naming.matches("notes.txt"), false);
  assert.equal(naming.matches("notes.cal"), false);
  assert.equal(naming.matches("plain text.txt"), false);
  assert.equal(naming.matches(""), false);
});

test("custom typePrefixes overlay defaults partially", () => {
  const naming = parseFileNaming({
    typePrefixes: {
      Table: "TAB",
      Custom: "zz",
      Page: "",
    },
  });

  assert.equal(naming.extension, ".txt");
  assert.equal(naming.matches("TAB32 - Customer.txt"), true);
  assert.equal(naming.matches("tab32 - Customer.txt"), true);
  assert.equal(naming.matches("t32 - Customer.txt"), false);
  assert.equal(naming.matches("zz7 - Custom Object.txt"), true);
  assert.equal(naming.matches("p38 - Customers.txt"), false);
  assert.equal(naming.matches("c50010 - Still Default.txt"), true);
});

test("typePrefixes keys are overlaid case-insensitively", () => {
  const naming = parseFileNaming({
    typePrefixes: { table: "tab" },
  });

  assert.equal(naming.matches("tab32 - Customer.txt"), true);
  assert.equal(naming.matches("t32 - Customer.txt"), false);
  assert.equal(naming.matches("p38 - Customers.txt"), true);
});

test("custom template with a new extension and special literal characters", () => {
  const naming = parseFileNaming({
    template: "[{prefix}] ({id}) - {name} (v1.0) +$.NAVOBJ",
  });

  assert.equal(naming.extension, ".navobj");
  assert.equal(naming.matches("[T] (18) - Customer (v1.0) +$.navobj"), true);
  assert.equal(naming.matches("[t] (18) - CUSTOMER (V1.0) +$.NAVOBJ"), true);
  assert.equal(naming.matches("t18 - Customer.navobj"), false);
  assert.equal(naming.matches("[t] (18) - Customer (v1.0) +$.txt"), false);
  assert.equal(naming.matches("[t] (18) - Customer (v1.0) +$.navobj.bak"), false);
  assert.equal(naming.matches("[t] (18) - Customer (v1.0) +$xnavobj"), false);
});

test("the reported extension is only the last extension of the template", () => {
  const naming = parseFileNaming({
    template: "{prefix}{id} - {name}.tar.gz",
  });

  assert.equal(naming.extension, ".gz");
  assert.equal(naming.matches("t32 - Archive.tar.gz"), true);
  assert.equal(naming.matches("t32 - Archive.tar.GZ"), true);
  assert.equal(naming.matches("t32 - Archive.gz"), false);
  assert.equal(naming.matches("t32 - Archive.tar.txt"), false);
});

test("a different configured extension rejects .txt and .cal files", () => {
  const jsonNaming = parseFileNaming({
    template: "{prefix}_{id}_{name}.json",
  });
  assert.equal(jsonNaming.extension, ".json");
  assert.equal(jsonNaming.matches("t_18_Customer.json"), true);
  assert.equal(jsonNaming.matches("t_18_Customer.txt"), false);
  assert.equal(jsonNaming.matches("t_18_Customer.cal"), false);
});

test("{type} accepts only known NAV types", () => {
  const naming = parseFileNaming({
    template: "{type} {id} - {name}.txt",
  });

  assert.equal(naming.extension, ".txt");
  for (const type of [
    "Table",
    "Page",
    "Report",
    "Codeunit",
    "XMLport",
    "Query",
    "MenuSuite",
    "Form",
    "Dataport",
  ]) {
    assert.equal(naming.matches(`${type} 32 - Object Name.txt`), true, type);
    assert.equal(naming.matches(`${type.toUpperCase()} 32 - Object Name.txt`), true, type);
  }
  assert.equal(naming.matches("table 32 - Customer.txt"), true);
  assert.equal(naming.matches("Widget 32 - Customer.txt"), false);
  assert.equal(naming.matches("TableX 32 - Customer.txt"), false);
  assert.equal(naming.matches("t32 - Customer.txt"), false);
});

test("template literals are not interpreted as regular expressions", () => {
  const naming = parseFileNaming({
    template: "{prefix}{id} - {name} (x)*.+.txt",
  });

  assert.equal(naming.extension, ".txt");
  assert.equal(naming.matches("t1 - Foo (x)*.+.txt"), true);
  assert.equal(naming.matches("t1 - Foo (x)*.+.TXT"), true);
  assert.equal(naming.matches("t1 - Foo (x)xx.+.txt"), false);
  assert.equal(naming.matches("t1 - Foo (x)*aa.txt"), false);
});

test("many {name} placeholders match safely without regexp backtracking", () => {
  const naming = parseFileNaming({
    template: "{prefix}{id} {name}{name}{name}{name}{name}{name}{name}{name}.txt",
  });

  assert.equal(naming.extension, ".txt");
  assert.equal(naming.matches("t1 abcdefgh.txt"), true);
  assert.equal(naming.matches("t1 abcdefg.txt"), false);
  assert.equal(
    naming.matches(`t1 ${"a".repeat(200)}.txt`),
    true,
  );
});

test("missing, incomplete or damaged config falls back to defaults", () => {
  const invalidValues = [
    undefined,
    null,
    "broken",
    42,
    [],
    {},
    { template: "" },
    { template: 123 },
    { template: null },
    { template: "{prefix}{id} - {name}" },
    { template: "{prefix}{id} - {name}." },
    { template: "{prefix}{id} - {name}.{type}" },
    { template: "{prefix}{id} - {name}.bad ext" },
    { template: "readme.txt" },
    { template: "{id} - {name}.txt" },
    { template: "{prefix} - {name}.txt" },
    { typePrefixes: null },
    { typePrefixes: [] },
    { typePrefixes: "bad" },
    { typePrefixes: { Table: 123 } },
  ];

  for (const value of invalidValues) {
    const naming = parseFileNaming(value);
    assert.equal(naming.extension, ".txt", JSON.stringify(value));
    assert.equal(
      naming.matches("t32 - Item Ledger Entry.txt"),
      true,
      JSON.stringify(value),
    );
    assert.equal(
      naming.matches("t32 - Item Ledger Entry.cal"),
      false,
      JSON.stringify(value),
    );
  }
});

test("a damaged template still keeps valid custom prefixes", () => {
  const naming = parseFileNaming({
    template: "{prefix}{id} - {name}",
    typePrefixes: { Table: "tab" },
  });

  assert.equal(naming.extension, ".txt");
  assert.equal(naming.matches("tab32 - Customer.txt"), true);
  assert.equal(naming.matches("t32 - Customer.txt"), false);
});
