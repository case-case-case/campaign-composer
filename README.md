# Smart Campaign Composer

A marketer will write a campaign request in Turkish, review the audience and SMS and email text that Claude proposes, and approve it for sending. The project is at its first step: the database schema, the Compose stack and health checks.

## Setup

You need Docker with Compose. No `.env` file and no API key.

```sh
make up     # or: docker compose up -d --build --wait
curl -i localhost:8080/readyz
make down
```

`/healthz` says the process is running. `/readyz` says it can reach a migrated database. If port 8080 is taken, run `PORT=18080 make up` and use that port.

## Tests

The Go tests need only Docker and make. They run in containers against a temporary PostgreSQL.

```sh
make test-go
make test-go PKG=./internal/db RUN=TestMigrateTwiceIsSafe
```

## Layout

The api is a Go program backed by one PostgreSQL database. A one-off `setup` container runs the migrations before the api starts. The full design is in `docs/superpowers/specs/`, and the reasons for the main choices are in `DECISIONS.md`.

## Known limitations

- There is no login, so the app only listens on this computer (`127.0.0.1`).

Not built yet:

- seed data
- audience rules and their SQL
- Claude integration and message text
- campaign approval
- sending: workers, rate limit and mock provider
- web interface
