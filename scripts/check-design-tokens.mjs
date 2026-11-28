import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const localDir = path.join(repoRoot, "packages", "design-tokens", "src");
const centralDir = path.resolve(repoRoot, "..", "haiven", "packages", "design-tokens", "src");

for (const name of ["tokens.json", "tokens.css"]) {
  const local = path.join(localDir, name);
  if (!existsSync(local)) {
    console.error(`Missing vendored design token file: ${local}`);
    process.exit(1);
  }
  const central = path.join(centralDir, name);
  if (!existsSync(central)) continue;
  if (readFileSync(local, "utf8") !== readFileSync(central, "utf8")) {
    console.error(`${name} does not match the central Haiven design tokens.`);
    process.exit(1);
  }
}

console.log("Vendored design tokens match the available Haiven source.");
