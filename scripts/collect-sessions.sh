#!/bin/sh
# Copies AI session logs (.jsonl) with keys and personal details masked, then
# reads the copy again with a separate check. Run it without arguments for usage.
# What counts as personal is read from this machine: the script itself is public.
if ! command -v python3 >/dev/null 2>&1 ||
	! python3 -c 'import sys; sys.exit(sys.version_info < (3, 8))' 2>/dev/null; then
	echo "collect-sessions: python3 (3.8 or newer) is needed and was not found" >&2
	exit 1
fi
here=$(cd "$(dirname "$0")" && pwd) || exit 1
exec python3 -I - "$here" "$@" <<'PY'
import base64, bisect, html, json, os, re, shutil, signal, subprocess, sys, tempfile, unicodedata
import urllib.parse

USAGE = "usage: collect-sessions.sh [-f] [-m <word file>] -o <output folder> <session folder>..."
LIMIT = 95 * 1000 * 1000
MASKS = ("home", "user", "email", "key", "masked")


class Stop(Exception):
    pass


# ---------------------------------------------------------------- the machine

def ask(*cmd):
    try:
        r = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        return ""
    return r.stdout.decode("utf-8", "replace").strip() if r.returncode == 0 else ""


def machine(script_dir):
    if not shutil.which("git"):
        raise Stop("git is needed to know which email addresses are yours")
    users = [os.environ.get("USER", ""), os.environ.get("LOGNAME", ""), ask("id", "-un"),
             os.path.basename(os.environ.get("HOME", "").rstrip("/"))]
    homes = [os.environ.get("HOME", "")]
    names = [ask("id", "-F")]
    entry = ask("getent", "passwd", ask("id", "-un")).split(":")
    if len(entry) >= 6:
        names.append(entry[4].split(",")[0])
        homes.append(entry[5])
    emails = [os.environ.get(k, "") for k in ("EMAIL", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL")]
    for where in (["--global"], ["-C", script_dir], []):
        for key, found in (("user.email", emails), ("user.name", names)):
            args = ["-C", script_dir, "config"] if where[:1] == ["-C"] else ["config"] + where
            found += ask("git", *(args + ["--get-all", key])).splitlines()
    hosts = [ask("hostname")] + [ask("scutil", "--get", k) for k in ("LocalHostName", "ComputerName", "HostName")]
    hosts += [h.split(".")[0] for h in hosts]

    def real(values, skip=()):
        return sorted({v.strip() for v in values if v.strip() and v.strip().lower() not in skip})

    found = {
        "users": real(users, ("root",)),
        "homes": real((h.rstrip("/") for h in homes), ("/root",)),
        "names": real(names, ("root", "system administrator")),
        "emails": [e for e in real(emails) if not e.lower().endswith("@users.noreply.github.com")],
        "hosts": real(hosts, ("localhost", "localhost.localdomain", "mac", "linux")),
    }
    if not found["homes"] and os.environ.get("HOME", "").rstrip("/") != "/root":
        raise Stop("HOME is not set")
    return found


# ---------------------------------------------------------------- the masking

SEP = r"[\s/\\_.+\-'’]"


def plain(text):
    """The text without accents, for names typed on another keyboard."""
    text = unicodedata.normalize("NFKD", text.replace("ı", "i"))
    return "".join(c for c in text if not unicodedata.combining(c))


ACCENTED = {"a": "âàá", "c": "ç", "e": "éèê", "g": "ğ", "i": "ıİîíì", "n": "ñ", "o": "öôóò", "s": "ş", "u": "üûúù"}
UNACCENT = str.maketrans({c: base for base, others in ACCENTED.items() for c in others})


def low(text):
    return text.translate(UNACCENT).lower()


def any_accent(part):
    return "".join("[%s%s]" % (c, ACCENTED[c]) if c in ACCENTED else re.escape(c) for c in low(part))


class Term:
    """A literal value to find, with any separator (or none) between its parts."""

    def __init__(self, label, value, split=True, word=None, exact=False):
        parts = [p for p in re.split(SEP + "+", value) if p] if split else [value]
        parts = parts or [value]
        body = (SEP + "{0,3}").join(re.escape(p) if exact else any_accent(p) for p in parts)
        if word is None:
            word = len("".join(parts)) < 5
        if word:
            body = r"(?<![^\W\d_])" + body + r"(?![^\W\d_])"
        self.label = label
        self.kind = "base64" if exact else label
        self.first = parts[0] if exact else low(parts[0])
        self.exact = exact
        self.regex = re.compile(body, 0 if exact else re.IGNORECASE)


def forms(value):
    return {unicodedata.normalize("NFC", value), unicodedata.normalize("NFD", value), plain(value)}


def base64_forms(value):
    """What base64 of a longer text holds where the value stands, at the three offsets."""
    raw = value.encode("utf-8", "surrogateescape")
    for shift, skip in ((0, 0), (1, 2), (2, 3)):
        coded = base64.b64encode(b"\0" * shift + raw).decode()
        core = coded[skip:(shift + len(raw)) * 8 // 6]
        yield core
        yield core.replace("+", "-").replace("/", "_")


def terms(who, words):
    out = []
    for user in who["users"]:
        out += [Term("user", f, split=False) for f in forms(user)]
    for name in who["names"]:
        parts = name.split()
        for f in forms(name) | (forms(parts[0] + " " + parts[-1]) if len(parts) > 2 else set()):
            out.append(Term("user", f))
        for part in parts if len(parts) > 1 else []:
            if len(part.strip(".")) >= 3:
                out += [Term("user", f, word=True) for f in forms(part)]
    for email in who["emails"]:
        out.append(Term("email", email, split=False, word=False))
        local = email.split("@")[0]
        if len(local) >= 4 and local.lower() not in ("info", "admin", "mail", "test", "contact", "hello"):
            out.append(Term("email", local))
    for label, values in (("email", who["emails"]), ("user", who["users"])):
        for value in values:
            if len(value) >= 5:
                out += [Term(label, f, split=False, word=False, exact=True) for f in base64_forms(value)]
    for value in who["hosts"] + words:
        out += [Term("masked", f, word=len(value) < 3) for f in forms(value)]
    return out


def home_patterns(homes):
    """Matches a home folder as a path and as a folder name made from that path."""
    for home in homes:
        parts = [re.escape(p) for p in re.split(r"[/\\ ._\-]+", home) if p]
        if parts:
            lead = r"(?:[/\\]+|-)" if len(parts) > 1 else r"[/\\]+"
            yield re.compile(lead + r"(?:[/\\]+|[ ._\-])+".join(parts) + r"(?![A-Za-z0-9])", re.IGNORECASE)


# (text that must be there, pattern); group 1, if there is one, is the secret.
SECRETS = [(n, re.compile(p)) for n, p in (
    ("sk-ant-", r"sk-ant-[A-Za-z0-9_\-]+"),
    ("sk-", r"(?<![A-Za-z0-9])sk-[A-Za-z0-9_\-]{12,}"),
    ("gh", r"gh[pousr]_[A-Za-z0-9]{16,}"),
    ("github_pat_", r"github_pat_[A-Za-z0-9_]{20,}"),
    ("gl", r"(?<![A-Za-z0-9])gl(?:pat|ptt|dt|rt|soat|ft)-[A-Za-z0-9_\-]{16,}"),
    ("xox", r"xox[abeoprs]-[A-Za-z0-9\-]{10,}"),
    ("xapp-", r"xapp-[A-Za-z0-9\-]{10,}"),
    ("hooks.slack.com", r"hooks\.slack\.com/services/([A-Za-z0-9/]{20,})"),
    ("IA", r"(?<![A-Z0-9])A[KS]IA[0-9A-Z]{16}"),
    ("AIza", r"AIza[0-9A-Za-z_\-]{30,}"),
    ("ya29.", r"ya29\.[0-9A-Za-z_\-]{20,}"),
    ("GOCSPX-", r"GOCSPX-[0-9A-Za-z_\-]{20,}"),
    ("hf_", r"(?<![A-Za-z0-9])hf_[A-Za-z0-9]{20,}"),
    ("npm_", r"(?<![A-Za-z0-9])npm_[A-Za-z0-9]{36}"),
    ("eyJ", r"(?<![A-Za-z0-9_\-])eyJ[A-Za-z0-9_\-]{5,}\.[A-Za-z0-9_\-]{5,}\.[A-Za-z0-9_\-]*"),
    ("", r"(?i)(?<![A-Za-z])bearer[ \t]+([A-Za-z0-9._~+/=\-]{8,})"),
    ("", r"(?i)aws_?secret_?access_?key[\x00\"' \t]*[=:][\x00\"' \t]*([A-Za-z0-9/+=]{30,})"),
    ("PRIVATE KEY", r"-----BEGIN[A-Z0-9 ]*PRIVATE KEY[^\x00]*?(?:-----END[A-Z0-9 ]*-----|(?=\x00)|\Z)"),
)]
KEY_END = re.compile(r"-----END[A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?(?:-----)?")
URL = re.compile(r"""://([^\s/:"'\x00]{0,100}):(?!\d+(?:[/?#]|$))([^\s"'\x00]{1,2000})@""")
TEST_URLS = {("app", "app"), ("postgres", "test")}
DOMAIN = re.compile(r"[\w\-]+(?:\.[\w\-]+)*\.[^\W\d_]{2,}")
PHONES = [re.compile(p) for p in (
    r"\+(?!90000)(?!90[ ()-]{1,2}000)\d(?:[ ().\-]{0,2}\d){8,}",
    r"(?<![\w.+\-])(?:0[ \-]?\(?|\()5\d{2}\)?[ \-]?\d{3}[ \-]?\d{2}[ \-]?\d{2}(?![\w\-])",
    r"(?<![\w.+\-])5\d{2} \d{3} \d{2} \d{2}(?![\w\-])",
    r"(?<![\w.+\-])905\d{9}(?![\w\-])",
)]


def allowed_email(local, domain):
    domain, local = domain.lower(), local.lower()
    return (re.search(r"(^|\.)example\.(com|test)$", domain) or "noreply" in domain
            or "noreply" in local or "no-reply" in local
            or (local == "git" and domain in ("github.com", "gitlab.com"))
            or domain.rsplit(".", 1)[1] in ("png", "jpg", "jpeg", "gif", "svg", "webp"))


def find(view, rules):
    """All (start, end, label) to mask in one decoding of a line."""
    out = []
    lowered = low(view)
    for term in rules["terms"]:
        if term.first in (view if term.exact else lowered):
            out += [(m.start(), m.end(), term.label) for m in term.regex.finditer(view)]
    for regex in rules["homes"]:
        out += [(m.start(), m.end(), "home") for m in regex.finditer(view)]
    passwords = []
    if rules["skip"] != "key":
        for needle, regex in SECRETS:
            if needle in view:
                group = 1 if regex.groups else 0
                out += [(m.start(group), m.end(group), "key") for m in regex.finditer(view)]
        for m in KEY_END.finditer(view) if "PRIVATE KEY" in view else ():
            start = m.start()
            while start and (view[start - 1] in "+/=\r\n" or view[start - 1].isalnum()):
                start -= 1
            out.append((start, m.end(), "key"))
        for m in URL.finditer(view) if "://" in view else ():
            scheme = re.search(r"[A-Za-z0-9+.\-]*$", view[max(0, m.start() - 30):m.start()]).group()
            if scheme.lower() in ("postgres", "postgresql") and (m.group(1), m.group(2)) in TEST_URLS:
                continue
            passwords.append((m.start(2), m.end(2)))
            out.append((m.start(2), m.end(2), "key"))
    if rules["skip"] != "email":
        at = view.find("@")
        while at >= 0:
            start = at
            while start and at - start < 100 and (view[start - 1].isalnum() or view[start - 1] in "._+-%'"):
                start -= 1
            domain = DOMAIN.match(view[at + 1:at + 256])
            if (start < at and domain and not allowed_email(view[start:at], domain.group())
                    and not any(a <= at <= b for a, b in passwords)):
                out.append((start, at + 1 + domain.end(), "email"))
            at = view.find("@", at + 1)
    for regex in PHONES:
        out += [(m.start(), m.end(), "masked") for m in regex.finditer(view)]
    return out


# A line is searched as written and with each layer of escaping taken off.
JSON_ESCAPE = re.compile(r'\\(?:u[0-9a-fA-F]{4}|.)|"')
ESCAPE = re.compile(
    r"""\x1b\[[0-?]*[ -/]*[@-~]|\\(?:u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|["'\\/bfnrt])"""
    r"|%[c-fC-F][0-9a-fA-F](?:%[89abAB][0-9a-fA-F])+|%[0-9a-fA-F]{2}"
    r"|&(?:#\d{1,6}|#x[0-9a-fA-F]{1,5}|amp|lt|gt|quot|apos);")
SHORT = {"b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t"}


def unescape(token):
    if token[0] == "\x1b":
        return ""
    if token[0] == "%":
        return bytes.fromhex(token.replace("%", "")).decode("utf-8", "replace")
    if token[0] == "&":
        return html.unescape(token)
    if len(token) > 2:
        return chr(int(token[2:], 16))
    return SHORT.get(token[1], token[1])


def decode(text, regex):
    """Returns the decoded text and where its escapes came from."""
    pieces, spots, done, length = [], [], 0, 0
    for m in regex.finditer(text):
        token = m.group()
        new = "\0" if token == '"' and regex is JSON_ESCAPE else unescape(token)
        pieces.append(text[done:m.start()])
        length += m.start() - done
        spots.append((length, len(new), m.start(), len(token)))
        pieces.append(new)
        length += len(new)
        done = m.end()
    pieces.append(text[done:])
    return "".join(pieces), spots


def source(spots, starts, pos, end):
    """Maps a position in decoded text back; `end` asks for where a match stops."""
    if end:
        pos -= 1
    i = bisect.bisect_right(starts, pos) - 1
    if i < 0:
        return pos + end
    new_at, new_len, old_at, old_len = spots[i]
    if pos < new_at + new_len:
        return old_at + old_len if end else old_at
    return old_at + old_len + (pos - new_at - new_len) + end


def mask(text, rules, is_json):
    """Returns the masked text and the labels used."""
    view, chain, quotes, found = text, [], [], []
    for depth in range(7):
        if depth or is_json:
            regex = JSON_ESCAPE if is_json and not depth else ESCAPE
            new, spots = decode(view, regex)
            if depth and new == view:
                break
            chain.append((spots, [s[0] for s in spots]))
            if regex is JSON_ESCAPE:
                quotes = [s[2] for s in spots if s[3] == 1]
            view = new
        for start, end, label in find(view, rules):
            for spots, starts in reversed(chain):
                start, end = source(spots, starts, start, 0), source(spots, starts, end, 1)
            found.append((start, end, label))
    merged = []
    for start, end, label in sorted(found):
        if merged and start < merged[-1][1]:
            last = merged[-1]
            if end - start > last[3]:
                last[2], last[3] = label, end - start
            last[1] = max(last[1], end)
        else:
            merged.append([start, end, label, end - start])
    out, done, labels = [], 0, []
    for start, end, label, _ in merged:
        new = "[%s]" % label
        if is_json and bisect.bisect_left(quotes, start) % 2 == 0:  # a bare number
            while start > done and (text[start - 1].isalnum() or text[start - 1] in "+-."):
                start -= 1
            while end < len(text) and (text[end].isalnum() or text[end] in "+-."):
                end += 1
            new = '"%s"' % new
        if start < done:
            continue
        out += [text[done:start], new]
        done = end
        labels.append(label)
    out.append(text[done:])
    return "".join(out), labels


# ------------------------------------------------------------------ the check
# Written apart from the masking above and stricter than it, so that a mistake
# there is not repeated here. It reports places and kinds, never values.

def fold(text):
    text = unicodedata.normalize("NFKD", text).replace("ı", "i")
    return "".join(c for c in text if not unicodedata.combining(c)).casefold()


def loosen(text):
    """One layer of colour codes and escaping taken off."""
    text = re.sub(r"\x1b\[[0-?]*[ -/]*[@-~]", "", text)

    def one(m):
        if m.group(1) or m.group(2):
            return chr(int(m.group(1) or m.group(2), 16))
        return {"b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t"}.get(m.group(3), m.group(3))

    text = re.sub(r"""\\(?:u([0-9a-fA-F]{4})|x([0-9a-fA-F]{2})|(["'\\/bfnrt]))""", one, text)
    return html.unescape(urllib.parse.unquote(text))


def squash(text):
    return re.sub(r"[\s/\\_.+\-'’]+", "", text)


class Check:
    PATTERNS = [(k, re.compile(p)) for k, p in (
        ("key", r"sk-ant-[A-Za-z0-9_\-]"), ("key", r"(?<![A-Za-z])sk-[A-Za-z0-9_\-]{12,}"),
        ("GitHub token", r"gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}"),
        ("GitLab token", r"(?<![A-Za-z0-9])gl(?:pat|ptt|dt|rt|soat|ft)-[A-Za-z0-9_\-]{16,}"),
        ("Slack token", r"xox[abeoprs]-[A-Za-z0-9\-]{10,}|xapp-[A-Za-z0-9\-]{10,}|hooks\.slack\.com/services/[A-Za-z0-9/]{20,}"),
        ("AWS key", r"(?<![A-Z0-9])A[KS]IA[0-9A-Z]{16}"),
        ("AWS secret", r"(?i)aws_?secret_?access_?key[\"' \t]*[=:][\"' \t]*[A-Za-z0-9/+=]{30,}"),
        ("Google key", r"AIza[0-9A-Za-z_\-]{30,}|ya29\.[0-9A-Za-z_\-]{20,}|GOCSPX-[0-9A-Za-z_\-]{20,}"),
        ("Hugging Face or npm token", r"(?<![A-Za-z0-9])(?:hf_[A-Za-z0-9]{20,}|npm_[A-Za-z0-9]{36})"),
        ("JWT", r"(?<![A-Za-z0-9_\-])eyJ[A-Za-z0-9_\-]{5,}\.[A-Za-z0-9_\-]{5,}\."),
        ("Bearer token", r"(?i)(?<![A-Za-z])bearer[ \t]+[A-Za-z0-9._~+/=\-]{8,}"),
        ("private key", r"-----(?:BEGIN|END)[A-Z0-9 ]*PRIVATE KEY"),
        ("phone number", r"\+(?!90[ ()-]{0,2}000)\d(?:[ ().\-]{0,2}\d){8,}"),
        ("phone number", r"(?<![\w.+\-])(?:(?:0[ \-]?\(?|\()5\d{2}\)?[ \-]?\d{3}[ \-]?\d{2}[ \-]?\d{2}|905\d{9}|5\d{2} \d{3} \d{2} \d{2})(?![\w\-])"),
    )]

    def __init__(self, who, words):
        self.values = []  # (kind, folded value, whole words only)
        for user in who["users"]:
            self.values.append(("user name", fold(user), len(user) < 3))
        for name in who["names"]:
            self.values.append(("full name", fold(name), False))
            if len(name.split()) > 1:
                self.values += [("part of the name", fold(p), True) for p in name.split() if len(p.strip(".")) >= 3]
        self.values += [("email", fold(e), False) for e in who["emails"]]
        self.values += [("host name", fold(h), len(h) < 3) for h in who["hosts"]]
        self.values += [("extra word", fold(w), len(w) < 3) for w in words]
        self.homes = [fold(h) for h in who["homes"]]
        self.coded = [c for v in who["emails"] + [u for u in who["users"] if len(u) >= 5]
                      for c in base64_forms(v)]

    def terms(self, text):
        text = fold(text)
        tight = squash(text)
        for kind, value, whole in self.values:
            if whole:
                if value in text and re.search(r"(?<![^\W\d_])%s(?![^\W\d_])" % re.escape(value), text):
                    yield kind
            elif value in text or (len(squash(value)) >= 10 and squash(value) in tight):
                yield kind
        for home in self.homes:
            if len(squash(home)) >= 10:
                if squash(home) in tight:
                    yield "home folder"
            elif re.search(re.escape(home) + r"(?![a-z0-9])", text):
                yield "home folder"

    def secrets(self, text):
        for kind, regex in self.PATTERNS:
            if regex.search(text):
                yield kind
        if "://" in text:
            for m in re.finditer(r"""([A-Za-z0-9+.\-]{0,30})://([^\s/:"'\x00]{0,100}):(?!\d+(?:[/?#]|$))([^\s"'\x00]{1,2000})@""", text):
                if not (m.group(1) in ("postgres", "postgresql") and (m.group(2), m.group(3)) in TEST_URLS):
                    yield "password in a URL"
        at = text.find("@")
        while at >= 0:
            local = re.search(r"[\w.+%'\-]*$", text[max(0, at - 100):at]).group()
            domain = re.match(r"[\w\-]+(?:\.[\w\-]+)*\.[^\W\d_]{2,}", text[at + 1:at + 256])
            if local and domain and not allowed_email(local, domain.group()):
                yield "email address"
            at = text.find("@", at + 1)

    def look(self, text, patterns=True):
        """Kinds of anything left in one string."""
        text = re.sub(r"\[(?:%s)\]" % "|".join(MASKS), "\0", text)
        for _ in range(7):
            yield from self.terms(text)
            if patterns:
                yield from self.secrets(text)
            for coded in self.coded:
                if coded in text:
                    yield "base64 of a name or email"
            new = loosen(text)
            if new == text:
                return
            text = new

    def line(self, line):
        """Returns what is wrong with a line of a log, or None."""
        if not line.strip():
            return None
        try:
            todo = [json.loads(line, object_pairs_hook=lambda pairs: [x for p in pairs for x in p])]
        except (ValueError, RecursionError):
            return "not valid JSON"
        for kind in self.look(line, patterns=False):
            return kind + " left"
        while todo:
            value = todo.pop()
            if isinstance(value, list):
                todo += value
            elif isinstance(value, str):
                for kind in self.look(value):
                    return kind + " left"
        return None


# ------------------------------------------------------------------- the run

def read_lines(path):
    """The lines of a file, and whether it ends with a line break."""
    with open(path, "rb") as f:
        text = f.read().decode("utf-8", "surrogateescape")
    lines = text.split("\n")
    ended = lines[-1] == ""
    if ended:
        lines.pop()
    return lines, ended


def parses(line):
    if not line.strip():
        return True
    try:
        json.loads(line)
        return True
    except (ValueError, RecursionError):
        return False


def logs_below(folder):
    """The .jsonl files below a folder, and how many other entries there are."""
    logs, others = [], 0

    def broken(error):
        raise Stop("a folder could not be read")

    for top, dirs, names in os.walk(folder, onerror=broken):
        dirs.sort()
        others += sum(os.path.islink(os.path.join(top, d)) for d in dirs)
        for name in sorted(names):
            path = os.path.join(top, name)
            if name.lower().endswith(".jsonl") and os.path.isfile(path):
                logs.append(os.path.relpath(path, folder))
            else:
                others += 1
    return logs, others


def inside(path, folder):
    return os.path.commonpath([path, folder]) == folder


def arguments(args):
    out, words, force, folders = None, None, False, []
    while args:
        arg = args.pop(0)
        if arg in ("-o", "-m") and args:
            if arg == "-o":
                out = args.pop(0)
            else:
                words = args.pop(0)
        elif arg == "-f":
            force = True
        elif arg == "--":
            folders, args = folders + args, []
        elif arg.startswith("-"):
            raise Stop(USAGE)
        else:
            folders.append(arg)
    if not out or not folders:
        raise Stop(USAGE)
    return out, words, force, folders


def run(script_dir, args, shown):
    out, word_file, force, folders = arguments(args)
    words = []
    if word_file:
        try:
            with open(word_file, encoding="utf-8-sig") as f:
                words = [w.strip() for w in f if w.strip() and not w.strip().startswith("#")]
        except (OSError, UnicodeError):
            raise Stop("the word file of -m could not be read as UTF-8 text")
    who = machine(script_dir)
    skip = os.environ.get("COLLECT_SESSIONS_TEST_SKIP", "")  # lets the test prove the check
    rules = {"terms": [t for t in terms(who, words) if skip not in (t.kind, t.label)],
             "homes": [] if skip == "home" else list(home_patterns(who["homes"])),
             "skip": skip}
    check = Check(who, words)

    def name_of(path):
        return "/".join(mask(part, rules, False)[0] for part in path.split(os.sep))

    shown.append(name_of)
    if not who["emails"]:
        print("note: git has no private email address configured")

    out = os.path.realpath(out)
    plan, taken, others, sessions = [], set(), 0, 0
    for folder in folders:
        folder = os.path.realpath(folder)
        if not os.path.isdir(folder):
            raise Stop("not a folder: " + name_of(folder))
        if inside(out, folder) or inside(folder, out):
            raise Stop("the output folder and a session folder may not contain each other")
        base = name_of(os.path.basename(folder) or "session")
        name, n = base, 1
        while name.lower() in taken:
            n += 1
            name = "%s-%d" % (base, n)
        taken.add(name.lower())
        logs, left = logs_below(folder)
        others += left
        for rel in logs:
            path = os.path.join(folder, rel)
            if word_file and os.path.samefile(path, word_file):
                raise Stop("the word file of -m is among the logs")
            if os.path.getsize(path) > LIMIT:
                raise Stop("over 95 MB, which GitHub would refuse: " + name_of(os.path.join(name, rel)))
            sessions += os.sep not in rel
            target = os.path.join(name, name_of(rel).replace("/", os.sep))
            stem, ext = os.path.splitext(target)
            n = 1
            while target.lower() in taken:
                n += 1
                target = "%s-%d%s" % (stem, n, ext)
            taken.add(target.lower())
            plan.append((path, target))
    if not plan:
        raise Stop("no .jsonl files found")
    old = logs_below(out)[0] if os.path.isdir(out) else []
    if old and not force:
        raise Stop("the output folder already holds .jsonl files (-f writes into it anyway)")

    counts, total = dict.fromkeys(MASKS, 0), 0
    with tempfile.TemporaryDirectory(prefix="collect-sessions-") as staging:
        written = {}
        for path, target in plan:
            lines, ended = read_lines(path)
            new = []
            for number, line in enumerate(lines, 1):
                if not parses(line):
                    raise Stop("%s line %d of the input is not valid JSON" % (name_of(target), number))
                text, labels = mask(line, rules, True)
                new.append(text)
                for label in labels:
                    counts[label] += 1
            staged = os.path.join(staging, target)
            os.makedirs(os.path.dirname(staged), exist_ok=True)
            with open(staged, "wb") as f:
                f.write(("\n".join(new) + ("\n" if ended else "")).encode("utf-8", "surrogateescape"))
            written[target] = len(lines)
            total += len(lines)

        # Read everything again from disk, with what was in the folder before.
        problems = []
        kept = [(os.path.join(out, rel), rel, None) for rel in old if rel not in written]
        every = [(os.path.join(staging, t), t, n) for t, n in written.items()] + kept
        for index, (path, rel, expected) in enumerate(every, 1):
            shown_name = name_of(rel)
            for kind in check.look(rel, patterns=False):
                shown_name = "file %d" % index  # its name must not be printed
                problems.append("%s: %s in the file name" % (shown_name, kind))
                break
            if os.path.getsize(path) > LIMIT:
                problems.append(shown_name + ": over 95 MB")
                continue
            lines = read_lines(path)[0]
            if expected is not None and len(lines) != expected:
                problems.append(shown_name + ": the number of lines changed")
            for number, line in enumerate(lines, 1):
                wrong = check.line(line)
                if wrong:
                    problems.append("%s line %d: %s" % (shown_name, number, wrong))
        if problems:
            for problem in problems[:50]:
                print("  " + problem)
            raise Stop("the check found %d problem(s); nothing was written" % len(problems))

        made = []
        try:
            for target in written:
                final = os.path.join(out, target)
                os.makedirs(os.path.dirname(final), exist_ok=True)
                if not inside(os.path.realpath(os.path.dirname(final)), out):
                    raise Stop("a link in the output folder leads out of it")
                made.append(final)
                if os.path.lexists(final):
                    os.remove(final)  # never write through a link
                shutil.move(os.path.join(staging, target), final)
        except BaseException:
            for final in made:
                if os.path.lexists(final):
                    os.remove(final)
            raise

    print("files: %d\nlines: %d\nsessions: %d" % (len(plan), total, sessions))
    print("masks: " + ", ".join("[%s] %d" % (m, counts[m]) for m in MASKS))
    print("%d other files left out" % others)


def main():
    def interrupted(*_):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGHUP, interrupted)
    shown = []  # the masking of names, once it is ready
    try:
        run(sys.argv[1], sys.argv[2:], shown)
    except Stop as e:
        print("collect-sessions: %s" % e, file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("collect-sessions: interrupted", file=sys.stderr)
        return 1
    except Exception as e:  # a message or traceback could quote a log
        where = e.__traceback__
        while where.tb_next:
            where = where.tb_next
        print("collect-sessions: failed (%s at script line %d)" % (type(e).__name__, where.tb_lineno), file=sys.stderr)
        return 1
    return 0


sys.exit(main())
PY
