#!/usr/bin/env python3
"""Builds a throwaway busboy world under HOME (must be inside a temp dir).

usage: world.py HOME FILES WORKTREES

Layout (all inside HOME):
  remotes/app.git                 bare origin
  code/app                        main checkout, pushed, with node_modules and .next
  code/app-worktrees/wtNNN        linked worktrees, one of six kinds by NNN % 6:
     0 merged   clean, pushed, merged PR (fake gh)      -> may be removable
     1 dirty    modified tracked file on a merged branch -> never removable
     2 unpushed commit after the merged tip              -> never removable
     3 stash    stash on the branch                      -> never removable
     4 locked   git worktree lock                        -> never removable
     5 untracked new file                                -> never removable
  Library/Caches, .npm/_cacache, .cache/yarn, odd names, symlink loops, hardlinks,
  a permission-denied folder, deep nesting. Everything is aged 60 days.
Prints a JSON manifest of the worktrees and their kinds on stdout.
"""
import json, os, subprocess, sys, time

home, nfiles, nwt = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
real = os.path.realpath(home)
tmp_roots = [os.path.realpath(os.environ.get("TMPDIR", "/tmp")), "/private/var/folders", "/private/tmp"]
if not any(real.startswith(r + "/") for r in tmp_roots) or real == os.path.realpath(os.path.expanduser("~" + os.environ.get("USER", ""))):
    sys.exit("refusing: HOME for a fixture must be inside a temp dir: " + real)

OLD = time.time() - 60 * 86400
datestr = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(OLD))
env = dict(os.environ, HOME=home, GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.path.join(home, ".gitconfig"),
           GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
           GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid",
           GIT_AUTHOR_DATE=datestr, GIT_COMMITTER_DATE=datestr)
os.makedirs(home, exist_ok=True)
with open(os.path.join(home, ".gitconfig"), "w") as f:
    f.write("[init]\n\tdefaultBranch = main\n[advice]\n\tdetachedHead = false\n[gc]\n\tauto = 0\n")

def git(cwd, *a):
    r = subprocess.run(["git", *a], cwd=cwd, env=env, capture_output=True, text=True)
    if r.returncode:
        sys.exit("git %s in %s: %s" % (" ".join(a), cwd, r.stderr))
    return r.stdout.strip()

def write(p, s="x"):
    os.makedirs(os.path.dirname(p), exist_ok=True)
    with open(p, "w") as f:
        f.write(s)

code = os.path.join(home, "code")
origin = os.path.join(home, "remotes", "app.git")
app = os.path.join(code, "app")
os.makedirs(os.path.dirname(origin), exist_ok=True)
git(home, "init", "-q", "--bare", origin)
git(code if os.path.isdir(code) else (os.makedirs(code) or code), "clone", "-q", origin, app)
write(os.path.join(app, ".gitignore"), "node_modules/\n.next/\n.turbo/\n")
write(os.path.join(app, "README.md"), "app\n")
git(app, "add", "-A"); git(app, "commit", "-qm", "init"); git(app, "push", "-q", "origin", "main")

kinds = ["merged", "dirty", "unpushed", "stash", "locked", "untracked"]
wts = []
wroot = os.path.join(code, "app-worktrees")
for i in range(nwt):
    kind = kinds[i % 6]
    name = "wt%03d" % i
    br = "merged-" + name
    p = os.path.join(wroot, name)
    git(app, "worktree", "add", "-q", "-b", br, p)
    write(os.path.join(p, "src", name + ".txt"), name)
    git(p, "add", "-A"); git(p, "commit", "-qm", name); git(p, "push", "-q", "origin", br)
    if kind == "dirty":
        write(os.path.join(p, "README.md"), "changed\n")
    elif kind == "unpushed":
        write(os.path.join(p, "later.txt"), "later"); git(p, "add", "-A"); git(p, "commit", "-qm", "later")
    elif kind == "stash":
        write(os.path.join(p, "README.md"), "stashed\n"); git(p, "stash", "-q")
    elif kind == "locked":
        git(app, "worktree", "lock", "--reason", "agent busy", p)
    elif kind == "untracked":
        write(os.path.join(p, "notes.txt"), "only here")
    wts.append({"path": os.path.realpath(p), "kind": kind, "branch": br})

# Bulk files: node_modules in the main app and in every merged worktree, .next in some.
targets = [os.path.join(app, "node_modules")] + [os.path.join(w["path"], "node_modules") for w in wts if w["kind"] == "merged"]
per = max(1, (nfiles - 2000) // len(targets))
count = 0
for t in targets:
    for j in range(per):
        d = os.path.join(t, "pkg%03d" % (j // 200), "lib")
        if j % 200 == 0:
            os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, "f%05d.js" % j), "w") as f:
            f.write("module.exports=%d\n" % j)
        count += 1
for w in wts[::3]:
    for j in range(50):
        write(os.path.join(w["path"], ".next", "cache", "c%03d" % j), "n" * 512)
        count += 1
write(os.path.join(app, ".next", "cache", "big"), "b" * 200000)

# Caches.
for j in range(300):
    write(os.path.join(home, "Library", "Caches", "com.example.app%02d" % (j % 10), "blob%03d" % j), "c" * 1024)
    count += 1
for j in range(200):
    write(os.path.join(home, ".npm", "_cacache", "content-v2", "%03d" % j), "n" * 2048)
    write(os.path.join(home, ".cache", "yarn", "v6", "%03d" % j), "y" * 2048)
    count += 2

# Odd names.
odd = os.path.join(app, "node_modules", "odd")
for n in ["caf\u00e9 \u540d\u524d.js", "it's \"quoted\".js", "spa  ces .js", "$(touch pwned).js", "-rf", "new\nline.js", "\u202eevil.js", "emoji \U0001F9F9.js"]:
    write(os.path.join(odd, n), "odd")
# Deep nesting (60 levels).
d = os.path.join(app, "node_modules", "deep")
for k in range(60):
    d = os.path.join(d, "d%02d" % k)
write(os.path.join(d, "bottom.js"), "deep")
# Symlink loops and links that leave the tree.
loop = os.path.join(app, "node_modules", "loop")
os.makedirs(loop, exist_ok=True)
os.symlink(".", os.path.join(loop, "self"))
os.symlink("../loop", os.path.join(loop, "parent"))
os.symlink("/", os.path.join(loop, "root"))
os.symlink(home, os.path.join(loop, "home"))
os.symlink("missing-target", os.path.join(loop, "dangling"))
os.symlink(os.path.join(home, "Library", "Caches"), os.path.join(home, ".cache", "yarn", "to-caches"))
# Hardlinks: one 1 MB file linked 50 times.
hl = os.path.join(app, "node_modules", "hard")
os.makedirs(hl, exist_ok=True)
write(os.path.join(hl, "h00"), "h" * (1 << 20))
for k in range(1, 50):
    os.link(os.path.join(hl, "h00"), os.path.join(hl, "h%02d" % k))
# Permission denied.
nope = os.path.join(app, "node_modules", "nope")
write(os.path.join(nope, "secret.js"), "s")
nope2 = os.path.join(home, "Library", "Caches", "com.example.locked")
write(os.path.join(nope2, "x"), "x")

# Age everything 60 days (git admin too), then lock the denied folders.
for root, dirs, files in os.walk(home, topdown=False, followlinks=False):
    for n in files + dirs:
        try:
            os.utime(os.path.join(root, n), (OLD, OLD), follow_symlinks=False)
        except OSError:
            pass
os.utime(home, (OLD, OLD))
os.chmod(nope, 0o000)
os.chmod(nope2, 0o000)
print(json.dumps({"files": count, "worktrees": wts, "app": os.path.realpath(app), "denied": [nope, nope2]}))

