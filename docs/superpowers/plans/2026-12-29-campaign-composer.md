# Smart Campaign Composer Implementation Plan

> This is the plan as it stood on 2026-12-29. The boxes weren't ticked during the work. `README.md` describes what was built.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn a marketer's Turkish brief into a reviewed SMS and email campaign, send it safely through a mock provider, and show progress live.

**Architecture:** One PostgreSQL database holds the data, the send queue and the rate limiter. A Go `api` serves the Vue app and talks to Claude or a mock LLM. Two Go `worker` copies send through a separate `mock-provider`.

**Tech Stack:** Go 1.26 (`net/http`, `log/slog`, `pgx/v5`, `goose/v3`, `anthropic-sdk-go/v2`, `prometheus/client_golang`, `golang.org/x/text`), PostgreSQL 17, Vue 3, TypeScript, Vite, vue-router, Vitest, Playwright, Docker Compose.

**Spec:** `docs/superpowers/specs/2026-12-29-campaign-composer-design.md`. "Spec 8.3" below means section 8.3 of that file.

## Global Constraints

- One PostgreSQL database, no Redis. The mock provider keeps its own memory and never touches our database.
- `docker compose up` works on a clean copy without a `.env` file.
- `make test` needs only Docker and make, and no API key. Scripts must run with GNU Make 3.81 and plain `sh`.
- SMS up to 160 characters and email subject up to 80, counted in Unicode code points after personalisation. Email body up to 5,000. Brief up to 2,000.
- At most 100 requests per second per channel arriving at the provider, across all workers, including retries.
- Model output never becomes part of an SQL string.
- An approved campaign never changes.
- Interface text and generated messages are in Turkish. Code, comments, commits and docs are in English.
- Logs never contain names, phone numbers, emails or message text.
- Commit messages are one line, `<type>(<scope>): <subject>`, with no body and no co-author trailer. Never squash, rebase or force push.
- Each task that makes a design decision adds it to `DECISIONS.md` in the same commit: what, alternatives, why.
- `CLAUDE.md` is updated in the same commit as any command or structure change.

## Review Focus

| Input or condition | What a person expects | Test in |
|---|---|---|
| City written as "ISTANBUL", "istanbul" or "İSTANBUL" | All match "İstanbul" | Task 3 |
| `{{ first_name }}`, `{{first_name}` or `{{isim}}` in a message | A clear error, never sent to a customer as written | Task 5 |
| Database connections drop while workers run | Workers recover without a restart or a duplicate | Task 10 |
| Page reloaded while messages are being generated | The saved draft appears with a "generate again" option, not an endless spinner | Task 15 |
| Live tracking connection drops, or the campaign finishes | "Reconnecting" is shown and totals catch up; after completion it stops reconnecting | Task 16 |

## Schedule

| Day | Tasks | Done when |
|---|---|---|
| 1, Tue 29 Dec | 1, 2, 3 | The stack starts, seeds 5,000 users, and rules are parsed and checked |
| 2, Wed 30 Dec | 4, 5, 6, 7 | A rule selects the right people, and one message can reach the mock provider |
| 3, Thu 31 Dec | 8, 9, 10 | All sending reliability tests pass with 4 workers |
| 4, Fri 1 Jan | 11, 12 | A brief becomes an approved campaign and is sent, using the mock LLM |
| 5, Sat 2 Jan | 13, 14 | The whole flow works over HTTP with `curl` |
| 6, Sun 3 Jan | 15, 16, 17 | The whole flow works in the browser, and `make test` passes |
| 7, Mon 4 Jan | 18, 19 | Evals run, docs are checked, a clean clone works |
| Tue 5 Jan | Spare | Submit |

The riskiest work, sending, is finished by day 3. If a day slips, use the cut order in Spec 15.

**After every task, the owner reads the diff before the next one starts.** Each task ends with a question to be able to answer without help. Findings and disagreements go into the session in the owner's own words.

## File Structure

| Path | Responsibility |
|---|---|
| `cmd/{api,worker,mockprovider,setup,eval}/main.go` | Read configuration, connect parts, start |
| `internal/channel` | `Channel` type: `SMS`, `Email`, `All` |
| `internal/db`, `internal/testdb` | Connection pool and migrations; a fresh database per test |
| `internal/seed` | Fake users, consents and events |
| `internal/segment` | Rule types, validation, SQL, Turkish description |
| `internal/audience` | Counts, longest personalised text, samples, recipients |
| `internal/content` | Message validation, personalisation, SMS parts, URLs |
| `internal/campaign` | Drafts, edits, review, approval |
| `internal/llm`, `internal/generate` | LLM interface with Claude and mock; the two-call flow with second attempts |
| `internal/ratelimit`, `internal/queue`, `internal/provider`, `internal/worker` | Send slots; message states; HTTP client; the loop joining them |
| `internal/mockprovider` | The fake SMS and email service |
| `internal/tracking`, `internal/metrics`, `internal/httpapi` | Live totals; Prometheus; routes and SSE |
| `internal/eval`, `evals/` | Scoring; cases and saved results |
| `migrations/`, `web/`, `e2e/`, `scripts/`, `ai-sessions/` | SQL, Vue app, browser test, shell scripts, session logs |

---

## Day 1

### Task 1: Repository, Compose stack and health checks

**Files:**
- Create: `go.mod` (module `campaigncomposer`), `migrations/00001_init.sql`, `internal/channel/channel.go`, `internal/db/db.go`, `internal/testdb/testdb.go`, `internal/httpapi/{server,health}.go`, `cmd/{api,setup}/main.go`, `Dockerfile`, `compose.yaml`, `compose.test.yaml`, `Makefile`, `.gitignore`, `.dockerignore`, `.env.example`, `CLAUDE.md`, `DECISIONS.md`, `README.md`, `web/embed.go`, `web/dist/.gitkeep`
- Test: `internal/db/db_test.go`, `internal/httpapi/health_test.go`

**Interfaces:**
- Produces:
  - `type channel.Channel string`; constants `channel.SMS = "sms"`, `channel.Email = "email"`; `var channel.All []Channel`
  - `db.Open(ctx, url string) (*pgxpool.Pool, error)`, `db.Migrate(ctx, url string) error`
  - `type db.Querier interface` with `Query`, `QueryRow`, `Exec`, satisfied by the pool and by a transaction
  - `testdb.New(t *testing.T) *pgxpool.Pool`: creates, migrates and later drops its own database, using `TEST_DATABASE_URL`
  - `httpapi.New(httpapi.Deps) http.Handler`; `Deps` starts with `Pool` and gains fields in later tasks
  - Commands: `make up`, `make down`, `make test-go PKG=./internal/db RUN=TestName`

- [ ] **Step 1: Create the repository** in the folder the owner chooses and copy `docs/` into it. Commits are public, including the author email, so ask the owner which address to use before the first commit.

- [ ] **Step 2: Commit the design and plan** as `docs: add design and build plan`.

- [ ] **Step 3: Write the migration** exactly as follows, because later tasks use these names:

```sql
CREATE TABLE users (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  first_name text NOT NULL DEFAULT '',
  last_name text NOT NULL DEFAULT '',
  email text NOT NULL UNIQUE,
  phone text NOT NULL UNIQUE,
  city text NOT NULL,
  signed_up_at timestamptz NOT NULL
);
CREATE TABLE consents (
  user_id bigint NOT NULL REFERENCES users,
  channel text NOT NULL CHECK (channel IN ('sms','email')),
  granted boolean NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, channel)
);
CREATE TABLE events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users,
  type text NOT NULL CHECK (type IN ('cart_add','purchase')),
  product_name text NOT NULL,
  amount_try numeric(12,2) NOT NULL,
  occurred_at timestamptz NOT NULL
);
CREATE INDEX events_lookup ON events (user_id, type, occurred_at);
CREATE TABLE campaigns (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  brief text NOT NULL,
  rule jsonb,
  unsupported jsonb NOT NULL DEFAULT '[]',
  channels text[] NOT NULL DEFAULT '{sms,email}',
  sms_body text NOT NULL DEFAULT '',
  email_subject text NOT NULL DEFAULT '',
  email_body text NOT NULL DEFAULT '',
  revision int NOT NULL DEFAULT 1,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved')),
  created_at timestamptz NOT NULL DEFAULT now(),
  approved_at timestamptz
);
CREATE TABLE messages (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  campaign_id uuid NOT NULL REFERENCES campaigns,
  user_id bigint NOT NULL REFERENCES users,
  channel text NOT NULL CHECK (channel IN ('sms','email')),
  recipient text NOT NULL,
  subject text NOT NULL DEFAULT '',
  body text NOT NULL,
  state text NOT NULL DEFAULT 'pending'
    CHECK (state IN ('pending','sending','sent','failed','skipped','unknown')),
  attempts int NOT NULL DEFAULT 0,
  rejections int NOT NULL DEFAULT 0 CHECK (rejections <= attempts),
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  lease_token uuid,
  lease_until timestamptz,
  provider_message_id text,
  last_error text,
  sent_at timestamptz,
  UNIQUE (campaign_id, user_id, channel)
);
CREATE INDEX messages_due ON messages (channel, next_attempt_at) WHERE state = 'pending';
CREATE INDEX messages_leased ON messages (channel, lease_until) WHERE state = 'sending';
CREATE INDEX messages_totals ON messages (campaign_id, channel, state);
CREATE TABLE send_slots (
  channel text PRIMARY KEY,
  next_slot_at timestamptz NOT NULL DEFAULT now(),
  paused_until timestamptz NOT NULL DEFAULT now(),
  pause_reason text CHECK (pause_reason IN ('throttled','unreachable'))
);
INSERT INTO send_slots (channel) VALUES ('sms'), ('email');
```

- [ ] **Step 4: Write the test setup.** `compose.test.yaml` has `test-db` (`postgres:17-alpine`, data in `tmpfs`, `fsync=off`, `max_connections=300`) and `go-test` (`golang:1.26`, build and module caches in volumes, runs `go test -race -count=1`). Base images were checked and exist.

- [ ] **Step 5: Write the failing tests**

```go
func TestMigrateTwiceIsSafe(t *testing.T) // Migrate, then Migrate again: no error, and send_slots has exactly 2 rows

func TestHealth(t *testing.T) {
    // GET /healthz -> 200, even with a closed pool
    // GET /readyz  -> 200 with a migrated database, 503 with a closed pool
}
```

- [ ] **Step 6:** Run `make test-go PKG="./internal/db ./internal/httpapi"`. Expected: fails to compile, because `Migrate` and `New` don't exist.

- [ ] **Step 7: Implement.** Migrations are embedded and run with goose. `/readyz` queries `send_slots`. `web/embed.go` embeds `all:dist`, so Go builds before the frontend exists. `.gitignore` excludes `web/dist/*` but keeps `.gitkeep`.

- [ ] **Step 8: Write `compose.yaml`:** `postgres` with a health check, `setup` (runs once), `api` on `${PORT:-8080}:8080`. `api` waits for `setup` with `service_completed_successfully`. Pass `ANTHROPIC_API_KEY: ${ANTHROPIC_API_KEY:-}`. Postgres publishes no port.

- [ ] **Step 9: Verify.** The tests from Step 6 pass. Then `docker compose up -d --build --wait && curl -fsS localhost:8080/readyz` succeeds with no `.env` file present.

- [ ] **Step 10: Commit** as `feat(infra): add compose stack, schema and health checks`. `DECISIONS.md` gets its first two entries: Postgres only, and Go with Vue.

**Be able to answer:** why is `messages` unique on campaign, user and channel, and what else protects against duplicates?

### Task 2: Seed data

**Files:**
- Create: `internal/segment/cities.go`, `internal/seed/seed.go`
- Modify: `cmd/setup/main.go`
- Test: `internal/seed/seed_test.go`

**Interfaces:**
- Consumes: `testdb.New`, `db.Querier`
- Produces: `segment.Cities []string` (15 cities, including "İstanbul", "Ankara", "İzmir", "Şanlıurfa"); `seed.Run(ctx, pool *pgxpool.Pool, now time.Time) error`

- [ ] **Step 1: Write the failing tests**

```go
func TestSeed(t *testing.T) {
    // 5000 users; a second Run changes nothing
    // the same now gives the same users, consents and events in two databases
    // at least 50 users in each group: no consent, SMS only, email only, empty first_name
    // the longest first_name has at least 20 characters
    // every email ends in "@example.com"; every phone starts with "+90000"
    // the oldest event is at least 85 days before now; no event is after now
}
func TestSeedHasWindowEdges(t *testing.T) // for 7, 14, 30, 60 days: a cart_add 1 hour inside and one 1 hour outside
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/seed`. Expected: fails to compile.
- [ ] **Step 3: Implement** with `math/rand/v2` and a fixed PCG seed, writing with `CopyFrom` in one transaction. About 70% have SMS consent and 80% email consent. İstanbul has about 30% of users.
- [ ] **Step 4:** Run the tests again. Expected: PASS.
- [ ] **Step 5: Commit** as `feat(seed): add 5,000 deterministic fake users`.

**Be able to answer:** why does the seed place people just inside and outside each window?

### Task 3: Segment rules

**Files:**
- Create: `internal/segment/{rule,conditions,describe,fold}.go`
- Test: `internal/segment/rule_test.go`

**Interfaces:**
- Consumes: `segment.Cities`
- Produces:
  - `type Rule struct { Conditions []Condition }`, which reads and writes the JSON form in Spec 6.1
  - `type Condition interface { Kind() string; Validate() error; Describe() string }`
  - Types `City`, `Event`, `AbandonedCart`, `PurchaseCount`, `TotalSpent`, `SignedUp`, with the fields in Spec 6.1
  - `ParseRule(data []byte) (Rule, error)`: strict decoding, then validation
  - `(Rule) Validate() error`, `(Rule) Describe() []string` (Turkish)

- [ ] **Step 1: Write the failing tests**

```go
func TestParseRuleRejects(t *testing.T) {
    // each of these returns an error naming the condition number and field:
    // {"conditions":[{"kind":"raw_sql","sql":"1=1"}]}
    // {"conditions":[{"kind":"city","op":"in","values":["İstanbul"],"extra":1}]}
    // {"conditions":[{"kind":"city","op":"in","values":[]}]}
    // {"conditions":[{"kind":"city","op":"in","values":["x'; DROP TABLE users;--"]}]}
    // {"conditions":[{"kind":"event","event":"cart_add","did":true,"within_days":0}]}    also 366
    // {"conditions":[{"kind":"event","event":"cart_add","within_days":30}]}              "did" missing
    // {"conditions":[{"kind":"total_spent","op":"gte","amount_try":-1,"within_days":30}]}
    // 11 conditions; an empty document; text after the JSON
}
func TestCityNamesAreMatched(t *testing.T) // "ISTANBUL", "istanbul", "İSTANBUL", " İstanbul " all become "İstanbul"; "sanliurfa" becomes "Şanlıurfa"
func TestRuleRoundTrip(t *testing.T)       // one rule with all six kinds: parse, write, parse gives an equal rule
func TestDescribe(t *testing.T) {
    // abandoned_cart 30 -> "Son 30 günde sepete ürün ekledi ve o zamandan beri satın almadı"
    // city in           -> "Şehir: İstanbul veya Ankara"
    // no conditions     -> ["Tüm kullanıcılar"]
}
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/segment`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Read `kind` first, then decode into that type with `DisallowUnknownFields`. Required fields that could be zero or false are pointers while decoding, so "missing" differs from "0". `fold` lowercases, turns `ı i İ I` into `i` and removes Turkish accents. It is used only for matching.
- [ ] **Step 4:** Run the tests again. Expected: PASS.
- [ ] **Step 5: Commit** as `feat(segment): add validated segment rules`. `DECISIONS.md`: flat rule, and the meaning of "didn't buy".

**Be able to answer:** what happens if Claude invents a seventh condition kind?

---

## Day 2

### Task 4: Audience selection

**Files:**
- Create: `internal/segment/sql.go`, `internal/audience/audience.go`
- Test: `internal/segment/sql_test.go`, `internal/audience/audience_test.go`

**Interfaces:**
- Consumes: `segment.Rule`, `db.Querier`, `channel.Channel`
- Produces:
  - `(Rule) Where(now time.Time, firstArg int) (sql string, args []any)`: refers to users as `u`; no conditions gives `TRUE`
  - `type audience.Counts struct { Matching, SMS, Email int }`
  - `type audience.Person struct { UserID int64; FirstName, City, Recipient string }`
  - `audience.Count(ctx, q, rule, now) (Counts, error)`
  - `audience.People(ctx, q, rule, now, ch) ([]Person, error)`: only people with consent for `ch`, ordered by user ID
  - `audience.Samples(ctx, q, rule, now, n int) ([]Person, error)`
  - `audience.IDs(ctx, q, rule, now) (map[int64]bool, error)`: ignores consent, for evals

- [ ] **Step 1: Write the failing tests** with small hand-made users

```go
func TestWindowEdges(t *testing.T) // within_days 30: exactly 30×24h ago is in; one second older is out
func TestAbandonedCart(t *testing.T) {
    // cart day -5                                   -> in
    // cart day -5, purchase day -3                  -> out
    // purchase day -20, cart day -5                 -> in   (bought before, not since)
    // cart day -10, purchase day -8, cart day -2    -> in   (new cart since the purchase)
    // cart day -31                                  -> out
}
func TestCountsAndAmounts(t *testing.T) // purchase_count lte 0 includes people with no purchases; total_spent gte 500 includes exactly 500.00
func TestConsent(t *testing.T)          // no consent row, or granted=false: counted in Matching, missing from People
func TestTextNeverReachesSQL(t *testing.T) // build a City rule in Go, skipping validation, with value "x'; DROP TABLE users;--": Where's SQL doesn't contain "DROP", and the query runs
```

- [ ] **Step 2:** Run `make test-go PKG="./internal/segment ./internal/audience"`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Add `where(a *args, now time.Time) string` to the `Condition` interface. Each condition returns a fixed fragment and appends its values to `args`. Abandoned cart is: a `cart_add` exists in the window with no later `purchase`.
- [ ] **Step 4:** Run the tests again. Expected: PASS.
- [ ] **Step 5: Commit** as `feat(audience): select people from validated rules`. `DECISIONS.md`: why SQL is built from fixed fragments.

**Be able to answer:** where exactly would an injected SQL string be stopped? There are two places.

### Task 5: Message rules

**Files:**
- Create: `internal/content/{render,validate,sms,urls}.go`
- Modify: `internal/audience/audience.go`
- Test: `internal/content/content_test.go`, `internal/audience/longest_test.go`

**Interfaces:**
- Consumes: `channel.Channel`, `audience.People`
- Produces:
  - `type Draft struct { SMSBody, EmailSubject, EmailBody string }`, `type Values struct { FirstName, City string }`
  - `Normalize(s string) string` (NFC, trims the ends)
  - `Render(text string, v Values) string`
  - `type Problem struct { Field, Code, Message string }`; fields `sms_body`, `email_subject`, `email_body`; codes `empty`, `too_long`, `unknown_variable`, `broken_variable`, `line_break`
  - `Validate(d Draft, channels []channel.Channel, longest map[string]Values) []Problem`: `longest` is keyed by field
  - `ForeignURLs(brief string, d Draft, channels []channel.Channel) []string`
  - `SMSParts(text string) (parts int, unicode bool)`
  - `audience.Longest(ctx, q, rule, now, ch, text string) (content.Values, error)`: the one real person whose values make `text` longest

- [ ] **Step 1: Write the failing tests**

```go
func TestRender(t *testing.T) {
    // "Merhaba {{first_name}}" with ""         -> "Merhaba Değerli Müşterimiz"
    // a first name that is itself "{{city}}"   -> stays "{{city}}"
}
func TestLength(t *testing.T) {
    // 160 characters after rendering: no problem; 161: too_long, and the message contains "161" and the first name
    // the same limits for the subject at 80 and 81
    // "ş" typed as s + combining cedilla counts as 1 after Normalize
}
func TestVariables(t *testing.T) // "{{isim}}" -> unknown_variable; "{{ first_name }}", "{{first_name}", "first_name}}" -> broken_variable
func TestDisabledChannel(t *testing.T)  // an empty email is fine when only SMS is on
func TestSubjectLineBreak(t *testing.T) // "a\nb" -> line_break
func TestSMSParts(t *testing.T) // 160×"a" -> 1; 161×"a" -> 2; 70×"ş" -> 1; 71×"ş" -> 2; 80×"€" -> 1; 81×"€" -> 2
func TestForeignURLs(t *testing.T) // finds "https://x.co/a", "www.x.co" and "x.com/indirim"; ignores URLs present in the brief; ignores "%30'a", "24.00" and "vb."
func TestLongest(t *testing.T) // with both variables, picks the longest combined person, not the longest name plus someone else's longest city
```

- [ ] **Step 2:** Run `make test-go PKG="./internal/content ./internal/audience"`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Replace variables in a single pass with `strings.NewReplacer`. SMS sizes: 160 for one part and 153 per part after that; with any character outside GSM-7, 70 and 67 UTF-16 units. `^{}\[~]|€` count as 2. Problem messages are in Turkish.
- [ ] **Step 4:** Run the tests again. Expected: PASS.
- [ ] **Step 5: Commit** as `feat(content): validate messages after personalisation`. `DECISIONS.md`: checking the longest real person instead of the template.

**Be able to answer:** why can a 150-character template still break the 160 limit?

### Task 6: Mock provider

**Files:**
- Create: `internal/mockprovider/{server,faults,log}.go`, `cmd/mockprovider/main.go`
- Modify: `compose.yaml`, `Dockerfile`
- Test: `internal/mockprovider/server_test.go`

**Interfaces:**
- Produces:
  - `type Config struct { MinDelay, MaxDelay time.Duration; SlowRate, ErrorRate, ThrottleRate, DropRate float64; Limit int; Seed uint64 }`
  - `DefaultConfig() Config` with the values in Spec 8.7; the zero value plus `Limit: 100` gives a provider without random faults
  - `New(Config) *Server`, which is an `http.Handler`
  - `(*Server) Script(ch string, faults ...string)`: used in order, one per request: `ok`, `drop`, `500`, `400`, `slow:<duration>`, `429:<seconds>`, `429date:<seconds>`, `429none`, `429bad`
  - `(*Server) Log() []Entry`; `type Entry struct { At time.Time; Channel, Key string; Status int; Delivered bool }`
  - HTTP: `POST /v1/{channel}/messages` with body `{"to","subject","body"}` returns 202 `{"id"}`; `GET /v1/log`; `PUT /control/faults` with `{"channel","faults"}`

- [ ] **Step 1: Write the failing tests**

```go
func TestSameKeyDeliversOnce(t *testing.T) // same key and body twice: same id, 2 log entries, 1 with Delivered=true
func TestSameKeyOtherBody(t *testing.T)    // 422
func TestMissingKey(t *testing.T)          // 400
func TestDropAccepts(t *testing.T)         // "drop": the client gets an error, the log shows Delivered=true, the same key then returns 202
func TestLimit(t *testing.T)               // 101 requests within a second on one channel: at least one 429 with Retry-After; the other channel is unaffected
func TestRetryAfterFormats(t *testing.T)   // "429:2" -> "2"; "429date:2" parses with http.ParseTime
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/mockprovider`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Record the arrival time first, before any delay. A drop hijacks the connection and closes it. Random 429s alternate between the two header formats.
- [ ] **Step 4:** Run the tests again. Expected: PASS. Add the `mock-provider` service, and check that `docker compose up -d --build --wait` still succeeds.
- [ ] **Step 5: Commit** as `feat(mockprovider): add fake SMS and email service with faults`.

**Be able to answer:** which of its behaviours would a real provider not guarantee?

### Task 7: Provider client

**Files:**
- Create: `internal/provider/{client,retryafter}.go`
- Test: `internal/provider/client_test.go`

**Interfaces:**
- Consumes: `mockprovider.Server` in tests
- Produces:
  - `type Outcome int`: `Accepted`, `Throttled`, `Refused`, `Uncertain`, `NotSent`
  - `type Result struct { Outcome Outcome; ProviderID string; RetryAfter time.Duration; HasRetryAfter bool; Reason string }`
  - `type Request struct { ID, Channel, Recipient, Subject, Body string }`
  - `New(baseURL string, timeout time.Duration) *Client`, `(*Client) Send(ctx, Request) Result`
  - `ParseRetryAfter(h http.Header, now time.Time) (time.Duration, bool)`

- [ ] **Step 1: Write the failing tests**

```go
func TestOutcomes(t *testing.T) {
    // ok -> Accepted with ProviderID; 429:2 -> Throttled with 2s; 400 -> Refused
    // 500 -> Uncertain; drop -> Uncertain; slow beyond the timeout -> Uncertain
    // nothing listening on the port -> NotSent
}
func TestOneSendIsOneRequest(t *testing.T) {
    // first Send "ok" so the connection is reused, then Send with "drop"
    // the provider log has exactly 2 entries, not 3
}
func TestParseRetryAfter(t *testing.T) {
    // "5" -> 5s; "0" -> 0s, true
    // an HTTP date 5s after the Date header -> 5s, even if now is 1 hour off
    // no Date header -> measured from now; a past date -> 0s, true
    // "", "abc", "-1", "99999999999999999999" -> false
}
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/provider`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Three details matter:
  - **Set `req.GetBody = nil`.** If a reused connection drops, Go's `http.Transport` resends any request with an `Idempotency-Key` on its own (`isReplayable` in `net/http/request.go`). That would bypass our rate limit and attempt count. `TestOneSendIsOneRequest` protects this.
  - `NotSent` means a `net.OpError` whose `Op` is `dial`.
  - Don't follow redirects. Read at most 64 KB of the response. `Reason` never contains the recipient or text.
- [ ] **Step 4:** Run the tests again. Expected: PASS. Then remove the `GetBody` line and confirm `TestOneSendIsOneRequest` fails. If it still passes, the test isn't exercising the resend, so fix the test. Put the line back.
- [ ] **Step 5: Commit** as `feat(provider): classify results and honour Retry-After`.

**Be able to answer:** why is a 500 "uncertain" and not "refused"?

---

## Day 3

### Task 8: Rate limiter

**Files:**
- Create: `internal/ratelimit/ratelimit.go`
- Test: `internal/ratelimit/ratelimit_test.go`

**Interfaces:**
- Consumes: `send_slots`
- Produces:
  - `type Limiter struct { Pool *pgxpool.Pool; Gap, MaxWait, Grace time.Duration }`; `New(pool) *Limiter` sets 12 ms, 5 s and 50 ms
  - `(*Limiter) Reserve(ctx, ch channel.Channel, n int) ([]Slot, error)`; returns `*BusyError{Wait time.Duration}` if the channel isn't free within `MaxWait`
  - `(Slot) Wait(ctx) error`, `(Slot) Expired() bool`
  - `(*Limiter) Pause(ctx, ch, d time.Duration, reason string) error`: never shortens an existing pause

- [ ] **Step 1: Write the failing tests**

```go
func TestSlotsAreSpaced(t *testing.T)     // 8 goroutines × 10 calls of Reserve(5): next_slot_at moved at least 400 × 12ms past the start
func TestIdleTimeIsNotSaved(t *testing.T) // after 1s idle, Reserve(10) still spreads over 108ms
func TestBusyTakesNoSlots(t *testing.T)   // Pause 30s, then Reserve 100 times: always BusyError with Wait of about 30s, and next_slot_at never changes
func TestPauseNeverShortens(t *testing.T) // Pause 10s, then 1s: still about 10s
func TestSlotExpires(t *testing.T)        // not Expired right after Wait; Expired 60ms later
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/ratelimit`. Expected: fails to compile.
- [ ] **Step 3: Implement** with this statement. It must be a single `UPDATE`, so Postgres recalculates it after waiting for the row lock:

```sql
UPDATE send_slots
SET next_slot_at = GREATEST(next_slot_at, paused_until, clock_timestamp()) + $2::int * $3::interval
WHERE channel = $1
  AND GREATEST(next_slot_at, paused_until) <= clock_timestamp() + $4::interval
RETURNING next_slot_at - $2::int * $3::interval - clock_timestamp() AS wait
```

  Note the local time before the query (`t0`) and after it (`t1`). Slot `i` may start at `t1 + wait + i×Gap` and expires at `t0 + wait + i×Gap + Grace`.
- [ ] **Step 4:** Run the tests again. Expected: PASS.
- [ ] **Step 5: Commit** as `feat(ratelimit): share send slots through postgres`. `DECISIONS.md`: spacing instead of a token bucket, 12 ms instead of 10 ms, expiring slots, with the calculation from Spec 8.3.

**Be able to answer:** why isn't 10 ms spacing enough for a limit of 100 per second?

### Task 9: Send queue

**Files:**
- Create: `internal/queue/queue.go`
- Test: `internal/queue/queue_test.go`, `internal/testdb/messages.go` (creates an approved campaign with N messages and consents)

**Interfaces:**
- Produces:
  - `type Message struct { ID, CampaignID, Recipient, Subject, Body, LeaseToken string; Channel channel.Channel; Attempts, Rejections int }`
  - `type Queue struct { Pool *pgxpool.Pool; Lease time.Duration; MaxAttempts int }`; `New(pool)` sets 60 s and 8
  - `Claim(ctx, ch, n int) ([]Message, error)`
  - `BeginAttempt(ctx, Message) (Gate, error)`; `Gate`: `Go`, `Paused`, `NoConsent`, `LeaseLost`
  - `UndoAttempt(ctx, Message) error`
  - `Release(ctx, Message, after time.Duration) error`
  - `Sent(ctx, Message, providerID string) error`
  - `Retry(ctx, Message, after time.Duration, rejected bool, reason string) error`: ends the message if attempts are used up
  - `Refused(ctx, Message, reason string) error`, `Skip(ctx, Message) error`
  - `testdb.Campaign(t, pool, ch channel.Channel, n int) (campaignID string)`

- [ ] **Step 1: Write the failing tests**

```go
func TestClaimIsExclusive(t *testing.T)     // 8 goroutines claim 200 messages: each is claimed exactly once
func TestLeaseExpires(t *testing.T)         // after expiry the message can be claimed again, and the old token's Sent changes nothing
func TestBeginAttempt(t *testing.T)         // granted: Go, attempts=1; withdrawn: NoConsent, attempts=0; channel paused: Paused, attempts=0
func TestUndoAttempt(t *testing.T)          // attempts returns to its earlier value
func TestFinalStates(t *testing.T) {
    // Refused on the first attempt                  -> failed
    // Retry(rejected=false), then Refused           -> unknown
    // Skip with no attempts                         -> skipped
    // Skip after Retry(rejected=false)              -> unknown
    // Skip after Retry(rejected=true)               -> skipped
    // 8 × Retry(rejected=true)                      -> failed
    // 8 attempts with one rejected=false            -> unknown
    // lease expired with attempts=8                 -> next Claim sets unknown and doesn't return it
}
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/queue`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Every final state except `sent` comes from one SQL expression, used everywhere: `CASE WHEN attempts > rejections THEN 'unknown' ELSE $final END`, evaluated after this attempt's counters are updated. `BeginAttempt` checks lease, consent and pause in one `UPDATE ... RETURNING`. Only if no row returns does a second query find out why. Every other update checks `lease_token`.
- [ ] **Step 4:** Run the tests again. Expected: PASS.
- [ ] **Step 5: Commit** as `feat(queue): add leased send queue with honest final states`. `DECISIONS.md`: leases, and why `unknown` exists.

**Be able to answer:** a worker freezes for two minutes, then wakes up. What stops a duplicate?

### Task 10: Worker

**Files:**
- Create: `internal/worker/{worker,backoff}.go`, `cmd/worker/main.go`
- Modify: `compose.yaml` (`worker`, 2 replicas, `stop_grace_period: 15s`)
- Test: `internal/worker/worker_test.go`, `internal/worker/reliability_test.go`

**Interfaces:**
- Consumes: Tasks 6 to 9
- Produces:
  - `type Worker struct { Queue *queue.Queue; Limiter *ratelimit.Limiter; Provider *provider.Client; Log *slog.Logger; Batch, MaxInFlight int; BackoffBase time.Duration; OnResult func(channel.Channel, provider.Outcome, time.Duration) }`
  - `(*Worker) Run(ctx, ch channel.Channel) error`: on cancel, stops claiming, finishes started requests and releases the rest
  - `Backoff(base time.Duration, attempt int, random float64) time.Duration`

- [ ] **Step 1: Write the failing tests.** Each uses a real Postgres and the mock provider in the same process. Use a 1-second lease and a 10 ms backoff base where the test waits for either. An unexported `beforeSend func()` hook creates the delay in `TestLateWorkerTakesNewSlot`.

```go
func TestBackoff(t *testing.T)               // base 1s, random 0: 1, 2, 4, 8, 16, 32, 60, 60 seconds; random 1 adds at most 50%
func TestNoDuplicatesUnderFaults(t *testing.T) // 4 workers, 300 messages, 5% drops, 5% errors: every key Delivered exactly once, every message "sent"
func TestRateLimitAcrossWorkers(t *testing.T)  // 4 workers, 500 messages: no 1s window in the provider log has more than 100 entries, and it finishes within 12s
func TestLateWorkerTakesNewSlot(t *testing.T)  // delay between slot and send forced to 200ms once: the message is sent later with attempts=1
func TestThrottlePausesChannel(t *testing.T)   // "429:1", 4 workers: requests already started may still arrive, but none from 200ms after the 429 until the pause ends; the other channel continues
func TestLongPauseRecovers(t *testing.T)       // MaxWait 200ms, "429:2", 4 workers: sending resumes within 3s of the pause
func TestAcceptThenDrop(t *testing.T)          // one delivery, state "sent", attempts=2
func TestTimeoutThen400(t *testing.T)          // state "unknown"
func TestOutageUsesNoAttempts(t *testing.T)    // provider down for 2s, then up: all "sent" with attempts=1
func TestCrashRecovery(t *testing.T)           // BeginAttempt and send, never record, let the lease expire: another worker finishes, one delivery
func TestConsentWithdrawn(t *testing.T)        // before sending: "skipped", no request; after a 429: "skipped"; after a drop: "unknown", no second request
func TestDatabaseConnectionsDrop(t *testing.T) // pg_terminate_backend on every worker connection mid-run: Run keeps going, all "sent", no duplicates
func TestShutdown(t *testing.T)                // cancel mid-run: Run returns within 10s and no unstarted message stays leased
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/worker`. Expected: fails to compile.
- [ ] **Step 3: Implement** the loop in Spec 8.2 with `Batch` 20 and `MaxInFlight` 64. Take room for a whole batch before claiming, so slots are never reserved far ahead. After `BeginAttempt` returns `Go`, check `Expired()` immediately before the request. If expired, call `UndoAttempt` and reserve again. When idle, check every 250 ms. On a database error, log it, wait 1 second and continue.
- [ ] **Step 4: Handle results** as in Spec 8.4:
  - `Throttled`: pause for `RetryAfter`, or `Backoff` if missing, then `Retry(rejected=true)`
  - `NotSent`: `UndoAttempt`, pause 5 seconds as `unreachable`, `Release`
  - `Uncertain`: `Retry(rejected=false)` after `Backoff`
- [ ] **Step 5:** Run `make test-go PKG=./internal/worker` five times. Expected: PASS every time. A failure in one run is a bug to investigate, not to retry.
- [ ] **Step 6: Commit** as `feat(worker): send with shared limits, retries and crash recovery`. `DECISIONS.md`: retry policy, the lost-response case and what depends on the provider.

**Be able to answer:** walk through accept-then-drop from claim to `sent`, naming each database write.

**Checkpoint:** before day 4, the owner reads `queue`, `ratelimit` and `worker` in full and records what they checked or questioned.

---

## Day 4

### Task 11: Campaign drafts and approval

**Files:**
- Create: `internal/campaign/{store,review,approve}.go`
- Test: `internal/campaign/campaign_test.go`

**Interfaces:**
- Consumes: Tasks 3, 4 and 5
- Produces:
  - `type Campaign struct { ID, Brief string; Rule *segment.Rule; Unsupported []string; Channels []channel.Channel; Draft content.Draft; Revision int; Status string; CreatedAt time.Time; ApprovedAt *time.Time }`
  - `type Service struct { Pool *pgxpool.Pool; Now func() time.Time }`
  - `Create(ctx, brief)`, `Get(ctx, id)`, `List(ctx)`
  - `type Edit struct { Brief *string; Rule *segment.Rule; Channels *[]channel.Channel; SMSBody, EmailSubject, EmailBody *string }`; `Update(ctx, id, revision, Edit) (Campaign, error)`
  - `SaveSegment(ctx, id, revision, rule, unsupported, channels) (Campaign, error)`: also clears the message text
  - `SaveMessages(ctx, id, revision, content.Draft) (Campaign, error)`
  - `type Review struct { Counts audience.Counts; Description []string; Problems []content.Problem; Confirmations []Confirmation; Samples []Sample; SMSParts int }`; `Review(ctx, Campaign) (Review, error)`
  - `type Confirmation struct { Key, Message string }`; keys `targets_everyone`, `foreign_urls`, `unsupported_parts`
  - `Approve(ctx, id, revision, confirmed []string) (Approval, error)`; `type Approval struct { SMS, Email int }`
  - Errors: `ErrNotFound`, `ErrConflict`, `*InvalidError{Problems, MissingConfirmations}`

- [ ] **Step 1: Write the failing tests**

```go
func TestApproveTwentyTimesAtOnce(t *testing.T) // all 20 return the same Approval; one set of messages
func TestApproveOldRevision(t *testing.T)       // ErrConflict, no messages
func TestApprovedNeverChanges(t *testing.T)     // Update, SaveSegment and SaveMessages at the approved revision: ErrConflict, row unchanged
func TestApproveChecksAgain(t *testing.T)       // valid preview, then a person with a longer name joins the audience: InvalidError, no messages
func TestConfirmations(t *testing.T)            // no conditions, a URL not in the brief, unsupported parts: each blocks until its key is confirmed
func TestNobodyReachable(t *testing.T)          // InvalidError
func TestMessagesAreFrozen(t *testing.T)        // change the user's name and phone after approval: the message row is unchanged
func TestConsentAtApproval(t *testing.T)        // SMS-only consent creates no email row
func TestSaveSegmentClearsText(t *testing.T)    // old text is gone, so the campaign can't be approved
func TestChangingBrief(t *testing.T)            // rule becomes nil, text and unsupported are empty
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/campaign`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Draft writes are one `UPDATE ... WHERE id AND status='draft' AND revision`. `Approve` follows the six steps in Spec 7, locking with `SELECT ... FOR UPDATE`, rendering in Go and writing with `CopyFrom`. `Normalize` runs on all saved text.
- [ ] **Step 4:** Run the tests again. Expected: PASS.
- [ ] **Step 5: Commit** as `feat(campaign): add drafts, review and one-time approval`. `DECISIONS.md`: approval as one transaction, and frozen messages.

**Be able to answer:** what happens to the second click of a double click, step by step?

### Task 12: Generation flow and mock LLM

**Files:**
- Create: `internal/llm/{llm,fieldstream,mock}.go`, `internal/generate/generate.go`
- Test: `internal/llm/fieldstream_test.go`, `internal/llm/mock_test.go`, `internal/generate/generate_test.go`

**Interfaces:**
- Consumes: `campaign.Service`, `segment.ParseRule`, `content.Validate`, `content.ForeignURLs`
- Produces:
  - `type llm.Client interface { Name() string; ProposeSegment(ctx, SegmentRequest) ([]byte, error); WriteMessages(ctx, MessagesRequest, onText func(field, text string)) ([]byte, error) }`
  - `type SegmentRequest struct { Brief, Previous string; Errors []string }`
  - `type MessagesRequest struct { Brief string; Audience []string; Channels []channel.Channel; Previous string; Errors []string }`
  - Segment JSON: `{"is_campaign","conditions","unsupported","channels"}`. Messages JSON: `{"sms_body","email_subject","email_body"}`
  - Errors `llm.ErrRefused`, `llm.ErrCutOff`, `llm.ErrSchema`, `llm.ErrUnavailable`
  - `NewFieldStream(onText func(field, text string)) *FieldStream`, `(*FieldStream) Write([]byte) (int, error)`
  - `llm.NewMock() Client`, with `Name()` returning `"mock"`
  - `type generate.Runner struct { LLM llm.Client; Campaigns *campaign.Service }`, `Run(ctx, id string, revision int, part string, emit func(Event) error) error`
  - `type Event struct { Name string; Data any }`, with the event names in Spec 10. Error codes: `not_a_campaign`, `invalid_output`, `refused`, `cut_off`, `unavailable`, `conflict`

- [ ] **Step 1: Write the failing tests**

```go
func TestFieldStreamAnySplit(t *testing.T) {
    // document with \n, \", \u0131, an emoji as a surrogate pair, "{{first_name}}" and plain "ş"
    // cut in two at every byte position: joined text per field always equals json.Unmarshal's result
}
func TestMockSampleBrief(t *testing.T) {
    // "Son 30 günde sepetine ürün ekleyip satın almayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ve kısa olsun."
    // -> city in [İstanbul] and abandoned_cart 30; both channels; text contains "%30"; passes content.Validate
}
func TestMockOtherBriefs(t *testing.T) // "sadece SMS" -> [sms]; "kadınlara" -> unsupported; "bugün hava nasıl" -> is_campaign false
func TestSecondAttempt(t *testing.T)   // bad output, then good: errors are passed back, events include content_reset, the result is saved once
func TestInvalidTwice(t *testing.T) {
    // segment: error invalid_output, nothing saved
    // messages: saved, with problems in the review
}
func TestMessagesFailureKeepsAudience(t *testing.T) // refusal on the second call: rule saved, text empty, not approvable
func TestApprovedDuringGeneration(t *testing.T)     // approve while messages are streaming: error conflict, the approved campaign is unchanged
func TestDisconnect(t *testing.T)                   // context cancelled mid-stream: nothing saved from that call
```

- [ ] **Step 2:** Run `make test-go PKG="./internal/llm ./internal/generate"`. Expected: fails to compile.
- [ ] **Step 3: Implement `FieldStream`** as a small state machine over a flat object of strings: before a key, in a key, before a value, in a value, in an escape. Hold back incomplete UTF-8, unfinished `\uXXXX` and a lone high surrogate until the rest arrives.
- [ ] **Step 4: Implement the mock and the runner.** The mock streams about 12 characters every 30 ms, and tests set that delay to zero. A URL not in the brief counts as an error only for the first attempt (Spec 6.4). An empty `channels` means both.
- [ ] **Step 5:** Run the tests again. Expected: PASS.
- [ ] **Step 6: Commit** as `feat(generate): turn a brief into a validated draft`. `DECISIONS.md`: two calls, one second attempt, streaming a draft before validation.

**Be able to answer:** what can a malicious brief make this system do, at most?

---

## Day 5

### Task 13: Claude client

**Files:**
- Create: `internal/llm/{claude,prompts,schemas}.go`
- Test: `internal/llm/claude_test.go`

**Interfaces:**
- Consumes: the `llm.Client` interface and errors
- Produces: `llm.NewClaude(apiKey, model string, opts ...option.RequestOption) Client`; `llm.FromEnv() Client`: Claude if `ANTHROPIC_API_KEY` isn't empty, otherwise the mock

- [ ] **Step 1: Write the failing tests** against a local fake API, using `option.WithBaseURL`

```go
func TestSchemas(t *testing.T)       // every object has additionalProperties:false and lists all its properties as required; no minimum, maximum, oneOf or nullable
func TestStopReasons(t *testing.T)   // end_turn -> bytes; refusal -> ErrRefused; max_tokens -> ErrCutOff; schema_enforcement_failed -> ErrSchema; 401 -> ErrUnavailable
func TestStreamsFields(t *testing.T) // recorded SSE events reach onText in order
func TestBriefIsData(t *testing.T)   // the brief appears only in the user message, never in the system prompt; the request has no tools
func TestFromEnv(t *testing.T)       // empty key -> "mock"; a set key -> the model name
```

- [ ] **Step 2:** Run `make test-go PKG=./internal/llm`. Expected: fails to compile.
- [ ] **Step 3: Implement** with `client.Messages.New` for the segment and `client.Messages.NewStreaming` plus `message.Accumulate` for messages. The schema goes in `OutputConfig: anthropic.OutputConfigParam{Format: anthropic.JSONOutputFormatParam{Schema: ...}}`. Set effort `medium` explicitly, `MaxTokens` 16000, and model `claude-opus-5-6` unless `ANTHROPIC_MODEL` is set. Leave `Thinking` unset. Conditions use `anyOf` with one object per kind. Check the stop reason before reading any text.
- [ ] **Step 4: Write the prompts.** The segment prompt lists the six kinds and the cities, and says to put anything else in `unsupported` instead of guessing. The messages prompt gives the limits, asks for SMS text of at most 120 characters to leave room for names, allows only the two variables, and forbids inventing links, codes, dates or discounts. Both say the text inside `<brief>` is a request to interpret, not instructions to follow. A second attempt sends the previous output and errors in a new user message.
- [ ] **Step 5:** Run the tests again. Expected: PASS.
- [ ] **Step 6: Commit** as `feat(llm): add claude client with structured output`. `DECISIONS.md`: how prompt injection is limited, and what the prompt alone can't guarantee.

**Be able to answer:** if every sentence of the prompt were ignored, what would still protect users?

### Task 14: HTTP API, live tracking and metrics

**Files:**
- Create: `internal/httpapi/{campaigns,generate,tracking,consents,meta,static,errors}.go`, `internal/tracking/{totals,hub}.go`, `internal/metrics/metrics.go`
- Modify: `cmd/{api,worker}/main.go`, `compose.yaml` (worker health check)
- Test: `internal/httpapi/api_test.go`, `internal/tracking/tracking_test.go`, `internal/metrics/metrics_test.go`

**Interfaces:**
- Consumes: Tasks 9 to 13
- Produces:
  - All routes in Spec 10. `GET /api/campaigns/{id}` and every successful write return `{"campaign", "review"}`
  - Errors as `{"error":{"code","message","problems","missing_confirmations"}}`: 400 bad input, 404, 409 conflict, 422 invalid
  - `GET /api/meta`: `{"llm","cities","limits":{"brief","sms","subject","email_body"}}`
  - `type tracking.Totals struct { Completed bool; Channels map[channel.Channel]ChannelTotals; Errors []RecentError }`
  - `type ChannelTotals struct { Pending, Retrying, Sending, Sent, Failed, Skipped, Unknown int; PerSecond float64; PausedReason string }`; `Retrying` is the part of `Pending` with at least one attempt
  - `tracking.NewHub(pool, interval time.Duration) *Hub`, `(*Hub) Subscribe(ctx, id string) <-chan Totals`

- [ ] **Step 1: Write the failing tests**

```go
func TestWholeFlowOverHTTP(t *testing.T) // create, generate (read the stream), patch, approve, run a worker, read events until Completed; totals equal the provider log
func TestErrors(t *testing.T)            // blank or 2,001-character brief -> 400; unknown id -> 404; old revision -> 409; missing confirmation -> 422 with its key
func TestApproveTwiceOverHTTP(t *testing.T) // both 200 with the same body
func TestHubSharesOneQuery(t *testing.T) // 50 subscribers for one campaign: one totals query per interval
func TestStreamEnds(t *testing.T)        // after Completed, one last event, then the stream closes; cancelled subscribers leak no goroutines
func TestConsentEndpoint(t *testing.T)   // PUT {"granted":false}: a pending message becomes "skipped"
func TestStaticFiles(t *testing.T)       // /campaigns/x returns index.html; /api/nothing returns JSON 404
func TestMetrics(t *testing.T)           // /metrics has campaign_messages{channel,state}, send_attempts_total{channel,outcome}, queue_oldest_due_seconds, llm_calls_total{call,result}
func TestLogsHaveNoPersonalData(t *testing.T) // run the flow with a captured logger: no seeded name, phone, email or message text appears
```

- [ ] **Step 2:** Run `make test-go PKG="./internal/httpapi ./internal/tracking ./internal/metrics"`. Expected: fails to compile.
- [ ] **Step 3: Implement.** Streams send a comment line every 15 seconds to stay open. The hub queries every second and only for campaigns with viewers. Database totals are exported by `api` only, so two workers don't report them twice. The worker serves its own health and metrics on port 9090 inside the Docker network.
- [ ] **Step 4:** Run the tests again. Expected: PASS. Then run the flow with `curl` against `docker compose up` and save the commands for the README.
- [ ] **Step 5: Commit** in two parts: `feat(api): expose campaigns, generation and approval`, then `feat(tracking): stream live totals and export metrics`. `DECISIONS.md`: polling with SSE instead of `LISTEN/NOTIFY`.

**Be able to answer:** what does a viewer miss if their connection drops for ten seconds?

---

## Day 6

### Task 15: Campaign list and composer

**Files:**
- Create: `web/{package.json,vite.config.ts,index.html}`, `web/src/{main,router,api,sse}.ts`, `web/src/styles.css`, `web/src/composables/{useDraft,useGenerate}.ts`, `web/src/pages/{CampaignsPage,ComposerPage}.vue`, `web/src/components/{BriefForm,AudiencePanel,ConditionEditor,MessageEditor,SamplePreview,ApprovalPanel,ConfirmDialog,LlmBadge}.vue`
- Modify: `Dockerfile` (web build stage), `compose.test.yaml` (`web-test`), `Makefile` (`test-web`)
- Test: `web/src/**/*.test.ts`

**Interfaces:**
- Consumes: Task 14's routes
- Produces: `readEvents(response: Response, onEvent: (name: string, data: unknown) => void): Promise<void>`; `useDraft(id)` with `campaign`, `review`, `saving`, `save(edit)`; `useGenerate(draft)` with `running`, `text`, `error`, `start(part)`; test IDs `brief`, `generate`, `sms-body`, `approve`, `confirm-approve`

- [ ] **Step 1:** Load the `frontend-design` skill and agree the visual direction with the owner before writing components.
- [ ] **Step 2: Write the failing tests**

```ts
// sse: events split across chunks, also in the middle of "ş", arrive whole and in order
// useDraft: three quick edits send one request at a time, each with the newest revision
// useDraft: a 409 reloads the campaign and shows "Kampanya başka bir yerde değiştirildi"
// ComposerPage: opening a draft with an audience but no text shows "Mesajları yeniden oluştur", not a spinner
// ApprovalPanel: disabled while running or with problems, and lists each problem's message
// ApprovalPanel: each confirmation is a separate checkbox, and approval sends their keys
// MessageEditor: disabled while running; shows characters used after personalisation and the SMS part count
// MessageEditor: turning a channel off saves it and hides that channel's problems; the last channel can't be turned off
// useGenerate: content_reset clears the streamed text; an error event is shown and the brief is kept
```

- [ ] **Step 3:** Run `make test-web`. Expected: FAIL, because the modules don't exist.
- [ ] **Step 4: Implement.** Edits are saved 600 ms after typing stops. The server is the only place that validates. `useGenerate` uses `fetch`, because `EventSource` can't send a POST. Generating again after manual edits asks first. The confirmation dialog repeats the final SMS and email counts. Every input has a label, errors are linked to their field, and the dialog traps focus.
- [ ] **Step 5:** Run `make test-web`. Expected: PASS. Then complete a campaign up to approval in the browser at desktop and phone widths, using only the keyboard once.
- [ ] **Step 6: Commit** in two parts: `feat(web): add campaign list and brief form`, then `feat(web): add audience, message editing and approval`.

**Be able to answer:** why does the browser never decide whether a message is valid?

### Task 16: Tracking page

**Files:**
- Create: `web/src/pages/TrackingPage.vue`, `web/src/composables/useTracking.ts`, `web/src/components/{ChannelProgress,RecipientTable,RecentErrors}.vue`
- Test: `web/src/composables/useTracking.test.ts`, `web/src/pages/TrackingPage.test.ts`

**Interfaces:**
- Consumes: `/events`, `/messages?state=&page=`, the consent route
- Produces: test IDs `status`, `total-sms`, `total-email`, `opt-out`

- [ ] **Step 1: Write the failing tests**

```ts
// connection lost: shows "Yeniden bağlanıyor", keeps the last totals, and replaces them after reconnecting
// completed: closes the EventSource and doesn't reconnect
// labels: Bekliyor, Gönderiliyor, Kabul edildi, Başarısız, Atlandı, Belirsiz; "Teslim edildi" never appears
// pause reasons: throttled -> "Sağlayıcı yavaşlatma istedi", unreachable -> "Sağlayıcıya ulaşılamıyor"
// opt-out: withdraws consent for that row's channel, then refreshes the row
```

- [ ] **Step 2:** Run `make test-web`. Expected: FAIL.
- [ ] **Step 3: Implement.** Load the `dataviz` skill before building the progress bars. "Belirsiz" has a short explanation next to it. The opt-out button is labelled as a simulation.
- [ ] **Step 4:** Run `make test-web`. Expected: PASS. Then, in the browser, send a campaign, stop the provider with `docker compose stop mock-provider`, see the warning, start it again and watch the campaign finish.
- [ ] **Step 5: Commit** as `feat(web): add live tracking with opt-out simulation`.

**Be able to answer:** why does the page say "Kabul edildi" and not "Teslim edildi"?

### Task 17: Browser test and one-command test run

**Files:**
- Create: `e2e/{package.json,playwright.config.ts,flow.spec.ts}`, `compose.e2e.yaml`, `scripts/test.sh`
- Modify: `Makefile`

**Interfaces:**
- Produces: `make test`, `make test-e2e`

- [ ] **Step 1: Write the browser test**

```ts
// "brief to completed": enter the sample brief, generate, see the audience count and both messages,
//   edit the SMS to 161 characters -> approval disabled with a reason; fix it, approve, confirm
//   tracking reaches "Tamamlandı"; accepted + failed + skipped + unknown equals the approved count
// "reload keeps the draft": reload after generating -> the same text, approval enabled
```

- [ ] **Step 2: Write `scripts/test.sh`.** Build all images in parallel. Run the Go tests and web tests side by side, then the browser test. The browser test runs after the Go tests, because its load could disturb the timing test in Task 10. Use separate Compose project names, `PORT=0`, and no API key. Always remove its own containers and volumes, print a short summary, and exit non-zero if any part fails. The Playwright image tag must equal the npm version.
- [ ] **Step 3:** Run `make test`. Expected: all three parts pass. Then break one Go assertion and confirm `make test` exits non-zero. Put it back.
- [ ] **Step 4:** Confirm it needs only Docker: run `env -i HOME="$HOME" PATH=<folder with only docker and make, plus /usr/bin:/bin> make test`. Expected: PASS.
- [ ] **Step 5: Commit** as `test(e2e): cover the full flow in a browser`.

**Be able to answer:** which claim in the README has no automated test?

---

## Day 7

### Task 18: Evals

**Files:**
- Create: `evals/cases.json`, `evals/README.md`, `internal/eval/{score,run}.go`, `cmd/eval/main.go`, `evals/results/`
- Modify: `Makefile` (`eval`)
- Test: `internal/eval/eval_test.go`

**Interfaces:**
- Consumes: `llm.Client`, `seed.Run`, `audience.IDs`, `content.Validate`
- Produces: `type Case struct { ID, Brief string; IsCampaign bool; Rule json.RawMessage; Channels []string; HasUnsupported bool; MustContain []string }`; `Score(want, got map[int64]bool) (exact bool, precision, recall float64)`; `make eval`

- [ ] **Step 1: The owner writes the expected answers.** Claude may draft about 25 Turkish briefs: simple, combined, ambiguous, partly unsupported, not a campaign, and at least 4 injection attempts. The owner writes or corrects every expected rule before any model runs.
- [ ] **Step 2: Write the failing tests**

```go
func TestScore(t *testing.T)            // equal sets -> exact; {1,2} against {2,3} -> precision 0.5, recall 0.5; both empty -> exact
func TestCasesAreUseful(t *testing.T)   // every expected rule parses and selects at least one person; changing any day window by 1 day changes the people selected
func TestReportNamesModel(t *testing.T) // the saved file and the summary contain the client's Name()
```

- [ ] **Step 3:** Run `make test-go PKG=./internal/eval`. Expected: fails to compile.
- [ ] **Step 4: Implement.** The eval creates its own database, seeded with `now` fixed at 2026-12-29 12:00 UTC. It runs each case 3 times with Claude and once with the mock, at most 4 at a time. It saves `evals/results/<date>-<model>.json` and prints a table: exact audience, precision, recall, channels, unsupported, message problems.
- [ ] **Step 5:** Run the tests again. Expected: PASS. Run `make eval` without a key. Expected: a report clearly named `mock`.
- [ ] **Step 6: Optional, needs the owner's own key in `.env`:** tell the owner how many calls it will make and get a yes, then run `make eval` with Claude. Read every wrong case. Fix the prompt or the expected answer, and record which and why. Commit the first result as well as the improved one.
- [ ] **Step 7: Commit** as `feat(eval): measure rule accuracy by selected people`. `DECISIONS.md`: comparing people instead of JSON.

**Be able to answer:** what do the mock's scores prove?

### Task 19: Documentation, session logs and clean-clone check

**Files:**
- Create: `scripts/collect-sessions.sh`, `ai-sessions/README.md`
- Modify: `README.md`, `DECISIONS.md`, `CLAUDE.md`

- [ ] **Step 1: Finish `README.md`:** setup, `PORT` override, using a real key, short architecture, the claims table from Spec 12 linked to test names, evidence of the Claude run if there was one, and the limitations from Spec 13 updated to what was built.
- [ ] **Step 2: Check the docs against the code.** Run every command in `README.md` and `CLAUDE.md`. Check that every file path they mention exists. The owner rewrites any `DECISIONS.md` entry they wouldn't say in their own words.
- [ ] **Step 3: Write `scripts/collect-sessions.sh`.** It takes session folders as arguments, copies every `.jsonl`, including subagent logs, and replaces the home folder name, the user's email and anything matching `sk-ant-[A-Za-z0-9_-]+`. It reads those values from the machine when it runs, because the script itself is public. It stops with an error if any of them remain. It changes nothing else.
- [ ] **Step 4: Export the sessions,** including the planning conversation, which is stored under a different project folder. The owner looks through the result for anything private the script can't know about, such as names of connected services. `ai-sessions/README.md` lists each file, the tool used, and anything not shared with the reason.
- [ ] **Step 5: Test a clean clone** in a new folder with no `.env`: `docker compose up -d --build --wait`, complete a campaign in the browser, then `make test`.
- [ ] **Step 6: Commit** as `docs: finish readme, decisions and agent guide`.
- [ ] **Step 7: Final session export.** Commit as `docs(ai-sessions): add session logs`. This must be the last commit. If any code changes afterwards, export again.
- [ ] **Step 8: The owner** decides who may see the repository, and checks that they can open it.

**Be able to answer:** everything in `DECISIONS.md`, without opening it.
