# Smart Campaign Composer

[![Tests](https://github.com/case-case-case/campaign-composer/actions/workflows/test.yml/badge.svg)](https://github.com/case-case-case/campaign-composer/actions/workflows/test.yml)

A marketer writes a campaign request in Turkish. Claude proposes who should get it, and writes an SMS and an email. The marketer checks both, corrects them and approves. Then two workers send the messages, and the marketer watches them go out.

You can try all of it without an API key: a mock model stands in for Claude, and a mock provider for the SMS and email service. The customers are made up, so no real person can get a message.

**The draft,** written by Claude. On the sheet the marketer decides, and beside it lies what the customers get:

![A campaign draft: the request, the audience with its conditions, the SMS and the email, and beside them how many people get a message and a preview on a phone](docs/images/draft.png)

**The sending,** here to all customers, with the mock model. The provider has just asked for a break:

![A campaign that is being sent: bars for SMS and email, a note that the provider asked for a break, and a table with the number of messages in each state](docs/images/tracking.png)

## Start

You need Docker with Compose.

```sh
docker compose up -d --build --wait    # or: make up
```

Open <http://localhost:8080>. The interface is in Turkish. If port 8080 is taken, run `PORT=18080 make up` and use that port.

The first start downloads images, builds the app and adds 5,000 made-up customers. On a MacBook with an M3 processor that took about a minute and a half, not counting the download of the base images. `make down` stops the app and keeps the data. `docker compose down -v` deletes the data too.

## Try it in five minutes

These three requests work with the mock model as they are:

| Request | What it shows |
|---|---|
| Son 30 günde sepetine ürün ekleyip satın almayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ve kısa olsun. | People who left something in their cart, and a discount |
| Bursa'daki müşterilere kısa ve eğlenceli bir SMS gönder | One city and only one channel |
| Tüm müşteriler için özel %20 indirim | All customers: you have to confirm such a large audience, and you have time to watch the sending |

Your own words often need a confirmation with the mock, because it lists every word that it doesn't know.

1. **Write.** Paste a request and press "Hedef kitleyi ve mesajları oluştur". The text appears while it is being written.
2. **Check.** On the left you change conditions, channels and texts. On the right you see how many people get a message, and what up to three of them will read. Make the SMS longer than 160 characters, and the page says why it can't be approved.
3. **Approve.** The panel at the bottom lists what is still missing. After "Onayla ve gönder" and a last question, nothing can be changed any more.
4. **Watch.** The page counts the messages by state, once a second.

While the campaign to all customers is being sent, try this:

- Press "Bu kanaldan çıkar (simülasyon)" next to somebody who is still waiting. This withdraws the person's consent, and a message that hasn't been tried yet ends as "Atlandı" (skipped).
- Stop the provider with `docker compose stop mock-provider`, and start it again with `docker compose start mock-provider`. The messages wait, and then go on.

## With Claude

Create a key in the [Claude Console](https://platform.claude.com), copy `.env.example` to `.env`, put the key after `ANTHROPIC_API_KEY=` and start the app again. The top of the page then names the model instead of "Mock LLM".

- The calls are billed to the account of the key: about 0.02 USD for one request, measured over 64 requests (`DECISIONS.md`, entry 26). In three trials a draft took 4 to 6 seconds.
- Claude gets the request and a description of the audience, never names, phone numbers or email addresses from the database.
- If a call fails, you see an error, and `docker compose logs api` shows the cause. The app never switches to the mock by itself.
- The default model, `claude-opus-5-6`, needs an account with [30-day data retention](https://platform.claude.com/docs/en/manage-claude/api-and-data-retention).

## How it works

```
Browser (Vue) ──HTTP and SSE──> api ──> Claude API or mock LLM
                                 │
                                 v
                             PostgreSQL
                                 ^
                                 │
                             worker x2 ──HTTP──> mock-provider
```

- **Claude only proposes.** Our code checks its answers, turns the conditions into SQL from fixed pieces, and describes the audience in its own words.
- **The approval is one transaction.** It checks everything again and creates one message for each person and channel.
- **PostgreSQL is also the queue and the rate limiter.** There is no Redis.
- **The mock provider fails on purpose.** Sometimes it is slow, answers with an error, asks us to slow down or drops the connection.

## What it promises

| Promise | Condition or limit | Test |
|---|---|---|
| Many clicks on "approve" create one set of messages | | `TestApproveTwentyTimesAtOnce` |
| An approved campaign never changes | | `TestApprovedNeverChanges`, `TestApprovedDuringGeneration` |
| **No message is delivered twice, if the provider honours the `Idempotency-Key`** | The mock provider does, until it is restarted | `TestNoDuplicatesUnderFaults`, `TestProviderRestarts`, `TestAcceptThenDrop`, `TestCrashRecovery` |
| At most 100 requests per second on each channel, for all workers together and with retries | The times that requests take to arrive differ by less than 150 ms. The real speed is about 83 | `TestRateLimitAcrossWorkers`, `TestStalledWorkerDoesNotBurst`, `TestNoDuplicatesUnderFaults` |
| Nobody who has withdrawn consent gets another request | A withdrawal in the milliseconds after the last check comes too late | `TestConsentWithdrawn` |
| If the provider can't be reached, messages wait and lose no attempt | If it can be reached but never answers, the 8 attempts are used up after about three minutes (calculated) | `TestOutageUsesNoAttempts` |
| If the provider asks us to slow down, all workers pause that channel | Requests that are already on their way still arrive | `TestThrottlePausesChannel` |
| A stopped worker finishes what it has started and gives back the rest | A crashed one can't. Its messages wait for up to 60 seconds, and then come first, unless the channel is paused just then | `TestShutdown`, `TestCrashRecovery`, `TestClaimTakesExpiredLeasesFirst` |
| `failed` means that the provider took no attempt. If we can't tell, it is `unknown` | | `TestFinalStates`, `TestTimeoutThen400` |
| The length limits hold for the longest real name | | `TestReviewUsesLongestPerson`, `TestApproveChecksAgain` |
| No text of a rule becomes part of the SQL | | `TestTextNeverReachesSQL` |
| Names, phone numbers, email addresses and texts stay out of the logs | | `TestLogsHaveNoPersonalData` |

## Tests and evals

```sh
make test        # all tests: the next three, one after the other
make test-go     # the Go tests, with a temporary PostgreSQL
make test-web    # types, tests and production build of the web app
make test-e2e    # the whole flow in a browser
make eval        # how well the model reads 41 Turkish requests
```

They need make and Docker with Compose 2.24.4 or newer, and no API key. On a MacBook with an M3 processor, 8 GB of memory for Docker and other programs open, `make test` takes a little over 3 minutes. The first run takes about 5 minutes, plus the download of about 1.5 GB of images.

After each push GitHub runs `make test` on Linux too, on an Intel and on an ARM computer, and starts the app there without `.env`. On 1 January 2027 that took between 5 and 7 minutes, and everything passed.

If one part of `make test` fails, the others still run. The last lines say what passed:

```
  Images           2 s  ready
  Go tests       159 s  passed
  Web tests        6 s  passed
  Browser test    24 s  passed
Everything passed.
```

- **The browser test** starts the app from `compose.yaml` and compares the numbers on the page with the log of the mock provider. If it fails, `e2e/results/` has a screenshot and a trace, which you can open on [trace.playwright.dev](https://trace.playwright.dev).
- **No test calls the real Claude API**, also not if you have set a key.
- **Some Go tests measure time**, so nothing else runs beside them, and the packages are tested one after the other. On a very busy computer they can still fail.
- **A running app isn't touched.** Every run has containers and images of its own, and removes them at the end, also after Ctrl-C. What stays makes the next run fast: the downloaded images, Docker's build cache, and two volumes with Go's modules and builds. That is about 7 GB, and half of it is the image with the browser (`docker image rm mcr.microsoft.com/playwright:v1.66.1-noble`).

The evals compare the people whom a rule selects with the people we expect. The results of 30 December 2026:

| | Requests | Exactly the right people | Texts counted as right |
|---|---|---|---|
| **Claude, the whole list with the present prompt** | 41, three times each | 111 of 111 | 108 of 114, the other 6 for a person to look at |
| The mock, the same list | 41, once each | 19 of 37 | 3 of 38 |
| Claude, before that: first list, earlier prompt | 31, three times each | 84 of 84 | 81 of 87, the other 6 for a person to look at |
| Claude, before that: unseen requests | 14, twice each | 26 of 26 | 24 of 26, the other 2 for a person to look at |

What these numbers don't show:

- **An AI drafted the requests, the expected answers and the prompt.** A person has confirmed all 41 answers, but saw an AI's judgement of each request first. The unseen requests are from an AI agent that knew neither the prompt nor the first list.
- **The scoring misses mistakes.** In 4 of the 81 Claude had changed a slogan. Only reading them showed it. The prompt has a rule for it now, and in the last run every slogan stayed as it was.
- **No mistake in this list doesn't mean that Claude makes none.** The list is now too easy to show whether another change of the prompt helps. Harder requests from real marketers would.

With a key, `make eval` only prints how many calls it would make. `make eval EVAL_CONFIRM=yes` makes them, for about 2.80 USD. [evals/README.md](evals/README.md) explains the scores.

## Known limitations

- **Not ready for real customers in Turkey.** Consent isn't synchronised with İYS, the national register for marketing consent, and nothing adds an opt-out text to the messages.
- **No login.** Whoever can open the app can approve a campaign, so it listens on this computer only.
- **No way back after the approval.** A campaign can't be paused, cancelled or sent at a later time.
- **`failed` and `unknown` messages can't be sent again** from the app. Somebody has to look into them.
- **`sent` means that the provider accepted the message**, not that it reached the person.
- **On a very busy computer the sending can almost stop.** It goes on when the computer has time again, and the worker logs a warning.
- **The mock provider forgets the accepted keys when it restarts**, so a message can then be delivered twice.
- **"Or" works between cities only**, not between other conditions.
- **Data is kept for good.** Nothing deletes old campaigns, messages or events.

## How it was built

*The AI wrote this section from its session logs and the Git history.*

Claude wrote nearly all of the code, the tests and the documents, in Claude Code. The [design](docs/superpowers/specs/2026-12-29-campaign-composer-design.md) and the [plan](docs/superpowers/plans/2026-12-29-campaign-composer.md) came first. Then a main session handed out the 19 tasks of the plan. For each task with code, one agent built, and another one, which hadn't seen the work, checked it against the plan and tried to break it. Its findings went back to the builder until they were closed. Two more agents reviewed the whole project at the end.

**What the owner decided:**

- one PostgreSQL database and no Redis, before anything was designed
- the design, before the plan and the code were written
- separate agents for building and reviewing, although that costs more
- after the first two tasks, to have every small finding fixed before going on
- after Task 4, to let the AI finish the other tasks without stopping. The important choices from that time are in [DECISIONS.md](DECISIONS.md)
- when Claude is called with a real key, and how much that may cost
- that the 41 expected answers of the evals are right, after seeing the AI's judgement of each, see [evals/README.md](evals/README.md)

**What the AI got wrong at first,** and what found it:

| Mistake | Found by |
|---|---|
| A foreign link in a text could hide behind an allowed one | the review of Task 5 |
| A message that may have arrived could end as `failed` | the review of Task 9 |
| Typed text was lost when somebody left the page after a conflict | the review of Task 15 |
| An offer for women from 25 to 35 was promised to everybody in the city | the first calls to the real Claude |
| Claude changed the words of a slogan, and the scores didn't show it | reading the texts of the first eval |

The masked logs of all AI sessions are in `ai-sessions/logs/`. [ai-sessions/README.md](ai-sessions/README.md) says how they were made and what each one is.

## Where to read on

- [DECISIONS.md](DECISIONS.md): the choices, their alternatives and their cost. It starts with the seven most important ones.
- [docs/details.md](docs/details.md): the same flow with `curl`, the audience rules, the two mocks, tracking and metrics.
- [The design](docs/superpowers/specs/2026-12-29-campaign-composer-design.md) and [the plan](docs/superpowers/plans/2026-12-29-campaign-composer.md), as they stood on the first day, apart from a few words.
- [CLAUDE.md](CLAUDE.md): commands, folders and rules for anyone who works on the code.
