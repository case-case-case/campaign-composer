# Details

What the README leaves out. The reasons for the choices are in [DECISIONS.md](../DECISIONS.md).

## The whole flow with curl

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

If the approval answers with `invalid`, it lists what to correct and which confirmations are missing. Put their keys into `confirmed`.

`GET /healthz` says that the api is running. `GET /readyz` says that it can reach a migrated database.

## The made-up customers

The first start fills the database with 5,000 customers, their consents for SMS and email, and 90 days of cart and purchase events. The events end at the time of that start. Later starts keep the data. `docker compose down -v` deletes it, and the next start makes it again.

Email addresses use `example.com`, and phone numbers start with `+90 000`, so nothing can reach a real person.

## Audience rules

A rule is a list of at most 10 conditions, and all of them have to match. A list without conditions means everyone.

| `kind` | Selects people who | Values |
|---|---|---|
| `city` | live in one of these cities, or in none of them | the 15 cities in `internal/segment/cities.go` |
| `event` | did or didn't add something to the cart, or buy something, in the last days | 1 to 365 days |
| `abandoned_cart` | added something to the cart in the last days and have bought nothing since | 1 to 365 days |
| `purchase_count` | bought at least or at most this often in the last days | 1 to 1,000 times, "at most" also 0 |
| `total_spent` | spent at least or at most this much in the last days | 1 to 100,000,000 whole lira, "at most" also 0 |
| `signed_up` | signed up in the last days, or longer ago | 1 to 365 days |

"In the last 30 days" means the last 30 times 24 hours. "At most" also selects people who bought nothing, and the description on the screen says so.

`internal/segment` reads a rule from JSON, refuses unknown kinds, fields and values, and describes the rule in Turkish. An example:

```json
{"conditions": [
  {"kind": "city", "op": "in", "values": ["İstanbul"]},
  {"kind": "abandoned_cart", "within_days": 30}
]}
```

## What is sent to Claude

With a key, the api sends this to Anthropic:

- the campaign request as the marketer wrote it, so it shouldn't contain customer data
- for the texts, also the channels, the description of the audience, such as "Şehir: İstanbul", and the parts of the request that the audience doesn't follow
- for a second attempt, also the first answer and what was wrong with it
- the version of the SDK and of Go, the operating system and the processor type

Names, phone numbers and email addresses from the database are never sent.

`ANTHROPIC_MODEL` in `.env` names another model than `claude-opus-5-6`. It has to support structured outputs and the effort setting. `GET /api/meta` says which model is in use.

The api logs one line for every complete answer, with the model and the number of `input` and `output` tokens. With the price list of the model, this gives the cost:

```sh
docker compose logs api | grep "llm tokens"
```

A call without a complete answer isn't in there, but it may be billed too.

## The mock model

It answers when there is no key. It reads a few fixed Turkish phrases: cities, "son N gün", words for carts and purchases, a percentage right before "indirim", and the names of the channels. It always writes the same few sentences.

Every other word has to be on a list of harmless ones, such as "müşteri" or "gönder". If a word isn't, its part of the sentence is listed for the marketer to confirm, and a discount in that part isn't offered. The reason is in `DECISIONS.md`, entry 27.

## The mock provider

The service `mock-provider` stands in for an external SMS and email service. It takes `POST /v1/sms/messages` and `POST /v1/email/messages`, both with an `Idempotency-Key` header, and delivers each key once. It allows 100 requests per second on each channel and answers more with a 429.

By default it also causes trouble on its own:

| What happens | Share of requests | Setting |
|---|---|---|
| The answer takes 1 to 3 seconds instead of 20 to 150 ms | 1% | `MOCK_SLOW_RATE` |
| A 500 or 503 | 3% | `MOCK_ERROR_RATE` |
| A 429 that asks for a break of 1 to 3 seconds | 0.5% | `MOCK_THROTTLE_RATE` |
| It accepts the message and drops the connection | 1% | `MOCK_DROP_RATE` |

`.env.example` lists all settings.

It publishes no port. This shows its own log of requests and deliveries, from inside the Docker network:

```sh
docker compose exec worker wget -qO- http://mock-provider:8081/v1/log
```

`PUT /control/faults` scripts the next answers of a channel, for example `{"channel":"sms","faults":["drop","429:2"]}`. The tests use the same faults.

It keeps everything in memory. A restart forgets the accepted keys, and the protection against duplicates with them.

## Sending

A message ends in one of four states:

| State | On the page | Meaning |
|---|---|---|
| `sent` | Kabul edildi | The provider accepted it. We don't know whether it reached the person |
| `failed` | Başarısız | The provider took none of the attempts |
| `skipped` | Atlandı | The person had withdrawn consent before any possible delivery |
| `unknown` | Belirsiz | We gave up, and the provider may have accepted it |

The workers log every attempt that did not succeed, with the ID of the message, the outcome and a reason code: `docker compose logs worker`. Successful attempts are not logged.

## Tracking

`GET /api/campaigns/{id}/events` is a stream of server-sent events. Every second it sends the complete totals of an approved campaign: messages by state, the speed, whether a channel is paused and why, and the most common errors. It ends when the campaign is completed. Whoever loses the connection misses nothing that the next event doesn't have.

`GET /api/campaigns/{id}/messages` lists the recipients, 50 on a page. It can be filtered by `state` and `channel`.

## Metrics

The metrics are in the Prometheus format and hold no customer data.

| Metric | Where | Labels |
|---|---|---|
| `campaign_messages` | api | `channel`, `state` |
| `queue_oldest_due_seconds` | api | |
| `llm_calls_total` | api | `call`, `result` |
| `send_attempts_total` | worker | `channel`, `outcome` |
| `send_duration_seconds` | worker | `channel` |

The api has them at `localhost:8080/metrics`. The two numbers from the database, `campaign_messages` and `queue_oldest_due_seconds`, are at most 5 seconds old. In `llm_calls_total`, `ok` also counts a second answer that was saved although its text still has problems.

Each worker has its own on port 9090, inside the Docker network only:

```sh
docker compose exec worker wget -qO- http://127.0.0.1:9090/metrics
```

## The web app

The page loads nothing from other servers. Its typeface, Schibsted Grotesk (SIL Open Font License), comes with the app.
