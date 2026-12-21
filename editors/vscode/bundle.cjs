const fs = require("node:fs");
const path = require("node:path");
const { isBuiltin } = require("node:module");
const esbuild = require("esbuild");

const result = esbuild.buildSync({
  entryPoints: ["src/extension.ts"],
  outfile: "out/extension.js",
  platform: "node",
  target: "node18",
  format: "cjs",
  external: ["vscode"],
  bundle: true,
  minify: true,
  metafile: true,
});

// Only Node.js and the VS Code host can supply modules outside the VSIX.
for (const dependency of result.metafile.outputs["out/extension.js"].imports) {
  if (dependency.path !== "vscode" && !isBuiltin(dependency.path)) {
    throw new Error("Unbundled dependency: " + dependency.path);
  }
}

// Preserve the licenses of packages actually included in the bundle.
const packages = new Set();
for (const input of Object.keys(result.metafile.inputs)) {
  const match = input.match(/^(.+\/)?node_modules\/(?:@[^/]+\/)?[^/]+/);
  if (match) packages.add(match[0]);
}
const notices = [...packages].sort().map(dir => {
  const { name, version } = JSON.parse(fs.readFileSync(path.join(dir, "package.json"), "utf8"));
  const license = fs.readdirSync(dir).find(file => /^license(\.(md|txt))?$/i.test(file));
  if (!license) throw new Error("Missing license for " + name);
  return name + " " + version + "\n\n" + fs.readFileSync(path.join(dir, license), "utf8").trim();
});
fs.writeFileSync("out/ThirdPartyNotices.txt", notices.join("\n\n") + "\n");
