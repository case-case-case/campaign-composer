# Smart Campaign Composer

## Commands

- `make up` / `make down`: start and stop the app (`PORT` changes the host port, default 8080)
- `make test`: all tests in Docker, one part after the other, with a summary at the end
- `make test-go`: only the Go tests; narrow with `PKG=./internal/db RUN=TestName`. Several runs don't disturb each other, but the tests that measure time need a quiet computer
- `make test-web`: only type check, tests and production build of the web app
- `make test-e2e`: only the browser test, always with the mock model. If a test in the browser fails, its trace and screenshot are in `e2e/results/`
- `make eval`: measures how well the model reads the briefs in `evals/cases.json`. Without a key it asks the mock; with one it only prints how many calls it would make, unless `EVAL_CONFIRM=yes` is typed behind it
- `go vet ./...`: quick local check
- `npm run dev` in `web/`, after `npm ci`: the web app with live reload, for the app on port 8080 (needs Node 24)
- `go test ./internal/llm -run TestRequests -update`: writes the requests in `testdata` again after a change to a prompt or schema
- `sh scripts/collect-sessions-test.sh`: tests the script for the session logs with made-up logs (needs `python3` and `git`)

## Layout

Programs:

- `cmd/api`: HTTP server for the API and the web app
- `cmd/setup`: runs the migrations, seeds an empty database and exits
- `cmd/worker`: sends on both channels, two copies in Compose, health and metrics on :9090
- `cmd/mockprovider`: fake SMS and email service on :8081
- `cmd/eval`: the evals, started by `make eval`

From the brief to the approval:

- `internal/httpapi`: routes, request bodies by exact names, error answers, server-sent events, protection against other websites (known hosts, no cross-site writes), request log, files of the web app
- `internal/generate`: turns a brief into a saved draft: two model calls, the checks of their answers, one second attempt, progress events
- `internal/llm`: the model interface and its errors, the Claude client with its prompts and schemas, the reader that streams text out of partial JSON, and the mock model
- `internal/strictjson`: reads JSON objects from outside by exact names, without repeats
- `internal/segment`: the city list and segment rules (strict parsing, validation, Turkish descriptions, the SQL for a rule)
- `internal/audience`: counts and selects the people a rule reaches, and finds who makes a text longest
- `internal/content`: message rules (variables, length limits, SMS parts, links the brief does not have)
- `internal/campaign`: drafts and edits by revision, the review of a draft (problems, confirmations, samples, lengths), and the approval that creates the messages

Sending:

- `internal/queue`: leases messages to workers, checks each attempt and decides the final states
- `internal/ratelimit`: send slots and pauses for each channel, shared by all workers through `send_slots`
- `internal/provider`: client for the SMS and email service: one request for each `Send`, its outcome and `Retry-After`
- `internal/worker`: the sending loop of one channel: claim, slot, last check, request, result; retries, pauses and shutdown
- `internal/mockprovider`: the fake service: idempotency keys, limit, faults and its request log, all in memory

Shared:

- `internal/tracking`: the totals of a campaign, the hub that reads them once for all viewers, and the recipient list
- `internal/metrics`: Prometheus metrics of the api (from the database, and model calls) and of the workers (attempts)
- `internal/logging`: sets up `log/slog` for every program and discards Go's standard log, which could print a provider's answer
- `internal/channel`: channel names
- `internal/db`: pool, migrations, the `Querier` interface
- `internal/seed`: fake users, consents and events
- `internal/testdb`: a separate database for each test, and campaigns with messages to send
- `internal/eval`: the cases, the customers they need, runs through `internal/generate`, scores by selected people, report
- `migrations/`: goose SQL files, embedded in the binaries

Web app:

- `web/embed.go`: embeds `web/dist`, which holds only `.gitkeep` until the image builds the web app
- `web/src/main.ts`, `App.vue`, `router.ts`: start, frame and addresses; `pages/` has one file for each address, `components/` their parts
- `web/src/api.ts`: every request and its types, and the lists of channels and texts; `sse.ts` reads the event stream of a POST
- `web/src/composables`: `useDraft` (one campaign: what is on the screen, saving, conflicts), `useGenerate` (a generation and its steps), `useApproval` (what blocks the approval, confirmations), `useLeaving` (nothing typed is lost with the page), `useQuestion` (asks before something is lost), `useTracking` (the live totals and the state of the connection), `useProgress` (which pauses to show, and what a screen reader hears), `useRecipients` (a page of the recipient list, consent), `useMeta` (what the server says about itself)
- `web/src/compare.ts`: what a loaded campaign changes on the page of a draft; `same.ts`: whether the server would store the same for two values
- `web/src/names.ts`: the Turkish names of the channels and texts; `trackingWords.ts`: every Turkish word for states, pauses and reasons on the tracking page; `format.ts`: numbers and times in Turkish
- `web/src/goTo.ts`, `keepFocus.ts`: move the focus to a field, and keep it when an element goes away; `justCreated.ts`: lets the page of a new campaign start to generate
- `web/src/styles.css`: all colours, sizes and shared classes
- `web/src/testing`: a stand-in for the server at the level of `fetch` and `EventSource`, and sample campaigns

Everything else:

- `Makefile`: the commands above; `compose.yaml`: the app; `compose.test.yaml`: the Go and web tests; `compose.e2e.yaml`: what the browser test changes in `compose.yaml`; `compose.eval.yaml`: the evals; `Dockerfile`: one image for all programs; `.env.example`: every setting
- `evals/`: the cases, how a person checks them, and the results. Only the person who has checked every expected answer sets `checked_by_person`
- `scripts/test.sh`: behind every `make test…`: builds the images, runs the parts under project names of their own, removes their containers, networks and images, and sums up
- `e2e/`: the browser test (Playwright with Chromium). The version in `e2e/package.json` and in `e2e/Dockerfile` must be the same
- `scripts/collect-sessions.sh`: copies AI session logs and masks keys and personal details; `ai-sessions/`: how that works, and the place for the logs
- `.github/workflows/test.yml`: runs `make test` on Linux after each push, and starts the app without `.env`
- `docs/images/`: the pictures in `README.md`; take them again when the pages change
- `README.md`: for a first look; `docs/details.md`: the API flow with `curl`, audience rules, mocks, tracking, metrics
- `DECISIONS.md`: every choice with its alternatives, reason and cost. Code comments name entries by number
- `docs/superpowers/`: design and plan, as they stood on the first day, apart from a few words

## Rules

- One PostgreSQL database, no Redis.
- `docker compose up` must work on a clean copy without `.env`; tests need only Docker and make.
- Scripts must work with GNU Make 3.81, plain `sh` and a path with spaces.
- Logs never contain names, phone numbers, emails or message text.
- Code, comments, commits and docs are in English.
- Commit messages are one line, `<type>(<scope>): <subject>`, with no body or trailers. Never rewrite history.
