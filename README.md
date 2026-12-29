# Smart Campaign Composer

A marketer will write a campaign request in Turkish, review the audience and SMS and email text that Claude proposes, and approve it for sending. So far there are the database schema, the Compose stack, health checks, seed data, the audience rules and the message rules.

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

- Claude integration and writing the message text
- campaign approval
- sending: workers, rate limit and mock provider
- web interface
