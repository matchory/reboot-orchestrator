/**
 * The pages the site publishes, named folder by folder rather than as
 * `**\/*.md`: `docs/` also holds the style guide, the contents page, the
 * maintainer pages and the design specs, which stay on GitHub.
 *
 * A plain module, so `content.config.ts`, `links.ts` (imported by
 * `astro.config.ts`, which cannot load `astro:content`) and the tests share it.
 */
export const docsPattern = [
  "getting-started.md",
  "guides/*.md",
  "cookbook/*.md",
  "reference/*.md",
  "reference/packages/*.md",
  "explanation/*.md",
];

/** Whether a file, relative to `docs/`, is a page the site publishes. */
export const isPublished = (path: string): boolean =>
  /^(getting-started|(guides|cookbook|reference|reference\/packages|explanation)\/[^/]+)\.md$/.test(
    path,
  );
