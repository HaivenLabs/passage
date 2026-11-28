import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const layout = readFileSync(resolve("app/layout.tsx"), "utf8");
const globals = readFileSync(resolve("app/globals.css"), "utf8");
const dockerfile = readFileSync(resolve("../../Dockerfile"), "utf8");

describe("hosted design tokens", () => {
  it("marks the document as Passage and imports token CSS", () => {
    expect(layout).toContain('data-haiven-product="passage"');
    expect(layout).toMatch(/@haiven\/design-tokens\/css|tokens\.css/);
  });

  it("does not import Google Fonts or keep raw brand hex", () => {
    expect(globals).not.toMatch(/fonts\.googleapis\.com/);
    expect(globals).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
    expect(globals).toMatch(/var\(--hv-/);
  });

  it("copies the design-tokens package manifest before the hosted install", () => {
    const installAt = dockerfile.indexOf(
      "pnpm install --frozen-lockfile --filter @haiven/passage-hosted",
    );
    const copyAt = dockerfile.indexOf("COPY packages/design-tokens/package.json");
    expect(copyAt).toBeGreaterThan(-1);
    expect(installAt).toBeGreaterThan(copyAt);
  });
});
