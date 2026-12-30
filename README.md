# Smart Campaign Composer

A marketer writes a campaign request in Turkish, reviews the audience and the SMS and email text that Claude proposes, and approves it. Two workers then send it through a mock provider, while the marketer watches the messages go out.

## Setup

You need Docker with Compose. No `.env` file and no API key.

```sh
make up     # or: docker compose up -d --build --wait
curl -i localhost:8080/readyz
make down
```

`/healthz` says the process is running. `/readyz` says it can reach a migrated database. If port 8080 is taken, run `PORT=18080 make up` and use that port.

## Web interface

Open `http://localhost:8080`. The interface is in Turkish.

1. **Write the request.** The app proposes an audience and writes an SMS and an email for it. The text appears while it is being written, marked as a draft.
2. **Check the draft.** The left side of the page is what you decide. The right side is what comes out of it: how many people get a message, and what up to three of the real recipients will see. You can change or remove conditions, turn a channel off and edit every text. Changes are saved by themselves.
3. **Approve it.** The panel at the bottom says what still blocks the approval and what you have to confirm. A last question repeats the numbers. After that the messages go out, and the campaign can't be changed any more.
4. **Watch it being sent.** For each channel, the page counts the messages in every state once a second. It says when the provider slows the sending down or can't be reached. If the page loses its own connection, it keeps the last numbers, says that they can be old, and connects again by itself. Below is the list of recipients, with filters.

To see more than a few seconds of sending, use a request to everyone, such as "Tüm müşterilere %20 indirim duyur." While it is being sent, you can:

- press "Bu kanaldan çıkar (simülasyon)" next to somebody who is still waiting. This withdraws the person's consent for that channel, and the message ends as "Atlandı" (skipped), or as "Belirsiz" (unclear) if an earlier attempt may have been accepted.
- stop the provider with `docker compose stop mock-provider`, and start it again with `docker compose start mock-provider`. Nothing is lost in between.

It can be used with the keyboard alone and from a width of 360 px. The page loads nothing from other servers: its typeface, Schibsted Grotesk (SIL Open Font License), comes with the app.

## Try it with curl

This makes a campaign from a request, shows the draft, approves it and follows the sending until it is completed. On the way it withdraws the consent of one person who is still waiting, so one message ends as `skipped`. It uses the mock model unless you have set a key.

```sh
API=localhost:8080/api
JSON='Content-Type: application/json'
ID=$(curl -s $API/campaigns -H "$JSON" -d "{\"brief\":\"Son 30 günde sepetine ürün ekleyip satın almayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ve kısa olsun.\"}" | sed 's/.*"campaign":{"id":"\([^"]*\).*/\1/')
curl -sN $API/campaigns/$ID/generate -H "$JSON" -d '{"revision":1,"part":"all"}'
curl -s $API/campaigns/$ID
curl -s $API/campaigns/$ID/approve -H "$JSON" -d '{"revision":3,"confirmed":[]}'
PERSON=$(curl -s "$API/campaigns/$ID/messages?state=pending&channel=sms&page=2" | sed 's/.*"user_id":\([0-9]*\).*/\1/')
curl -s -X PUT $API/users/$PERSON/consents/sms -H "$JSON" -d '{"granted":false}'
curl -sN $API/campaigns/$ID/events
curl -s "$API/campaigns/$ID/messages?state=skipped"
```

If the approval answers with `invalid`, it lists what to correct and which confirmations are missing; put their keys into `confirmed`.

## Seed data

The first start fills the database with 5,000 fake users, their SMS and email consents, and 90 days of cart and purchase events, ending at the time of that start. Later starts keep it. `docker compose down -v` deletes it, so the next start makes it again.

Emails use `example.com` and phone numbers start with `+90 000`, so nothing can reach a real person.

## Audience rules

A rule is a list of conditions that must all match, on city, cart and purchase events, abandoned carts, purchase count, total spent and sign-up date. `internal/segment` reads a rule from JSON, rejects unknown kinds, fields and values, and describes it in Turkish.

## Claude

The api asks Claude if `ANTHROPIC_API_KEY` is set, and a mock model if it is empty. `GET /api/meta` says which one.

To set a real key, create one in the [Claude Console](https://platform.claude.com), copy `.env.example` to `.env` and put the key after `ANTHROPIC_API_KEY=`. Git ignores `.env`, and Compose passes the key to the api container. Calls are billed to the account of the key. If a key doesn't work, the calls fail with an error; the app doesn't switch to the mock. `docker compose logs api` then shows the cause, such as `HTTP 401, authentication_error`.

`ANTHROPIC_MODEL` is for another model than `claude-opus-5-6`. It has to support structured outputs and the effort setting.

What is sent to Anthropic:

- the campaign request as the marketer wrote it, so it shouldn't contain customer data
- for the text, also the channels and the description of the audience, such as "Şehir: İstanbul"
- for a second attempt, also the first answer and what was wrong with it
- the version of the SDK and of Go, the operating system and the processor type

Customers' names, phone numbers and email addresses from the database are never sent. The default model needs an account with 30-day data retention; see [how Anthropic keeps API data](https://platform.claude.com/docs/en/manage-claude/api-and-data-retention).

## Mock model

The stand-in for Claude needs no API key: it reads a few fixed Turkish phrases (cities, "son N gün", cart and purchase words, a percentage right before "indirim", channel names) and always writes the same few sentences. Every other word has to be on a short list of harmless ones, such as "müşteri" or "gönder"; if it isn't, its clause is listed for the marketer to confirm, and a discount in that clause isn't offered.

## Mock provider

The `mock-provider` service stands in for an external SMS and email service. The workers send to it. It takes `POST /v1/sms/messages` and `POST /v1/email/messages` with an `Idempotency-Key` header, accepts each key once, and allows 100 requests per second on each channel. By default it is also sometimes slow, fails, asks the sender to wait or drops the connection; `.env.example` lists the settings. `GET /v1/log` shows requests and deliveries, and `PUT /control/faults` scripts the next answers of a channel, for example `{"channel":"sms","faults":["drop","429:2"]}`.

It publishes no port, so call it from inside the Compose network. It keeps everything in memory: a restart forgets the accepted keys, and the duplicate protection with them.

## Sending

Two `worker` containers send the messages of approved campaigns. What they promise, each with its test in `internal/worker`:

- **At most 100 requests per second on each channel**, for all workers together, as long as the times that requests take to arrive differ by less than 150 ms. The real speed is about 83 (`TestRateLimitAcrossWorkers`).
- **No message is delivered twice**, also when connections drop or a worker crashes (`TestNoDuplicatesUnderFaults`, `TestCrashRecovery`). For a request whose answer got lost, this depends on the provider honouring the `Idempotency-Key`.
- **A 429 pauses the channel for all workers** (`TestThrottlePausesChannel`), and a provider that can't be reached uses up no attempts (`TestOutageUsesNoAttempts`).
- **Nobody who has withdrawn consent gets another request** (`TestConsentWithdrawn`). Consent is checked in the database just before each one, so a withdrawal in the milliseconds after that check comes too late.
- **A stopped worker finishes what it has started** and gives back the rest (`TestShutdown`). The messages of a crashed worker wait for up to 60 seconds.

A message ends as `sent`, `failed`, `skipped` (consent withdrawn) or `unknown`. `unknown` means that we gave up and the provider may have accepted it. `sent` means that the provider accepted it, not that it reached the person.

The workers log message IDs, outcomes and reason codes: `docker compose logs worker`.

## Tracking and metrics

`GET /api/campaigns/{id}/events` is a stream of server-sent events. Every second it sends the complete totals of an approved campaign: messages by state, the speed, whether a channel is paused and why, and the most common errors. It ends when the campaign is completed. A viewer whose connection drops misses nothing that the next event doesn't have. `GET /api/campaigns/{id}/messages` lists the recipients.

Prometheus metrics, which hold no customer data:

- `localhost:8080/metrics`: `campaign_messages` by channel and state, `queue_oldest_due_seconds`, and `llm_calls_total` by call and result. The numbers from the database are at most 5 seconds old.
- port 9090 of each worker, inside the Docker network only: `send_attempts_total` by channel and outcome, and `send_duration_seconds`. To see them: `docker compose exec worker wget -qO- http://127.0.0.1:9090/metrics`

## Tests

The tests need only Docker and make. The Go tests run in containers against a temporary PostgreSQL. `make test-web` checks the types of the web app, runs its tests and builds it.

```sh
make test-go
make test-go PKG=./internal/db RUN=TestMigrateTwiceIsSafe
make test-web
```

The tests of the web app use a simulated browser and stand in for the server.

## Evals

The tests check our code. The evals measure the model: 31 Turkish briefs, among them ambiguous ones and 4 injection attempts. For each campaign we expect an audience, the channels, and something that its texts have to name, such as the discount or the free shipping. An audience is compared by the people it selects. One brief is so vague that its audience isn't scored.

```sh
make eval
```

What has been measured so far:

- **Claude: nothing.** No eval has been run with it, so we have no number for how well it reads briefs.
- **The mock:** `evals/results/2026-12-30-mock.json`. It only shows that the eval itself runs, and says nothing about Claude.
- **The expected answers** were drafted by an AI and not yet checked by a person.

With a key, `make eval` prints how many calls it would make to which model, and stops. `make eval EVAL_CONFIRM=yes` makes them, and they cost money. The yes only counts when it is typed there, not in `.env`. `evals/README.md` explains the scores and how to check the expected answers.

## Layout

The api and the workers are Go programs backed by one PostgreSQL database. The web app in `web/` is Vue with TypeScript; the image builds it, and the api serves it. A one-off `setup` container runs the migrations and seeds an empty database before they start. The full design is in `docs/superpowers/specs/`, and the reasons for the main choices are in `DECISIONS.md`.

## Known limitations

- There is no login, so the app only listens on this computer (`127.0.0.1`), answers only to `localhost` and its addresses, and refuses requests that another website sends from your browser. `ALLOWED_HOSTS` adds names to answer to.
