import { glob } from "astro/loaders";
import { z } from "astro/zod";
import { defineCollection } from "astro:content";
import { docsPattern } from "./lib/published.ts";

const docs = defineCollection({
  loader: glob({ pattern: docsPattern, base: "../docs" }),
  schema: z.object({
    title: z.string(),
    description: z.string(),
    category: z.enum(["tutorial", "guide", "reference", "explanation"]),
    tags: z.array(z.string()),
  }),
});

export const collections = { docs };
