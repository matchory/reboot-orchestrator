import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { join, relative } from "node:path";
import { test } from "node:test";
import { sidebarGroups } from "../src/lib/navigation.ts";
import { docsPattern, isPublished } from "../src/lib/published.ts";

const docs = join(import.meta.dirname, "../../docs");

function published(): string[] {
  const out: string[] = [];
  const walk = (dir: string) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = join(dir, entry.name);
      if (entry.isDirectory()) walk(path);
      else if (isPublished(relative(docs, path)))
        out.push(relative(docs, path).replace(/\.md$/, ""));
    }
  };
  walk(docs);
  return out.sort();
}

test("navigation covers every published page exactly once", () => {
  const slugs = sidebarGroups.flatMap((g) => g.items.map((i) => i.slug));
  assert.deepEqual([...slugs].sort(), published());
  assert.equal(new Set(slugs).size, slugs.length, "a page is listed twice");
});

test("specs, the style guide and maintainer pages are not published", () => {
  for (const path of ["specs/x.md", "STYLE.md", "README.md", "releasing.md"]) {
    assert.equal(isPublished(path), false, path);
  }
  for (const path of [
    "getting-started.md",
    "guides/a.md",
    "cookbook/a.md",
    "reference/a.md",
    "reference/packages/a.md",
    "explanation/a.md",
  ]) {
    assert.equal(isPublished(path), true, path);
  }
});

test("every pattern publishes something, and only what it names", () => {
  for (const pattern of docsPattern) {
    const sample = pattern.replaceAll("*", "x");
    assert.equal(isPublished(sample), true, pattern);
    assert.equal(isPublished(sample.replace(/\.md$/, ".txt")), false, pattern);
  }
  assert.equal(isPublished("cookbook/deep/x.md"), false);
});
