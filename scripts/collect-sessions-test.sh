#!/bin/sh
# Runs collect-sessions.sh on made-up logs, with a made-up home folder, user,
# host and email. It never touches real session logs.
# Secrets are assembled from two halves, so that this file holds none.
here=$(cd "$(dirname "$0")" && pwd)
command -v python3 >/dev/null 2>&1 || { echo "python3 is needed" >&2; exit 1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/collect test.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
# not exec: the trap above has to run when the cases are done
python3 -I - "$here/collect-sessions.sh" "$tmp" <<'PY'
import base64, json, os, shutil, signal, subprocess, sys, time

SCRIPT, TMP = sys.argv[1], os.path.realpath(sys.argv[2])
USER = "zelihamade"
FULL = "Zelîha Nur Uydurma"
HOME = TMP + "/made home/" + USER
HOST = "Zelihas-Workbench-77.local"
MAIL = "zeliha.personal@mailbox-made.org"
REPOMAIL = "zm@repo-made.io"
NOREPLY = "1234+madehandle@users.noreply.github.com"

failed = []


def case(name, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + name)
    if not ok:
        failed.append(name)
        if detail:
            print("     " + str(detail)[:600])


def write(path, text, mode=None):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="") as f:
        f.write(text)
    if mode:
        os.chmod(path, mode)


def read(path):
    with open(path, encoding="utf-8", newline="") as f:
        return f.read()


def tree(root):
    out = {}
    for d, _, names in os.walk(root):
        for n in names:
            p = os.path.join(d, n)
            with open(p, "rb") as f:
                out[os.path.relpath(p, root)] = f.read()
    return out


# The script runs from a made-up repository, so that no real configuration
# is read, and with stand-ins for the commands that describe the machine.
repo = TMP + "/made repo"
os.makedirs(repo + "/scripts")
shutil.copy(SCRIPT, repo + "/scripts/collect-sessions.sh") if os.path.exists(SCRIPT) else None
write(HOME + "/.gitconfig", "[user]\n\temail = %s\n\tname = %s\n" % (MAIL, FULL))
subprocess.run(["git", "init", "-q", repo], check=True, env=dict(os.environ, HOME=HOME))
subprocess.run(["git", "-C", repo, "config", "user.email", REPOMAIL], check=True, env=dict(os.environ, HOME=HOME))


def machine(user=USER, full=FULL, host=HOST):
    bin_ = "%s/bin-%s-%d" % (TMP, user, len(os.listdir(TMP)))
    write(bin_ + "/id", '#!/bin/sh\ncase "$1" in\n-un) echo "%s";;\n-F) echo "%s";;\n*) exit 1;;\nesac\n' % (user, full), 0o755)
    write(bin_ + "/hostname", '#!/bin/sh\necho "%s"\n' % host, 0o755)
    for name in ("scutil", "getent"):
        write(bin_ + "/" + name, "#!/bin/sh\nexit 1\n", 0o755)
    env = {k: v for k, v in os.environ.items()
           if not k.startswith("GIT_") and k not in ("EMAIL", "XDG_CONFIG_HOME", "COLLECT_SESSIONS_TEST_SKIP",
                         "COLLECT_SESSIONS_JOBS")}
    env.update(HOME=HOME, USER=user, LOGNAME=user, GIT_CONFIG_NOSYSTEM="1",
               PATH=bin_ + os.pathsep + os.environ["PATH"])
    return env


ENV = machine()


def run(*args, env=None, cwd=None, **extra):
    e = dict(env or ENV, **extra)
    return subprocess.run(["sh", repo + "/scripts/collect-sessions.sh"] + list(args), env=e,
                          cwd=cwd or TMP, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                          universal_newlines=True, timeout=300)


def J(value, **kw):
    return json.dumps(value, ensure_ascii=False, **kw)


def session(name, *lines, last_newline=True):
    folder = TMP + "/in put/" + name
    shutil.rmtree(folder, ignore_errors=True)
    write(folder + "/s1.jsonl", "\n".join(lines) + ("\n" if last_newline else ""))
    return folder


def masked(text, name="one", **kw):
    """Masks one string value and returns it, or None if the run failed."""
    out = TMP + "/out/" + name
    shutil.rmtree(out, ignore_errors=True)
    r = run("-o", out, session(name, J({"t": text})), **kw)
    if r.returncode:
        print(r.stdout)
        return None
    return json.loads(read(out + "/" + name + "/s1.jsonl"))["t"]


def check(label, text, want):
    got = masked(text)
    case(label, got == want, "got %r" % got)


# 1. Copying.
a = TMP + "/in put/proj a"
b = TMP + "/in put/other/proj a"
write(a + "/s1.jsonl", J({"t": "first"}) + "\n")
write(a + "/s1/subagents/agent-1.jsonl", J({"t": "sub"}) + "\n" + J({"t": "last"}))
write(a + "/notes.txt", "not copied\n")
write(a + "/s1/meta.json", "{}\n")
write(b + "/s1.jsonl", J({"t": "second"}) + "\n")
write(a + "/-" + "-".join(HOME.strip("/").replace(" ", "-").split("/")) + "-x/f.jsonl", "{}\n")
before = tree(TMP + "/in put")
out = TMP + "/out put/all"
r = run("-o", out, a, b)
got = tree(out)
case("every .jsonl is copied with its subfolders", r.returncode == 0 and "proj a/s1.jsonl" in got
     and "proj a/s1/subagents/agent-1.jsonl" in got, r.stdout + str(sorted(got)))
case("two session folders with one name do not overwrite each other",
     got.get("proj a-2/s1.jsonl") == before["other/proj a/s1.jsonl"], sorted(got))
case("nothing but .jsonl is copied and the rest is counted",
     all(n.endswith(".jsonl") for n in got) and "2 other files left out" in r.stdout, r.stdout)
case("folder names are masked too", "proj a/[home]-x/f.jsonl" in got, sorted(got))
case("the input is not changed", tree(TMP + "/in put") == before)
case("a last line without a line break stays so",
     got.get("proj a/s1/subagents/agent-1.jsonl") == before["proj a/s1/subagents/agent-1.jsonl"])
case("the summary counts files, lines and sessions",
     "files: 4" in r.stdout and "lines: 5" in r.stdout and "sessions: 2" in r.stdout, r.stdout)
r = run("-o", out, a)
case("an output folder with logs is refused", r.returncode != 0 and tree(out) == got, r.stdout)
r = run("-f", "-o", out, a, b)
case("-f allows it", r.returncode == 0, r.stdout)
r = run("-f", "-o", a, a)
case("the output may not be the input", r.returncode != 0 and tree(TMP + "/in put") == before, r.stdout)
r = run("-o", a + "/sub", a)
case("the output may not be inside the input", r.returncode != 0 and tree(TMP + "/in put") == before, r.stdout)
rel = TMP + "/rel out"
r = run("-o", "rel out", "in put/proj a")
case("relative paths with spaces work", r.returncode == 0 and os.path.exists(rel + "/proj a/s1.jsonl"), r.stdout)

# 2. The machine's own details.
check("home path", "cd '%s/x y'" % HOME, "cd '[home]/x y'")
check("home path in upper case", HOME.upper() + "/A", "[home]/A")
check("home as a folder name", "projects/" + HOME.replace("/", "-").replace(" ", "-") + "-app", "projects/[home]-app")
check("home inside escaped JSON", J({"cwd": HOME}).replace("/", "\\/"), '{"cwd": "[home]"}')
check("user name alone, any case", "by %s and %s_x" % (USER, USER.title()), "by [user] and [user]_x")
check("user name percent encoded", "u=%2FUsers%2F" + USER, "u=%2FUsers%2F[user]")
check("user name split by a colour code", "zeliha\x1b[31mmade\x1b[0m", "[user]\x1b[0m")
check("user name written as escapes twice over", "a \\\\u007aelihamade b", "a [user] b")
check("user name after a backslash that looks like an escape", "C:\\x\\" + USER, "C:\\x\\[user]")
check("full name", "from Zelîha Nur Uydurma.", "from [user].")
check("full name without accents, glued or dashed", "zelihanuruydurma ZELIHA-NUR-UYDURMA zeliha.uydurma", "[user] [user] [user]")
check("full name with only some accents", "Zeliha Nur Uydurma, ZELÎHA-nur-uydurma", "[user], [user]")
check("one part of the full name", "Uydurma's task", "[user]'s task")
check("host name", "on Zelihas-Workbench-77.local or zelihas-workbench-77", "on [masked] or [masked]")
check("global git email", "mail %s!" % MAIL.upper(), "mail [email]!")
check("repository git email", REPOMAIL, "[email]")
coded = base64.b64encode(MAIL.encode()).decode().rstrip("=")
check("base64 of the email", coded, "[email]" + coded[len(MAIL) * 8 // 6:])
write(HOME + "/.gitconfig", "[user]\n\temail = %s\n\tname = %s\n" % (NOREPLY, FULL))
check("a GitHub noreply address of the owner stays", NOREPLY, NOREPLY)
write(HOME + "/.gitconfig", "[user]\n\temail = %s\n\tname = %s\n" % (MAIL, FULL))

# 3. Secrets.
body = "AbC123dEf456GhI789jKl012MnO345pQr678"
tokens = {
    "Anthropic key": "sk-" + "ant-api03-" + body,
    "short Anthropic key": "sk-" + "ant-x1",
    "other sk- key": "sk-" + "proj-" + body,
    "GitHub token": "gh" + "p_" + body,
    "GitHub fine grained token": "github" + "_pat_" + body,
    "GitLab token": "gl" + "pat-" + body,
    "Slack token": "xo" + "xb-1111-2222-" + body,
    "AWS key id": "AK" + "IAABCDEFGHIJKLMNOP",
    "Google key": "AI" + "za" + body,
    "Hugging Face token": "h" + "f_" + body,
    "JWT": "ey" + "JhbGciOiJIUzI1NiJ9.ey" + "JzdWIiOiIxIn0.c2lnbmF0dXJl",
}
for label, token in tokens.items():
    check(label, "k=%s;" % token, "k=[key];")
check("Bearer token", "Authorization: Bearer " + body, "Authorization: Bearer [key]")
check("AWS secret access key", "aws_secret_access_key = " + "wJalrXUtnFEMI/K7MDENG/bPxRfiCY" + "EXAMPLEKEY",
      "aws_secret_access_key = [key]")
pem = "-----BEGIN RSA PRIVATE" + " KEY-----\nMIIEow" + body + "\n" + body + "\n-----END RSA PRIVATE" + " KEY-----"
check("private key block", "a\n" + pem + "\nb", "a\n[key]\nb")
check("private key block cut off", "a\n" + pem[:60], "a\n[key]")
check("the end of a private key block", "a: " + pem.split("\n", 1)[1], "a: [key]")
check("a private key marker without its dashes", "grep -----BEGIN OPENSSH PRIVATE" + " KEY", "grep [key]")
check("a password after a user name with @", "smtp://me@example.com:" + "hunter2@mail.example.com",
      "smtp://me@example.com:[key]@mail.example.com")
check("password in a connection URL", "db postgres://admin:" + "s3cr@t/x@db.internal:5432/x",
      "db postgres://admin:[key]@db.internal:5432/x")
keep = "postgres://app:app@postgres:5432/app postgres://postgres:test@localhost/db http://localhost:8080/a@b"
check("the project's test URLs stay", keep, keep)
split = J({"t": "k=sk-ant-SPLIT"}).replace("sk-ant-SPLIT", "sk\\u002dant\\u002d" + body)
o = TMP + "/out/split"
r = run("-o", o, session("split", split))
case("a secret split across escape sequences",
     r.returncode == 0 and read(o + "/split/s1.jsonl") == J({"t": "k=[key]"}) + "\n", r.stdout)
inner = J({"a": J({"b": "sk-" + "ant-" + body})})
check("a secret inside JSON inside JSON", inner, J({"a": J({"b": "[key]"})}))
raw_key = J({"sk-" + "ant-" + body: 1, "d": 1}).replace('"d"', '"d": "%s", "d"' % MAIL)
o = TMP + "/out/dup"
r = run("-o", o, session("dup", raw_key))
case("object keys and repeated keys are masked too",
     r.returncode == 0 and body not in read(o + "/dup/s1.jsonl") and MAIL not in read(o + "/dup/s1.jsonl"), r.stdout)

# 4. Other people's addresses and phone numbers.
check("other email addresses", "To: a.b+c@some-firm.com.tr", "To: [email]")
stay = "a@example.com b@x.example.test noreply@anthropic.com %s git@github.com:o/r.git logo@2x.png" % NOREPLY
check("example and noreply addresses stay", stay, stay)
check("phone numbers", "+90 532 123 45 67, 0532 123 45 67, +1 (415) 555-0134", "[masked], [masked], [masked]")
stay = "+900001234567 1767052800000 2026-12-30T10:00:00+03:00 0b5e1234-5321-4321-9abc-053212345670"
check("test phones, times and ids stay", stay, stay)

# 5. Extra words.
words = TMP + "/my words.txt"
write(words, "# a comment\n\nOtherProj\nSecret Service Hub\nqzv\n")
o = TMP + "/out/words"
r = run("-m", words, "-o", o, session("words", J({"t": "otherproj_db secret-service-hub QZV, a comment"})))
case("words from -m are masked, comments and blank lines ignored",
     r.returncode == 0 and json.loads(read(o + "/words/s1.jsonl"))["t"] == "[masked]_db [masked] [masked], a comment", r.stdout)
case("the word file and its words are neither copied nor printed",
     "OtherProj" not in r.stdout and "Secret Service" not in r.stdout and list(tree(o)) == ["words/s1.jsonl"], r.stdout)
r = run("-m", TMP + "/missing", "-o", TMP + "/out/nowords", session("words", "{}"))
case("a missing word file is an error", r.returncode != 0 and not tree(TMP + "/out/nowords"), r.stdout)

o = TMP + "/out/glued-words"
write(words, "gs9\n")
r = run("-m", words, "-o", o, session("gw", J({"t": "QUJgs9Dxx gs9_db"})))
case("a three letter word is masked even inside another",
     r.returncode == 0 and json.loads(read(o + "/gw/s1.jsonl"))["t"] == "QUJ[masked]Dxx [masked]_db", r.stdout)

# 6. Masks, summary, long lines.
o = TMP + "/out/sum"
line = J({"t": "%s %s %s %s" % (HOME, USER, MAIL, tokens["GitHub token"]), "n": 1})
r = run("-o", o, session("sum", line, "", line))
two = read(o + "/sum/s1.jsonl").split("\n") if r.returncode == 0 else ["", "", ""]
case("the same thing gets the same mask", two[0] == two[2] == J({"t": "[home] [user] [email] [key]", "n": 1}), two)
case("the summary counts each mask", "[home] 2, [user] 2, [email] 2, [key] 2, [masked] 0" in r.stdout, r.stdout)
case("no masked value is printed", not any(v in r.stdout for v in (USER, MAIL, tokens["GitHub token"], "Uydurma")), r.stdout)
o = TMP + "/out/long"
big = ("QUJD" * 700000) + " " + MAIL + " " + ("x\\ny@" * 2000) + ("abc." * 300000)
r = run("-o", o, session("long", J({"t": big})))
case("a line of several megabytes", r.returncode == 0 and MAIL not in read(o + "/long/s1.jsonl")
     and len(read(o + "/long/s1.jsonl")) > 3000000, r.stdout[-500:])

# 7. The check after writing.
for label, kind, value in (("an email", "email", MAIL), ("a user name", "user", USER),
                           ("a key", "key", tokens["GitHub token"]), ("base64", "base64", base64.b64encode(USER.encode()).decode())):
    o = TMP + "/out/check-" + kind
    r = run("-o", o, session("chk", J({"t": "fine"}), J({"t": "v " + value})), COLLECT_SESSIONS_TEST_SKIP=kind)
    case("the check stops %s that the masking missed" % label,
         r.returncode != 0 and not tree(o) and "chk/s1.jsonl line 2" in r.stdout and value not in r.stdout, r.stdout)
short = machine(user="kim", full="", host="localhost")
o = TMP + "/out/glued"
r = run("-o", o, session("glued", J({"t": "xkimx"})), env=short)
case("the check is broader than the masking", r.returncode != 0 and not tree(o) and "line 1" in r.stdout, r.stdout)
o = TMP + "/out/stale"
write(o + "/old/s.jsonl", J({"t": MAIL}) + "\n")
r = run("-f", "-o", o, session("new", "{}"))
case("-f still checks logs that were there before",
     r.returncode != 0 and list(tree(o)) == ["old/s.jsonl"] and "old/s.jsonl line 1" in r.stdout, r.stdout)
o = TMP + "/out/name"
folder = session("named", "{}")
write(folder + "/" + USER + ".jsonl", "{}\n")
r = run("-o", o, folder, COLLECT_SESSIONS_TEST_SKIP="user")
case("a file name that the masking missed is stopped and not printed",
     r.returncode != 0 and not tree(o) and "in the file name" in r.stdout and USER not in r.stdout, r.stdout)
o = TMP + "/out/badjson"
r = run("-o", o, session("bad", "{}", '{"t": "cut'))
case("a line that is not valid JSON is an error", r.returncode != 0 and not tree(o) and "line 2" in r.stdout, r.stdout)
o = TMP + "/out/number"
write(words, "5e55512\n")
r = run("-m", words, "-o", o, session("num", '{"n": 5e55512}'))
case("a masked number leaves valid JSON", r.returncode == 0 and read(o + "/num/s1.jsonl") == '{"n": "[masked]"}\n', r.stdout)

# 8. Size and tools.
folder = session("huge", "{}")
with open(folder + "/big.jsonl", "wb") as f:
    f.truncate(96 * 1000 * 1000)
o = TMP + "/out/huge"
r = run("-o", o, folder)
case("a file over 95 MB is an error", r.returncode != 0 and not tree(o) and "95 MB" in r.stdout, r.stdout)
nopy = TMP + "/no python"
os.makedirs(nopy)
os.symlink(shutil.which("dirname"), nopy + "/dirname")
r = subprocess.run([shutil.which("sh"), SCRIPT, "-o", "x", "y"], env={"PATH": nopy, "HOME": HOME},
                   stdout=subprocess.PIPE, stderr=subprocess.STDOUT, universal_newlines=True)
case("a missing python3 is said clearly", r.returncode != 0 and "python3" in r.stdout, r.stdout)
r = run("-o", TMP + "/out/none")
case("no session folder is an error", r.returncode != 0 and "usage" in r.stdout, r.stdout)

# 9. Names that are cut off or joined, and the rest of the review.
AY = machine(user="aylindenizoz", full="Aylin Deniz Öztürk", host="localhost")


def ay(label, text, want):
    got = masked(text, env=AY)
    case(label, got == want, "got %r" % got)


def stopped(label, value, env=None, name="stop", **extra):
    o = TMP + "/out/" + name
    shutil.rmtree(o, ignore_errors=True)
    r = run("-o", o, session(name, value), env=env, **extra)
    case(label, r.returncode == 1 and not tree(o) and "line 1" in r.stdout, r.stdout)


ay("a cut off home path", "ls /Users/aylindeni", "ls /Users/[user]")
ay("a cut off folder name", "-Users-aylindenizo\u2026 x", "-Users-[user]\u2026 x")
ay("another name under /Users and /home", "/Users/qwerty/a /home/qwerty.x", "/Users/[user]/a /home/[user]")
stay = "/Users/Shared/x /Users/runner/work src/home/index.ts my-home-page"
ay("public folders and other homes stay", stay, stay)
ay("a cut off user name", "aylindeniz console, aylinde+", "[user] console, [user]+")
CUT = machine(user="bartholomew", full="", host="localhost")
stopped("the check stops a cut off user name that masking missed", J({"t": "ps bartholo+ x"}), env=CUT,
        COLLECT_SESSIONS_TEST_SKIP="user")
stopped("the check stops another home path that masking missed", J({"t": "/home/qwerty/x"}), env=CUT,
        COLLECT_SESSIONS_TEST_SKIP="user")
ay("name parts written together", "AylinDeniz denizozturk aozturk a.ozturk", "[user] [user] [user] [user]")
ay("a long name part inside a word", "Aylins-MBP.home", "[user]s-MBP.home")
stopped("the check stops joined names that masking missed", J({"t": "by denizozturk"}), env=AY,
        COLLECT_SESSIONS_TEST_SKIP="user")

for form in ("\u00d6ZT\u00dcRK", "\u00f6zt\u00fcrk", "OZTURK", "O\u0308ZTU\u0308RK"):
    ay("a name in this spelling alone: " + ascii(form), form, "[user]")
CAPS = machine(user="gi", full="G\u00fcl\u015fen \u0130nan\u00e7", host="localhost")
for form in ("\u0130NAN\u00c7", "G\u00dcL\u015eEN", "inan\u00e7", "INANC"):
    got = masked(form, env=CAPS)
    case("a name in this spelling alone: " + ascii(form), got == "[user]", "got %r" % got)
check("a name in this spelling alone: ZEL\u00ceHA", "ZEL\u00ceHA", "[user]")
for label, form in (("octal", r"\303\226zt\303\274rk"), ("hex", r"\xc3\x96zt\xc3\xbcrk")):
    ay("a name in %s byte escapes" % label, form, "[user]")

# Key blocks in lists.
line1, line2 = "MIIEowIBAAKCAQEA7" + body, "Zx9" + body + body[:8]
BEGIN, END = "-----BEGIN PRIVATE" + " KEY-----", "-----END PRIVATE" + " KEY-----"


def value_of(obj, name="lst"):
    o = TMP + "/out/" + name
    shutil.rmtree(o, ignore_errors=True)
    r = run("-o", o, session(name, J(obj)))
    return json.loads(read(o + "/" + name + "/s1.jsonl")) if r.returncode == 0 else r.stdout


got = value_of({"l": [BEGIN, line1, line2, END, "after"]})
case("a key block stored as a list of lines", got == {"l": ["[key]"] * 4 + ["after"]}, got)
got = value_of({"l": ["before", line1, line2, END]})
case("the tail of a key block in a list", got == {"l": ["before"] + ["[key]"] * 3}, got)
got = value_of({"l": "x\n3\t%s\n4\t%s\n5\t%s" % (line1, line2, END)})
case("the tail of a numbered key block", isinstance(got, dict) and line1 not in got["l"] and line2 not in got["l"], got)
stopped("the check stops key lines next to a key marker", J({"a": BEGIN, "b": line1}))

# AWS as its tools print them.
aws = "wJalrXUtnFEMI/K7MDENG+bPxRfiCY" + "EXAMPLEKEY0"
got = value_of({"SecretAccessKey": aws, "SessionToken": aws})
case("AWS credentials as JSON fields", got == {"SecretAccessKey": "[key]", "SessionToken": "[key]"}, got)
check("AWS credentials printed inside a string", '"SecretAccessKey": "%s", "SessionToken": "%s"' % (aws, aws),
      '"SecretAccessKey": "[key]", "SessionToken": "[key]"')
stopped("the check stops AWS fields that masking missed", J({"SecretAccessKey": aws}), COLLECT_SESSIONS_TEST_SKIP="key")
check("AWS_SESSION_TOKEN", "export AWS_SESSION_TOKEN=" + aws, "export AWS_SESSION_TOKEN=[key]")

# Shapes the review found.
check("a colour code without its escape character", "[31m" + tokens["Hugging Face token"] + "[0m", "[31m[key][0m")
check("a quoted bearer token", "Bearer '%s'" % body, "Bearer '[key]'")
check("bearer with a colon", "bearer: " + body, "bearer: [key]")

# The word file.
o = TMP + "/out/hash"
write(words, "# comment\n#\n#internal-room\nShopHub\n")
r = run("-m", words, "-o", o, session("hash", J({"t": "in #internal-room: shop-hub shop_hub Shop.Hub shophub SHOP HUB"})))
got = json.loads(read(o + "/hash/s1.jsonl"))["t"] if r.returncode == 0 else r.stdout
case("a word that starts with # is a word", got.startswith("in [masked]:"), got)
case("words match whatever joins their parts", got.endswith(": " + " ".join(["[masked]"] * 5)), got)
case("the number of extra words is said", "extra words: 2" in r.stdout, r.stdout)
for bad in ("ab", "12345", "--"):
    write(words, "fine\n" + bad + "\n")
    r = run("-m", words, "-o", TMP + "/out/bad-word", session("bw", "{}"))
    case("a word such as %r is refused" % bad, r.returncode == 1 and "line 2" in r.stdout
         and not tree(TMP + "/out/bad-word"), r.stdout)
r = run("-o", TMP + "/out/loud", session("loud", "{}"), COLLECT_SESSIONS_TEST_SKIP="key")
case("the test switch is announced loudly", "COLLECT_SESSIONS_TEST_SKIP" in r.stdout and "DO NOT PUBLISH" in r.stdout, r.stdout)

# Suspicions: written, listed, and a status of their own.
random = "q7RkT2mZp9XwB4nLc8VhJ3sFd6GyA1eUo5iNtKbM0zQx"
for label, obj, kind, hidden in (
        ("a password in text", {"t": "password=correct-horse-battery"}, "secret word", "correct-horse"),
        ("a password field", {"password": "correcthorsebattery"}, "secret word", "correcthorse"),
        ("Basic authorization", {"t": "Basic dXNlcjpodW50ZXIy"}, "Basic", "dXNlcjpo"),
        ("curl -u", {"t": "curl -s -u admin:hunter2 http://localhost"}, "curl -u", "hunter2"),
        ("a long random string", {"t": "got " + random}, "random", random),
        ("an unfilled path under /Users", {"t": "cd /Users/$WHO/x"}, "/Users/", "$WHO")):
    o = TMP + "/out/sus"
    shutil.rmtree(o, ignore_errors=True)
    r = run("-o", o, session("sus", "{}", J(obj)))
    case("suspicion: " + label, r.returncode == 3 and tree(o) and "Look at these before you publish" in r.stdout
         and "sus/s1.jsonl line 2" in r.stdout and kind in r.stdout and hidden not in r.stdout, (r.returncode, r.stdout))
calm = {"a": "commit 9a6696a1b2c3d4e5f60718293a4b5c6d7e8f9012", "b": "0b5e1234-5321-4321-9abc-053212345670",
        "c": "sha512-" + random + random + "==", "d": "go.sum h1:" + random + "=", "e": "msg_01" + random,
        "signature": random, "f": "Basic information", "g": "internal/httpapi/campaigns_events_test.go",
        "input_tokens": 123456789012}
r = run("-o", TMP + "/out/calm", session("calm", J(calm)))
case("hashes, ids and checksums are not suspicions", r.returncode == 0, r.stdout)

# Folders, failures and links.
a = TMP + "/in put/case"
session("case", "{}")
if os.path.exists(TMP + "/in put/CASE"):
    r = run("-o", TMP + "/in put/CASE/out", a)
    case("output inside input is seen whatever the case", r.returncode == 1 and not os.path.exists(a + "/out"), r.stdout)
else:
    print("skip output inside input in another case (file names are case sensitive here)")

o = TMP + "/out/swap"
first = session("first", J({"t": "old"}))
run("-o", o, first)
session("first", J({"t": "new"}))
second = session("second", "{}")
write(o + "/second", "in the way\n")
before = tree(o)
r = run("-f", "-o", o, first, second)
case("a failed move leaves the earlier export as it was", r.returncode == 1 and tree(o) == before
     and sorted(os.listdir(TMP + "/out")) == sorted(n for n in os.listdir(TMP + "/out") if not n.startswith("swap.")),
     (r.stdout, sorted(tree(o))))
case("a failed move names the file and the reason, not a script line",
     "second" in r.stdout and "script line" not in r.stdout and ("exists" in r.stdout or "directory" in r.stdout.lower()), r.stdout)
os.remove(o + "/second")
r = run("-f", "-o", o, first, second)
case("-f swaps in the new export", r.returncode == 0 and b"new" in tree(o)["first/s1.jsonl"]
     and not [n for n in os.listdir(TMP + "/out") if n.startswith("swap.")], r.stdout)

if os.geteuid():
    folder = session("locked", "{}")
    write(folder + "/inner/x.jsonl", "{}\n")
    os.chmod(folder + "/inner", 0)
    r = run("-o", TMP + "/out/locked", folder)
    os.chmod(folder + "/inner", 0o755)
    case("an unreadable folder is an error that names it", r.returncode == 1 and "inner" in r.stdout
         and "Permission denied" in r.stdout and not tree(TMP + "/out/locked"), r.stdout)
    os.chmod(folder + "/s1.jsonl", 0)
    r = run("-o", TMP + "/out/locked", folder)
    os.chmod(folder + "/s1.jsonl", 0o644)
    case("an unreadable file is an error that names it", r.returncode == 1 and "s1.jsonl" in r.stdout
         and "Permission denied" in r.stdout and "script line" not in r.stdout, r.stdout)
else:
    print("skip unreadable folder and file (running as root)")

folder = session("links", "{}")
write(TMP + "/elsewhere/real.jsonl", J({"t": "linked " + MAIL}) + "\n")
os.symlink(TMP + "/elsewhere/real.jsonl", folder + "/link.jsonl")
os.symlink(TMP + "/elsewhere", folder + "/linked-folder")
o = TMP + "/out/links"
r = run("-o", o, folder)
case("a linked log is copied masked, a linked folder is left out", r.returncode == 0
     and sorted(tree(o)) == ["links/link.jsonl", "links/s1.jsonl"] and "1 other files left out" in r.stdout
     and MAIL.encode() not in tree(o)["links/link.jsonl"] and MAIL in read(TMP + "/elsewhere/real.jsonl"), r.stdout)
write(TMP + "/victim.jsonl", "{}\n")
os.remove(o + "/links/s1.jsonl")
os.symlink(TMP + "/victim.jsonl", o + "/links/s1.jsonl")
session("links", J({"t": "fresh"}))
r = run("-f", "-o", o, folder)
case("a link in the output is replaced, not written through", r.returncode == 0
     and read(TMP + "/victim.jsonl") == "{}\n" and not os.path.islink(o + "/links/s1.jsonl"), r.stdout)

folder = session("slow", *[J({"t": ("word " + MAIL + " ") * 2000})] * 400)
scratch = TMP + "/scratch"
os.makedirs(scratch)
p = subprocess.Popen(["sh", repo + "/scripts/collect-sessions.sh", "-o", TMP + "/out/slow", folder],
                     env=dict(ENV, TMPDIR=scratch), stdout=subprocess.PIPE, stderr=subprocess.STDOUT, universal_newlines=True)
while p.poll() is None and not [n for n in os.listdir(scratch) if n.startswith("collect-sessions-")]:
    time.sleep(0.01)
time.sleep(0.2)
p.send_signal(signal.SIGTERM)
said = p.communicate(timeout=120)[0]
case("an interrupted run leaves nothing behind", p.returncode == 1 and "interrupted" in said
     and not tree(TMP + "/out/slow") and not os.listdir(scratch), (p.returncode, said))

# 10. Byte escapes as Latin-1 writes them.
for label, form in (("hex", r"\xd6zt\xfcrk"), ("octal", r"\326zt\374rk"), ("escaped twice", r"\\xd6zt\\xfcrk")):
    ay("a name in Latin-1 byte escapes, " + label, form, "[user]")
got = masked(r"inan\xe7\xa0x", env=CAPS)
case("a name in Latin-1 byte escapes before another high byte", got is not None and "inan" not in got, "got %r" % got)
for label, form in (("hex", r"inan\xe7"), ("octal", r"inan\347")):
    got = masked("by " + form + " x", env=CAPS)
    case("the surname in Latin-1 byte escapes, " + label, got == "by [user] x", "got %r" % got)
for label, form in (("hex", r"\xd6zt\xfcrk"), ("octal", r"\326zt\374rk")):
    stopped("the check stops a Latin-1 name in %s that masking missed" % label, J({"t": "by " + form}), env=AY,
            COLLECT_SESSIONS_TEST_SKIP="user")

# 11. -w withholds the strings that the masking could not clear.
KIM = machine(user="kim", full="", host="localhost")


def withheld(label, obj, want, env=None, **extra):
    o = TMP + "/out/w"
    shutil.rmtree(o, ignore_errors=True)
    r = run("-w", "-o", o, session("w", J({"t": "fine"}), J(obj), J({"t": "also fine"})), env=env, **extra)
    got = read(o + "/w/s1.jsonl").split("\n") if tree(o) else []
    ok = r.returncode in (0, 3) and len(got) == 4 and got[3] == "" and \
        [json.loads(x) for x in got[:3]] == [{"t": "fine"}, want, {"t": "also fine"}]
    case(label, ok and "w/s1.jsonl line 2" in r.stdout, (r.returncode, r.stdout, got))
    return r


r = withheld("-w replaces only the string that holds the leftover",
             {"a": ["keep", {"b": "xkimx", "c": "keep too"}], "d": 1},
             {"a": ["keep", {"b": "[withheld]", "c": "keep too"}], "d": 1}, env=KIM)
case("the summary counts the withheld strings", "strings withheld: 1" in r.stdout and "kim" not in r.stdout, r.stdout)
withheld("-w replaces a key that holds a leftover", {"xkimx": "v"}, {"[withheld]": "v"}, env=KIM)
token = tokens["GitHub token"]
withheld("-w withholds a token inside escapes of escapes", {"t": J(J({"k": token})), "u": "keep"},
         {"t": "[withheld]", "u": "keep"}, COLLECT_SESSIONS_TEST_SKIP="key")
withheld("-w withholds an AWS field", {"SecretAccessKey": aws, "u": "keep"},
         {"SecretAccessKey": "[withheld]", "u": "keep"}, COLLECT_SESSIONS_TEST_SKIP="key")
withheld("-w withholds lines of a key block", {"a": BEGIN, "b": line1}, {"a": "[key]", "b": "[withheld]"})
o = TMP + "/out/w-no"
r = run("-o", o, session("w", J({"t": "xkimx"})), env=KIM)
case("without -w the message names the option", r.returncode == 1 and not tree(o) and "-w" in r.stdout, r.stdout)
write(words, "5e55512\n")
r = run("-w", "-m", words, "-o", o, session("w", '{"n": 5e55512}'), COLLECT_SESSIONS_TEST_SKIP="masked")
case("-w still stops for a leftover outside a string", r.returncode == 1 and not tree(o) and "line 1" in r.stdout, r.stdout)
o = TMP + "/out/w-old"
write(o + "/old/s.jsonl", J({"t": "xkimx"}) + "\n")
r = run("-w", "-f", "-o", o, session("new", "{}"), env=KIM)
case("-w does not change logs that were there before", r.returncode == 1
     and tree(o) == {"old/s.jsonl": (J({"t": "xkimx"}) + "\n").encode()}, r.stdout)

# 12. Several cores.
many = TMP + "/in put/many"
for i in range(12):
    write("%s/s%02d.jsonl" % (many, i), "".join(J({"t": "n%d %s %s cd %s/$X" % (i, MAIL, token, "/Users")}) + "\n"
                                             for _ in range(1 + 50 * (i % 3))) + J({"t": "xkimx"}) + "\n")
results = []
for jobs in ("1", "4"):
    o = TMP + "/out/jobs"
    shutil.rmtree(o, ignore_errors=True)
    r = run("-w", "-o", o, many, env=KIM, COLLECT_SESSIONS_JOBS=jobs)
    results.append((r.returncode, r.stdout, tree(o)))
case("several cores give the same result as one", results[0] == results[1] and results[0][0] == 3
     and len(results[0][2]) == 12 and "strings withheld: 12" in results[0][1], (results[0][:2], results[1][:2]))
shutil.rmtree(TMP + "/out/jobs", ignore_errors=True)
scratch = TMP + "/scratch-jobs"
os.makedirs(scratch)
for label, extra, said in (
        ("a worker that dies", {"COLLECT_SESSIONS_TEST_DIE": "s05"}, "worker"),
        ("an error in a worker", {}, "s05.jsonl line 2")):
    if not extra:
        write(many + "/s05.jsonl", "{}\nnot json\n")
    r = run("-o", TMP + "/out/jobs", many, COLLECT_SESSIONS_JOBS="4", TMPDIR=scratch, **extra)
    case(label + " is an error and leaves nothing", r.returncode == 1 and said in r.stdout
         and "Traceback" not in r.stdout and not tree(TMP + "/out/jobs") and not os.listdir(scratch),
         (r.returncode, r.stdout[-600:], os.listdir(scratch)))

folder = TMP + "/in put/slow-many"
for i in range(8):
    write("%s/s%d.jsonl" % (folder, i), "".join(J({"t": ("word " + MAIL + " ") * 2000}) + "\n" for _ in range(100)))
p = subprocess.Popen(["sh", repo + "/scripts/collect-sessions.sh", "-o", TMP + "/out/slow-many", folder],
                     env=dict(ENV, TMPDIR=scratch, COLLECT_SESSIONS_JOBS="4"), stdout=subprocess.PIPE,
                     stderr=subprocess.STDOUT, universal_newlines=True)
while p.poll() is None and not [n for n in os.listdir(scratch) if n.startswith("collect-sessions-")]:
    time.sleep(0.01)
time.sleep(0.6)
started = time.time()
p.send_signal(signal.SIGINT)
said = p.communicate(timeout=120)[0]  # returns once every process has let go of the output
case("an interrupted run stops its workers and leaves nothing", p.returncode == 1 and "interrupted" in said
     and "Traceback" not in said and time.time() - started < 60 and not tree(TMP + "/out/slow-many")
     and not os.listdir(scratch), (p.returncode, said[-600:], os.listdir(scratch)))

# The same at many moments, the start of the workers among them.
bad = []
for number, delay in enumerate((0, 0.01, 0.02, 0.04, 0.06, 0.1, 0.15, 0.2, 0.3, 0.5) * 2):
    p = subprocess.Popen(["sh", repo + "/scripts/collect-sessions.sh", "-o", TMP + "/out/at-any-time", folder],
                         env=dict(ENV, TMPDIR=scratch, COLLECT_SESSIONS_JOBS="4"), stdout=subprocess.PIPE,
                         stderr=subprocess.STDOUT, universal_newlines=True)
    while p.poll() is None and not [n for n in os.listdir(scratch) if n.startswith("collect-sessions-")]:
        time.sleep(0.002)
    time.sleep(delay)
    p.send_signal(signal.SIGINT if number % 2 else signal.SIGTERM)
    try:
        said = p.communicate(timeout=90)[0]
    except subprocess.TimeoutExpired:
        p.kill()
        bad.append((delay, "hangs"))
        break
    if p.returncode != 1 or "interrupted" not in said or "Traceback" in said or os.listdir(scratch) \
            or tree(TMP + "/out/at-any-time"):
        bad.append((delay, p.returncode, os.listdir(scratch), said[-300:]))
        shutil.rmtree(scratch)
        os.makedirs(scratch)
case("an interruption at any moment is clean", not bad, bad)

# 13. What the second review found the check to overlook.
def listed(label, obj, kind, hidden=(), env=None, strings=1):
    o = TMP + "/out/sus2"
    shutil.rmtree(o, ignore_errors=True)
    r = run("-o", o, session("sus2", "{}", J(obj)), env=env)
    line = "sus2/s1.jsonl line 2: %s (%d string%s)" % (kind, strings, "" if strings == 1 else "s")
    case("listed: " + label, r.returncode == 3 and tree(o) and line in r.stdout
         and not any(h in r.stdout for h in hidden), (r.returncode, r.stdout[-400:]))


SECRET, BASIC = "value after a secret word", "curl -u"
listed("curl over two lines", {"t": "curl -s \\\n  -u admin:hunter2 http://localhost"}, BASIC, ["hunter2"])
listed("curl as a list of arguments", {"args": ["curl", "-s", "-u", "a:b", "http://localhost"]}, BASIC)
listed("curl as a list written in a string", {"t": J(["/usr/bin/curl", "--user", "a:hunter2"])}, BASIC, ["hunter2"])
listed("a password around the owner's name", {"t": "password=%s1987!gizli" % USER}, SECRET, ["gizli"])
listed("a password field around the owner's name", {"password": USER + "1987!gizli"}, SECRET, ["gizli"])
for label, value in (("a bracket inside", "kZ9(vq7Lm2xQw8"), ("a bracket first", "(vq7Lm2xQw8rT"),
                     ("a dollar first that names nothing", "$9xvq7Lm2xQw8"), ("a dollar and a sign", "$tr0ng!Passw0rd")):
    listed("a password with " + label, {"t": "DB_PASSWORD=" + value}, SECRET, [value[3:]])
listed("a passphrase in double quotes", {"t": 'password = "correct horse battery staple"'}, SECRET, ["horse"])
listed("a passphrase in single quotes", {"t": "api_key: 'correct horse battery staple'"}, SECRET, ["horse"])
listed("a passphrase in a field", {"password": "correct horse battery staple"}, SECRET, ["horse"])
for name in ("pass", "DB_PASS", "dbPass", "parola", "\u015fifre", "\u015e\u0130FRE", "sifresi", "pwd", "MYSQL_PWD", "passphrase"):
    listed("the name " + ascii(name), {"t": name + ": Zq8!mnbvcxz12"}, SECRET, ["mnbvcxz"])
    listed("the field " + ascii(name), {name: "Zq8!mnbvcxz12"}, SECRET, ["mnbvcxz"])
quiet = {"a": "--- PASS: TestCampaignApproval (0.00s)", "b": "PWD=%s/project/directory" % HOME,
         "c": "passed: all_of_the_tests", "d": "password=os.Getenv(\"DB\") token=$DATABASE_TOKEN secret=${APP_SECRET}",
         "e": "token := loadTheToken(ctx)", "f": "Authorization: Bearer " + body, "g": "password=" + USER,
         "h": "curl -u %s:%s http://localhost" % (USER, tokens["GitHub token"]), "password": "<your-password>",
         "i": "compass: northnorthwest"}
r = run("-o", TMP + "/out/quiet", session("quiet", J(quiet)))
case("code, variables, masks and test output are not listed", r.returncode == 0, r.stdout)
listed("an image block", {"content": [{"type": "image", "source": {"type": "base64", "data": random}}]},
       "image or attached file")
listed("an image a tool read", {"toolUseResult": {"type": "image", "file": {"base64": random, "type": "image/png"}}},
       "image or attached file")
listed("a line is listed once per kind with its count",
       {"a": "password=Zq8mnbvcxz12", "b": "token=Zq8mnbvcxz12", "c": "secret=Zq8mnbvcxz12 password=Zq8mnbvcxz99"},
       SECRET, strings=3)
o = TMP + "/out/w-short"
r = run("-w", "-o", o, session("ws", J({"a": BEGIN, "b": line1, "c": "Ab3dEf==", "d": "keep me!", "e": ["Zz9="]})))
got = json.loads(read(o + "/ws/s1.jsonl")) if tree(o) else r.stdout
case("-w withholds short base64 strings of a line with a key marker, and no keys",
     got == {"a": "[key]", "b": "[withheld]", "c": "[withheld]", "d": "keep me!", "e": ["[withheld]"]}
     and "ws/s1.jsonl line 1: 3" in r.stdout, got)

print("%d failed" % len(failed))
sys.exit(1 if failed else 0)
PY
