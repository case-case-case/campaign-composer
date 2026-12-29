# Smart Campaign Composer: design

Date: 2026-12-29
Status: approved on 2026-12-29

> This is the plan as it stood on that date. `README.md` and `DECISIONS.md` describe the system as built.

## 1. What this is and why

A marketer writes a campaign request in plain Turkish, for example: "Send a 30% discount reminder to people in Istanbul who added products to their cart in the last 30 days but didn't buy. Friendly and short." Claude proposes an audience and the SMS and email text. The marketer reviews, edits and approves. The system then sends the messages through a mock provider and shows progress live.

It is planned for seven days, from 29 December 2026 to 5 January 2027. What matters most, in this order: the work with the model, the architecture and its decisions, reliable sending, the web app, and tests and code quality.

Success means that anybody can clone the repository, run one command, complete the whole flow without an API key, and find a test behind every reliability claim.

### Goals

- The full flow works: brief, audience, messages, approval, sending, live tracking.
- Sending stays correct through double approvals, several workers, crashes, provider errors and lost responses.
- Claude's output is always treated as an untrusted proposal.
- Every important decision is simple enough to explain in a short talk.

### Non-goals

- The four bonus items: scheduled sending, A/B variants, content by user language, CI.
- Login and user roles, cancelling a campaign during sending, provider delivery receipts.

### Anti-goals

- Claiming "exactly once" delivery without naming the condition it depends on.
- Presenting mock LLM scores as evidence of Claude's accuracy.
- Documentation that describes something the code doesn't do.

## 2. Constraints

- Go backend, Vue 3 frontend, one PostgreSQL database, no Redis.
- `docker compose up` works on a clean copy with no `.env` file. `.env.example` documents the optional `ANTHROPIC_API_KEY`.
- `make test` needs only Docker and make, with no API key.
- SMS up to 160 characters, email subject up to 80 characters.
- At most 100 messages per second per channel, across all workers and including retries.
- Raw AI session logs go in `ai-sessions/`, with keys and personal details masked. This includes the conversation that produced this document.
- Small commits. No squash, rebase or force push.

## 3. Approaches considered

| Approach | Gains | Costs |
|---|---|---|
| **A. Postgres only (chosen)** | Approval and queueing are one transaction, so they can't disagree. One system to run, test and explain. | The database carries data, queue and rate limiter. At millions of messages a day the queue would probably need to move out. |
| B. Postgres and Redis | A common choice for queues and rate limiting, with more room to scale. | Approval must update two systems. A crash between them loses or repeats messages unless we add an outbox table and a relay process. |
| C. Kafka and separate services | Built for very high volume. | Far more setup than this volume needs. |

A was chosen because it removes a whole type of failure, and this app needs only 200 messages per second in total.

## 4. Architecture

```
Browser (Vue) ──HTTP and SSE──> api ──> Claude API or mock LLM
                                 │
                                 v
                             PostgreSQL
                                 ^
                                 │
                             worker x2 ──HTTP──> mock-provider
```

| Service | Responsibility |
|---|---|
| `postgres` | All application data, the send queue and the rate limiter |
| `setup` | Runs once: migrations, then seed data if the database is empty |
| `api` | Serves the built Vue app and the HTTP API. Talks to Claude. Never talks to the provider. |
| `worker` (2 copies) | Sends messages. Never talks to Claude. |
| `mock-provider` | Imitates an external SMS and email service. Keeps its own in-memory log and has no access to our database. |

All Go programs are built into one image and started with different commands. The API serves the frontend, so there is one address (`localhost:8080`) and no cross-origin setup.

```
cmd/            api, worker, mockprovider, setup, eval
internal/
  segment/      rule types, validation, SQL compilation
  llm/          interface, Claude client, mock
  content/      message validation, personalisation, SMS part count
  campaign/     drafts, edits, approval
  queue/        claiming, leases, outcomes
  ratelimit/    shared send slots
  provider/     HTTP client, error classification, Retry-After
  httpapi/      routes, SSE
migrations/  web/  evals/  e2e/  ai-sessions/
```

## 5. Data model

| Table | Key columns |
|---|---|
| `users` | `id`, `first_name` (may be empty), `last_name`, `email` (unique), `phone` (unique), `city`, `signed_up_at` |
| `consents` | `user_id`, `channel`, `granted`, `updated_at`; primary key (`user_id`, `channel`). A missing row means no consent. |
| `events` | `user_id`, `type` (`cart_add` or `purchase`), `product_name`, `amount_try`, `occurred_at` |
| `campaigns` | `id`, `brief`, `rule` (JSON), `unsupported` (JSON), `channels`, `sms_body`, `email_subject`, `email_body`, `revision`, `status` (`draft` or `approved`), `approved_at` |
| `messages` | `id` (UUID, also the idempotency key), `campaign_id`, `user_id`, `channel`, `recipient`, `subject`, `body`, `state`, `attempts`, `rejections`, `next_attempt_at`, `lease_token`, `lease_until`, `provider_message_id`, `last_error`, `sent_at`; unique (`campaign_id`, `user_id`, `channel`) |
| `send_slots` | `channel`, `next_slot_at`, `paused_until`, `pause_reason` (`throttled` or `unreachable`) |

Only `draft` and `approved` are stored for a campaign. "Sending" and "completed" are worked out from its messages, so two workers finishing at once can't leave it in the wrong state.

**An approved campaign never changes.** Every write to a campaign, including saving generated results, requires `status = 'draft'` and the expected `revision`. Otherwise it returns 409.

**Seed data:** 5,000 fake users from a fixed random seed, with 90 days of cart and purchase events. It includes people with no consent, consent for one channel, an empty first name and a very long first name, plus events just inside and outside common windows such as 30 days. Emails use `example.com`. Phone numbers use the invalid prefix `+90 000`.

## 6. From brief to draft

### 6.1 Segment rule

Claude returns a flat list of conditions. All of them must match.

| Kind | Fields | Meaning |
|---|---|---|
| `city` | `op` (`in`, `not_in`), `values` | Values must be in our city list |
| `event` | `event`, `did` (true or false), `within_days` | Did or didn't add to cart or purchase in the window |
| `abandoned_cart` | `within_days` | Added to cart in the window and has not purchased anything since the latest cart add |
| `purchase_count` | `op` (`gte`, `lte`), `value`, `within_days` | Number of purchases in the window |
| `total_spent` | `op` (`gte`, `lte`), `amount_try`, `within_days` | Total purchase amount in the window |
| `signed_up` | `op` (`within`, `before`), `days` | Signed up within the last N days, or earlier than that |

Alongside the conditions, Claude returns:

- `is_campaign`: false when the brief isn't a campaign request. The UI then asks for a new brief.
- `unsupported`: parts of the brief the rule can't express, such as "women" or "people who opened our last email".
- `channels`: the channels asked for, or both if the brief names none.

**Why flat:** Claude's structured output doesn't support recursive schemas, and a flat list is easier to show and edit. "Istanbul or Ankara" works through `values`. Other uses of "or" go into `unsupported`.

**The audience description on screen is written by our code from the validated rule**, never by Claude. What the marketer reads is therefore always what will run, even after an edit.

**"Didn't buy":** the sample brief can also mean "made no purchase at all in the last 30 days". We read it as `abandoned_cart` and show that reading on screen. The other reading is still possible with two `event` conditions.

### 6.2 Validation and SQL

1. Decode strictly. Unknown fields or kinds are errors.
2. Check values: known cities, 1 to 365 days, non-negative amounts, at most 10 conditions.
3. Each kind has its own Go function that returns a fixed SQL fragment and bind parameters. No text from Claude or the marketer ever becomes part of the SQL string.

"Now" is passed in as a parameter, which lets tests check the exact edge of a window. "Last 30 days" means the last 30 × 24 hours.

### 6.3 Claude calls

There are two calls, both using `claude-opus-5-6` by default (`ANTHROPIC_MODEL` overrides it), the official Go SDK and JSON schema output (`output_config.format`).

1. **Segment:** not streamed. The result is validated and the audience is counted. Saving it also clears any old message text and increases `revision`.
2. **Messages:** streamed. The API reads the partial JSON and forwards text to the browser as `sms_body`, `email_subject` and `email_body` arrive. The complete result is saved once, at the end.

If the second call fails, the good audience is kept and the text is empty, so the campaign can't be approved with text written for a different audience. The marketer can retry only the messages or write them by hand.

The streamed text is labelled as a draft and editing is locked while it arrives. Nothing is approvable until the complete result is saved, because validation runs on the saved campaign. According to the API docs, a string starts flowing word by word only after its first 200 bytes, so the SMS will usually appear in one piece and the email body will flow.

| Problem | Behaviour |
|---|---|
| Output fails our validation, or stop reason `schema_enforcement_failed` | One more attempt, with the validation errors included when there are any |
| Segment still invalid | Show an error, keep the brief, offer "try again" |
| Messages still invalid | Save them with the errors shown. The marketer can fix the text by hand. |
| Stop reason `refusal` or `max_tokens` | Show a clear error and save nothing from that call |
| Timeout, 429 or 5xx from Claude | The SDK's own retries, then a clear error |
| Browser disconnects | The current call is cancelled and nothing from it is saved. The marketer can generate again. |

**Mock LLM:** used when `ANTHROPIC_API_KEY` is empty. It recognises cities, day counts, cart and purchase words, percentages and channel names with simple rules, and streams its text in small pieces. The UI shows a "Mock LLM" badge. If a key is set but doesn't work, the user sees the error. The app never switches to the mock silently.

### 6.4 Message rules

- Allowed variables: `{{first_name}}` and `{{city}}`. Any other variable is an error.
- An empty first name becomes "Değerli Müşterimiz".
- **SMS length is checked after personalisation**, using the real person in the audience whose values make this text longest, including the fallback. The error names the case, for example: "167 characters for the first name Abdurrahman Can". The 80-character subject limit works the same way.
- A character is one Unicode code point. The UI also shows how many SMS parts the text needs, because Turkish letters such as ş, ğ and ı usually reduce a part from 160 to 70 characters. This is information only and doesn't block approval.
- A URL that isn't in the brief makes generated text fail validation once, so Claude gets a second try. If one is still there, or the marketer adds one, it needs the confirmation described in 6.5. The rule is the same whoever wrote the URL, so we don't need to track that.
- The email body is plain text up to 5,000 characters. It is always escaped when displayed.

### 6.5 Prompt injection

The brief is untrusted because it may contain pasted text from anywhere. The prompt marks it as data, but we don't rely on that. The real limits are structural:

- Claude has no tools and no database access, and never sees customer data.
- Its output can only be known condition kinds, message text and the `unsupported` notes. All text is escaped when shown.
- Consent is enforced in our SQL and is not part of the rule, so no rule can turn it off.
- Nothing is sent without human approval.
- The marketer must confirm two things separately before approval, and the API enforces both: a rule with no conditions (it targets everyone), and any URL that isn't in the brief. Our code detects these, not Claude.

A filled `unsupported` list also needs confirming, but that is a help, not a protection: it depends on Claude reporting honestly.

## 7. Review and approval

The marketer sees the audience as plain-language conditions with counts: matching people, reachable by SMS, reachable by email. They can:

- change a condition's values or remove it
- change the brief, which clears the audience and messages (this is how new conditions are added)
- turn a channel off
- edit all message text, with live validation and a preview for sample recipients
- generate everything again, or only the messages. The UI warns first if this would replace manual edits.

Every change increases `revision`.

**Approval is one transaction:**

1. Lock the campaign row.
2. If it is already approved at the same revision, return the existing result. If the revision differs, return 409. Approval itself doesn't change `revision`.
3. Validate the rule and messages again.
4. Find the audience as of now, keeping only people with consent for each channel.
5. Render each message and insert one row per person and channel.
6. Set the campaign to `approved`.

If any message breaks a limit, or nobody can be reached, nothing is saved and the API returns 422. A double click waits for the lock and gets the same result. The unique constraint is a second safeguard.

The audience can differ slightly from the preview if data changed in between. The tracking page shows the final numbers. Rendered text and recipient are stored, so every retry sends exactly what was approved.

## 8. Sending

### 8.1 Message states

```
pending ──> sending ──> sent
   ^           ├──────> failed    provider rejected it, or attempts ran out
   │           ├──────> skipped   consent was withdrawn before any possible delivery
   └───────────┴──────> unknown   we stopped and can't tell if it was accepted
     (retry)
```

`sent` means the provider accepted the message. We don't track handset or inbox delivery.

`attempts` goes up before each request. `rejections` goes up only when the provider clearly refused (429 or another 4xx). If `attempts` is greater than `rejections`, an attempt may have been accepted. A worker crash is covered too, because the attempt was counted and never answered.

**One rule decides every final state other than `sent`:** if an attempt may have been accepted, the message ends as `unknown`. Otherwise it ends as `failed`, or as `skipped` when consent was the reason. For example, a timeout followed by a 400 ends as `unknown`.

### 8.2 Worker loop, per channel

1. **Claim** up to 20 due messages with `FOR UPDATE SKIP LOCKED`, setting a new `lease_token` and a 60-second lease. Messages in `sending` whose lease has expired can be claimed again. One that has already used all 8 attempts goes straight to its final state.
2. **Reserve** one send slot per message (8.3) and wait for it. If the channel is busy or paused for more than 5 seconds, no slots are taken and the messages return to `pending` until the channel is free.
3. **Check just before sending**, in one SQL statement: we still hold the lease, the channel isn't paused, and consent still stands. Only then does `attempts` go up. If the channel is paused, the message returns to `pending`. If consent is gone, see 8.6. If the lease is lost, the worker drops the message.
4. **Check the slot is still valid** (8.3). If it is too late, take `attempts` back down, because nothing was sent, and return to step 2.
5. **Send** with a 5-second timeout and the message ID as `Idempotency-Key`.
6. **Record** the result only if the lease token still matches.

### 8.3 Rate limit

The limit counts requests **arriving at the provider**, because that is what a real provider would measure.

Each channel has one row in `send_slots`. Reserving moves `next_slot_at` forward by 12 ms per message, starting from the latest of the current time, `next_slot_at` and `paused_until`. The same statement refuses to reserve if that start is more than 5 seconds away. Otherwise, repeated reservations that are never used would push the next slot away faster than time passes, and the channel would stop for good.

The database returns how long to wait, so differences between worker clocks don't matter.

A token bucket was rejected because it allows a full burst plus a refill, nearly 200 messages, inside one second.

Even spacing isn't enough on its own, because a stalled worker could release many delayed messages together. So a slot expires 50 ms after its time. The worker measures this from **before** it asked for the slot, so a slow database reply counts as lateness too.

**Why this holds:** 101 requests need 100 gaps of 12 ms, which is 1,200 ms of slots. One second plus 50 ms of allowed lateness covers only 1,050 ms. That leaves 150 ms for differences in network time. If the network varies by more than that, the provider answers 429 and we slow down as in 8.4.

The cost is a real speed of about 83 per second instead of 100.

### 8.4 Results and retries

| Provider result | Action |
|---|---|
| 2xx | `sent` |
| 429 | Pause the whole channel and retry this message after `Retry-After` |
| Other 4xx | Stop, no retry |
| 5xx, timeout, dropped connection | Retry with the same idempotency key |
| Couldn't connect at all | Nothing was sent, so the attempt isn't counted. Pause the channel for 5 seconds and try again. |

- **Backoff:** starts at 1 second, doubles up to 60 seconds, plus random jitter. At most 8 attempts.
- **`Retry-After`** may be seconds or an HTTP date. A date is compared with the response's own `Date` header when present, to avoid clock differences. We may wait longer than the header says, never less. A missing or invalid header falls back to normal backoff.
- **Provider down:** because failed connections aren't counted, a provider outage delays messages instead of using up their attempts. The tracking page shows that the provider can't be reached.
- **After the last attempt:** the final state follows the rule in 8.1.

### 8.5 Lost responses and duplicates

If the provider accepts a message and the connection drops, we can't know what happened. We retry with the same key, and the provider returns the original result without sending again.

**No duplicate sending therefore depends on the provider honouring the key.** Our mock does. With a provider that doesn't, we would stop after an uncertain attempt, mark the message `unknown` and let a person decide, because a missing marketing message is better than a repeated one. `DECISIONS.md` will say this.

### 8.6 Consent withdrawn after approval

The check in step 3 runs before every attempt, including retries. If consent is gone, the message becomes `skipped`, or `unknown` if an earlier attempt may have been accepted. A withdrawal in the few milliseconds between that check and the provider receiving the request can't be stopped. Consent granted after approval doesn't add anyone to the campaign.

### 8.7 Mock provider

`POST /v1/sms/messages` and `POST /v1/email/messages`, both requiring `Idempotency-Key`. Defaults, adjustable by environment variable:

| Behaviour | Default |
|---|---|
| Normal delay | 20 to 150 ms |
| Slow response, 1 to 3 seconds | 1% |
| 500 or 503 | 3% |
| 429 with `Retry-After` of 1 to 3 seconds, alternating between the two formats | 0.5% |
| Accepts the message, then drops the connection | 1% |
| More than 100 requests in any one second on a channel | Always 429 |

A repeated key returns the original result. A repeated key with a different body returns 422. `GET /v1/log` lists requests and deliveries, and a control endpoint lets tests script exact faults. Both exist only in the mock. The log is in memory, so restarting the mock clears its known keys and the duplicate protection that depends on them.

## 9. Live tracking and operations

- **Live updates:** server-sent events. While a campaign has viewers, the API counts its messages by channel and state once a second and sends the full totals. Reconnecting needs no catch-up because every update is complete. Postgres `LISTEN/NOTIFY` was considered, but it adds moving parts for less than a second of gain.
- **Tracking page:** totals and progress per channel, current speed, messages waiting to retry, recent errors, and a recipient list that can be filtered by state.
- **Simulate opt-out:** a button on each recipient withdraws consent, so that anybody can watch a pending message become `skipped`.
- **`/healthz`** says the process is running. **`/readyz`** says it can reach a migrated database.
- **`/metrics`** on `api` and `worker`, in Prometheus format: messages by state, attempts by result, send duration, queue size, age of the oldest due message, Claude calls by result.
- Logs are structured and contain message IDs, never names, phone numbers, emails or message text.

## 10. HTTP API

| Method and path | Purpose |
|---|---|
| `POST /api/campaigns` | Create a draft from a brief (up to 2,000 characters) |
| `GET /api/campaigns`, `GET /api/campaigns/{id}` | List and read |
| `POST /api/campaigns/{id}/generate` | `part` is `all` or `messages`. Requires `revision`. The response is an event stream: `segment`, `audience`, `content_delta`, `content_reset` (a second attempt is starting), `content_final`, `error`. Events that save something carry the new `revision`. |
| `PATCH /api/campaigns/{id}` | Edit the brief, rule, channels or text. Requires `revision` |
| `POST /api/campaigns/{id}/approve` | Approve. Requires `revision`, plus the list of confirmations from 6.5 when needed |
| `GET /api/campaigns/{id}/events` | Live totals |
| `GET /api/campaigns/{id}/messages` | Recipient list, filtered by state |
| `PUT /api/users/{id}/consents/{channel}` | Grant or withdraw consent |
| `GET /api/meta` | Which LLM is in use, the city list and the text limits |

Any write with an old `revision`, or to an approved campaign, returns 409. If the marketer edits in another tab while messages are being generated, the edit wins and the generated result is discarded with a clear message.

## 11. Frontend

Vue 3, TypeScript and Vite. The interface and generated messages are in Turkish. Code and documentation are in English.

1. **Campaigns:** list with status, and "new campaign".
2. **Composer:** brief at the top, then audience, then messages, filling in as results arrive. Approval is at the bottom, with the reasons listed whenever it is disabled. A confirmation dialog repeats the final counts.
3. **Tracking:** section 9.

Loading, empty, error and disconnected states are part of the work for each page, as are keyboard use and screen-reader labels.

## 12. How we show it works

`make test` builds a separate Docker environment with its own temporary Postgres. It runs the Go tests, the Vue tests and one browser test of the full flow. The first run downloads large images.

| Claim | Test |
|---|---|
| Rules can't inject SQL | Hostile values are rejected or stay bind parameters |
| Windows are exact | Users just inside and outside the edge |
| Length holds after personalisation | Longest name and fallback cases |
| Double approval is safe | 20 simultaneous approvals create one set of messages |
| Stale edits can't be approved | Old revision returns 409 |
| Approved campaigns can't change | Approve while messages are still being generated; the late result is discarded |
| No duplicates with several workers | 4 workers, random faults; the provider log shows each message delivered at most once |
| Rate limit holds | 4 workers, 500 messages; no one-second window in the provider log exceeds 100 |
| Stalled workers don't burst | An artificially delayed worker reserves a new slot, and `attempts` is unchanged |
| A long pause doesn't block a channel | `Retry-After: 30` with several workers; sending resumes on time |
| A provider outage doesn't lose messages | Provider stopped and restarted; attempts aren't used up |
| `Retry-After` is respected | Both formats, plus missing and invalid values |
| Lost responses don't duplicate | Accept-then-drop leads to one delivery and state `sent` |
| Crashed worker recovers | Expired lease is claimed again, with one delivery. A crash on attempt 8 ends as `unknown` |
| Final states are honest | Timeout then 400 ends as `unknown`; only refusals end as `failed` |
| Consent withdrawal is respected | Withdrawn after approval, and between retries |
| Bad Claude output is contained | Invalid JSON, unknown kinds, long SMS, refusal, cut-off stream |

**Evals** measure Claude's accuracy separately from the tests. About 25 Turkish briefs each have an expected rule, expected channels and expected `unsupported` parts. They include ambiguous briefs and injection attempts.

- Rules are compared by **the people they select** from the seed data, not by their JSON.
- Messages are checked for limits, allowed variables, the right discount and no invented URLs. Tone is judged by a person.
- `make eval` uses Claude if a key is set, otherwise the mock. Reports always name the model. Mock results only show that the eval itself runs.
- A person writes or checks every expected answer. Otherwise the AI would be grading itself.

## 13. Known limitations, to be listed in the README

- No login. Anyone who can open the app can approve a campaign.
- `sent` means accepted by the provider, not delivered.
- A sending campaign can't be paused or cancelled.
- `failed` and `unknown` messages can't be resent from the UI.
- "Or" between different kinds of condition isn't supported.
- `abandoned_cart` looks at any later purchase, not at the same product.
- A real launch in Turkey would also need İYS consent sync and opt-out text in messages.
- Claude Opus 5.6 normally requires 30-day data retention at Anthropic. Briefs are sent, customer data is not.

## 14. Deliverables

- A Git repository with small commits and its whole history.
- `README.md`: setup, short architecture summary, known limitations, and evidence of any run with real Claude.
- `DECISIONS.md`: each important decision, its alternatives and why it was chosen.
- `CLAUDE.md`: commands, architecture and project rules, all matching the code.
- `ai-sessions/`: the raw `.jsonl` file of every session, including subagent logs, plus a `README.md` naming the tools used and any session that can't be shared.

**Only the owner can do these:** read and challenge the code during the sessions, write or check the eval answers, judge the tone of the Turkish text, provide an API key for the optional Claude run, and mask and export the session logs.

## 15. Order of work

1. Repository and first commit, Compose setup, migrations, seed, health checks
2. Segment rules and SQL
3. Mock provider
4. Queue, workers, rate limit and their tests
5. LLM interface, mock, Claude client, generation stream
6. Approval
7. Frontend: composer, then tracking
8. Browser test, evals, a run with real Claude
9. `README.md`, `DECISIONS.md`, `CLAUDE.md`, session logs, test from a clean clone

If time runs short, cut in this order: the campaign list page, the preview for several sample recipients, the current-speed display. The reliability tests are not cut.

## 16. Left to the builder

Go libraries for routing, migrations and database access. Vue component library and visual design. Prompt wording. Index choices. Worker pool sizes, as long as sections 8.2 and 8.3 hold. File layout inside each package.
