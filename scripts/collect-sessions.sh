#!/bin/sh
# Copies AI session logs (.jsonl) with keys and personal details masked, then
# reads the copy again with a separate check. Run it without arguments for usage.
# Exit status: 0 clean, 1 nothing written, 3 written but with suspicions to read.
# What counts as personal is read from this machine: the script itself is public.
if ! command -v python3 >/dev/null 2>&1 ||
	! python3 -c 'import sys; sys.exit(sys.version_info < (3, 8))' 2>/dev/null; then
	echo "collect-sessions: python3 (3.8 or newer) is needed and was not found" >&2
	exit 1
fi
here=$(cd "$(dirname "$0")" && pwd) || exit 1
# Worker processes import the program, so it goes into a file of its own, in a
# folder that only this user can read. The program removes it when it ends.
code=$(mktemp -d "${TMPDIR:-/tmp}/collect-code.XXXXXX") || exit 1
cat >"$code/collect_sessions.py" <<'PY' || { rm -f "$code/collect_sessions.py"; rmdir "$code"; exit 1; }
import base64, bisect, html, json, os, re, shutil, signal, subprocess, sys, tempfile, unicodedata
import urllib.parse
import multiprocessing, multiprocessing.connection

USAGE = "usage: collect-sessions.sh [-f] [-w] [-m <word file>] -o <output folder> <session folder>..."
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
    # lower case first: the table of accents holds only small letters
    return text.replace("İ", "i").lower().translate(UNACCENT).replace("\u0307", "")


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


def word_parts(word):
    """"ShopHub", "shop-hub" and "Shop Hub" are one word in two parts."""
    spaced = "".join(" " + c if i and c.isupper() and (word[i - 1].islower() or word[i - 1].isdigit()
                     or word[i - 1].isupper() and word[i + 1:i + 2].islower()) else c
                     for i, c in enumerate(word))
    return " ".join(p for p in re.split(SEP + "+", spaced) if p)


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
        whole = [name]
        if len(parts) > 1:
            whole += [a + " " + b for a, b in zip(parts, parts[1:])]
            whole += [parts[0] + " " + parts[-1], parts[0][0] + " " + parts[-1]]
        for value in whole:
            out += [Term("user", f) for f in forms(value)]
        for part in parts if len(parts) > 1 else []:
            if len(part.strip(".")) >= 3:
                # from five letters on, also inside a longer word
                out += [Term("user", f, word=len(part) < 5) for f in forms(part)]
    for email in who["emails"]:
        out.append(Term("email", email, split=False, word=False))
        local = email.split("@")[0]
        if len(local) >= 4 and local.lower() not in ("info", "admin", "mail", "test", "contact", "hello"):
            out.append(Term("email", local))
    for label, values in (("email", who["emails"]), ("user", who["users"])):
        for value in values:
            if len(value) >= 5:
                out += [Term(label, f, split=False, word=False, exact=True) for f in base64_forms(value)]
    for value in who["hosts"] + [word_parts(w) for w in words]:
        out += [Term("masked", f, word=len(value) < 3) for f in forms(value)]
    return out


# Whatever stands where a user name belongs, ours or not, cut off or whole.
AFTER_HOME = [re.compile(p) for p in (
    r"[/\\]+Users[/\\]+(?!(?:Shared|runner)(?![\w\-]))(\w(?:[\w.\-]*\w)?)",
    r"(?<![\w.\-\]/\\])[/\\]+home[/\\]+(?!(?:Shared|runner)(?![\w\-]))(\w(?:[\w.\-]*\w)?)",
    r"(?<![^\W_])-(?:Users|home)-(?!(?:Shared|runner)(?![^\W_]))([^\W_](?:[\w.]*[^\W_])?)",
)]


def cut_off(users):
    """A beginning of the user name, six letters or more, that ends at a non-letter."""
    for user in users:
        if len(user) > 6:
            rest = ""
            for c in reversed(user[6:]):
                rest = "(?:%s%s)?" % (any_accent(c), rest)
            yield low(user[:6]), re.compile(any_accent(user[:6]) + rest + r"(?![^\W\d_])", re.IGNORECASE)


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
    ("", r"""(?i)(?<![A-Za-z])bearer(?:[ \t]*[:=][ \t]*|[ \t]+)["'`]?([A-Za-z0-9._~+/=\-]{8,})"""),
    ("", r"(?i)(?:secret_?access_?key|session_?token)[\x00\"' \t]*[=:][\x00\"' \t]*([A-Za-z0-9/+=]{30,})"),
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


# A line of a key block, perhaps with the number or file name a tool puts before it.
KEY_LINE = re.compile(r"[ \t]*(?:[\w./\-]{0,200}(?::\d*[:\-]?|\t|\||→)[ \t]*|\d+[ \t]+)?([+\- >]?[A-Za-z0-9+/=]{16,})[ \t\r]*")
SHORT_KEY_LINE = re.compile(r"[ \t]*(?:\d+[ \t:|→]+)?([A-Za-z0-9+/=]+)[ \t\r]*")


def key_body(view, start):
    """Where the lines of a key block begin, seen from its END marker."""
    while start and (view[start - 1] in "+/=" or view[start - 1].isalnum()):
        start -= 1

    def begins(end):  # a line starts after a line break, or where its string does
        return max(view.rfind("\n", 0, end), view.rfind("\0", 0, end)) + 1

    line, last = begins(start), True
    while line and view[line - 1] == "\n":
        before = begins(line - 1)
        text = view[before:line - 1]
        m = KEY_LINE.fullmatch(text) or (last and SHORT_KEY_LINE.fullmatch(text))
        if not m:
            break
        start, line, last = before + m.start(1), before, False
    return start


TOKEN = re.compile(r'"[^"\\]*(?:\\.[^"\\]*)*"|[\[\]{}:]')
BEGINS = re.compile(r"-----BEGIN[A-Z0-9 ]*PRIVATE KEY")
ENDS = re.compile(r"-----END[A-Z0-9 ]*PRIVATE KEY")


def listed_keys(line):
    """Spans of the strings of a list that hold the lines of one key block."""
    def spans(strings):
        texts = []
        for a, b in strings:
            try:
                texts.append(json.loads(line[a:b]))
            except ValueError:
                texts.append("")
        inside_block = False
        for i, text in enumerate(texts):
            begins, ends = list(BEGINS.finditer(text)), list(ENDS.finditer(text))
            if inside_block:
                yield strings[i]
                inside_block = not ends
            elif begins and (not ends or ends[-1].start() < begins[-1].start()):
                inside_block = True
            elif ends and not begins:
                j = i - 1
                while j >= 0 and (KEY_LINE.fullmatch(texts[j]) or j == i - 1 and SHORT_KEY_LINE.fullmatch(texts[j])):
                    yield strings[j]
                    j -= 1

    stack, last = [], None
    for m in TOKEN.finditer(line):
        token = m.group()
        if token[0] == '"':
            last = (m.start(), m.end())
            if stack and stack[-1] is not None:
                stack[-1].append(last)
        elif token in "[{":
            stack.append([] if token == "[" else None)
        elif token in "]}" and stack:
            strings = stack.pop()
            if strings:
                for a, b in spans(strings):
                    if b - a > 2:
                        yield a + 1, b - 1, "key"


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
    if rules["skip"] != "user":
        for regex in AFTER_HOME:
            out += [(m.start(1), m.end(1), "user") for m in regex.finditer(view)]
        for needle, regex in rules["cut"]:
            if needle in lowered:
                out += [(m.start(), m.end(), "user") for m in regex.finditer(view)]
    passwords = []
    if rules["skip"] != "key":
        for needle, regex in SECRETS:
            if needle in view:
                group = 1 if regex.groups else 0
                out += [(m.start(group), m.end(group), "key") for m in regex.finditer(view)]
        for m in KEY_END.finditer(view) if "PRIVATE KEY" in view else ():
            out.append((key_body(view, m.start()), m.end(), "key"))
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
    r"""\x1b\[[0-?]*[ -/]*[@-~]|\[\d{1,3}(?:;\d{1,3}){0,8}[mK]|\[K"""  # colour codes, with or without ESC
    r"""|(?:\\3[0-7]{2}(?:\\2[0-7]{2})+)|\\x[c-fC-F][0-9a-fA-F](?:\\x[89abAB][0-9a-fA-F])+"""  # UTF-8 bytes
    r"""|\\(?:u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|[0-3][0-7]{2}|["'\\/bfnrt])"""
    r"|%[c-fC-F][0-9a-fA-F](?:%[89abAB][0-9a-fA-F])+|%[0-9a-fA-F]{2}"
    r"|&(?:#\d{1,6}|#x[0-9a-fA-F]{1,5}|amp|lt|gt|quot|apos);")
SHORT = {"b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t"}


def from_bytes(raw):
    """Bytes written as escapes are UTF-8, or else Latin-1."""
    try:
        return raw.decode("utf-8")
    except UnicodeError:
        return raw.decode("latin-1")


def unescape(token):
    if token[0] in "\x1b[":
        return ""
    if token[0] == "\\" and len(token) > 6 and token[1] != "u":
        codes = re.findall(r"\\(?:x([0-9a-fA-F]{2})|([0-7]{3}))", token)
        return from_bytes(bytes(int(h, 16) if h else int(o, 8) for h, o in codes))
    if token[0] == "%":
        return bytes.fromhex(token.replace("%", "")).decode("utf-8", "replace")
    if token[0] == "&":
        return html.unescape(token)
    if token[1] in "0123":
        return chr(int(token[1:], 8))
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
    if is_json and rules["skip"] != "key" and "PRIVATE KEY" in text:
        found += listed_keys(text)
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
    text = re.sub(r"\x1b\[[0-?]*[ -/]*[@-~]|\[\d[0-9;]*[mK]|\[K", "", text)

    def octets(m):
        codes = re.findall(r"\\(?:x([0-9a-fA-F]{2})|([0-7]{3}))", m.group())
        data = bytes(int(h, 16) if h else int(o, 8) & 255 for h, o in codes)
        try:
            return data.decode("utf-8")
        except UnicodeError:
            return data.decode("latin-1")

    text = re.sub(r"(?:\\[23][0-7]{2}|\\x[89a-fA-F][0-9a-fA-F]){2,}", octets, text)

    def one(m):
        if m.group(1) or m.group(2):
            return chr(int(m.group(1) or m.group(2), 16))
        if m.group(4):
            return chr(int(m.group(4), 8))
        return {"b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t"}.get(m.group(3), m.group(3))

    text = re.sub(r"""\\(?:u([0-9a-fA-F]{4})|x([0-9a-fA-F]{2})|(["'\\/bfnrt])|([0-3][0-7]{2}))""", one, text)
    return html.unescape(urllib.parse.unquote(text))


def squash(text):
    return re.sub(r"[\s/\\_.+\-'’]+", "", text)


def joined(parts):
    return r"[\s/\\_.+\-'’]*".join(re.escape(p) for p in parts)


def fold_text(text):
    return text.casefold() if text.isascii() else fold(text)


def name_like(text):
    """Forty or more base64 characters that look like the body of a key."""
    for m in re.finditer(r"(?m)^[ \t]*(?:\d+[ \t:|→]+)?[+\- >]?([A-Za-z0-9+/=]{40,})[ \t\r]*$", text):
        if all(re.search(c, m.group(1)) for c in ("[A-Z]", "[a-z]", "[0-9]")):
            return True
    return False


class Pairs(list):
    """A JSON object as its (key, value) pairs, repeated keys included."""


def media_blocks(value):
    """How many images or attached files a parsed line holds, and its argument lists."""
    blocks, commands, todo = 0, [], [value]
    while todo:
        value = todo.pop()
        if isinstance(value, Pairs):
            blocks += ("type", "base64") in value
            blocks += sum(k == "base64" and isinstance(v, str) and len(v) >= 40 for k, v in value)
            todo += [v for _, v in value]
        elif isinstance(value, list):
            todo += value
            words = [v for v in value if isinstance(v, str)]
            if any(w == "curl" or w.endswith("/curl") for w in words):
                commands.append(" ".join(words))
    return blocks, commands


def strings(value):
    """Every (key it stands under, string) of a parsed line, keys included."""
    todo = [("", value)]  # a stack, filled backwards: strings come in the order of the line
    while todo:
        key, value = todo.pop()
        if isinstance(value, Pairs):
            media = any(p in value for p in (("type", "base64"), ("type", "redacted_thinking")))
            for k, v in reversed(value):
                todo.append(("signature" if media and k == "data" or k == "base64" else k, v))
                todo.append(("", k))
        elif isinstance(value, list):
            todo += [(key, v) for v in reversed(value)]
        elif isinstance(value, str):
            yield key, value


# Names that a password or key stands after. "pass" only as a word of its own,
# and not in the "--- PASS:" of Go's test output.
SECRET_NAME = (r"(?:(?i:secret|token|passw(?:or)?d|passphrase|api[_\-]?key|authorization|parola|[sş]ifre|pwd)"
               r"|(?:(?<![A-Za-z])(?i:pass)|(?<=[a-z])Pass)(?<!--- PASS)(?![a-z]))")
ASSIGNED = (r"(?P<name>" + SECRET_NAME + r""")[\w\-]{0,30}["']?(?:[ \t]*(?::=|=>|==|[:=])[ \t]*"""
            r"|(?<=--password)[ \t]+|(?<=--token)[ \t]+|(?<=--pass)[ \t]+|(?<=--pwd)[ \t]+)"
            r"(?:(?i:bearer|token|apikey)[ \t]+)?")
AFTER_NAME = [re.compile(ASSIGNED + end) for end in (
    r"""(?P<quote>["'])(?P<value>(?:(?!(?P=quote))[^\n\x00]){12,})(?P=quote)""",  # a passphrase, spaces and all
    r"""["']?(?P<value>[^\s"',;\x00]{12,})""")]
A_MASK = re.compile(r"\[(?:%s)\]" % "|".join(MASKS + ("withheld",)))
NO_SECRET = re.compile(
    r"""\$\{.*|\$[A-Za-z_]\w*(?:$|[/)}\]:].*)"""  # $NAME and ${...}
    r"|[A-Za-z_][\w.]*\((?:$|\)|[A-Za-z_][\w.]*\)).*"  # a call: name( or name(other)
    r"|<[A-Za-z_][\w\- ]*>|\{\{?[ ]?[A-Za-z_.][\w.]*[ ]?\}\}?")  # a placeholder
CURL = re.compile(r"""\bcurl\b[^\n]{0,500}?(?<=[\s"',\[])(?:-[A-Za-z]*u|--user)"""
                  r"""(?:["']?[ \t]*,[ \t]*["']?|[ \t=]*["']?)([^\s"'\x00\-][^\s"'\x00]*)""")


def private(value):
    """Whether a value may be a secret. A mask counts as part of it, but masks alone do not."""
    bare = re.sub(r"(?i)^\s*(?:bearer|token|apikey|basic)\b", "", A_MASK.sub("", value))
    return bool(re.sub(r"""[\s:;,./\\\-_'"=]+""", "", bare)) and not NO_SECRET.fullmatch(value)


def curl_user(text):
    text = re.sub(r"\\\r?\n[ \t]*", " ", text)  # a command continued on the next line
    return any(private(m.group(1)) for m in CURL.finditer(text))


def random_looking(text):
    """A long run of mixed letters and digits that is no hash, id or checksum."""
    text = re.sub(r"(?:sha(?:1|256|384|512)-|h1:)[A-Za-z0-9+/=]+", " ", text)
    text = re.sub(r"\b(?:msg|toolu|srvtoolu|req|chatcmpl|call|resp)_[A-Za-z0-9]+", " ", text)
    text = re.sub(r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}", " ", text)
    for run in re.findall(r"[A-Za-z0-9+/_=\-]{40,}", text):
        kinds = re.sub(r"[^A-Za-z0-9]", "", run)
        kinds = re.sub(r"[0-9]", "0", re.sub(r"[A-Z]", "A", re.sub(r"[a-z]", "a", kinds)))
        changes = sum(a != b for a, b in zip(kinds, kinds[1:])) / max(1, len(kinds))
        # paths and long identifiers seldom change between cases and digits
        pieces = [run] if "/" not in run or changes >= 0.3 else run.split("/")
        for piece in pieces:
            if (len(piece) >= 40 and changes >= 0.2 and re.search("[A-Za-z]", piece) and re.search("[0-9]", piece)
                    and not re.fullmatch(r"[0-9a-f]{40}|[0-9a-f]{64}", piece)):
                return True
    return False


def doubts(key, text):
    """What may be private but cannot be told for certain. Masks are still in the text."""
    # a path after PWD is a folder, not a password
    def folder(name, value):
        return name.lower().endswith("pwd") and value.startswith(("/", "[home]"))

    name = re.search(SECRET_NAME, key)
    if name and len(text) >= 12 and private(text) and not folder(name.group(), text):
        yield "value after a secret word"
    for regex in AFTER_NAME:
        for m in regex.finditer(text):
            if private(m.group("value")) and not folder(m.group("name"), m.group("value")):
                yield "value after a secret word"
    if re.search(r'"type"\s*:\s*"base64"', text):
        yield "image or attached file"
    if re.search(r"(?<![A-Za-z])Basic[ \t]+(?=[A-Za-z0-9+/]+[A-Z0-9+/=])[A-Za-z0-9+/]{8,}", text):
        yield "Basic authorization"
    if curl_user(text):
        yield "curl -u"
    if key != "signature" and random_looking(text):
        yield "long random-looking string"
    if re.search(r"""/Users/(?!(?:Shared|runner)\b)[^\s/"'`\x00.,;:)\]|*\[\\^…]""", text):
        yield "path under /Users/"


BASE64_ONLY = re.compile(r"\s*[A-Za-z0-9+/=][A-Za-z0-9+/=\s]*")


class Check:
    PATTERNS = [(k, re.compile(p)) for k, p in (
        ("key", r"sk-ant-[A-Za-z0-9_\-]"), ("key", r"(?<![A-Za-z])sk-[A-Za-z0-9_\-]{12,}"),
        ("GitHub token", r"gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}"),
        ("GitLab token", r"(?<![A-Za-z0-9])gl(?:pat|ptt|dt|rt|soat|ft)-[A-Za-z0-9_\-]{16,}"),
        ("Slack token", r"xox[abeoprs]-[A-Za-z0-9\-]{10,}|xapp-[A-Za-z0-9\-]{10,}|hooks\.slack\.com/services/[A-Za-z0-9/]{20,}"),
        ("AWS key", r"(?<![A-Z0-9])A[KS]IA[0-9A-Z]{16}"),
        ("AWS secret", r"(?i)(?:secret_?access_?key|session_?token)[\"' \t]*[=:][\"' \t]*[A-Za-z0-9/+=]{30,}"),
        ("Google key", r"AIza[0-9A-Za-z_\-]{30,}|ya29\.[0-9A-Za-z_\-]{20,}|GOCSPX-[0-9A-Za-z_\-]{20,}"),
        ("Hugging Face or npm token", r"(?<![A-Za-z0-9])(?:hf_[A-Za-z0-9]{20,}|npm_[A-Za-z0-9]{36})"),
        ("JWT", r"(?<![A-Za-z0-9_\-])eyJ[A-Za-z0-9_\-]{5,}\.[A-Za-z0-9_\-]{5,}\."),
        ("Bearer token", r"""(?i)(?<![A-Za-z])bearer(?:[ \t]*[:=][ \t]*|[ \t]+)["'`]?[A-Za-z0-9._~+/=\-]{8,}"""),
        ("private key", r"-----(?:BEGIN|END)[A-Z0-9 ]*PRIVATE KEY"),
        ("phone number", r"\+(?!90[ ()-]{0,2}000)\d(?:[ ().\-]{0,2}\d){8,}"),
        ("phone number", r"(?<![\w.+\-])(?:(?:0[ \-]?\(?|\()5\d{2}\)?[ \-]?\d{3}[ \-]?\d{2}[ \-]?\d{2}|905\d{9}|5\d{2} \d{3} \d{2} \d{2})(?![\w\-])"),
    )]
    HOMES = [re.compile(p) for p in (
        r"[/\\]Users[/\\]+(?!(?:Shared|runner)(?![\w\-]))\w",
        r"(?<![\w.\-\]/\\])[/\\]+home[/\\]+(?!(?:Shared|runner)(?![\w\-]))\w",
        r"(?<![^\W_])-(?:Users|home)-(?!(?:Shared|runner)(?![^\W_]))[^\W_]",
    )]

    def __init__(self, who, words):
        self.values = []  # (kind, text that must be there, pattern)

        def add(kind, value, parts=None, whole=False):
            parts = [fold(p) for p in (parts or [value])]
            body = joined(parts)
            if whole:
                body = r"(?<![^\W\d_])" + body + r"(?![^\W\d_])"
            self.values.append((kind, parts[0], re.compile(body)))

        for user in who["users"]:
            add("user name", user, whole=len(user) < 3)
        for name in who["names"]:
            parts = name.split()
            add("full name", name, parts)
            if len(parts) > 1:
                for pair in list(zip(parts, parts[1:])) + [(parts[0], parts[-1]), (parts[0][0], parts[-1])]:
                    add("joined name", "", list(pair), whole=len("".join(pair)) < 5)
                for part in parts:
                    if len(part.strip(".")) >= 3:
                        add("part of the name", part, whole=len(part) < 5)
        for email in who["emails"]:
            add("email", email)
        for host in who["hosts"]:
            add("host name", host, whole=len(host) < 3)
        for word in words:
            add("extra word", word, word_parts(word).split() or [word])
        self.cut = [fold(u) for u in who["users"] if len(u) > 6]
        self.homes = [fold(h) for h in who["homes"]]
        self.coded = [c for v in who["emails"] + [u for u in who["users"] if len(u) >= 5]
                      for c in base64_forms(v)]

    def terms(self, text):
        text = fold_text(text)
        for kind, first, regex in self.values:
            if first in text and regex.search(text):
                yield kind
        for user in self.cut:
            at = text.find(user[:6])
            while at >= 0:
                end = at + 6
                while end - at < len(user) and end < len(text) and text[end] == user[end - at]:
                    end += 1
                if end == len(text) or not text[end].isalpha():
                    yield "cut off user name"
                at = text.find(user[:6], at + 1)
        tight = None
        for home in self.homes:
            if len(squash(home)) >= 10:
                tight = squash(text) if tight is None else tight
                if squash(home) in tight:
                    yield "home folder"
            elif re.search(re.escape(home) + r"(?![a-z0-9])", text):
                yield "home folder"

    def secrets(self, text):
        for kind, regex in self.PATTERNS:
            if regex.search(text):
                yield kind
        for regex in self.HOMES:
            if regex.search(text):
                yield "name of a home folder"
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

    def versions(self, text, blank=True):
        """The string as it is and with each layer of escaping taken off."""
        if blank:
            text = A_MASK.sub("\0", text)
        for _ in range(7):
            yield text
            new = loosen(text)
            if new == text:
                return
            text = new

    def look(self, text, patterns=True):
        """Kinds of anything left in one string."""
        for version in self.versions(text):
            yield from self.terms(version)
            if patterns:
                yield from self.secrets(version)
            for coded in self.coded:
                if coded in version:
                    yield "base64 of a name or email"

    def fault(self, key, text, marked):
        """What is wrong with one string, or None."""
        for kind in self.look(text):
            return kind + " left"
        if re.search("(?i)secret_?access_?key|session_?token", key) and re.fullmatch("[A-Za-z0-9/+=]{30,}", text):
            return "AWS secret left"
        if marked and key != "signature" and any(name_like(v) for v in self.versions(text)):
            return "lines of a private key left"
        return None

    def line(self, line, source):
        """Returns what is wrong with a line of a log (or None), and what to doubt,
        each kind with the number of strings or blocks that hold it."""
        if not line.strip():
            return None, []
        try:
            value = json.loads(line, object_pairs_hook=Pairs)
        except (ValueError, RecursionError):
            return "not valid JSON", []
        for kind in self.look(line, patterns=False):
            return kind + " left", []
        # a key marker in the line, before or after masking, makes long base64 lines certain
        marked = "PRIVATE KEY" in source
        found = {}
        for key, text in strings(value):
            wrong = self.fault(key, text, marked)
            if wrong:
                return wrong, []
            kinds = set()
            for version in self.versions(text, blank=False):
                kinds.update(doubts(key, version))
            for kind in kinds:
                found[kind] = found.get(kind, 0) + 1
        blocks, commands = media_blocks(value)
        if blocks:
            found["image or attached file"] = found.get("image or attached file", 0) + blocks
        for command in commands:
            if any(curl_user(v) for v in self.versions(command, blank=False)):
                found["curl -u"] = found.get("curl -u", 0) + 1
        return None, sorted(found.items())

    def holders(self, line, source):
        """Where the strings of a line stand that are wrong by themselves."""
        try:
            value = json.loads(line, object_pairs_hook=Pairs)
        except (ValueError, RecursionError):
            return []
        marked = "PRIVATE KEY" in source
        tokens = [m.span() for m in TOKEN.finditer(line) if m.group()[0] == '"']
        # Beside a key marker, the short lines of the key go too: every value that is only base64.
        return [(a, b) for (a, b), (key, text) in zip(tokens, strings(value))
                if any(self.look(line[a + 1:b - 1], patterns=False)) or self.fault(key, text, marked)
                or marked and BASE64_ONLY.fullmatch(text) and not line[b:].lstrip().startswith(":")]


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
        raise error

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
    """Whether path is the folder or below it, also where names ignore case."""
    if os.path.commonpath([path, folder]) == folder:
        return True
    while os.path.exists(folder):
        if os.path.exists(path) and os.path.samefile(path, folder):
            return True
        parent = os.path.dirname(path)
        if parent == path:
            break
        path = parent
    return False


def read_words(word_file):
    """One word or phrase per line; a comment is "#" alone or followed by a space."""
    try:
        with open(word_file, encoding="utf-8-sig") as f:
            lines = [w.strip() for w in f]
    except (OSError, UnicodeError):
        raise Stop("the word file of -m could not be read as UTF-8 text")
    words = []
    for number, word in enumerate(lines, 1):
        if not word or word == "#" or word.startswith(("# ", "#\t")):
            continue
        if len(word) < 3 or not any(c.isalpha() for c in word):
            raise Stop("line %d of the word file: a word needs a letter and at least 3 characters" % number)
        words.append(word)
    return words


def swap_in(staging, written, out):
    """Builds the new output folder beside the old one, then exchanges the two."""
    parent = os.path.dirname(out)
    os.makedirs(parent, exist_ok=True)
    work = tempfile.mkdtemp(prefix=os.path.basename(out) + ".", dir=parent)
    try:
        new, old = os.path.join(work, "new"), os.path.join(work, "old")
        if os.path.isdir(out):
            shutil.copytree(out, new, symlinks=True)
        else:
            os.mkdir(new)
        for target in written:
            final = os.path.join(new, target)
            try:
                os.makedirs(os.path.dirname(final), exist_ok=True)
                if not inside(os.path.realpath(os.path.dirname(final)), os.path.realpath(new)):
                    raise Stop("a link in the output folder leads out of it")
                if os.path.islink(final):
                    os.remove(final)  # never write through a link
                shutil.copyfile(os.path.join(staging, target), final)
            except OSError as e:
                raise OSError(e.errno, e.strerror, os.path.join(out, target))
        alive()
        if os.path.lexists(out):
            os.rename(out, old)
        try:
            os.rename(new, out)
        except BaseException:
            if os.path.lexists(old):
                os.rename(old, out)
            raise
    finally:
        shutil.rmtree(work, ignore_errors=True)


STATE = {}


def alive():
    """Stops here if a signal asked for it. Raising from the signal handler itself
    could strike while a worker is being started, and hang or leave files behind."""
    if STATE.get("stopped"):
        raise KeyboardInterrupt


def setup(who, words, skip):
    """Builds what masking and checking need, once in each process."""
    STATE["rules"] = {"terms": [t for t in terms(who, words) if skip not in (t.kind, t.label)],
                      "homes": [] if skip == "home" else list(home_patterns(who["homes"])),
                      "cut": list(cut_off(who["users"])),
                      "skip": skip}
    STATE["check"] = Check(who, words)


def start_worker(*config):
    # the parent answers an interruption and ends the workers itself
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    STATE["worker"] = True
    setup(*config)


def name_of(path):
    return "/".join(mask(part, STATE["rules"], False)[0] for part in path.split(os.sep))


def write_lines(path, lines, ended):
    with open(path, "wb") as f:
        f.write(("\n".join(lines) + ("\n" if ended else "")).encode("utf-8", "surrogateescape"))


def mask_file(path, staged, target):
    die = os.environ.get("COLLECT_SESSIONS_TEST_DIE")
    if die and die in path and STATE.get("worker"):
        os._exit(3)  # lets the test see a worker vanish
    lines, ended = read_lines(path)
    new, counts = [], dict.fromkeys(MASKS, 0)
    for number, line in enumerate(lines, 1):
        alive()
        if not parses(line):
            raise Stop("%s line %d of the input is not valid JSON" % (name_of(target), number))
        text, labels = mask(line, STATE["rules"], True)
        new.append(text)
        for label in labels:
            counts[label] += 1
    os.makedirs(os.path.dirname(staged), exist_ok=True)
    write_lines(staged, new, ended)
    return len(lines), counts


def check_lines(lines, sources):
    wrong, suspicions = [], []
    for number, line in enumerate(lines, 1):
        alive()
        fault, doubtful = STATE["check"].line(line, sources[number - 1] if number <= len(sources) else line)
        if fault:
            wrong.append((number, fault))
        suspicions += [(number, kind, held) for kind, held in doubtful]
    return wrong, suspicions


def check_file(index, path, rel, expected, origin, withhold):
    """Reads one file of the result again. `expected` is None for an earlier export."""
    problems, withheld = [], []
    shown_name = name_of(rel)
    for kind in STATE["check"].look(rel, patterns=False):
        shown_name = "file %d" % index  # its name must not be printed
        problems.append("%s: %s in the file name" % (shown_name, kind))
        break
    if os.path.getsize(path) > LIMIT:
        return problems + [shown_name + ": over 95 MB"], [], [], False
    lines, ended = read_lines(path)
    if expected is not None and len(lines) != expected:
        problems.append(shown_name + ": the number of lines changed")
    sources = read_lines(origin)[0] if expected is not None else lines
    wrong, suspicions = check_lines(lines, sources)
    if wrong and withhold and expected is not None:
        for number, _ in wrong:
            line = lines[number - 1]
            spans = STATE["check"].holders(line, sources[number - 1] if number <= len(sources) else line)
            for a, b in reversed(spans):
                line = line[:a] + '"[withheld]"' + line[b:]
            if spans:
                lines[number - 1] = line
                withheld.append((shown_name, number, len(spans)))
        write_lines(path, lines, ended)
        wrong, suspicions = check_lines(read_lines(path)[0], sources)  # the complete check, again
    problems += ["%s line %d: %s" % (shown_name, n, fault) for n, fault in wrong]
    return (problems, ["%s line %d: %s (%d string%s)" % (shown_name, n, kind, held, "" if held == 1 else "s")
                       for n, kind, held in suspicions], withheld,
            bool(wrong) and expected is not None)


def guarded(work, *args):
    """Runs a task; a failure comes back as data, so that no message of a worker is printed."""
    try:
        return "done", work(*args)
    except Stop as e:
        return "stop", str(e)
    except OSError as e:
        return "os", (e.errno, e.strerror, e.filename)
    except Exception as e:
        where = e.__traceback__
        while where.tb_next:
            where = where.tb_next
        return "bug", "%s at script line %d" % (type(e).__name__, where.tb_lineno)


def jobs(files):
    try:
        cores = len(os.sched_getaffinity(0))
    except AttributeError:
        cores = os.cpu_count() or 1
    asked = os.environ.get("COLLECT_SESSIONS_JOBS", "")
    return max(1, min(int(asked) if asked.isdigit() else cores, files))


def serve(pipe, config):
    """A worker process: takes tasks from its pipe until it is told to end."""
    try:
        start_worker(*config)
        for task in iter(pipe.recv, None):
            pipe.send(guarded(*task))
    except BaseException:  # a traceback could quote a log; the parent sees the pipe close
        os._exit(1)


class Workers:
    """Runs one task per file on several cores and gives the results in order."""

    def __init__(self, count, config):
        self.children = {}  # pipe -> process
        self.count, self.config = count if count > 1 else 0, config

    def __enter__(self):
        context = multiprocessing.get_context("spawn")
        try:
            for _ in range(self.count):
                alive()
                mine, theirs = context.Pipe()
                child = context.Process(target=serve, args=(theirs, self.config), daemon=True)
                # a child inherits this, so Ctrl-C never reaches one that is still starting
                before = signal.pthread_sigmask(signal.SIG_BLOCK, (signal.SIGINT, signal.SIGHUP))
                try:
                    child.start()
                    self.children[mine] = child
                finally:
                    signal.pthread_sigmask(signal.SIG_SETMASK, before)
                    theirs.close()
        except BaseException:
            self.__exit__(*sys.exc_info())
            raise
        return self

    def __exit__(self, kind, *_):
        for pipe, child in self.children.items():
            if kind:  # nothing may go on writing while the folders are removed
                child.kill()
                continue
            try:
                pipe.send(None)
            except OSError:  # it is gone already, its work done
                pass
        for pipe, child in self.children.items():
            child.join()
            pipe.close()
        self.children = {}

    def each(self, work, tasks, sizes):
        if not self.children:
            for task in tasks:
                alive()
                yield self.result(guarded(work, *task))
            return
        waiting = sorted(range(len(tasks)), key=lambda i: sizes[i])  # popped from the end: the largest first
        idle, busy, answers = list(self.children), {}, {}
        try:
            for wanted in range(len(tasks)):
                while wanted not in answers:
                    alive()
                    while waiting and idle:
                        pipe = idle.pop()
                        busy[pipe] = waiting.pop()
                        pipe.send((work,) + tuple(tasks[busy[pipe]]))
                    for pipe in multiprocessing.connection.wait(list(busy), timeout=0.2):
                        answers[busy.pop(pipe)] = pipe.recv()
                        idle.append(pipe)
                yield self.result(answers.pop(wanted))
        except (EOFError, OSError) as e:
            if isinstance(e, OSError) and e.filename:
                raise
            raise Stop("a worker process ended unexpectedly; nothing was written")

    @staticmethod
    def result(answer):
        status, value = answer
        if status == "stop":
            raise Stop(value)
        if status == "os":
            raise OSError(*value)
        if status == "bug":
            raise Stop("failed (%s)" % value)
        return value


def arguments(args):
    out, words, force, withhold, folders = None, None, False, False, []
    while args:
        arg = args.pop(0)
        if arg in ("-o", "-m") and args:
            if arg == "-o":
                out = args.pop(0)
            else:
                words = args.pop(0)
        elif arg == "-f":
            force = True
        elif arg == "-w":
            withhold = True
        elif arg == "--":
            folders, args = folders + args, []
        elif arg.startswith("-"):
            raise Stop(USAGE)
        else:
            folders.append(arg)
    if not out or not folders:
        raise Stop(USAGE)
    return out, words, force, withhold, folders


def run(script_dir, args, shown):
    out, word_file, force, withhold, folders = arguments(args)
    words = read_words(word_file) if word_file else []
    if word_file:
        print("extra words: %d" % len(words))
    who = machine(script_dir)
    skip = os.environ.get("COLLECT_SESSIONS_TEST_SKIP", "")  # lets the test prove the check
    if skip:
        print("!!! COLLECT_SESSIONS_TEST_SKIP=%s: masking is partly switched off. DO NOT PUBLISH this output. !!!" % skip)
    config = (who, words, skip)
    setup(*config)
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
        written, origins, problems, suspicions, withheld, fixable = {}, {}, [], [], [], False
        with Workers(jobs(len(plan)), config) as workers:
            tasks = [(path, os.path.join(staging, target), target) for path, target in plan]
            sizes = [os.path.getsize(path) for path, _ in plan]
            for (path, target), (lines, found) in zip(plan, workers.each(mask_file, tasks, sizes)):
                written[target], origins[target] = lines, path
                total += lines
                for label in MASKS:
                    counts[label] += found[label]

            # Read everything again from disk, with what was in the folder before.
            kept = [(os.path.join(out, rel), rel, None) for rel in old if rel not in written]
            every = [(os.path.join(staging, t), t, n) for t, n in written.items()] + kept
            tasks = [(i, path, rel, n, origins.get(rel), withhold) for i, (path, rel, n) in enumerate(every, 1)]
            sizes = [os.path.getsize(path) for path, _, _ in every]
            for wrong, doubtful, replaced, can_withhold in workers.each(check_file, tasks, sizes):
                problems += wrong
                suspicions += doubtful
                withheld += replaced
                fixable = fixable or can_withhold
        if problems:
            for problem in problems[:50]:
                print("  " + problem)
            hint = ""
            if fixable and not withhold:
                hint = (". After looking at those lines, -w can replace each string that holds"
                        " a leftover with [withheld]")
            raise Stop("the check found %d problem(s); nothing was written%s" % (len(problems), hint))

        swap_in(staging, written, out)

    print("files: %d\nlines: %d\nsessions: %d" % (len(plan), total, sessions))
    print("masks: " + ", ".join("[%s] %d" % (m, counts[m]) for m in MASKS))
    print("%d other files left out" % others)
    if withhold:
        print("strings withheld: %d" % sum(n for _, _, n in withheld))
        for name, number, n in withheld:
            print("  %s line %d: %d" % (name, number, n))
    if suspicions:
        print("\nwritten, with %d suspicion(s):" % len(suspicions))
        for suspicion in suspicions:
            print("  " + suspicion)
        print("Look at these before you publish")
        return 3
    return 0


def main():
    stop_signals = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)

    def interrupted(*_):
        STATE["stopped"] = True  # alive() acts on it

    for number in stop_signals:
        signal.signal(number, interrupted)
    shown = []  # the masking of names, once it is ready
    try:
        return run(sys.argv[1], sys.argv[2:], shown)
    except Stop as e:
        print("collect-sessions: %s" % e, file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("collect-sessions: interrupted", file=sys.stderr)
        return 1
    except shutil.Error as e:  # from copying the earlier export
        path, _, why = e.args[0][0]
        print("collect-sessions: %s: %s" % (shown[0](str(path)) if shown else "a file", why.split(":")[0]), file=sys.stderr)
        return 1
    except OSError as e:
        name = shown[0](e.filename) if shown and isinstance(e.filename, str) else "a file"
        print("collect-sessions: %s: %s" % (name, e.strerror or type(e).__name__), file=sys.stderr)
        return 1
    except Exception as e:  # a message or traceback could quote a log
        where = e.__traceback__
        while where.tb_next:
            where = where.tb_next
        print("collect-sessions: failed (%s at script line %d)" % (type(e).__name__, where.tb_lineno), file=sys.stderr)
        return 1


if __name__ == "__main__":
    try:
        status = main()
    finally:
        own = os.path.dirname(os.path.abspath(__file__))
        if os.path.basename(own).startswith("collect-code."):
            shutil.rmtree(own, ignore_errors=True)
    sys.exit(status)
PY
exec python3 -I "$code/collect_sessions.py" "$here" "$@"
