# Agent browser: fewer tool calls (2026-12-18, desktop 0.1.29)

David (2026-12-18): "When an agent uses the browser it hits the tool limit fairly quickly." His desktop log
(2026-12-16): a `snapshot` after almost every `click` / `type` / `wait_for`, often two, plus `extract` /
`extract_table`, so one simple task used 50–100+ tool calls. The limit is per run: `AGENT_MAX_TOOL_CALLS`, default
40 (`apps/agent/src/config.ts`), counted in `ThreadDoc.toolCalls` by `asDriver` (`apps/agent/src/tools.ts`): one per
Orbit tool call, also each call from a code-mode script; a job's script counts against the job instead.

What changed is in [`docs/agent-browser.md`](../docs/agent-browser.md) ("Since 0.1.29"). This file keeps the research,
the choices and the numbers.

## How open-source agent browsers stay efficient

| Project | Technique | Fit for Orbit |
|---|---|---|
| Microsoft Playwright MCP | Every tool that acts on the page returns the accessibility snapshot with refs in its own result; `--snapshot-mode` incremental (default in recent READMEs) / full / none: only the changes since the last snapshot. `browser_fill_form` fills many fields in one call. | Taken: actions return the outline, or only what changed; `browser_steps` covers forms. |
| Vercel agent-browser | `snapshot -i` (interactive elements only) with refs `@e1`, `-c` compact, `-d` depth, `-s` scope to a selector; about 200–400 tokens a page instead of 3,000–5,000 for the DOM (vendor claim). | Already had refs and an interactive outline; added a size cap, list cut, duplicate links once, regions with refs to scope a read. |
| browser-use | Several actions per model step (`max_actions_per_step`, default 10), run in order, only while the page does not change; element indices tied to one DOM read. | Taken as `browser_steps` (20 at most), stopping at the first failure; the description says to end the batch at a step that opens a new page. |
| Stagehand (Browserbase) | `act` / `extract` / `observe`; `observe` once, then act without more model calls; scope `extract` to a region (up to 10× fewer tokens, their claim); cached actions. | Taken in part: `browser_extract` with `ref` (a region) and `find`. No model call inside the tool (cost, and the sidecar has no model of its own). Caching fits routines' saved scripts, which already exist. |
| T3 Code | `preview_snapshot` gives DOM, accessibility tree and screenshot in one call; Take control / give back in the same browser. | We already had the shared tab and Take control; one call per read is the same idea. |
| Turbo Browser MCP, Browserless | `batch_actions`; "command batching collapses multi-field forms from 10+ tool calls into 3" (vendor claim). | Same as `browser_steps`. |

Not taken: a model inside the tool (Stagehand `act("click the blue button")`: another model call per step and
another place for page text to steer a model); offscreen filtering of the outline (an agent must reach elements
below the fold without scroll + outline round trips; we only drop elements beside the page, such as carousel slides);
screenshots by default (images cost more tokens than the outline).

## Choices

- **In the sidecar, not the desktop.** The outline after an action, the settle wait, the diff, `browser_steps` and
  `find` run in `apps/agent/src/browser.ts` as several browser calls inside one tool call. So every desktop version
  gets them, and every step still goes through the server's checks and the desktop's approvals, site gate,
  password/payment refusals and audit row. The desktop change is only the outline itself (`assets/agent.js`) and two
  arguments (`browser_snapshot` `all`, `browser_extract` `ref`).
- **Stable refs** make the diff safe: a line that did not change keeps its ref, and the element behind it is the same.
  An older desktop numbers refs again; then a line that "did not change" means the same role and name at the same
  number, and any insertion changes most lines, so the whole outline comes back (the diff is used only under 60 % of
  the outline's size).
- **Safety limits stay.** The run limit stays 40: with the numbers below, typical browser tasks need 2–9 calls, so 40
  is enough; if logs still show runs at the limit after 0.1.29, raise `AGENT_MAX_TOOL_CALLS` to 60 (an env value, no
  code change) rather than stop counting browser calls. A batch counts 1 because its steps are checked one by one by
  the server and the desktop exactly as single calls.

## Benchmark (`apps/agent/bench/browser.ts`)

Three tasks on a local test site (`bench/pages/gen.ts`: a shop with a 14-link menu, a cookie banner, 60 categories
and 40 footer links on every page), run with the sidecar's real tools against headless Chromium with the real
`agent.js`. A scripted agent does each task: **before** = `main` at 9acedcd (sidecar and `agent.js`) with the flow
the old descriptions taught and David's log shows (one outline after each action, conservatively not two; `wait_for`
after a submit); **after** = this branch, with outlines in action results and `browser_steps`. Tokens are characters
/ 4 of the tool results; "tokens read" adds that each result is read again on every later model turn.

| Task | Tool calls before → after | Result tokens before → after | Tokens read before → after |
|---|---|---|---|
| Search orders, read the 40-row table | 6 → 3 | 2,989 → 2,455 | 7,963 → 4,626 |
| Fill a 10-field contact form and send | 26 → 2 | 13,579 → 1,630 | 183,386 → 2,446 |
| Open 3 blog articles and read them | 15 → 9 | 9,996 → 8,724 | 72,099 → 43,125 |
| **All three** | **47 → 14** | **26,564 → 12,809** | **263,448 → 50,197** |

Browser time per task grows a little (the settle wait: about 0.6–2.5 s per action), but each saved tool call saves a
model turn (several seconds), so tasks end sooner. Run it again:

```bash
export PATH=/root/.local/node/bin:$PATH   # Node 24 (type stripping)
cd apps/agent && node bench/browser.ts after
rm -rf /tmp/bench-main && mkdir /tmp/bench-main && (cd ../.. && git archive main apps/agent apps/desktop/crates/orbit-desktop/assets/agent.js | tar -x -C /tmp/bench-main)
ln -s "$PWD/node_modules" /tmp/bench-main/apps/agent/node_modules
node bench/browser.ts before /tmp/bench-main/apps/agent /tmp/bench-main/apps/desktop/crates/orbit-desktop/assets/agent.js
```

Not measured: a real model's choices (the tasks are scripted, so the numbers show what the tools allow, not what a
model does). Check after the release in the desktop log: steps per run, and runs that reach the limit.

## Sources

- Playwright MCP: [snapshots](https://playwright.dev/mcp/snapshots), [introduction](https://playwright.dev/mcp/introduction), [forms / browser_fill_form](https://playwright.dev/mcp/tools/forms), [README mirror with `--snapshot-mode`](https://www.gitlink.org.cn/mirrors/playwright-mcp), [accessibility snapshots (Mintlify)](https://www.mintlify.com/microsoft/playwright-mcp/concepts/accessibility-snapshots)
- Vercel agent-browser: [agent-browser.dev](https://agent-browser.dev/), [snapshots](https://agent-browser.dev/snapshots), [DeepWiki: snapshots](https://deepwiki.com/vercel-labs/agent-browser/4.3-snapshots)
- browser-use: [browser actions](https://tessl.io/registry/tessl/pypi-browser-use/files/docs/browser-actions.md), [DOM processing](https://tessl.io/registry/tessl/pypi-browser-use/files/docs/dom-processing.md), [system prompt](https://glama.ai/mcp/servers/@dsouza-anush/browser-use-heroku/blob/430d35aa1e00a656b3bcf1f2292d05e41a40f657/browser_use/agent/system_prompt.md)
- Stagehand: [observe (v3)](https://docs.stagehand.dev/v3/basics/observe.md), [caching](https://docs.stagehand.dev/v4/best-practices/caching), [v3 changelog](https://www.browserbase.com/changelog/stagehand-v3), [Browserbase MCP tools](https://docs.browserbase.com/integrations/mcp/tools)
- T3 Code: [DeepWiki: MCP and preview automation](https://deepwiki.com/pingdotgg/t3code/5.9-mcp-and-preview-automation), [Codrops overview](https://tympanus.net/codrops/discover/t3-code/)
- Batching elsewhere: [Turbo Browser MCP](https://mcpservers.org/servers/tthanh2k6/turbo-browser-mcp), [Browserless agent](https://www.browserless.io/blog/introducing-browserless-agent)
