# Smart Campaign Composer

## Commands

- `make up` / `make down`: start and stop the app (`PORT` changes the host port, default 8080)
- `make test-go`: all Go tests in Docker; narrow with `PKG=./internal/db RUN=TestName`
- `make test-web`: type check, tests and production build of the web app in Docker
- `make eval`: measures how well the model reads the briefs in `evals/cases.json`. Without a key it asks the mock; with one it only prints how many calls it would make, unless `EVAL_CONFIRM=yes` is typed behind it
- `go vet ./...`: quick local check
- `npm run dev` in `web/`, after `npm ci`: the web app with live reload, for the app on port 8080 (needs Node 24)
- `go test ./internal/llm -run TestRequests -update`: writes the requests in `testdata` again after a change to a prompt or schema

## Layout

- `cmd/api`: HTTP server for the API and the web app; `cmd/setup`: runs the migrations, seeds an empty database and exits; `cmd/mockprovider`: fake SMS and email service on :8081; `cmd/worker`: sends on both channels, two copies in Compose, health and metrics on :9090
- `cmd/eval`, `internal/eval`: the evals: cases, the customers they need, runs through `internal/generate`, scores by selected people, report
- `evals/`: the cases, how a person checks them, and the results. Only the person who has checked every expected answer sets `checked_by_person`
- `internal/db`: pool, migrations, the `Querier` interface
- `internal/httpapi`: routes, request bodies by exact names, error answers, server-sent events, protection against other websites (known hosts, no cross-site writes), request log, files of the web app
- `internal/channel`: channel names
- `internal/mockprovider`: the fake service: idempotency keys, limit, faults and its request log, all in memory
- `internal/seed`: fake users, consents and events
- `internal/segment`: the city list and segment rules (strict parsing, validation, Turkish descriptions, the SQL for a rule)
- `internal/audience`: counts and selects the people a rule reaches, and finds who makes a text longest
- `internal/content`: message rules (variables, length limits, SMS parts, links the brief does not have)
- `internal/campaign`: drafts and edits by revision, the review of a draft (problems, confirmations, samples, lengths), and the approval that creates the messages
- `internal/strictjson`: reads JSON objects from outside by exact names, without repeats
- `internal/llm`: the model interface and its errors, the Claude client with its prompts and schemas, the reader that streams text out of partial JSON, and the mock model
- `internal/generate`: turns a brief into a saved draft: two model calls, the checks of their answers, one second attempt, progress events
- `internal/ratelimit`: send slots and pauses for each channel, shared by all workers through `send_slots`
- `internal/provider`: client for the SMS and email service: one request for each `Send`, its outcome and `Retry-After`
- `internal/queue`: leases messages to workers, checks each attempt and decides the final states
- `internal/worker`: the sending loop of one channel: claim, slot, last check, request, result; retries, pauses and shutdown
- `internal/tracking`: the totals of a campaign, the hub that reads them once for all viewers, and the recipient list
- `internal/metrics`: Prometheus metrics of the api (from the database, and model calls) and of the workers (attempts)
- `internal/logging`: sets up `log/slog` for every program and discards Go's standard log, which could print a provider's answer
- `internal/testdb`: a separate database for each test, and campaigns with messages to send
- `migrations/`: goose SQL files, embedded in the binaries
- `web/embed.go`: embeds `web/dist`, which holds only `.gitkeep` until the image builds the web app
- `web/src`: the web app: `api.ts` (every request and its types), `router.ts`, `sse.ts` (reads the event stream of a POST), `compare.ts` (what a loaded campaign changes on the page of a draft), `styles.css` (all colours, sizes and shared classes), `pages/`, `components/`
- `web/src/composables`: `useDraft` (one campaign: what is on the screen, saving, conflicts), `useGenerate` (a generation and its steps), `useApproval` (what blocks the approval, confirmations), `useLeaving` (nothing typed is lost with the page), `useTracking` (the live totals and the state of the connection), `useProgress` (which pauses to show, and what a screen reader hears), `useRecipients` (a page of the recipient list, consent), `useMeta`
- `web/src/trackingWords.ts`: every Turkish word for states, pauses and reasons on the tracking page
- `web/src/testing`: a stand-in for the server at the level of `fetch`, and sample campaigns
- `docs/superpowers/`: design and plan

## Rules

- One PostgreSQL database, no Redis.
- `docker compose up` must work on a clean copy without `.env`; tests need only Docker and make.
- Scripts must work with GNU Make 3.81, plain `sh` and a path with spaces.
- Logs never contain names, phone numbers, emails or message text.
- Code, comments, commits and docs are in English.
- Commit messages are one line, `<type>(<scope>): <subject>`, with no body or trailers. Never rewrite history.
