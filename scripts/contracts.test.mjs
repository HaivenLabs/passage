import assert from "node:assert/strict";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { validateOpenApiDocument, validateContracts } from "./validate-contracts.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const contractPath = path.join(
  root,
  "packages",
  "contracts",
  "openapi",
  "v1",
  "passage.openapi.v1.json",
);

test("canonical OpenAPI contract is versioned JSON", async () => {
  const document = JSON.parse(await readFile(contractPath, "utf8"));
  assert.equal(document.openapi, "3.1.0");
  await validateContracts(root);
  await assert.rejects(readFile(path.join(root, "packages", "contracts", "openapi.yaml")), {
    code: "ENOENT",
  });
});

test("rejects a dangling component ref", async () => {
  const dir = await mkdtemp(path.join(os.tmpdir(), "passage-contract-"));
  const file = path.join(dir, "broken.openapi.json");
  await writeFile(
    file,
    JSON.stringify({
      openapi: "3.0.0",
      info: { title: "broken", version: "0.0.0" },
      paths: {
        "/example": {
          get: {
            responses: {
              200: {
                description: "ok",
                content: {
                  "application/json": { schema: { $ref: "#/components/schemas/Missing" } },
                },
              },
            },
          },
        },
      },
      components: { schemas: {} },
    }),
  );
  await assert.rejects(
    async () => validateOpenApiDocument(JSON.parse(await readFile(file, "utf8"))),
    /unresolved|3\.1\.0/,
  );
  await rm(dir, { recursive: true });
});
