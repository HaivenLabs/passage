import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

test("passage-go uses the fleet Go version", () => {
  const goMod = readFileSync(path.join(root, "packages", "passage-go", "go.mod"), "utf8");
  assert.match(goMod, /^go 1\.26\s*$/m);
});
