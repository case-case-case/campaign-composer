#!/bin/sh
# Runs collect-sessions.sh on made-up logs, with a made-up home folder, user,
# host and email. It never touches real session logs.
# Secrets are assembled from two halves, so that this file holds none.
here=$(cd "$(dirname "$0")" && pwd)
command -v python3 >/dev/null 2>&1 || { echo "python3 is needed" >&2; exit 1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/collect test.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
exec python3 -I - "$here/collect-sessions.sh" "$tmp" <<'PY'
import base64, json, os, shutil, subprocess, sys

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
    bin_ = TMP + "/bin-" + user
    write(bin_ + "/id", '#!/bin/sh\ncase "$1" in\n-un) echo "%s";;\n-F) echo "%s";;\n*) exit 1;;\nesac\n' % (user, full), 0o755)
    write(bin_ + "/hostname", '#!/bin/sh\necho "%s"\n' % host, 0o755)
    for name in ("scutil", "getent"):
        write(bin_ + "/" + name, "#!/bin/sh\nexit 1\n", 0o755)
    env = {k: v for k, v in os.environ.items()
           if not k.startswith("GIT_") and k not in ("EMAIL", "XDG_CONFIG_HOME", "COLLECT_SESSIONS_TEST_SKIP")}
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
write(words, "# a comment\n\nOtherProj\nSecret Service Hub\nqz\n")
o = TMP + "/out/words"
r = run("-m", words, "-o", o, session("words", J({"t": "otherproj_db secret-service-hub QZ, a comment"})))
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
write(words, "55512345\n")
r = run("-m", words, "-o", o, session("num", '{"n": 55512345}'))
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

print("%d failed" % len(failed))
sys.exit(1 if failed else 0)
PY
