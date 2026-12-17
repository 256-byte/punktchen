---
name: verify-vbb-fact
description: Check an assumption about punktchen's upstream data against the real data instead of guessing (CLAUDE.md rule 13), then record it as a numbered row in docs/DATA_MODEL.md §7 "Verified facts". Covers the VBB static GTFS feed, the VBB GTFS-RT feed, the VBB line colour list and the Berlin Geoportal WFS (toilets, fountains). Use whenever code or a plan depends on how the data looks — ID formats, route types, times after 24:00, ring/loop lines, missing or optional fields, realtime coverage, feed behaviour — or when a "(verify)" mark in the docs is to be resolved, or the user asks "is it true that VBB …?".
argument-hint: "[the question about the data]"
---

# verify-vbb-fact

Rule 13: **do not guess about the data.** Answer the question with numbers from the real data, write it down so nobody has to look again, and only then build on it.

Talk to the user in Turkish; the §7 row is English.

## 1. Check what is already known

- Search `docs/DATA_MODEL.md` §7 first (`grep -n` for the field, table or keyword). Many facts are already verified (#1–#34+). If a row answers the question, cite it (`§7 #N`) and stop — unless the row is old and the question is about the **current** feed, then go on and update that row instead of adding a duplicate.
- Also look for open `(verify)` marks in DATA_MODEL / PLAN / PROGRESS that this question resolves.

## 2. Turn the question into a measurable claim

Write it as something that can be counted: "X is set on N % of Y", "format of Z is …, examples …", "never / always …". State **which data** answers it (static zip, live RT, recorded RT, Compose DB, WFS) before running anything.

## 3. Get the evidence (cheapest source first)

All commands from the repo root (CLAUDE.md §5); downloaded data stays in `backend/data/` (git-ignored, rule 11).

| Source | How |
|---|---|
| Imported schedule in the Compose DB (fastest for most questions) | `docker compose up -d --wait db`, then `docker compose exec db psql -U punktchen -d punktchen -c "<SQL>"`. Tables in schema `gtfs` (`stops`, `routes`, `trips`, `stop_times`, derived `pole_directions`, `stations`, `trip_info`, `service_dates`, see DATA_MODEL §2–3), import log `meta.feed_imports`, `amenities.*`. Read-only queries only. |
| Static zip, whole-feed reports | `go -C backend run ./internal/tools/gtfsexplore static` (and `stops -name <text>` / `stops -id <id>`). Zip at `backend/data/gtfs/GTFS.zip`; fetch the current one with `… gtfsexplore download` (~85 MB) if it is missing or older than the question needs. |
| Realtime (GTFS-RT) | Existing samples in `backend/data/gtfsrt/*.pb` (check their dates). New samples: `go -C backend run ./internal/tools/gtfsexplore record -n 2` — **mind the 7 requests/minute limit** (rule 7) and never run it while the Compose backend's poller is also running hard against it; analyse with `… gtfsexplore rt <files>` or `… coverage <files>` (coverage needs the imported schedule in the Compose DB). |
| Small fixtures (for a quick check or a test) | `backend/testdata/gtfs/vbb-wedding-800m.zip`, `backend/testdata/gtfsrt/*.pb`, `backend/testdata/amenities/`. Say clearly that a fixture result is a subset, not the whole feed. |
| Provider pages (terms, limits, URLs) | https://production.gtfsrt.vbb.de/, https://unternehmen.vbb.de/digitale-services/datensaetze/ — read them, quote numbers, not prose. |

When a one-off probe is needed (a script or Go test that is not worth keeping), put it in the scratchpad or delete it afterwards, and say so in the evidence column (as #31 does).

## 4. Read the result honestly

- Give counts **and** a share, plus 1–3 real example IDs/values.
- Say which feed version it is (file date or download date; for RT the sample times in UTC and Berlin time). Weekday vs. night vs. Sunday changes realtime numbers a lot.
- If the data contradicts an assumption in the code or docs, say that first — it is the important part of the answer.
- If the data cannot settle it (e.g. needs more nights of RT), say what is missing instead of rounding it into a fact.

## 5. Record it in DATA_MODEL §7

Add a row at the end of the §7 table (next free number; the table must stay one block — no blank line between rows, or Markdown ends the table there):

```
| N | **Short title.** Fact with numbers and examples. ⇒ what it means for the code/API. | how (tool + subcommand / SQL / file / page) | YYYY-MM-DD |
```

- Use the style of the existing rows: bold title, numbers, `⇒` consequence, cross-references like `§3.2` or `#18`.
- If it resolves a `(verify)` mark elsewhere, remove that mark and point to `§7 #N`.
- If it changes an upstream value in config or docs (URL, rate limit), update that value too (project feedback: keep upstream facts current) and say so.
- If the fact changes the design (new table, new rule in the merge), that is not this skill: tell the user and continue with an ADR / PLAN discussion.

## 6. Report (Turkish, short)

- Cevap: one sentence, with the number.
- Kanıt: source, feed date, command/SQL used.
- §7'ye eklenen satır numarası, and what (if anything) in the code or plan should change because of it.
