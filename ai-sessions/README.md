# AI session logs

**The logs are not here yet.** This page is a template. It is completed when the
logs are exported, at the end of the work.

## Tools used

| Tool | Model | Used for |
| --- | --- | --- |
| to be filled in | to be filled in | to be filled in |

## How the logs are made

The tool writes each session as a `.jsonl` file, one JSON object per line.
Subagents have their own files in subfolders. They are copied with:

```sh
sh scripts/collect-sessions.sh -m <word file> -o ai-sessions/logs <session folder>...
```

- A session folder is a folder with `.jsonl` files. The planning conversation is
  stored under a different project folder, so it is passed as well.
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
| `[masked]` | the host name, phone numbers and the words of the word file |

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

| File | Tool | What the session did |
| --- | --- | --- |
| to be filled in | to be filled in | to be filled in |

## Not shared

| What | Reason |
| --- | --- |
| to be filled in | to be filled in |
