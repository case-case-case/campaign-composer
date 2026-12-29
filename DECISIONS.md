# Decisions

## 1. PostgreSQL only, no Redis

**Decision:** one PostgreSQL database holds the application data and the state of the rate limiter, and will also hold the send queue.

**Alternatives:** PostgreSQL with Redis for the queue and limiter; Kafka with separate services.

**Why:** approval and queueing can be one transaction, so they can't disagree. With Redis, a crash between the two writes loses or repeats messages unless an outbox table and a relay are added. There is also only one system to run, test and explain.

**Cost:** one database carries everything. At millions of messages a day the queue would probably need to move out.

## 2. Go backend, Vue frontend

**Decision:** Go for the server programs; Vue 3 with TypeScript for the interface, which will be served by the api.

**Alternatives:** one language on both sides, such as TypeScript with Node; a separate web server for the frontend.

**Why:** goroutines and contexts suit concurrent sending workers, and Go builds small binaries that fit in one image. Vue covers the few pages needed with little setup. Serving the frontend from the api will give one address and no cross-origin setup.

**Cost:** two toolchains, and types are not shared between server and interface.

## 3. The app listens on this computer only

**Decision:** Compose publishes the api on `127.0.0.1`, not on every network interface.

**Alternatives:** publish on all interfaces; add a login.

**Why:** there is no login, so anyone who can reach the app can use all of it. A login is outside the scope of this project.

**Cost:** it can't be opened from another device without editing `compose.yaml`.

## 4. A segment rule is a flat list

**Decision:** a rule is a list of conditions, and all of them must match.

**Alternatives:** nested and/or groups.

**Why:** Claude's structured output doesn't support recursive schemas, and a flat list is easier to show and edit. "At least 0" comparisons are rejected, because they match everyone but would not get the confirmation that the design requires for a rule that targets everyone. Other rules can still reach everyone or nearly everyone, such as one that names every city or one with a very high "at most" limit, so approval will have to compare the audience with the total number of users. That isn't built yet.

**Cost:** "or" across different kinds of condition isn't supported. "Or" between cities works, because one condition takes several.

## 5. "Didn't buy" means no purchase since the latest cart add

**Decision:** an abandoned cart is a cart add in the window with no purchase since the latest one.

**Alternatives:** no purchase at all in the window.

**Why:** someone who bought something and then left a new cart has still abandoned that cart. On the seeded data, for İstanbul and 30 days, the two readings select 351 and 206 people (measured by the project lead). The screen will show which reading was used.

**Cost:** the request can be meant the other way, and then the audience is larger than the marketer wanted.

## 6. SQL comes from fixed fragments, not from the model

**Decision:** each kind of condition returns a piece of SQL written in our code. The values from a rule go in as bind parameters. Connecting Claude isn't built yet; it will have to propose a rule, never SQL.

**Alternatives:** let the model write the query; put escaped values into the SQL text.

**Why:** whoever the query selects will get a message. A fixed set of fragments can be read and tested in advance. Text in a rule never becomes part of the query; an operator only chooses between the fixed fragments. `internal/audience` validates the rule again before querying, so an unknown operator or event name is an error there. In the SQL alone it would select nobody.

**Cost:** the audience can only be described with the kinds of condition we have written. A new kind needs new code and tests.

## 7. Length is checked on the longest real person, not on the template

**Decision:** `audience.Longest` renders a text for each person who may be sent to on the channel, and keeps the values that make it longest. The limit is checked on that rendered text. Nothing calls this check yet: editing and approval aren't built.

**Alternatives:** count the template; add the longest name and the longest city in the data to it.

**Why:** a variable and its value differ in length. `{{city}}` is 8 characters, so a 159-character template that uses it once is 161 for someone in Diyarbakır, and each further use of a long value adds more. The longest name and the longest city may belong to different people, so adding them can reject a text that fits everyone. A real case can also be named in the error, so the marketer sees why.

**Cost:** each text with a variable loads the whole audience and renders it once. The error message holds a customer's first name, or city, so it must stay out of logs and out of anything sent to Claude; the length and the limit are separate fields for that.

## 8. Spaced send slots that expire, not a token bucket

**Decision:** each channel has one row with the time of its next free slot, and `internal/ratelimit` takes one slot per message with a single `UPDATE`. Slots are 12 ms apart, and a slot expires 50 ms after its time. Time in which nobody sends isn't saved up. Nothing uses the slots yet: the worker isn't built, and it will have to check the expiry just before each request.

**Alternatives:** a token bucket; 10 ms between slots; slots that don't expire.

**Why:** the limit is 100 requests arriving at the provider in any one second. A full token bucket lets 100 out at once and refills during the same second, so nearly 200 can arrive. Slots that don't expire have a similar problem: a worker that stalls could send everything it missed together.

101 requests have 100 gaps between them. At 12 ms that is 1,200 ms. If the first request is 50 ms late and the last is on time, they are still 1,150 ms apart, which leaves 150 ms for differences in how long requests take to arrive. At 10 ms the gaps are exactly 1,000 ms, so any lateness at all puts 101 requests inside one second.

**Cost:** about 83 messages per second on each channel instead of 100. If travel times differ by more than 150 ms, the provider can still refuse a request. The slots follow the database server's clock, so if that clock is set forward, new slots can overlap with ones already handed out for a few seconds. The same can happen after one worker's machine was suspended on its own, because Go's clock may stop during sleep and old slots then still look valid. If the database takes 50 ms or longer to answer, every slot of the batch has expired before it can be used, although `Reserve` reports success. That is the safe side: too little is sent, not too much.
