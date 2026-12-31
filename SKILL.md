---
name: pp-cronometer
description: "Unofficial CLI for Cronometer. Read and write your Cronometer diary, water, biometrics, exercises, notes, macro targets, day completion, repeat items and custom-food deletes from the terminal, plus nutrients and fasting history"
author: "rsub122"
license: "Apache-2.0"
argument-hint: "<command> [args] | install cli|mcp"
allowed-tools: "Read Bash"
metadata:
  openclaw:
    requires:
      bins:
        - cronometer-cli
---

# Cronometer CLI (unofficial)

## Prerequisites: Install the CLI

This skill drives the `cronometer-cli` binary. Verify it before invoking any command:

```bash
cronometer-cli --version
```

If it is missing, install it (Go 1.26.11 or newer):

```bash
go install github.com/rsub122/cronometer-cli/cmd/cronometer-cli@latest
```

Prebuilt binaries are on https://github.com/rsub122/cronometer-cli/releases.

Cronometer has no public API for individuals. This CLI uses the routes the
cronometer.com web app itself calls: the form login, the GWT-RPC service
(`/cronometer/app`), the CSV export route (`/export`), and the REST food search
(`/api/v3/user/{id}/food-search/string`).

## Agent rules

- For "log my usual X", run `foods recent` (or `foods frequent`) before `foods search` and reuse its `food_id`, `measure_id`, `amount` and `meal` with `diary add`.
- Food writes (`diary add`, `diary quick-add`, `repeat-items add`) need `--meal` (or `CRONOMETER_DEFAULT_MEAL`). Meals resolve from the account's own diary groups; run `diary-groups` when unsure and never assume Breakfast is slot 1.
- Exit 4 means the session is dead: tell the user to run `auth login` (or `auth mobile-login` for the mobile session). Never log in for them. Exit 5 with "Cronometer unavailable" is an outage, not a session problem; do not re-login for it.
- `auth status` exits with the web session's state; a dead mobile session shows as `mobile.dead: true`. `auth keepalive` exits 4 if any saved session is dead.
- Prefer `nutrition daily` (0 exports for ranges of 90 days or less) over `export daily-summary`. Exports are counted locally; at about 10 per 24 h export-backed commands exit 7. Check `export budget`.
- The servings export has no per-food nutrients; `diary find-food` reports null totals unless `--rebuild-nutrients` is passed.
- `cronometer-mcp --read-only` (or `CRONOMETER_READ_ONLY=1`) serves only read tools and makes the CLI refuse writes.

## When Not to Use This CLI

Do not use it for:

- Editing recipes or setting a recipe's cooked weight / yield (not supported; edit in the app). Creating recipes whose ingredients are custom foods gives inflated per-100 g values (Cronometer leaves them out of the batch weight); check the `warning` field.
- Micronutrient targets (not supported) or a stored calorie target
  (Cronometer computes calories automatically from BMR + activity).
- Anything you have not been asked to change. Every write touches the real
  account; preview with `--dry-run` first.

## Command Reference

| Command | What it returns | Route |
|---|---|---|
| `auth login` | Sign in with `CRONOMETER_USERNAME` / `CRONOMETER_PASSWORD` (or `--password-stdin`); saves session | form login + GWT `authenticate` |
| `auth status [--offline] [--no-mobile]` | Logged-in state, masked account, user id, cookie *names*, live web verification, plus a `mobile` object (present/verified/dead/verify_error/idle_hours/next; one read-only `get_myfoods` check). Exit code follows the **web** session: 4 if web is dead; a dead mobile session is `mobile.dead:true` + a stderr warning with exit 0; an outage is exit 0 with `verified:false`. `--offline` reads only the session files, `--no-mobile` skips the mobile check | GWT `generateAuthorizationToken` (token discarded), mobile `get_myfoods` |
| `auth logout [--local-only]` | Ends server session, deletes session file | GWT `logout` |
| `auth keepalive [--only web\|mobile]` | One read-only ping per saved session (web + mobile) so it does not expire idle; exit 4 if a session is dead, needs no credentials | GWT `generateAuthorizationToken`, mobile `get_myfoods` |
| `diary [--date/--start/--end/--days] [--group] [--food]` | Food log (servings): day, group, food, amount, category. The servings export has had no per-food nutrients since July 2026 (a warning says so); use `nutrition daily` for day totals or `diary find-food --rebuild-nutrients` for per-food kcal/protein | `/export?generate=servings` |
| `nutrition daily [--source auto\|rpc\|export]` | One row per logged day (food or exercise), every nutrient total | <= 90 days: GWT `getCalendarInfo` + `getTotalNutrients` per day (0 exports); else `/export?generate=dailySummary` |
| `nutrition totals` | Sum + per-day average of each nutrient over a range | same rows as `nutrition daily`, aggregated locally |
| `export budget` | Exports used/left in the rolling 24 h, `paused_until` after a 429, `next_free_at` | local ledger, no network |
| `nutrition vs-targets` | Calories/protein/net carbs/fat vs that day's template target (<=31 days); falls back to `getDaysTargetTemplate` when no scheduled template | `getTotalNutrients` (or dailySummary) + GWT `getDailyMacroTargetTemplate` / `getDaysTargetTemplate` |
| `nutrition remaining` | Macros left for one day vs effective day target (same source as `targets day`) | `getTotalNutrients` (or dailySummary) + GWT `getDaysTargetTemplate` |
| `exercises` | Exercise log | `/export?generate=exercises` |
| `biometrics list [--metric]` | Biometric entries for a range | `/export?generate=biometrics` |
| `biometrics recent` | Latest entry per manually logged metric, with metric name/unit matched from that day's biometrics export (`--no-names` skips) | GWT `getRecentBiometrics` + `/export?generate=biometrics` |
| `notes` | Diary notes | `/export?generate=notes` |
| `diary day --date D` | Every entry on one day with entry ids (servings, biometrics, exercises, notes) and the completion flag | GWT `getDayInfo` |
| `water show --date D` | Water servings and total | GWT `getDayInfo` + `getDrinkingWater` |
| `biometrics metrics` | Biometric types with metric ids and unit ids | GWT `getMetrics` |
| `foods mine` | Your custom foods and recipes (id, name, type) | GWT `findMyFoods` |
| `foods recent [--days 30] [--end D] [--sort recent\|frequent] [--query Q] [--limit N]` / `foods frequent` | Foods you logged in the window, one row per food: `food_id`, `name`, `count` (= `recent_count`), `days_logged`, `first_used`/`last_used`/`last_time`, the usual serving (`measure_id`, `measure`, `amount`, `grams`, also as `reference_serving`), the usual `meal`/`diary_group`, and a ready `diary_add` line. Top level: `foods_count` (rows returned), `total_foods` (distinct foods in the window matching --query, before --limit) and `truncated`. Use it before `foods search` for "log my usual X": pass `--food food_id --unit measure_id --amount amount --meal meal` to `diary add`. Read-only, 0 exports, no nutrients | GWT `getDayInfo` per day + REST food lookup per distinct food (name/measures) |
| `foods measures <food-id>` | A food's units with measure ids and grams (takes `food_id`/`food_source_id`, not `default_measure_id`) | REST `GET /api/v3/food/{id}` |
| `targets day [--date]` | Effective macro targets for a day incl. the synthesized default, the macro mode (fixed / ratio / keto), every target preference, and a note on calories | GWT `getDaysTargetTemplate` + `authenticate` settings |
| `targets show [--date]` | Macro template target for a day; if none is assigned, `template: null` plus the account macro split (`macro_ratio_pct`). The default energy target is not exposed by any known route | GWT `getDailyMacroTargetTemplate` (+ `authenticate` settings) |
| `targets schedule` | Template assigned to each weekday | GWT `getAllMacroSchedules` |
| `targets templates` | Saved macro target templates | GWT `getMacroTargetTemplates` |
| `fasts list [--start --end]` | Fasting history: id, name, status (active/upcoming/completed), start/end RFC3339 in the account TZ, duration hours | GWT `getUserFasts` / `getUserFastsForRange` |
| `fasts stats` | Completed count, longest, total, 7-fast average (hours; completed fasts only) plus `listed` active/upcoming/completed counts | GWT `getFastingStats` + `getUserFasts` |
| `diary find-food [query] [--days N] [--rebuild-nutrients [--no-verify]] [--by-day] [--group MEAL] [--variants] [--trend week\|month] [--compare previous]` | Rank foods by how often they appear in diary history; `energy_kcal_total`/`protein_g_total` are null from the export, filled by `--rebuild-nutrients` (<= 93 days, verified against daily totals on stderr). v0.6.6 food-history views (same single export): `--by-day` lists each matching entry (day, group, food, amount, grams when the amount is a weight); `--group MEAL` keeps one meal (breakfast, lunch, dinner, snacks, supplements, uncategorized, or any diary group name; alone it shows the ranking for that meal); `--variants` breaks matches down by food name and brand; `--trend week\|month` gives counts per period with empty periods kept; `--compare previous` compares with the same-length window right before. One view alone prints rows; `--group` alone, `--compare` alone or combined views print one report (`summary` plus `foods`, `entries`, `variants`, `trend`, `compare`), so use `--json` for reports. Not with `--rebuild-nutrients`. MCP tool `diary_find_food` has the same options (`by-day`, `group`, `variants`, `trend`, `compare`), read-only | servings export aggregate, or GWT `getDayInfo` + REST food lookup (+ `getTotalNutrients` day-total check) |
| `diary dupes [--date D \| --range A..B \| --days N] [--min-kcal K]` | Entries logged twice on a day: `same_food` (food id + grams), `same_exercise`, `same_exercise_other_name` (different names, same minutes + whole kcal), `same_calories` (different foods, same whole kcal >= K, default 25); ids, kcal, `delete_hint`; read-only, `source` always null | GWT `getDayInfo` per day + REST food lookup per food |
| `wrapped [--year Y] [--top N] [--max-calls N] [--no-foods] [--no-day-extremes] [--no-weight] [--no-fasts]` / `year-review` | Year in review as a markdown card (`--plain` = same text, `--json` = full data): days logged, completed and exercise days, longest and current logging streak; year totals and averages for energy, protein, carbs, net carbs, fat, fiber; highest and lowest calorie days; top foods by servings and by days logged with total grams (liters for drinks), top sources of calories/protein/carbs/fat by share; completed fasts; first and last weight; monthly trend. `calls` lists every read made (`exports_used` is always 0) and `skipped_sections` when `--max-calls` (default 1500) was reached. Read-only; MCP tool `year_review` | GWT `getCalendarInfo`, `getTotalNutrients` per month (+ per logged day for the extremes), `getDayInfo` per logged day, `getUserFastsForRange`, `getMetrics`; REST food lookup per distinct food |
| `nutrition daily --format cronometer-csv` | Writes Cronometer's `dailysummary.csv` header, column order and units (Date ... Valine (g), Completed; blank = no value), for importers and coaches. Not with --water/--raw-keys/--json/--csv/--plain/--select (an explicit --format wins over --agent) | same as `nutrition daily` (0 exports for <= 90 days) |
| `nutrition daily --exclude-group NAME` | Takes a diary group's servings (e.g. `Supplements`) out of each day's totals using the REST food lookup's per-100 g values; repeatable or comma-separated, case-insensitive, unknown name exits 2. Rows get `excluded_groups`, `excluded_servings`, `supplements_included` (false only when a "supplement" group was excluded); a day with an unreadable excluded food gets null nutrients + `exclusion_error`. Every `nutrition daily` JSON row has `supplements_included` (true by default) | daily totals + GWT `getDayInfo` per logged day + REST food lookup per distinct excluded food |
| `nutrition daily --water` | Adds `water_logged_g`, `water_from_food_g`, `water_logged_entries` per day (`water_g` already includes logged water) | dailySummary + GWT `getDrinkingWater` + `getDayInfo` per day |
| `repeat-items` | Recurring foods | GWT `getRepeatedItems` |
| `foods search <q> [--max] [--only RECIPE]` | Food database hits (ids, source, type) | REST food search |
| `foods get <food-source-id>` | Display name, serving measures (measure id, amount, description, grams), `default_measure_id` and `nutrients_per_100g` (main macros; null when the food has no nutrient list); `--raw` prints the upstream JSON | REST `GET /api/v3/food/{id}` |
| `diary-groups [--live]` | Diary group slots, names and the `wire_index` writes send; accounts without DGnn settings get Cronometer's default layout (Uncategorized=0, Breakfast=1 .. Snacks=4, `source: default`); `device_data` marks the DIDEVIMP group | GWT `authenticate` settings map |
| `export <kind\|all> [--format csv\|json] [-o path]` | Raw CSV exports (servings, daily-summary, exercises, biometrics, notes) | `/export` |
| `gwt check` | Live web-app build pins + type-signature check + `layout_drift` for decoded types; `web_build` (RPC method names vs the compiled proxy), `rpc_probes` and `rest_probes` (unauthenticated), `drift.status`; exit 5 on drift. `--unauthenticated` never reads the session | public `cronometer.nocache.js`, `<perm>.cache.js` + deferred fragments, `<policy>.gwt.rpc`, unauthenticated `/cronometer/app` and REST probes |

Date flags on every ranged command: `--date YYYY-MM-DD|today|yesterday`,
`--start`, `--end` (inclusive), or `--days N` (last N days ending today).
Relative dates and naive fast timestamps honor `CRONOMETER_ACCOUNT_TZ` (IANA)
when set; otherwise the process local timezone.
Export-backed rows use snake_case keys (`energy_kcal`, `protein_g`,
`b12_cobalamin_ug`); pass `--raw-keys` for Cronometer's original headers.
GWT-backed commands accept `--raw` to dump the decoded response for debugging.

`biometrics recent` names metrics via `getMetrics` (falls back to the export).
Note: `getRecentBiometrics` appears to keep the last-used value per metric even
after that entry is deleted, so it is not proof an entry still exists; use
`biometrics list` or `diary day`.

## Write commands

Rules shared by every write:

- `--dry-run` prints the exact GWT request (`<nonce>` in place of the session
  nonce) and sends nothing.
- Deletes, edits/overwrites, target changes, copying onto a non-empty day,
  `diary clear`, and repeat items need `--yes`. Without it the command exits 2
  (or asks on a TTY). `--agent` never prompts.
- Output includes the affected ids (`ids`), with `--json` for machines. An add
  that is answered but leaves no new entry exits 5 ("no new entry appeared")
  instead of printing empty `ids`.
- Entry ids are checked against `--date` before an edit/delete is sent.

| Command | Effect | Route | Scope |
|---|---|---|---|
| `diary add --date D --food ID [--amount N --unit U \| --grams G] [--meal M] [--time HH:MM]` | Log a serving. No `--unit`: the food's default serving (as `foods search` shows it), never silently 1 g | `updateDiary` (+ REST food search when `--unit`/`--grams` are omitted) | day |
| `diary quick-add --date D [--protein G] [--carbs/--carbohydrate G] [--fat G] [--calories K \| --total-calories K] [--meal M]` | Log macros via CRDB Quick Add foods (no custom food create). Macros carry 4/4/9 kcal per g; `--calories` is EXTRA on top (stderr warning when combined with macros); `--total-calories` logs only the remainder so the quick-add totals K (error if negative) | `updateDiary` (per macro) | day |
| `diary edit ID --date D [--amount/--unit/--grams/--meal/--time] --yes` | Change a serving | `editServing` | day |
| `diary delete ID... --date D --yes` | Remove servings | `removeServing` | day |
| `diary copy-day --from D1 --to D2 [--yes]` | Copy every entry | `copyDay` | target day |
| `diary copy-meal --from D1 --meal M --to D2 [--to-meal M2] [--yes]` | Copy one group's servings (web-app copy/paste) | `getDayInfo` + `editDiaryEntries` | target day |
| `diary clear --date D --yes` | Delete everything on a day | `clearDay` | day |
| `diary complete / incomplete --date D` | Mark a day complete / incomplete | `setDayComplete` | day |
| `water add --date D --amount N [--unit mL\|L\|cup\|fl oz]` / `water remove ID --date D --yes` | Log / remove water (servings of the Water food) | `updateDiary` / `removeServing` | day |
| `biometrics add --date D --metric NAME\|ID --value V [--unit U]` / `edit ID --value V --yes` / `delete ID --yes` | Biometrics | `addBiometric` / `editBiometric` / `removeMeasurement` | day |
| `exercises add --date D --minutes N --calories K [--name S]` / `edit` / `delete` | Custom exercise entries | `addExercise` / `editExercise` / `removeExercise` | day |
| `notes add --date D --text S` / `edit ID --text S --yes` / `delete ID --yes` | Diary notes | `addNote` / `editNote` / `removeNote` | day |
| `fasts add --start TIME [--end TIME] [--goal-hours N] [--name ...]` | Start or record a fast (a goal is stored as a planned end) | `addFast` | history |
| `fasts edit FAST_ID --yes [--start|--end|--goal-hours|--name]` | Edit a fast | `editFast` | history |
| `fasts delete FAST_ID --yes` | Delete a fast | `deleteFast` | history |
| `repeat-items add --food ID --days mon,wed --meal M --yes` / `delete ID --yes` | Recurring foods | `addRepeatItem` / `deleteRepeatItem` | **future days, every week** |
| `foods retire FOOD_ID --yes` (alias `foods delete`) | Retire one of your custom foods/recipes like the web app does: it leaves `foods mine`; diary entries, recipes and repeat items that use it are kept (only ids listed by `foods mine`). MCP `foods_retire` | `findMyFoods` + `retireFood` (no replacement) | **account** |
| `foods custom create --name N --serving-g G --kcal K [--protein --fat --carbs --fiber --sugar --sodium-mg --sat-fat --nutrient ID=AMT]` | New custom food (per-serving values; stored per 100 g; g/oz measures added) | mobile `add_food` | **account** |
| `foods custom edit ID [same flags] --yes` | Change only the passed fields; same id | mobile `add_food` (id kept) | **account** |
| `foods custom retire ID --yes` / `recipes retire ID --yes` (alias `delete`) | Retire your own custom food / recipe (kind checked against `foods mine`; web session only). MCP `foods_custom_retire` / `recipes_retire` | web `findMyFoods` + `retireFood` | **account** |
| `recipes create --name N --ingredient FOOD_ID:GRAMS... [--serving-g G --serving-name S]` | Weight-based recipe (every ingredient by its 1 g measure). Read `stored_batch_grams` / `warning` in the output | mobile `get_foods` + `add_food` | **account** |
| `foods custom list/show`, `recipes list/show` | Read your custom foods / recipes as stored | mobile `get_myfoods`, `get_foods` | read |
| `auth mobile-login [--code N]`, `auth mobile-status` | One-time mobile sign-in (env credentials; 0600 session file) | mobile `/api/v2/login` | local |
| `targets set-fixed [--protein G --protein-max G] [--fat G --fat-max G] --yes` | Fixed-amount macro targets | `setUserPreference` (`targets.fixed.*`) | **account-wide** |
| `targets set-ratio --protein P --carbs C --fat F --yes` | Macro split in % (used in ratio mode) | `setUserPreference` (`macroProtein/Carbs/Lipids`) | **account-wide** |
| `targets set-template TEMPLATE_ID [--protein/--carbs/--fat/--calories/--auto-calories] --yes` | Edit a saved macro template | `updateMacroTargetTemplate` | **account-wide** (every day using it) |

Before any account-wide change: run `targets day --json` and keep the output
so the exact original can be restored.

### Blocked (no confirmed route)

- Recipe edit and recipe cooked weight / yield: the mobile API has no yield
  field and ignores the sent batch weight; an edit test dropped the serving
  measure.
- Micronutrient targets (read and write): the `getTarget` route answered
  `InvalidRightsException` in testing; `Target` fields unconfirmed.
- Calorie target write: calories are automatic (BMR + activity); there is no
  stored value to set outside a saved template.
- Fixed carbs target: the web app computes the net/total pair from the fiber
  target client-side; not ported.

### Finding the right command

```bash
cronometer-cli which "<capability in your own words>"
```

## Auth Setup

```bash
CRONOMETER_USERNAME=you@example.com CRONOMETER_PASSWORD=... cronometer-cli auth login
cronometer-cli auth status
```

- The password is read only during `auth login`, used for one POST to
  `https://cronometer.com/login`, and never written to disk or printed.
- Saved: session cookies (incl. `sesnonce`), numeric user id, masked email,
  GWT build pins — in `~/.config/cronometer-pp-cli/session.json`, mode 0600,
  directory 0700. Files with looser permissions are refused.
- Sessions eventually expire server-side; commands then exit 4 with
  "run auth login again". The CLI never re-logs in on its own.
- Optional: `export CRONOMETER_ACCOUNT_TZ=America/New_York` so `today` /
  `yesterday` and naive timestamps match the Cronometer account calendar day
  even when the host clock is UTC (shown on `auth status` as `account_tz`).
- If calls fail after a Cronometer deploy, run `cronometer-cli gwt check`
  (`drift.summary` names any removed RPC or route); the client also re-discovers the build once automatically on
  `IncompatibleRemoteServiceException`.

## Agent Mode

Add `--agent` to any command. Expands to: `--json --compact --no-input --no-color`.

Global format flags share one contract on promoted, novel, sync, and `--deliver` paths:

- `--json` — one JSON document on stdout (sync progress events go to stderr)
- `--compact` — keep identity/status/timestamp fields; does not change the document vs stream shape
- `--csv` / `--plain` — tabular rows (collection envelopes unwrap to the row array)
- `--quiet` — one identity value per row, no envelope

- **Pipeable** — JSON on stdout, errors on stderr
- **Filterable** — `--select` keeps a subset of fields. Dotted paths descend into nested structures; arrays traverse element-wise. Critical for keeping context small on verbose APIs:

  ```bash
  cronometer-cli diary --days 7 --agent --select day,food_name,energy_kcal,protein_g
  ```
- **Previewable** — `--dry-run` shows the request without sending
- **Non-interactive** — never prompts, every input is a flag
- **Writes are explicit** — mutating commands are listed under Write commands; they never run without `--yes` when destructive, and `--dry-run` previews them

### Response envelope

Commands that read from the local store or the API wrap output in a provenance envelope:

```json
{
  "meta": {"source": "live" | "local", "synced_at": "...", "reason": "..."},
  "results": <data>
}
```

Parse `.results` for data and `.meta.source` to know whether it's live or local. A human-readable `N results (live)` summary is printed to stderr only when stdout is a terminal AND no machine-format flag (`--json`, `--csv`, `--compact`, `--quiet`, `--plain`, `--select`) is set — piped/agent consumers and explicit-format runs get pure JSON on stdout.

## Paths and state

Agents should treat the CLI's path resolver as part of the runtime contract:

- Use `--home <dir>` for one invocation, or set `CRONOMETER_HOME=<dir>` to relocate all four path kinds under one root.
- Use per-kind env vars only when a specific kind must diverge: `CRONOMETER_CONFIG_DIR`, `CRONOMETER_DATA_DIR`, `CRONOMETER_STATE_DIR`, `CRONOMETER_CACHE_DIR`.
- Resolution order is per-kind env var, `--home`, `CRONOMETER_HOME`, XDG (`XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME`), then platform defaults.
- `config` contains settings like `config.toml` and profiles. `data` contains `credentials.toml`, `data.db`, cookies, and auth sidecars. `state` contains persisted queries, jobs, and `teach.log`. `cache` contains regenerable HTTP/cache files.
- Stored secrets live in `credentials.toml` under the data dir. Existing legacy `config.toml` secrets are read for compatibility and leave `config.toml` on the first auth write.
- Run `cronometer-cli doctor --fail-on warn` to surface path warnings. `agent-context` exposes a schema v4 `paths` block for agents that need the resolved dirs.
- For MCP, pass relocation through the MCP host config. The MCP binary does not inherit CLI flags:

  ```json
  {
    "mcpServers": {
      "cronometer": {
        "command": "cronometer-mcp",
        "env": {
          "CRONOMETER_HOME": "/srv/cronometer"
        }
      }
    }
  }
  ```

Fleet precedence: an inherited per-kind env var overrides an explicit `--home` for that kind. Use `CRONOMETER_HOME` or per-kind vars as durable fleet levers, and use `--home` only for a single invocation. Relocation is not reversible by unsetting env vars; move files manually before clearing `CRONOMETER_HOME`, or `doctor` will not find credentials left under the former root.

## Agent Feedback

When you (or the agent) notice something off about this CLI, record it:

```
cronometer-cli feedback "the --since flag is inclusive but docs say exclusive"
cronometer-cli feedback --stdin < notes.txt
cronometer-cli feedback list --json --limit 10
```

Entries are stored locally as `feedback.jsonl` under the resolved data dir. They are never POSTed unless `CRONOMETER_FEEDBACK_ENDPOINT` is set AND either `--send` is passed or `CRONOMETER_FEEDBACK_AUTO_SEND=true`. Default behavior is local-only.

Write what *surprised* you, not a bug report. Short, specific, one line: that is the part that compounds.

## Output Delivery

Every command accepts `--deliver <sink>`. The output goes to the named sink in addition to (or instead of) stdout, so agents can route command results without hand-piping. Three sinks are supported:

| Sink | Effect |
|------|--------|
| `stdout` | Default; write to stdout only |
| `file:<path>` | Atomically write output to `<path>` (tmp + rename). Binary-response commands write decoded payload bytes (not the base64 JSON envelope) and print a small JSON receipt on stdout; `--json`/`--csv` do not refuse when this sink is set. |
| `webhook:<url>` | POST the output body to the URL (`application/json`) |

Unknown schemes are refused with a structured error naming the supported set. Webhook failures return non-zero and log the URL + HTTP status on stderr.

## Named Profiles

A profile is a saved set of flag values, reused across invocations. Use it when a scheduled or recurring agent reuses the same saved flags while providing different input each run.

```
cronometer-cli profile save briefing --json
cronometer-cli --profile briefing nutrition daily --days 7
cronometer-cli profile list --json
cronometer-cli profile show briefing
cronometer-cli profile delete briefing --yes
```

Explicit flags always win over profile values; profile values win over defaults. `agent-context` lists all available profiles under `available_profiles` so introspecting agents discover them at runtime.

## Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 2 | Usage error (wrong arguments) |
| 3 | Resource not found |
| 4 | Auth: not logged in, session expired, or login rejected |
| 5 | API error (upstream issue) |
| 7 | Rate limited (wait and retry) |
| 10 | Config error |

## Argument Parsing

Parse `$ARGUMENTS`:

1. **Empty, `help`, or `--help`** → show `cronometer-cli --help` output
2. **Starts with `install`** → ends with `mcp` → MCP installation; otherwise → see Prerequisites above
3. **Anything else** → Direct Use (execute as CLI command with `--agent`)

## MCP Server Installation

The MCP server mirrors this CLI's command tree. Install it:

```bash
go install github.com/rsub122/cronometer-cli/cmd/cronometer-mcp@latest
```

It reads the same session file; run `cronometer-cli auth login` first.

For an assistant that should only read, start it with `--read-only` (or set
`CRONOMETER_READ_ONLY=1` in the MCP host config): write tools are not listed or
callable, and the CLI it spawns refuses write RPCs.

## Direct Use

1. Check if installed: `which cronometer-cli`
   If not found, offer to install (see Prerequisites at the top of this skill).
2. Match the user query to the best command from the Unique Capabilities and Command Reference above.
3. Execute with the `--agent` flag:
   ```bash
   cronometer-cli <command> [subcommand] [args] --agent
   ```
4. If ambiguous, drill into subcommand help: `cronometer-cli <command> --help`.
