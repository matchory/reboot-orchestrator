# The documentation website

The site at <https://matchory.github.io/reboot-orchestrator/>, built with Astro from the pages in
[`../docs/`](../docs/README.md). It started as a copy of the site of
[matchory/tslink](https://github.com/matchory/tslink) at
`4af33a0ffc377f3fdd40efd2acc948976179aa2e`; nothing ties the two together since.

```sh
pnpm install
pnpm dev          # http://localhost:4321/reboot-orchestrator/
pnpm build        # into dist/, with the search index
pnpm check-links  # every link in dist/ and in the repository's Markdown
```

Which files under `docs/` are published is set in `src/lib/published.ts`; the sidebar, in
`src/lib/navigation.ts`, must list each of them once (`node --test scripts/navigation.test.ts`).
