# Smart Campaign Composer

A marketer will write a campaign request in Turkish, review the audience and SMS and email text that Claude proposes, and approve it for sending. So far there are the database schema, the Compose stack, health checks, seed data, the audience rules, the message rules, campaign drafts and their approval, sending by two workers through a shared rate limit, a mock SMS and email provider, and the step that turns a request into a draft, with Claude or a mock model.

## Setup

You need Docker with Compose. No `.env` file and no API key.

```sh
make up     # or: docker compose up -d --build --wait
curl -i localhost:8080/readyz
make down
```

`/healthz` says the process is running. `/readyz` says it can reach a migrated database. If port 8080 is taken, run `PORT=18080 make up` and use that port.

## Seed data

The first start fills the database with 5,000 fake users, their SMS and email consents, and 90 days of cart and purchase events, ending at the time of that start. Later starts keep it. `docker compose down -v` deletes it, so the next start makes it again.

Emails use `example.com` and phone numbers start with `+90 000`, so nothing can reach a real person.

## Audience rules

A rule is a list of conditions that must all match, on city, cart and purchase events, abandoned carts, purchase count, total spent and sign-up date. `internal/segment` reads a rule from JSON, rejects unknown kinds, fields and values, and describes it in Turkish. Nothing in the running app uses it yet.

## Claude

`internal/llm` has a client for the Claude API and a mock that needs no key. It uses Claude if `ANTHROPIC_API_KEY` is set, and the mock if it is empty. Nothing in the running app calls either of them yet, so a key has no effect so far.

To set a real key, create one in the [Claude Console](https://platform.claude.com), copy `.env.example` to `.env` and put the key after `ANTHROPIC_API_KEY=`. Git ignores `.env`, and Compose passes the key to the api container. Calls are billed to the account of the key. If a key doesn't work, the calls fail with an error; the app doesn't switch to the mock.

`ANTHROPIC_MODEL` is for another model than `claude-opus-5-6`. It has to support structured outputs and the effort setting. `compose.yaml` doesn't pass it to a container yet.

What is sent to Anthropic:

- the campaign request as the marketer wrote it, so it shouldn't contain customer data
- for the text, also the channels and the description of the audience, such as "Şehir: İstanbul"
- for a second attempt, also the first answer and what was wrong with it
- the version of the SDK and of Go, the operating system and the processor type

Customers' names, phone numbers and email addresses from the database are never sent. The default model needs an account with 30-day data retention; see [how Anthropic keeps API data](https://platform.claude.com/docs/en/manage-claude/api-and-data-retention).

## Mock model

The stand-in for Claude needs no API key. It reads only a few fixed Turkish phrases in the request: cities, "son N gün", cart and purchase words, a percentage right before "indirim", and channel names. It doesn't try to understand more. A number, a period or a negation outside these phrases isn't applied, but listed for the marketer to confirm, for example "90 gün içinde satın almayan" or "İstanbul'da yaşamayan". Some of what it lists would be a normal condition for Claude, such as "1000 TL'den fazla harcayan". Other words that it doesn't know can go unnoticed, so read the audience before you approve it.

Its text is always the same few sentences, and it never adds a link, a code, a date or a discount that the request doesn't have.

## Mock provider

The `mock-provider` service stands in for an external SMS and email service. The workers send to it. It takes `POST /v1/sms/messages` and `POST /v1/email/messages` with an `Idempotency-Key` header, accepts each key once, and allows 100 requests per second on each channel. By default it is also sometimes slow, fails, asks the sender to wait or drops the connection; `.env.example` lists the settings. `GET /v1/log` shows requests and deliveries, and `PUT /control/faults` scripts the next answers of a channel, for example `{"channel":"sms","faults":["drop","429:2"]}`.

It publishes no port, so call it from inside the Compose network. It keeps everything in memory: a restart forgets the accepted keys, and the duplicate protection with them.

## Sending

Two `worker` containers send the messages of approved campaigns. So far nothing in the app can approve one, so they find nothing to do. What they promise, each with its test in `internal/worker`:

- **At most 100 requests per second on each channel**, for all workers together, as long as the times that requests take to arrive differ by less than 150 ms. The real speed is about 83 (`TestRateLimitAcrossWorkers`).
- **No message is delivered twice**, also when connections drop or a worker crashes (`TestNoDuplicatesUnderFaults`, `TestCrashRecovery`). For a request whose answer got lost, this depends on the provider honouring the `Idempotency-Key`.
- **A 429 pauses the channel for all workers** (`TestThrottlePausesChannel`), and a provider that can't be reached uses up no attempts (`TestOutageUsesNoAttempts`).
- **Nobody who has withdrawn consent gets another request** (`TestConsentWithdrawn`). Consent is checked in the database just before each one, so a withdrawal in the milliseconds after that check comes too late.
- **A stopped worker finishes what it has started** and gives back the rest (`TestShutdown`). The messages of a crashed worker wait for up to 60 seconds.

A message ends as `sent`, `failed`, `skipped` (consent withdrawn) or `unknown`. `unknown` means that we gave up and the provider may have accepted it. `sent` means that the provider accepted it, not that it reached the person.

The workers log message IDs, outcomes and reason codes: `docker compose logs worker`.

## Tests

The Go tests need only Docker and make. They run in containers against a temporary PostgreSQL.

```sh
make test-go
make test-go PKG=./internal/db RUN=TestMigrateTwiceIsSafe
```

## Layout

The api and the workers are Go programs backed by one PostgreSQL database. A one-off `setup` container runs the migrations and seeds an empty database before they start. The full design is in `docs/superpowers/specs/`, and the reasons for the main choices are in `DECISIONS.md`.

## Known limitations

- There is no login, so the app only listens on this computer (`127.0.0.1`).

Not built yet:

- generating from the app (`internal/generate` turns a request into an audience and text, with Claude or the mock model, but nothing calls it yet)
- the HTTP API for campaigns (`internal/campaign` has drafts, review and approval, but nothing calls it yet)
- web interface
