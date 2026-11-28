import { readdir, readFile } from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const root = path.resolve(import.meta.dirname, "..");

export function validateOpenApiDocument(document) {
  if (document.openapi !== "3.1.0") {
    throw new Error("OpenAPI document must declare version 3.1.0");
  }
  if (!document.info || !document.paths) {
    throw new Error("OpenAPI document must define info and paths");
  }
  for (const ref of collectRefs(document)) {
    if (!ref.startsWith("#/")) continue;
    if (!resolvePointer(document, ref)) {
      throw new Error(`unresolved OpenAPI component reference ${ref}`);
    }
  }
  return document;
}

function collectRefs(node, refs = []) {
  if (Array.isArray(node)) {
    for (const item of node) collectRefs(item, refs);
    return refs;
  }
  if (node && typeof node === "object") {
    for (const [key, value] of Object.entries(node)) {
      if (key === "$ref" && typeof value === "string") refs.push(value);
      else collectRefs(value, refs);
    }
  }
  return refs;
}

function resolvePointer(document, ref) {
  const parts = ref.slice(2).split("/");
  let node = document;
  for (const part of parts) {
    if (!node || typeof node !== "object" || !Object.hasOwn(node, part)) return false;
    node = node[part];
  }
  return true;
}

export async function validateContracts(repoRoot = root) {
  const openapiPath = path.join(
    repoRoot,
    "packages",
    "contracts",
    "openapi",
    "v1",
    "passage.openapi.v1.json",
  );
  const configPath = path.join(repoRoot, "docs", "config.schema.json");
  const migrationsDir = path.join(repoRoot, "backend", "migrations");

  validateOpenApiDocument(JSON.parse(await readFile(openapiPath, "utf8")));

  const config = JSON.parse(await readFile(configPath, "utf8"));
  if (config.$schema !== "https://json-schema.org/draft/2020-12/schema") {
    throw new Error("configuration schema must use JSON Schema 2020-12");
  }
  if (config.type !== "object" || config.additionalProperties !== false) {
    throw new Error("configuration schema must be a closed object");
  }
  for (const required of [
    "environment",
    "http_addr",
    "public_url",
    "database_url",
    "cookie_name",
    "email_provider",
  ]) {
    if (!config.required?.includes(required))
      throw new Error(`configuration schema must require ${required}`);
  }

  const migrationFiles = await readdir(migrationsDir);
  const migrations = new Map();
  for (const name of migrationFiles) {
    const match = /^(\d{6})_[a-z0-9_]+\.(up|down)\.sql$/.exec(name);
    if (!match) throw new Error(`migration filename is not versioned: ${name}`);
    const sides = migrations.get(match[1]) ?? new Set();
    sides.add(match[2]);
    migrations.set(match[1], sides);
  }
  for (const [version, sides] of migrations) {
    if (!sides.has("up") || !sides.has("down"))
      throw new Error(`migration ${version} must have both up and down files`);
  }
  return migrations.size;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const count = await validateContracts();
    console.log(`Contracts and ${count} migration pairs validated.`);
  } catch (error) {
    console.error(`Contract validation failed: ${error.message}`);
    process.exit(1);
  }
}
