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
- The output folder must not hold `.jsonl` files already, unless `-f` is given.
- `python3` and `git` are needed.

## What is masked

| Mask | What it replaces |
| --- | --- |
| `[home]` | the home folder, as a path or as a folder name made from it |
| `[user]` | the user name and the full name, or a part of it |
| `[email]` | the owner's email and anyone else's address |
| `[key]` | API keys and tokens (Anthropic and other `sk-` keys, GitHub, GitLab, Slack, AWS, Google, Hugging Face, npm), bearer tokens, JWTs, private key blocks, passwords in connection URLs |
| `[masked]` | the host name, phone numbers and the words of the word file |

These stay: `example.com`, `example.test` and `noreply` addresses, phone numbers
that start with `+90000` (test data) and the test database URLs of this project.

After writing, the script reads the copy again with a separate, stricter check.
If anything is left, or a line is no longer valid JSON, it names the file and line
and writes nothing.

## What masking cannot do

It finds known values and known shapes. It does not know which other text is
private, and it does not see inside images or compressed data. The owner reads
through the result before committing it.

## Files

| File | Tool | What the session did |
| --- | --- | --- |
| to be filled in | to be filled in | to be filled in |

## Not shared

| What | Reason |
| --- | --- |
| to be filled in | to be filled in |
