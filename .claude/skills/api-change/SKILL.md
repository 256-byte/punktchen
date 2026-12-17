---
name: api-change
description: Change the punktchen HTTP API contract-first (ADR-0003) — edit api/openapi.yaml, regenerate Go (oapi-codegen) and TypeScript (openapi-typescript) code, adapt handlers and the app, update contract/golden tests and DATA_MODEL §5, and handle the cached/persisted old shape. Use for any change to an endpoint, query parameter, header, status code or response/request schema (new field, renamed field, new enum value, new layer kind), even when the request only mentions the Go handler or the mobile code.
argument-hint: "[what should change in the API]"
---

# api-change

`api/openapi.yaml` is the source of truth (ADR-0003, CLAUDE.md rule 5). Order is fixed: **YAML → generate → backend → mobile → tests → docs**. Never hand-edit generated files:
- `backend/gen/openapi/openapi.gen.go` (oapi-codegen, config `backend/internal/api/oapi-codegen.yaml`: models + strict std-http server, enum values prefixed: `ModeBus`, `StatusOk`)
- `backend/gen/queries/*` (sqlc — only if the change also needs a new query in `backend/db/queries/`)
- `mobile/src/api/schema.gen.ts` (openapi-typescript)

Talk to the user in Turkish; the YAML, code and docs are English.

## 1. Before editing: classify the change

Write down for the user, in one or two lines:
- **Endpoints and schemas** touched.
- **Compatible or breaking** for an app that is already installed: adding an optional field or a new endpoint is compatible; removing/renaming a field, making a field required in a request, narrowing a type, or adding an **enum value the app switches on** (e.g. `mode`, `status`, layer `kind`) is breaking for old app builds.
- **Architecture?** A new endpoint family, protocol or storage is an architecture change → ADR first, ask the user (CLAUDE.md rule 3). A new field usually is not.
- Does it fit the **active phase** in `docs/PROGRESS.md`? If not, stop and ask.

## 2. Edit `api/openapi.yaml`

Keep the file's conventions:
- OpenAPI **3.1** (JSON Schema 2020-12): nullable is `type: [string, "null"]`, not `nullable: true`.
- Reusable shapes go under `components/schemas`, referenced with `$ref`; every new property gets a `description`.
- Times: `format: date-time`, absolute ISO-8601 with offset, never durations like "3 min" (rule 8, ADR-0007).
- Errors use the `Error` schema with a matching status; `/v1/nearby` and `/v1/stations/{stationId}` keep their `ETag` / `304` responses.
- List `required` explicitly. A field the app must be able to trust is required; "may be missing in VBB data" means optional (check DATA_MODEL §7 instead of guessing, rule 13).
- Bump `info.version` (minor for compatible additions, and say so in the report).

## 3. Generate

```powershell
go -C backend generate ./...          # oapi-codegen + sqlc (Docker must be running)
npm --prefix mobile run gen:api       # → mobile/src/api/schema.gen.ts
```

Then `git diff --stat`: the generated files must change the way you expect, and nothing else. CI regenerates and fails on any drift, so the generated files are committed together with the YAML.

## 4. Backend

- `go -C backend build ./...` first: the strict server interface tells you which handler signatures broke.
- Handlers live in `backend/internal/api/`; layer payloads are built in the providers (`internal/transit/provider.go`, `internal/amenities/`). Fill new fields there with the generated types — no hand-written mirror structs.
- Caching: the `/v1/nearby` ETag and cell cache key is `nearbyKey(cell, radius, providerVersions)` (`internal/api/layers.go`); the station ETag depends only on the snapshot version. Neither contains the schema shape. If the new shape must reach clients even when data versions do not change, say so and handle it (e.g. part of the key), do not ignore it.

## 5. Mobile

- `npm --prefix mobile run typecheck` shows every place the new types break.
- API access stays in `mobile/src/api/` (`client.ts`, `nearby.ts`, `station.ts`); `src/core` may import the generated **types** only, never React / RN / Expo (rule 10).
- **Persisted cache:** the last `/v1/nearby` answer survives app restarts in AsyncStorage (`mobile/src/api/persistence.ts`). If the response shape changed in a way old data no longer fits (removed/renamed/now-required field), bump `PERSIST_BUSTER` (`'v1'` → `'v2'`) so old data is dropped instead of crashing the first render.
- New enum values: make sure every `switch` / lookup over that enum has a sane default (old app builds will meet values they do not know — note this for the user if the change is breaking).

## 6. Tests

| What | Where |
|---|---|
| Every response validated against the YAML (kin-openapi) | `backend/internal/api/contract_test.go` — add a case for each new endpoint, parameter or status |
| Golden API JSON (Wedding fixture) | `backend/internal/transit/testdata/*.golden.json` — regenerate with `go -C backend test ./internal/transit/ -run TestProviderWeddingGolden -update`, then **read the golden diff**: only the intended fields may change |
| Handler behaviour, ETag/304 | `backend/internal/api/*_test.go` |
| Mobile logic using the new field | Vitest under `mobile/src/core` (coverage gate 90 %), Jest for UI |

Run the checks as in CLAUDE.md §5: `go -C backend vet ./...`, `go -C backend test ./...`, the Docker lint, `npm --prefix mobile run typecheck`, `lint`, `test`. If they pass, a manual `curl.exe` against the Compose stack for the changed endpoint is a good final look (`docker compose up -d --build --wait` first).

## 7. Docs

- `docs/DATA_MODEL.md` §5 "API (contract summary)": endpoint table, rules line, example JSON — keep it in step with the YAML (the YAML wins on conflict).
- `docs/ARCHITECTURE.md` only if a flow changed (caching, new handler path).
- New data fact found while filling the field → DATA_MODEL §7.
- Task done → hand over to the `finish-task` skill (PROGRESS.md, commit).

## 8. Report (Turkish, short)

- Contract change and **compatible / breaking**, `info.version` old → new.
- Generated files that changed.
- Tests added or updated, golden diffs explained, checks run.
- Anything the user must decide or check on the phone (persisted cache, old app builds, new enum values).
