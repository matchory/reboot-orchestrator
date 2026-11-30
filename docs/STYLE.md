# Documentation style

This guide is for anyone writing `README.md` or a page in `docs/`, whether you're a person or an agent. The pages
are published at <https://matchory.github.io/reboot-orchestrator/> and read on GitHub, so they have to work in both places.

## Voice

Write the way an experienced colleague explains something at a whiteboard: directly, precisely, and without padding.

- **Talk to the reader.** Use "you" and the present tense: "You set a maintenance window", not "The user
  configures a maintenance window". Contractions are fine.
- **Lead with what the reader wants.** Open a page or section with the outcome or the answer, then the details.
  Nobody needs "This page describes…" first.
- **Give the reason with the fact.** "A restore must wait for its service: after a reboot it runs before the service
  has started" is easier to follow and to remember than the rule alone.
- **Be exact.** Name the command, value, default and condition. When something depends on a condition, state the
  condition instead of writing "usually" or "in most cases". When you quote a number, say where it was measured.
- **Be honest about limits.** Say plainly what reboot-orchestrator doesn't do, what can go wrong, and whom the reader has to
  trust. A reader who is told the limits trusts the rest of the page.
- **Don't sell.** No "seamless", "robust", "powerful", "effortless" or "simply". If a feature is good, the facts
  will show it.

### Tells to avoid

Prose that reads generated loses the reader's trust. Cut these on sight:

- An opener that restates the heading ("In this guide, we will look at…").
- A closing paragraph that summarizes what the reader just read.
- Lists of three adjectives or three parallel clauses where one would do.
- Bold labels on every bullet when the bullets are short sentences anyway.
- "Note that", "It's worth mentioning", "Importantly".
- Linking words that only connect: "Thus", "Hence", "Additionally", "Furthermore".
- Hedges that stand in for a missing fact: "may", "might", "typically", "generally".

## Page types

Each page has one job. The type goes in the page's frontmatter as `category`.

| Type | `category` | Where | Its job |
| --- | --- | --- | --- |
| Tutorial | `tutorial` | `docs/getting-started.md` | Take a new user from nothing to a working result, one example, start to finish |
| Guide | `guide` | `docs/guides/` | Help an operator do one task, including how to tell it worked |
| Reference | `reference` | `docs/reference/` | List every fact about one interface, so the reader can look it up |
| Cookbook recipe | `guide` | `docs/cookbook/` | Solve one concrete case with a tested hook: the problem, the hook, why it is safe, what to adjust |
| Explanation | `explanation` | `docs/explanation/` | Say why reboot-orchestrator works the way it does, and what follows from that |

A recipe shows each hook file exactly as it is in `contrib/examples/` (a test compares them) and links that file.

A guide usually starts with what you'll have at the end and what you need first, then the steps, then how to
check the result and where to go next. Skip a section when it would be empty.

A reference page has a short introduction, then one entry per item (a label, option or setting): its heading, a
table of facts (value, default), then what it does and its conditions, in prose or a short list. Reference pages
don't give advice; they link to the guide that does.

Every fact has one home. Other pages link to it instead of repeating it, unless the reader needs it right there to
follow a step.

## Frontmatter

Every page that's published on the site starts with frontmatter:

```yaml
---
title: Coordinate a fleet
description: Let only one host of a group reboot at a time, with a FleetLock server.
category: guide
tags: [fleetlock, lock, cluster]
---
```

`description` is one sentence. It appears in search results and link previews.

## Terms

Use one term for one concept.

| Use | Meaning | Not |
| --- | --- | --- |
| host | A machine reboot-orchestrator runs on | node, except for a cluster's own term (an Elasticsearch node) |
| run | One start of `rebootctl run`, by the timer or by hand | attempt; an *attempt* is one pass through the gates within a run |
| reboot required | What the sentinel reports | reboot needed, pending reboot |
| maintenance window | When a run may start, and for how long | reboot window, schedule |
| hook | A `.hook` file, or a unit wanted by a phase's target (a *target member*) | plugin, script (a hook may run a script) |
| phase | `precondition`, `drain`, `stop` or `health` | stage, step |
| precondition | A hook that says whether a reboot is safe now, changing nothing | check, gate (a *gate* is any of the run's checks) |
| drain / restore | Moving work off the host / putting it back | undrain, revert |
| fleet lock | The FleetLock lock a host takes before draining | mutex, semaphore |
| lock group | The FleetLock group whose slots hosts share | pool |
| outcome | How a run ended: `rebooting`, `not_required`, `paused`, `blocked`, `window_closed`, `failed` | result, status |
| package | A contrib package, `reboot-orchestrator-<name>` | plugin, extension |

## Markdown

- One H1 per file, matching the frontmatter `title`.
- Lines of at most 120 characters. Tables are exempt.
- `-` for bullets; number ordered lists `1.`, `2.`, `3.`.
- Give every fenced code block a language: `bash`, `yaml`, `json`, `ini`, `text` or `mermaid`.
- Link between pages with relative `.md` links, anchors included:
  `[window](../reference/configuration.md#maintenancewindow)`. They work on GitHub, and the site rewrites them.
- Draw diagrams in Mermaid. The site renders them; GitHub does too.
- Use `> [!WARNING]` only for a risk to data, security or availability, and `> [!NOTE]` for anything else worth
  pulling out. Use them sparingly: a page full of callouts has none.
- Put commands, options, labels, paths and values in code format.
- Don't write dates or provisional text such as "still to be tested". History belongs in the Releases' notes.

## Before and after

| Before | After |
| --- | --- |
| This page describes how drains are restored after a reboot. | After a reboot, every drain that ran is restored before the health check starts. Here's how, and what a restore has to cope with. |
| The restore must wait for the service. Thus it polls. | A restore after a reboot runs early in boot, before the service is up, so it waits for the service before it puts the node back. |
| In most cases, use a fleet lock. | Use a fleet lock as soon as two hosts serve the same thing: without one, both may reboot in the same window. |
