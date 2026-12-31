# AI session logs

The logs are in `logs/claude-code/`: all 74 files, as a masked copy from 31 December 2026.
The main session made that copy itself, so its own last minutes are missing.

**The logs name commits by older numbers.** On 31 December 2026 the history was
written again once, to take out private details. No commit was left out or joined
with another one, and the dates and messages stayed. The name of the author is
another one, and only the design, the plan, these logs and this page have other
words than before.

## Tools used

| Tool | Model | Used for |
| --- | --- | --- |
| Claude Code, main session | Claude Opus 5.6 | planning, handing out the tasks, checking results, the evals |
| Claude Code, subagents | Claude Opus 5.6 | the harder tasks (limiter, queue, worker, approval, both model clients, web app, tests, evals, docs) and most first reviews |
| Claude Code, subagents | Claude Sonnet 5.6 | the smaller tasks (setup, seed, rules, audience, messages, mock provider, provider client, the log script) and most second reviews |
| Claude Code, one subagent | Claude Haiku 5.5 | reading the page that describes the project |

The app itself also calls Claude Opus 5.6. The answers of the evals are in
`evals/results/`.

## How the logs are made

The tool writes each session as a `.jsonl` file, one JSON object per line.
Subagents have their own files in subfolders. They are copied with:

```sh
sh scripts/collect-sessions.sh -m <word file> -o ai-sessions/logs <session folder>...
```

- A session folder is a folder with `.jsonl` files. The planning conversation and
  the building are in the same one. Several folders can be passed.
- Every `.jsonl` below a session folder is copied, keeping the subfolders. Nothing
  else is copied; the script says how many other files it left out.
- The word file has one word or phrase per line that must not be published, such
  as names of other projects and connected services. It is not committed.
  - A comment is a line that is `#` alone or starts with `# `. `#general` is a word.
  - A word needs a letter and at least 3 characters.
  - Write the parts of a name with a space, `-`, `_`, `.` or a capital: `Shop Hub`
    or `ShopHub` also finds `shop-hub` and `shophub`. `shophub` finds only itself.
  - The script prints how many words it read.
- The output folder must not hold `.jsonl` files already, unless `-f` is given.
- `python3` and `git` are needed. The files are handled on all cores.
- With `-w`, each string that still holds a certain leftover after masking is
  replaced whole by `[withheld]`, the copy is checked again, and the file and line
  of every such string is listed. Use it only after looking at what those lines
  are, since it hides a gap in the masking and not only one value.

## What is masked

| Mask | What it replaces |
| --- | --- |
| `[home]` | the owner's home folder, as a path or as a folder name made from it |
| `[user]` | the user name (also cut off, from 6 letters on), the full name, its parts and common joinings, and whatever follows `/Users/`, `/home/` or `-Users-` |
| `[email]` | the owner's email and anyone else's address |
| `[key]` | API keys and tokens (Anthropic and other `sk-` keys, GitHub, GitLab, Slack, AWS, Google, Hugging Face, npm), bearer tokens, JWTs, private key blocks, passwords in connection URLs |
| `[masked]` | the host name, phone numbers and the words of the word file. After the export also other private details |
| `[withheld]` | a whole text that can't be masked in parts: 4 with a leftover of a name or key, and 39 with the text that the project started from |

These stay: `example.com`, `example.test` and `noreply` addresses, phone numbers
that start with `+90000` (test data), the test database URLs of this project and
the folders `Shared` and `runner` under `/Users/` and `/home/`.

Phone numbers are found when they start with `+` or look like a Turkish mobile number.

## The check

The script reads its copy again with a second check. It has two kinds of rules.

- **Certain:** a value or key shape that should have been masked is still there, or
  a line is not valid JSON. It names file and line, and writes nothing (status 1).
  `-w` can withhold the strings concerned; anything it cannot remove still stops it.
  On such a line that also names a private key, `-w` withholds every value that is
  only base64, however short.
- **Suspicions:** a value after a secret word, `Basic ...`, `curl -u`, a long
  random-looking string, `/Users/` followed by something that is not a mask, and
  every image or attached file (`"type":"base64"` blocks). The copy is written and
  the status is 3. Each line is listed once per kind, with the number of strings
  that hold it. The owner looks at each of them before publishing.

The secret words are `secret`, `token`, `password`, `passwd`, `passphrase`, `pass`,
`pwd`, `parola`, `şifre`, `sifre`, `api_key` and `authorization`. A value is listed
from **12 characters** on; a mask inside it counts. A value with spaces is seen
only in quotes or as a JSON field. Skipped: values that are only masks, `$NAME` and
`${...}`, calls such as `name(`, placeholders such as `<name>`, a path after `PWD`,
and Go's `--- PASS:` lines.

## What to look for by hand

Masking finds known values and known shapes only. A clean run does not mean that
nothing private is left. Read through the result for:

- other people's names, and names of other projects, companies and services that
  are not in the word file. **Put the names of your accounts on connected services
  (mail, code hosting, model hubs, chat) into the word file**: the script doesn't
  know them;
- the logs of the sessions about this script itself: they talk about ways to
  disguise a name, so read them by hand;
- your own name in forms the script doesn't build: nicknames, other initials,
  a part shorter than 3 letters, a part shorter than 5 letters inside a longer word
  (it is masked only when it stands alone), a beginning of the user name shorter
  than 6;
- passwords and keys without a known shape, above all ones shorter than 12
  characters and ones shown without a secret word next to them;
- a secret that is exactly 40 or 64 lower case hex characters (it looks like a hash);
- a secret cut in two over separate strings or log lines, or only the middle of a key;
- images, screenshots, attached files, and encoded or compressed data;
- addresses, IDs, account numbers and phone numbers written in other forms;
- what you simply would not want to publish.

## Files

The names below stay the same in the copy. The logs of the subagents are in the folder
`subagents` of the session that started them. The number of a task is its number in
the [plan](../docs/superpowers/plans/2026-12-29-campaign-composer.md).

| File | Model | What it did |
| --- | --- | --- |
| `b3dfa4ea….jsonl` | Opus 5.6 | First conversation: reading the description, first advice, the choice of PostgreSQL only |
| `ff2ddc6d….jsonl` | Opus 5.6 | Main session. Repeats the start of the first one, then: design, plan, handing out and checking the tasks, evals, documents |
| `agent-a47b60bdd934d7f7e.jsonl` | Haiku 5.5 | Read the page that describes the project |
| `agent-afcd719c234345c9e.jsonl` | Opus 5.6 | Check whether somebody could build from the design |
| `agent-ac0b5e9c88a317174.jsonl` | Sonnet 5.6 | Review Task 1 |
| `agent-aafaa48ef8238f111.jsonl` | Sonnet 5.6 | Implement Task 1: repo, Compose, health |
| `agent-ad1cce618915227d5.jsonl` | Sonnet 5.6 | Re-review Task 1 fix round 1 |
| `agent-a2b25f2a769bdeec5.jsonl` | Sonnet 5.6 | Review Task 2 |
| `agent-a03af4f73725c1f83.jsonl` | Sonnet 5.6 | Implement Task 2: seed data |
| `agent-a219b2e310b29c79f.jsonl` | Sonnet 5.6 | Re-review Task 2 fix round 1 |
| `agent-a3299031cbee381a2.jsonl` | Opus 5.6 | Review Task 3 |
| `agent-a67d1ba39a56251fd.jsonl` | Sonnet 5.6 | Implement Task 3: segment rules |
| `agent-a7b37443250896072.jsonl` | Sonnet 5.6 | Re-review Task 3 fix round 1 |
| `agent-aec7ac4c72472e78e.jsonl` | Opus 5.6 | Review Task 4 |
| `agent-abf7eb0d33dbfe564.jsonl` | Sonnet 5.6 | Implement Task 4: audience selection |
| `agent-adf8280b9fa858630.jsonl` | Sonnet 5.6 | Re-review Task 4 fixes |
| `agent-a89f3bf7cd2b304c8.jsonl` | Opus 5.6 | Review Task 5 |
| `agent-a172db6c8f776c5c1.jsonl` | Opus 5.6 | Re-review Task 5 fixes |
| `agent-a35cea86477f5c35a.jsonl` | Sonnet 5.6 | Implement Task 5: message rules |
| `agent-a24ad5431ed0ff4e8.jsonl` | Opus 5.6 | Re-review Task 5, round 2 |
| `agent-a422792e0fc1d4524.jsonl` | Opus 5.6 | Review Task 6 |
| `agent-aaa5ece7d9b41c6fd.jsonl` | Sonnet 5.6 | Implement Task 6: mock provider |
| `agent-accb5453f46290d8b.jsonl` | Sonnet 5.6 | Re-review Task 6 fixes |
| `agent-ae87e438e179e7b1d.jsonl` | Opus 5.6 | Review Task 7 |
| `agent-a87e880dd406affdc.jsonl` | Sonnet 5.6 | Implement Task 7: provider client |
| `agent-aa8b13f6b58af24b3.jsonl` | Sonnet 5.6 | Re-review Task 7 fixes |
| `agent-a11ffd85c54a4eeae.jsonl` | Opus 5.6 | Review Task 8 |
| `agent-a94297d88cc54cb5c.jsonl` | Opus 5.6 | Implement Task 8: rate limiter |
| `agent-a51dcfc0fb3708351.jsonl` | Sonnet 5.6 | Re-review Task 8 fixes |
| `agent-a6689ace88ab415b9.jsonl` | Opus 5.6 | Review Task 9 |
| `agent-a0b8d9d76088f3d7f.jsonl` | Opus 5.6 | Implement Task 9: send queue |
| `agent-a7005e43d451bfd76.jsonl` | Sonnet 5.6 | Re-review Task 9 fixes |
| `agent-a8add6f2e127aa60c.jsonl` | Opus 5.6 | Review Task 10 |
| `agent-af2e832a3502d1741.jsonl` | Opus 5.6 | Implement Task 10: worker |
| `agent-a63125222415a9f57.jsonl` | Sonnet 5.6 | Re-review Task 10 fixes |
| `agent-ad7fa9bb06d3883a9.jsonl` | Opus 5.6 | Review Task 11 |
| `agent-a030c0c4135af0c67.jsonl` | Opus 5.6 | Implement Task 11: drafts and approval |
| `agent-aeb63286d6fb0c105.jsonl` | Sonnet 5.6 | Re-review Task 11 fixes |
| `agent-aaffec9a274146ffc.jsonl` | Opus 5.6 | Review Task 12 |
| `agent-a40bb6434ebf95175.jsonl` | Sonnet 5.6 | Re-review Task 12 fixes |
| `agent-a393cbb68d631fd61.jsonl` | Sonnet 5.6 | Re-review Task 12, round 2 |
| `agent-a138effe480aac64a.jsonl` | Sonnet 5.6 | Re-review Task 12, round 3 |
| `agent-a8d72d9e964ffc802.jsonl` | Opus 5.6 | Implement Task 12: brief to draft |
| `agent-aca86223d82e5cad4.jsonl` | Opus 5.6 | Review Task 13 |
| `agent-ac5941d82a09cbb39.jsonl` | Opus 5.6 | Implement Task 13: Claude client |
| `agent-a89f49704846298cd.jsonl` | Sonnet 5.6 | Re-review Task 13 fixes |
| `agent-a7bfdbdd66341e430.jsonl` | Opus 5.6 | Review Task 14 |
| `agent-a1e47de9c3198e606.jsonl` | Opus 5.6 | Implement Task 14: API and live tracking |
| `agent-a1d7c8d8840fce1c4.jsonl` | Sonnet 5.6 | Re-review Task 14 fixes |
| `agent-ab920d2ea192147bd.jsonl` | Opus 5.6 | Review Task 15 |
| `agent-a29ac42bd3256806d.jsonl` | Opus 5.6 | Re-review Task 15 fixes |
| `agent-a97bb0e74f83775b6.jsonl` | Opus 5.6 | Implement Task 15: list and composer |
| `agent-a5bca6310dd4f19b2.jsonl` | Opus 5.6 | Re-review Task 15, rounds 2 and 3 |
| `agent-aba47f04b6a5e3291.jsonl` | Opus 5.6 | Review Task 16 |
| `agent-a33bf2f59d3980102.jsonl` | Sonnet 5.6 | Re-review Task 16 fixes |
| `agent-a97d9c79c4360f661.jsonl` | Opus 5.6 | Implement Task 16: tracking page |
| `agent-a7bb72db49fbad889.jsonl` | Opus 5.6 | Implement Task 17: browser test, one command |
| `agent-acb7e378b522f6deb.jsonl` | Opus 5.6 | Review Task 18 |
| `agent-a43803292e1a1d09f.jsonl` | Sonnet 5.6 | Re-review Task 18 fixes |
| `agent-a2d37024f257245d8.jsonl` | Sonnet 5.6 | Re-review Task 18, rounds 2 and 3 |
| `agent-add3f9aad84f081ad.jsonl` | Opus 5.6 | Implement Task 18: evals |
| `agent-a4ab83ebbe80c769a.jsonl` | Opus 5.6 | Review the session log script |
| `agent-ae9d74388dd755c43.jsonl` | Opus 5.6 | Re-review the session log script |
| `agent-acd4f96571dd6d9d2.jsonl` | Sonnet 5.6 | Build the session log script (Task 19) |
| `agent-ac587584207df17cd.jsonl` | Opus 5.6 | Finish the docs (Task 19) |
| `agent-aaee90ed03379efea.jsonl` | Opus 5.6 | Fix the collected small leftovers |
| `agent-a12aa9eef720f3328.jsonl` | Opus 5.6 | Final review: web, docs, first impression |
| `agent-a24b811bd16c8c25a.jsonl` | Opus 5.6 | Final review: backend and LLM |
| `agent-a6ed9e439d1476727.jsonl` | Sonnet 5.6 | Re-review the last web round |
| `agent-afe4313dbb2042f02.jsonl` | Opus 5.6 | Last web round |
| `agent-a7a937a7844181cae.jsonl` | Opus 5.6 | Prepare the last server fixes as a patch |
| `agent-a55ee58dd9cfe5cc2.jsonl` | Opus 5.6 | Review the last server fixes |
| `agent-a5dec0b53c1ea04be.jsonl` | Opus 5.6 | Review the browser test and make test |
| `agent-a52d45993fd85ede9.jsonl` | Opus 5.6 | Write new test briefs, unseen by the prompt |

## Not shared

| What | Reason |
| --- | --- |
| Files beside the logs: long command outputs, pictures and descriptions of the subagents | The script copies only `.jsonl` files. The logs hold the start of each long output |
| The text that the project started from | The owner doesn't want it to be public. The [design](../docs/superpowers/specs/2026-12-29-campaign-composer-design.md) says what was built |
| The word file for the masking | It names what must not be published |
| The notes that the agents kept while working (`.superpowers/`) | They aren't logs, and Git ignores them |
