import { getCollection } from "astro:content";
import { resolve } from "node:path";

export const docsDir = resolve("../docs");
export async function getDocPaths() {
  return getCollection("docs");
}
