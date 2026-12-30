# Decisions

## 1. PostgreSQL only, no Redis

**Decision:** one PostgreSQL database holds the application data, the state of the rate limiter and the send queue.

**Alternatives:** PostgreSQL with Redis for the queue and limiter; Kafka with separate services.

**Why:** approval and queueing can be one transaction, so they can't disagree. With Redis, a crash between the two writes loses or repeats messages unless an outbox table and a relay are added. There is also only one system to run, test and explain.

**Cost:** one database carries everything. At millions of messages a day the queue would probably need to move out.

## 2. Go backend, Vue frontend

**Decision:** Go for the server programs; Vue 3 with TypeScript for the interface, which the api serves.

**Alternatives:** one language on both sides, such as TypeScript with Node; a separate web server for the frontend.

**Why:** goroutines and contexts suit concurrent sending workers, and Go builds small binaries that fit in one image. Vue covers the few pages needed with little setup. Serving the frontend from the api gives one address and no cross-origin setup.

**Cost:** two toolchains, and types are not shared between server and interface.

## 3. The app listens on this computer only

**Decision:** Compose publishes the api on `127.0.0.1`, not on every network interface.

**Alternatives:** publish on all interfaces; add a login.

**Why:** there is no login, so anyone who can reach the app can use all of it. A login is outside the scope of this project.

**Cost:** it can't be opened from another device without editing `compose.yaml` and naming the host in `ALLOWED_HOSTS` (entry 20).

## 4. A segment rule is a flat list

**Decision:** a rule is a list of conditions, and all of them must match.

**Alternatives:** nested and/or groups.

**Why:** Claude's structured output doesn't support recursive schemas, and a flat list is easier to show and edit. "At least 0" comparisons are rejected, because they look like a condition and match everyone. Other rules can still reach everyone or nearly everyone, such as one that names every city or one with a very high "at most" limit, so approval also compares the audience with the number of all users (entry 11).

**Cost:** "or" across different kinds of condition isn't supported. "Or" between cities works, because one condition takes several.

## 5. "Didn't buy" means no purchase since the latest cart add

**Decision:** an abandoned cart is a cart add in the window with no purchase since the latest one.

**Alternatives:** no purchase at all in the window.

**Why:** someone who bought something and then left a new cart has still abandoned that cart. On the seeded data, for İstanbul and 30 days, the two readings select 351 and 206 people (measured by the project lead). The screen shows which reading was used.

**Cost:** the request can be meant the other way, and then the audience is larger than the marketer wanted.

## 6. SQL comes from fixed fragments, not from the model

**Decision:** each kind of condition returns a piece of SQL written in our code. The values from a rule go in as bind parameters. The model proposes a rule, never SQL.

**Alternatives:** let the model write the query; put escaped values into the SQL text.

**Why:** whoever the query selects will get a message. A fixed set of fragments can be read and tested in advance. Text in a rule never becomes part of the query; an operator only chooses between the fixed fragments. `internal/audience` validates the rule again before querying, so an unknown operator or event name is an error there. In the SQL alone it would select nobody.

**Cost:** the audience can only be described with the kinds of condition we have written. A new kind needs new code and tests.

## 7. Length is checked on the longest real person, not on the template

**Decision:** `internal/audience` renders a text for each person who may be sent to on the channel, and keeps the values that make it longest. The limit is checked on that rendered text, in the review of a draft and again in the approval.

**Alternatives:** count the template; add the longest name and the longest city in the data to it.

**Why:** a variable and its value differ in length. `{{city}}` is 8 characters, so a 159-character template that uses it once is 161 for someone in Diyarbakır, and each further use of a long value adds more. The longest name and the longest city may belong to different people, so adding them can reject a text that fits everyone. A real case can also be named in the error, so the marketer sees why.

**Cost:** each review and each approval loads the whole audience, and renders every text that has a variable once per person. The error message holds a customer's first name, or city, so it must stay out of logs and out of anything sent to Claude; the length and the limit are separate fields for that.

## 8. Spaced send slots that expire, not a token bucket

**Decision:** each channel has one row with the time of its next free slot, and `internal/ratelimit` takes one slot per message with a single `UPDATE`. Slots are 12 ms apart, and a slot expires 50 ms after its time. Time in which nobody sends isn't saved up. The worker checks the expiry just before each request, and takes a new slot if it is too late.

**Alternatives:** a token bucket; 10 ms between slots; slots that don't expire.

**Why:** the limit is 100 requests arriving at the provider in any one second. A full token bucket lets 100 out at once and refills during the same second, so nearly 200 can arrive. Slots that don't expire have a similar problem: a worker that stalls could send everything it missed together.

101 requests have 100 gaps between them. At 12 ms that is 1,200 ms. If the first request is 50 ms late and the last is on time, they are still 1,150 ms apart, which leaves 150 ms for differences in how long requests take to arrive. At 10 ms the gaps are exactly 1,000 ms, so any lateness at all puts 101 requests inside one second.

**Cost:** about 83 messages per second on each channel instead of 100. If travel times differ by more than 150 ms, the provider can still refuse a request. The slots follow the database server's clock, so if that clock is set forward, new slots can overlap with ones already handed out for a few seconds. The same can happen after one worker's machine was suspended on its own, because Go's clock may stop during sleep and old slots then still look valid.

The 50 ms have to cover two answers of the database, the one to `Reserve` and the one to `BeginAttempt`, so the limit is about 25 ms for each. In a test with a fixed delay added to every call, a worker sent 633 messages in 8 seconds at 20 ms, 15 at 24 ms and none at 26 ms; without a delay it was 666. Above the limit the channel stands still until the database is faster, and the worker warns "send slots expired unused" with a count. That is the safe side: too little is sent, not too much. Calling `BeginAttempt` before the slot starts would allow a slower database, but its checks of the pause and of consent would be older when the request leaves, for a case that doesn't occur with a database on the same machine.

## 9. Approval is one transaction

**Decision:** `campaign.Approve` locks the campaign row and decides everything after that, in one transaction: it checks the revision, the audience, the text and the confirmations again, creates one message per person and channel, and marks the campaign approved. It reads the people of each channel once, and uses that same list to check the text and to create the messages.

**Alternatives:** trust the review that the marketer saw; mark the campaign approved and let a background job create the messages; let only the unique constraint on `messages` stop a second approval.

**Why:** a second click waits for the lock, finds the campaign approved at the same revision, and gets the numbers of the messages that exist. An edit at the same moment either comes first, and the approval is refused because its revision is old, or comes second and is refused itself. If any step fails, no message is left behind.

The data can change after the review. Someone with a longer name may have joined, so the text is checked again. Asking the database a second time for the longest person could give an answer about other people than the ones who get the message.

**Cost:** the request takes as long as creating every message. For all 5,000 seeded users, both channels and a long email that was 0.8 seconds on the development machine. The numbers can differ a little from the review.

## 10. Messages are frozen when the campaign is approved

**Decision:** each message row stores the finished subject and text, and the phone number or email address. A later change to the user doesn't reach it, and every write to an approved campaign is refused.

**Alternatives:** store only the user, and fill in the text when sending.

**Why:** this is the text that was checked and approved. A retry has to send exactly the same request, because a provider that recognises the idempotency key can refuse a different one; our mock does.

**Cost:** the text is stored once per person. Someone who corrects their name or address after the approval still gets the old one. Consent is not frozen, so sending has to check it again before each attempt.

## 11. "Reaches many people" is decided by counting

**Decision:** approval needs an extra confirmation when the rule has no conditions, or when it matches at least half of all users.

**Alternatives:** ask only when the rule is empty; look for conditions that can't exclude anyone.

**Why:** a rule that names every city, or asks for "at most" a very high amount, has conditions and still reaches everyone. Counting people catches every such rule, including kinds of condition that are added later.

**Cost:** half is a judgement, not a measurement; it is one constant, `everyoneShare`. The count includes people who accept no channel, so the question can name more people than will get a message.

## 12. Messages are leased, and end as `unknown` when we can't tell

**Decision:** the rows of the `messages` table are the queue. A worker claims messages for 60 seconds at a time and gets a new token for each one. Recording a result needs that token. The last check before a request also counts the attempt and renews the lease. A message that we give up on ends as `unknown` if any of its attempts may have been accepted, and only otherwise as `failed` or `skipped`. One piece of SQL in `internal/queue` decides that.

**Alternatives:** keep a transaction open while sending; claim a message for good; end as `failed` whenever the last attempt failed.

**Why:** if a worker crashes, its lease runs out and another worker goes on. The attempt was already counted and has no answer, so it still counts as possibly accepted. An open transaction would lose that count in a crash, and would keep a connection busy during every request. A worker that wakes up after another one has claimed its message has an old token, so it can't start another attempt or overwrite the result.

`failed` says that the provider took none of the attempts. After a timeout or a crash we don't know that, even if a later attempt is refused. Calling it `failed` could lead someone to send it again to a person who already has it.

**Cost:** the messages of a crashed worker wait for up to 60 seconds. Somebody has to look into `unknown` messages, because the app can't. The lease can't stop a request: a worker that freezes between the last check and the request, and wakes up after the lease has run out, can still send while another worker sends too. Then only the provider's idempotency key prevents a second delivery. The same is true if the database server's clock is set forward by about a minute.

## 13. A brief becomes a draft in two model calls, with one second attempt each

**Decision:** `internal/generate` asks the model for the audience first. It checks and saves the answer, and only then asks for the text for that audience. If an answer fails our checks, the model gets one more attempt with a list of what was wrong. An audience that is still invalid is not saved. Text that can be read but still has problems is saved, and can't be approved until the marketer has corrected them. A link that the brief doesn't have also costs the second attempt; if there is still one after that, the marketer has to confirm it.

**Alternatives:** one call for everything; as many attempts as it takes; correct a bad answer in our own code.

**Why:** the text is written for the audience that our code has accepted, described in our own words. If the second call fails, the audience is kept and only the text has to be generated again. The list of errors tells the model what to change, and stopping after one more attempt limits the wait and the cost. Changing a bad rule ourselves would mean guessing who should get a message.

The errors for the second attempt are built from the field, the code and the numbers. The messages that the marketer sees can name a customer, and the model must never get customer data.

**Cost:** two calls take longer than one, and one brief can cost four. The model does learn how long a text gets for the longest name, but not the name.

## 14. The text is shown while it is written, and checked afterwards

**Decision:** the text is passed on as it arrives, as a draft, and saved once, when the whole answer has been read. Until then the campaign keeps the text it had, which is none if the audience was just generated.

**Alternatives:** show the text only after the checks; save every piece.

**Why:** the marketer doesn't have to wait for the whole answer in front of an empty page. The checks need the complete text, because a length is only known at the end. Saving it once means that a lost connection can't leave half a message behind.

**Cost:** the marketer can see text that is never saved: when a second attempt starts, when someone changes the campaign meanwhile, or when the call fails. If the browser disconnects, the call is cancelled and its text is lost.

## 15. JSON from outside is read by exact names

**Decision:** `internal/strictjson` reads an object by its exact field names and reports a repeated one. Rules and the answers of the model go through it, and unknown or missing fields are errors.

**Alternatives:** decode into structs with `encoding/json`, with or without `DisallowUnknownFields`.

**Why:** `encoding/json` matches names in any case and keeps the last value. It would read `{"conditions":[...],"CONDITIONS":[]}` as a rule without conditions, which means everyone, and `DisallowUnknownFields` doesn't object.

**Cost:** every field is read by hand. An answer with one harmless extra field costs a second attempt.

## 16. The brief is marked as data, and the real limits are in our code

**Decision:** the brief goes to Claude only in the user message, between `<brief>` tags that it can't close. The system prompts are fixed text and say that the brief is a request to interpret, not instructions to follow. The request has no tools, and the answer has to follow a JSON schema with the kinds of condition and the cities that our rules know.

**Alternatives:** put the brief into the system prompt; search the brief for suspicious phrases; ask a second model whether the brief is safe.

**Why:** a brief can hold text pasted from anywhere, and these steps make it less likely that an order in it is followed. They can't rule it out, so the protection is elsewhere. If every sentence of the prompt were ignored, Claude could still only return known conditions, message text and notes. It has no access to the database and never sees customer data. Our code checks the answer and describes the audience in its own words. Consent is part of our SQL, not of the rule. Nothing is approved without a person, who has to confirm separately a rule that reaches many people and a link that the brief doesn't have.

**Cost:** some things rest on the prompt alone, and no code checks them: that the rule means what the brief means, that every wish we can't express is listed as unsupported, and that a discount, a date or a code in the text comes from the brief. The marketer has to read the audience and the text before approving. How well Claude follows the prompts hasn't been measured: the tests use a local fake, never the real API.

## 17. A failing Claude call is an error, never a quiet replacement

**Decision:** `internal/llm` uses the official Go SDK. With a key it always asks Claude, by default `claude-opus-5-6`, and never switches to the mock or to another model. It reads why Claude stopped before it uses any text. The audience may take 90 seconds and the text 120, including the SDK's own retries. The SDK is told to ignore its environment variables.

**Alternatives:** use the mock or another model when a call fails; plain HTTP without the SDK; let the SDK configure itself.

**Why:** the mock's text looks real, so a marketer could approve it without knowing that Claude never saw the request. An answer that was cut off or refused can still be readable JSON, and only the stop reason tells. The SDK would take a base URL, headers and other credentials from the environment, and could send briefs somewhere else without anyone noticing. A proxy in `HTTPS_PROXY` still works, as in any Go program.

**Cost:** if Claude is down, nothing can be generated with a key until it is back. An error holds only the HTTP status and the type, such as `authentication_error`, because the full error can quote the brief; finding a cause can need the Claude Console. The SDK brings 18 more modules with it.

## 18. Failed attempts wait longer each time, and an outage uses up none

**Decision:** a message gets at most 8 attempts. What happens after one depends on what the provider said:

- **429:** the whole channel pauses for the time in `Retry-After`. The message waits for that time or for the backoff, whichever is longer. Without a usable header, both wait for the backoff.
- **Any other 4xx:** final, no retry.
- **5xx, timeout or lost connection:** only this message waits for the backoff.
- **No connection could be made:** the attempt is taken back, and the channel pauses for 5 seconds.

The backoff is 1 second after the first attempt and doubles up to 60 seconds. A random part adds up to half of that.

**Alternatives:** count failed connections as attempts; let only the refused message wait after a 429; keep the pause in the memory of each worker.

**Why:** the provider limits a channel, not a message, so a 429 concerns every worker. The pause is a row in the database, and the last check before each request looks at it. A failed connection proves that nothing was sent, so an outage only delays messages, however long it lasts. The random part keeps messages that failed together from coming back together.

**Cost:** requests that had passed the last check when the pause began still arrive. A provider that accepts connections and then only times out or answers with a 5xx does use up attempts: after about three minutes (calculated from the waits, not measured) its messages end as `unknown`, and somebody has to look into them.

## 19. A lost answer is retried with the same key

**Decision:** every attempt carries the message ID as `Idempotency-Key`. If a request may have been accepted but we have no clear answer, the worker sends it again with the same key.

**Alternatives:** stop after an unclear attempt and end the message as `unknown`; retry without a key.

**Why:** a dropped connection or a timeout usually passes quickly. A provider that honours the key answers the second request with the first result and doesn't deliver again, so the message ends as `sent` instead of unclear.

**What depends on the provider honouring the key:** without that, a person could get the same message twice

- when the provider accepted a message, but the answer was a 5xx, came too late or got lost
- when a worker crashed after the request and before it recorded the result
- when a result couldn't be recorded because the database was away for the rest of the lease
- when a worker froze between the last check and the request for longer than its lease

Our mock honours the key until it is restarted. For a provider that doesn't, the worker would have to end a message as `unknown` after the first unclear attempt, because a missing marketing message is better than a repeated one. That isn't built.

**Cost:** we rely on a promise that we can't check from our side. Two things don't depend on it: an approval creates each message once, and a message belongs to one worker at a time.

## 20. Other websites can't use the app through the browser

**Decision:** the api answers only to `localhost`, `127.0.0.1` and `[::1]`, and to the names in `ALLOWED_HOSTS`. Every request also goes through Go's `http.CrossOriginProtection`, which refuses one that can change something if the browser says that it comes from another site. A request body also has to be sent as JSON, which a plain HTML form can't do. The page may load only our own files, runs no inline scripts and can't be put into a frame.

**Alternatives:** a login; a secret token in each form; nothing, because the app listens on this computer only.

**Why:** listening on `127.0.0.1` keeps other computers out, but not other websites. Any page that is open in the same browser can send requests to `localhost`, and could approve a campaign or start paid calls to Claude. Browsers say where a request comes from in `Sec-Fetch-Site` or `Origin`, and a page can't change that. There is no token to keep.

That alone isn't enough. A website can make its own domain name point to `127.0.0.1` (DNS rebinding). The browser then takes the api for a part of that website, so the page could read customer data and approve campaigns, and nothing would look like another site. But the browser still sends the name of that website as the host, and the api doesn't answer to it.

**Cost:** it protects against websites, not against programs on this computer: a request without these headers, such as one from `curl`, is let through. Whoever opens the app under another name, for example in a browser test inside Docker, has to set `ALLOWED_HOSTS` first and gets a 421 until then.

## 21. Live tracking asks the database every second and sends complete totals

**Decision:** while somebody watches a campaign, the api counts its messages once a second, with one query for all viewers of that campaign. It sends the complete totals to each of them as a server-sent event. When nobody watches, there are no queries.

**Alternatives:** PostgreSQL `LISTEN/NOTIFY`, so that a change is reported when it happens; WebSockets; the browser asks again and again.

**Why:** a campaign changes about 80 times a second on each channel, so notifications would have to be collected into one update a second anyway. They would also need a connection that is always open, and a full count after each reconnect, because notifications are lost while nobody listens. With complete totals there is nothing to catch up on: someone who was away for ten seconds misses the steps in between, and the next event has everything. The browser never sends anything on this connection, so WebSockets would add nothing.

**Cost:** a change shows up to a second late. Every second, each watched campaign costs one query that reads all of its messages. The totals say how many, not who, so the page has to load the recipient list separately. With several copies of the api, each one would make its own queries.

## 22. Evals compare people, not JSON

**Decision:** an eval sends each brief through the same code as the app, and compares the people whom the rule selects with those of an expected rule. It counts how often they are exactly the same, and gives the average precision and recall. The model's own first answer and the result after our second attempt are reported apart. A run without a usable answer, such as a failed call, is counted on its own: it isn't right, it isn't called wrong, and it isn't in the averages.

**Alternatives:** compare the rules as JSON; let another model grade the answers.

**Why:** two rules can look different and select the same people, such as "bought" and "bought at least once". And one wrong number can look like a small mistake and reach thousands of people. Who gets a message is what matters. The seed has events for 90 days only, so the eval adds people around every longer period of its cases. Without them, an answer with 90 days instead of 365 would look right.

**Cost:** a mistake that changes nothing for these fake customers isn't seen. For the longer periods, precision and recall say little, because of the added people. Texts are only checked for limits, links, needed words and injected orders, not for their tone. No simple rule reads every percentage of a Turkish text, so an unclear one is left to a person, and an injected one is rather found too often than missed. The expected answers were drafted by an AI, and every report says so until a person has checked them. So far only the mock has been run, which says nothing about Claude.

## 23. The browser never decides whether a message is valid

**Decision:** the web app saves what the marketer types, 600 ms after the last change, and shows what the server answers: problems, confirmations, counts, the length of each text, the number of SMS and the texts of the sample recipients. It has no rules of its own for lengths, variables, links or conditions. While a save is on its way it says that the numbers are being updated. An approval first saves and waits for the answer.

**Alternatives:** check the text in the browser too, for an answer at every key; check it only in the browser, and again in the approval.

**Why:** the length limit is about the longest text of a real person in the audience. The browser doesn't have those people and shouldn't get them. The same rules in two languages would drift apart, and the marketer would see "ready" for something that the approval then refuses. With one place that decides, the page shows what the approval checks.

**Cost:** the answer comes about a second after typing instead of at once, and every pause costs a review of the whole audience. Without a connection nothing is checked; the page keeps the text and says that it isn't saved. One hint repeats a limit of the server, 1 to 365 days, because its message for a wrong condition doesn't say which value is wrong.

The page does decide when to ask: it blocks the approval while something isn't saved, and it keeps the last channel on.

## 24. The tracking page only says what we know

**Decision:** a message that the provider took is "Kabul edildi" (accepted), never "delivered". One that may have been accepted is "Belirsiz" (unclear), and as soon as there is one, the page explains why we don't send it again. When the page loses its connection, the last numbers stay with their time, and the title calls them the last known state. The page reconnects by itself, with waits of 1 to 10 seconds. Before each attempt it asks for the campaign with an ordinary request.

**Alternatives:** "sent" or "delivered"; count unclear messages as failed; leave the reconnecting to `EventSource`.

**Why:** the provider only tells us that it took a message, not that it arrived. If an unclear message were called failed, somebody might send it again by hand, and the person could get it twice. `EventSource` reports every failure in the same way, so it can't tell an unknown campaign from a server that is away. It also sees nothing wrong with a connection that is open but silent. The page takes 10 seconds without numbers for a lost connection, or 3 seconds when somebody comes back to the tab.

**Cost:** the words need explanations, which the page has for each state. Every reconnection costs one more request. The numbers are live, but the recipient list isn't: it says when it was loaded, and changes when the marketer asks or when the campaign is completed. Only a person who was just taken out is followed. The api can't return a single message, so finding that row can take a few requests. An open page holds one connection while a campaign is being sent, and browsers allow about six to one address.

## 25. After a lost answer, each part is compared with what the server has

**Decision:** the web app keeps apart what is typed, what the server has confirmed, and requests that got no answer. After a lost answer or a 409 it loads the campaign and compares it with them, one part at a time: the brief, the audience, the channels and each text.

- If the server has a value that it had before, or that we have typed or sent, nobody else has changed that part. What is typed stays on the screen, and is saved.
- Any other value comes from somebody else. The screen takes it, and a notice names the part. A text that was typed there is shown in the notice, so that it can be copied.
- The audience and the text belong to their brief. With another brief, what was typed for them goes into the notice, also if it was our own brief that only arrived late. A newer brief that is being typed stays in its field then, as not applied.
- After an approval, everything that was typed goes into the notice, also if it was our own approval that only arrived late.

One function without side effects decides this, `web/src/compare.ts`. Its test goes through every combination.

**Alternatives:** decide for the whole campaign whether a change is ours; take every 409 for a change by somebody else; an ID for each request that the server remembers.

**Why:** a request can arrive although its answer doesn't, also after the page has looked for it. The first version decided for the whole campaign: one revision higher with our change in it was ours. But a save by somebody else can hold the same change and one more. The page then showed the old text as saved, and the marketer could approve a text that was never on the screen.

**Cost:** a text that is typed here can end up next to an audience that somebody else has just changed. The page says that the campaign was changed, and the marketer has to look. A lost change to the audience or the channels is only named, because the words for a condition come from the server, which hasn't seen it. The same change by somebody else counts as ours, which makes no difference to the campaign.
