# Smart Campaign Composer

A marketer will write a campaign request in Turkish, review the audience and SMS and email text that Claude proposes, and approve it for sending. So far there are the database schema, the Compose stack, health checks, seed data, the audience rules, the message rules, campaign drafts and their approval, the rate limiter, the send queue, a mock SMS and email provider, and the step that turns a request into a draft, with a mock model.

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

## Mock model

`internal/llm` has a stand-in for Claude that needs no API key. It looks for a few Turkish words in the request: cities, "son N gün", cart and purchase words, a percentage and channel names. It lists some things it recognises but can't express, such as "kadınlara", for the marketer to confirm. Its text is always the same few sentences, and it never adds a link, a code, a date or a discount that the request doesn't have.

## Mock provider

The `mock-provider` service stands in for an external SMS and email service, and nothing in the app calls it yet. It takes `POST /v1/sms/messages` and `POST /v1/email/messages` with an `Idempotency-Key` header, accepts each key once, and allows 100 requests per second on each channel. By default it is also sometimes slow, fails, asks the sender to wait or drops the connection; `.env.example` lists the settings. `GET /v1/log` shows requests and deliveries, and `PUT /control/faults` scripts the next answers of a channel, for example `{"channel":"sms","faults":["drop","429:2"]}`.

It publishes no port, so call it from inside the Compose network. It keeps everything in memory: a restart forgets the accepted keys, and the duplicate protection with them.

## Tests

The Go tests need only Docker and make. They run in containers against a temporary PostgreSQL.

```sh
make test-go
make test-go PKG=./internal/db RUN=TestMigrateTwiceIsSafe
```

## Layout

The api is a Go program backed by one PostgreSQL database. A one-off `setup` container runs the migrations and seeds an empty database before the api starts. The full design is in `docs/superpowers/specs/`, and the reasons for the main choices are in `DECISIONS.md`.

## Known limitations

- There is no login, so the app only listens on this computer (`127.0.0.1`).

Not built yet:

- the Claude client (`internal/generate` turns a request into an audience and text, but only with the mock model, and nothing calls it yet)
- the HTTP API for campaigns (`internal/campaign` has drafts, review and approval, but nothing calls it yet)
- sending: the workers (the queue and the rate limiter exist, but nothing sends with them yet)
- web interface
