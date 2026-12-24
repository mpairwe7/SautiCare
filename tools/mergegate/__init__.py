"""The merge gate: it merges a pull request into main only when every answer
it reads says yes, and refuses on anything it cannot read (ADR-0042;
evaluation audit V-02).

`python3 -m tools.mergegate --repo OWNER/NAME PR [--dry-run]` checks, in order:
  * the PR is open, not a draft, targets main, is mergeable, and its head is
    a full commit SHA;
  * main's ruleset still requires every expected check (strictly) and
    resolved review threads;
  * main's own CI passed on main's head;
  * every expected check passed on the PR's head commit, from the app the
    ruleset names; any other check or status that failed or is pending is
    printed as a WARNING and does not block (owner decision O-1);
  * CodeRabbit's latest review is of the head commit, and CodeRabbit has
    been quiet for QUIET. If CodeRabbit has not reviewed the head (its quota
    is spent), owner decision O-2 lets the gate go on only when the head is
    at least QUIET old and GitHub reports the PR CLEAN or UNSTABLE just before the merge
    (BLOCKED only until the gate's own writes clear it); it prints a WARNING
    and the merge commit records it;
  * every review thread is settled by its last word: CodeRabbit's, and a
    concession; or it is deferred explicitly (--defer) to an open issue,
    on CodeRabbit's own last word that no further change is needed in this
    PR, with no objection beside it, and the merge commit records it.
If CodeRabbit's latest decisive review still requests changes once every
thread is settled, it posts `@coderabbitai resolve` (never while a thread is
open), waits up to 15 minutes for CodeRabbit to stop requesting changes, and
reads everything again except the quiet window (CodeRabbit just answered).
Then it re-reads the head, resolves the settled threads, judges every thread
and CodeRabbit's review again (a thread now open is reopened, and refuses; so
does a deferred or accepted thread whose last word is not the one first read),
reads the quiet window again (unless it posted the resolve command), merges
with `--match-head-commit`, and waits for main's CI on the merge commit.
Any gh error, timeout, empty or unreadable answer refuses: exit 2, with the
reason on stderr, and nothing merged. Exit 0: merged and main's CI passed on
the merge commit (or, with --dry-run, every read passed and nothing was
written). Exit 3: merged, but main's CI on the merge commit failed or could
not be confirmed. If the merge command itself fails, GitHub's state of the
PR decides: open is exit 2, merged goes on to main's CI, and unreadable is
exit 3 (MAY HAVE MERGED). It never reviews or dismisses a review, and the resolve
command is the only comment it posts.
"""
import argparse
import json
import os
import re
import shlex
import subprocess
import sys
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any

SHA = re.compile(r"^[0-9a-f]{40}$")
REPO = re.compile(r"^[\w.-]+/[\w.-]+$")
CHECKS_FILE = Path(__file__).with_name("required_checks.txt")
REVIEWER = "coderabbitai"            # CodeRabbit's login in GraphQL, as a Bot
REVIEWER_REST = "coderabbitai[bot]"  # and in REST
ACTIONS_APP = 15368                  # GitHub Actions, the app main's ruleset names for every required check
RESOLVE_COMMAND = "@coderabbitai resolve"
# CodeRabbit answers a reply up to 22 minutes later (PR #13: 1324 s), often
# after first marking the finding addressed; its last word must be final.
QUIET = timedelta(minutes=30)
# CodeRabbit's own edit of its finding once it judges it fixed: the last
# visible line, in one of the four forms seen on PRs #2-#18 (228 of 228).
MARKED = re.compile(r"✅ (Addressed in commits? [0-9a-f]{7,40}( to [0-9a-f]{7,40})?|Addressed in the latest update"
                    r"|Confirmed as addressed by @[\w-]+)")
WITHDRAWN = "<!-- <review_comment_withdrawn> -->"  # counts only at the top level of a reply
# A reply concedes only when its whole visible text is one verdict on the whole
# finding. A clause inside longer prose is not: CodeRabbit concedes one part and
# raises another in the same reply (PRs #11, #14, #15), and its "Review thread
# resolved." footer accompanies those replies too.
CONCEDES = re.compile(r"(✅ Addressed in commits? [0-9a-f]{7,40}( to [0-9a-f]{7,40})?|LGTM"
                      r"|(The finding|This finding|This|It) (is|has been) (now )?(addressed|resolved))[.!]?")
OBJECTS = re.compile(r"(?i)\b(not|no longer|still|remains?|however|but|unverified|missing|unresolved"
                     r"|rate.limit\w*)\b|please|\?")
# What a reader does not see as the comment's own word: code fences (an
# unclosed one runs to the end), collapsed sections (innermost first; an
# unclosed one hides the rest), HTML comments, and quoted lines. As in CommonMark,
# a fence closes on a run of its own character at least as long as its opener, and
# a backtick opener's info string has no backtick (otherwise it is inline code).
FENCE = re.compile(r"^ {0,3}(?:(`{3,})[^`\n]*|(~{3,})[^\n]*)\n.*?(?:^ {0,3}(?(1)\1`*|\2~*)[ \t]*$|\Z)",
                   re.M | re.S)
DETAILS = re.compile(r"<details\b[^>]*>(?:(?!<details\b).)*?</details>", re.S)
COMMENT = re.compile(r"<!--.*?(?:-->|\Z)", re.S)
# Ruleset 27260742 does not require code-owner review, by the owner's decision
# O-1 (audit V-03). If that changes, flip this; the docs test then requires the
# qualifier gone.
CODE_OWNER_REVIEW_ENFORCED = False
# High-stakes paths. O-1/O-2 still bind, so a hit is a WARNING, not a refuse.
HIGH_STAKES_PREFIXES = (
    "triage-rules/",
    "config/gated/",
    "config/study.yaml",
    "governance/",
    "db/",
    "tools/amendgate/",
    "tools/mergegate/",
    "scripts/ci/",
    ".github/",
)
DEFER = re.compile(r"^(\d+)=(\d+)$")
# CodeRabbit's consent to a deferral, as it wrote it on PR #14: "I do not see
# another code or plan change needed in this PR".
CONSENTS = re.compile(r"(?i)\b(I do not see (another|any)|no (further|other|more)) ([\w-]+ ){0,3}"
                      r"change (is )?needed in this PR\b")
# A sentence beside that consent which objects to the merge: it opens with a contrast, or
# asks for a change before the merge or in this PR. Not a word list: the PR #14 consent
# also says "remains", "not", "Please add it to the issue" and "resolved before merging".
DEFER_OBJECTS = re.compile(r"(?i)^(however|but)\b|^(?=.*\b(please|must|should|needs? to|ha(s|ve) to)\b)"
                           r"(?=.*(\bbefore (the |this )?merg|\bthis (PR|pull request)\b))")
THREADS = """query($owner: String!, $name: String!, $n: Int!, $after: String) {
  repository(owner: $owner, name: $name) { pullRequest(number: $n) {
    reviewThreads(first: 100, after: $after) {
      pageInfo { hasNextPage endCursor }
      nodes { id isResolved comments(first: 100) {
        pageInfo { hasNextPage }
        nodes { author { login __typename } editor { login __typename } body url createdAt lastEditedAt }
      } } } } } }"""
RESOLVE = "mutation($id: ID!) { resolveReviewThread(input: {threadId: $id}) { thread { isResolved } } }"
UNRESOLVE = "mutation($id: ID!) { unresolveReviewThread(input: {threadId: $id}) { thread { isResolved } } }"


class Refused(Exception):
    """A reason not to merge."""


def _show(args) -> str:
    return " ".join(a if len(a) <= 60 else a[:57] + "..." for a in args)


# A network blip against api.github.com (2026-11-14). The same read is retried,
# bounded; a write never is, because a lost answer may mean it happened.
TRANSIENT = re.compile(r"error connecting to api\.github\.com|i/o timeout|TLS handshake timeout"
                       r"|connection reset by peer|unexpected EOF|HTTP 50[234]")


def _is_write(args: tuple[str, ...]) -> bool:
    return args[:2] in (("pr", "merge"), ("pr", "comment")) or any(a.startswith("query=mutation") for a in args)


def gh(*args: str) -> str:
    """Run gh; any failure to get a clean answer refuses."""
    cmd = shlex.split(os.environ.get("MERGEGATE_GH", "gh")) + list(args)
    timeout = float(os.environ.get("MERGEGATE_TIMEOUT", "120"))
    retries = 0 if _is_write(args) else int(os.environ.get("MERGEGATE_RETRIES", "4"))
    wait = float(os.environ.get("MERGEGATE_RETRY_WAIT", "10"))
    for attempt in range(retries + 1):
        try:
            p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
        except subprocess.TimeoutExpired:
            raise Refused(f"gh {_show(args)}: timed out after {timeout:g} s") from None
        except OSError as e:
            raise Refused(f"gh {_show(args)}: could not run: {e}") from None
        if p.returncode == 0:
            return p.stdout
        if attempt < retries and TRANSIENT.search(p.stderr):
            time.sleep(wait * (attempt + 1))
            continue
        raise Refused(f"gh {_show(args)}: exit {p.returncode}: {p.stderr.strip() or '(no stderr)'}")
    raise AssertionError("unreachable")


def gh_json(*args: str) -> Any:
    out = gh(*args)
    if not out.strip():
        raise Refused(f"gh {_show(args)}: empty answer")
    try:
        return json.loads(out)
    except json.JSONDecodeError as e:
        raise Refused(f"gh {_show(args)}: unreadable answer ({e})") from None


def get(obj: Any, key: str, kind: type, what: str) -> Any:
    """obj[key], which must be a `kind`; anything else refuses."""
    v = obj.get(key) if isinstance(obj, dict) else None
    if not isinstance(v, kind):
        raise Refused(f"{what}: `{key}` is missing or not a {kind.__name__}")
    return v


def pages(path: str) -> list:
    """Every page of a paginated REST endpoint (`--paginate --slurp`)."""
    p = gh_json("api", path, "--paginate", "--slurp")
    if not isinstance(p, list) or not p:
        raise Refused(f"gh api {path}: no pages")
    return p


def items(path: str) -> list[dict]:
    """The elements of a paginated REST array endpoint."""
    out = []
    for page in pages(path):
        if not isinstance(page, list) or not all(isinstance(x, dict) for x in page):
            raise Refused(f"gh api {path}: a page is not a list of objects")
        out += page
    return out


def counted(path: str, key: str) -> list[dict]:
    """The elements under `key` of a paginated REST object endpoint whose
    pages carry `total_count`; a short count refuses (a truncated answer)."""
    out, totals = [], set()
    for page in pages(path):
        out += get(page, key, list, f"gh api {path}")
        totals.add(get(page, "total_count", int, f"gh api {path}"))
    if len(totals) != 1 or len(out) != totals.pop() or not all(isinstance(x, dict) for x in out):
        raise Refused(f"gh api {path}: the answer is truncated or inconsistent")
    return out


def high_stakes_hits(paths: list[str]) -> list[str]:
    hits = []
    for p in paths:
        if any(p == pref.rstrip("/") or p.startswith(pref) for pref in HIGH_STAKES_PREFIXES):
            hits.append(p)
    return hits


def expected_checks() -> list[str]:
    lines = [ln.strip() for ln in CHECKS_FILE.read_text(encoding="utf-8").splitlines()]
    names = [ln for ln in lines if ln and not ln.startswith("#")]
    if not names:
        raise Refused(f"{CHECKS_FILE.name} names no check")
    return names


def check_pr(repo: str, pr: int) -> dict:
    v = gh_json("pr", "view", str(pr), "--repo", repo, "--json",
                "number,state,isDraft,baseRefName,headRefName,headRefOid,mergeable,mergeStateStatus,title,author,files")
    what = f"PR #{pr}"
    if get(v, "number", int, what) != pr:
        raise Refused(f"{what}: GitHub answered for another PR")
    if (state := get(v, "state", str, what)) != "OPEN":
        raise Refused(f"{what} is {state}, not open")
    if get(v, "isDraft", bool, what):
        raise Refused(f"{what} is a draft")
    if (base := get(v, "baseRefName", str, what)) != "main":
        raise Refused(f"{what} targets {base}, not main")
    mergeable = get(v, "mergeable", str, what)
    if mergeable == "UNKNOWN":
        raise Refused(f"{what}: GitHub has not computed mergeability yet (UNKNOWN); re-run")
    if mergeable != "MERGEABLE":
        raise Refused(f"{what} is not mergeable ({mergeable})")
    head = get(v, "headRefOid", str, what)
    if not SHA.match(head):
        raise Refused(f"{what}: the head commit is unreadable ({head!r})")
    files = v.get("files") if isinstance(v.get("files"), list) else []
    paths = [f.get("path", "") for f in files if isinstance(f, dict)]
    return {"head": head, "head_ref": get(v, "headRefName", str, what), "title": get(v, "title", str, what),
            "author": get(get(v, "author", dict, what), "login", str, what),
            "merge_state": v.get("mergeStateStatus"), "files": paths}  # merge_state judged only under O-2


def check_ruleset(repo: str, expected: list[str]) -> dict[str, Any]:
    """main's rules must require each expected check, strictly, and resolved
    threads. Returns each expected name's integration_id (the app that must
    report it; None if the ruleset names none)."""
    what = "main's rules"
    weak, required = [], {}
    threads = False
    for rule in items(f"repos/{repo}/rules/branches/main"):
        kind = get(rule, "type", str, what)
        params = rule.get("parameters") or {}
        if kind == "pull_request" and params.get("required_review_thread_resolution") is True:
            threads = True
        if kind == "required_status_checks" and params.get("strict_required_status_checks_policy") is True:
            for c in get(params, "required_status_checks", list, what):
                required[get(c, "context", str, what)] = c.get("integration_id")
    if not threads:
        weak.append("resolved review threads are not required")
    if missing := [n for n in expected if n not in required]:
        weak.append("not required as strict checks: " + ", ".join(missing))
    if weak:
        raise Refused("main protection is missing or weaker than expected: " + "; ".join(weak))
    return {n: required[n] for n in expected}


def ci_run(repo: str, sha: str) -> dict | None:
    """The CI push run on main for commit sha, or None if there is none yet."""
    runs = gh_json("run", "list", "--repo", repo, "--branch", "main", "--event", "push", "--workflow", "ci",
                   "--commit", sha, "--limit", "1", "--json", "databaseId,headSha,status,conclusion")
    if not isinstance(runs, list):
        raise Refused("gh run list: unreadable answer")
    if not runs:
        return None
    run = runs[0]
    if get(run, "headSha", str, "main's CI run") != sha:
        raise Refused(f"main's CI run is for {run['headSha'][:7]}, not {sha[:7]}")
    get(run, "status", str, "main's CI run")
    return run


def check_main_green(repo: str) -> None:
    sha = get(get(gh_json("api", f"repos/{repo}/branches/main"), "commit", dict, "main"), "sha", str, "main")
    if not SHA.match(sha):
        raise Refused(f"main's head commit is unreadable ({sha!r})")
    run = ci_run(repo, sha)
    if run is None:
        raise Refused(f"main's CI has no push run on main's head {sha[:7]}")
    if (run["status"], run.get("conclusion")) != ("completed", "success"):
        raise Refused(f"main's CI on {sha[:7]} is {run['status']}/{run.get('conclusion')}, not completed/success")


def check_checks(repo: str, head: str, required: dict[str, Any]) -> list[str]:
    """Every required check passed on head, from the app the ruleset names.
    Any other check run or commit status that failed or is pending does not
    block (owner decision O-1): it is returned as a warning."""
    problems, warnings, passed = [], [], set()
    for r in counted(f"repos/{repo}/commits/{head}/check-runs?per_page=100", "check_runs"):
        name = get(r, "name", str, "a check run")
        status, conclusion = get(r, "status", str, name), r.get("conclusion")
        app = get(get(r, "app", dict, name), "id", int, name)
        bad = problems if name in required else warnings
        if name in required and required[name] is not None and app != required[name]:
            problems.append(f"{name}: reported by app {app}, not the app main's ruleset names")
        elif status != "completed":
            bad.append(f"{name}: {status}")
        elif conclusion == "success":
            passed.add(name)
        elif name in required or conclusion not in ("neutral", "skipped"):
            bad.append(f"{name}: {conclusion}")
    for s in counted(f"repos/{repo}/commits/{head}/status?per_page=100", "statuses"):
        ctx, state = get(s, "context", str, "a commit status"), get(s, "state", str, "a commit status")
        if ctx in required:
            problems.append(f"{ctx}: a commit status, not a check run")
        elif state != "success":
            warnings.append(f"{ctx}: {state}")
    problems += [f"{n}: missing" for n in required if n not in passed]
    if problems:
        raise Refused(f"checks on {head[:7]}: " + "; ".join(problems))
    return warnings


def when(s: Any) -> datetime:
    try:
        t = datetime.fromisoformat(s.replace("Z", "+00:00"))
    except (AttributeError, TypeError, ValueError):
        raise Refused(f"unreadable time {s!r}") from None
    if t.tzinfo is None:
        raise Refused(f"time without a zone {s!r}")
    return t


def now() -> datetime:
    s = os.environ.get("MERGEGATE_NOW")
    return when(s) if s else datetime.now(timezone.utc)


def login(obj: dict, key: str = "user") -> str | None:
    return (obj.get(key) or {}).get("login")


def coderabbit_reviews(repo: str, pr: int) -> list[dict]:
    """CodeRabbit's submitted reviews, oldest first."""
    mine = [r for r in items(f"repos/{repo}/pulls/{pr}/reviews?per_page=100")
            if login(r) == REVIEWER_REST and r.get("submitted_at")]
    return sorted(mine, key=lambda r: when(r["submitted_at"]))


def requests_changes(mine: list[dict]) -> bool:
    """Whether CodeRabbit's latest decisive review requests changes."""
    decisive = [r["state"] for r in mine if r.get("state") in ("APPROVED", "CHANGES_REQUESTED")]
    return bool(decisive) and decisive[-1] == "CHANGES_REQUESTED"


def check_review(repo: str, pr: int, head: str, quiet: bool = True, head_ref: str = "") -> tuple[bool, str | None]:
    """Whether CodeRabbit's latest review is of head, and (if quiet) that it
    has been quiet for QUIET. A head it has not reviewed must be at least
    QUIET old by when GitHub received it (O-2), so the gate never races a review
    that has just started. Returns whether its latest decisive review
    requests changes, and why the head is unreviewed (None if reviewed)."""
    mine = coderabbit_reviews(repo, pr)
    # A thread reply or a command approval is a review with an empty body,
    # stamped with whatever the head was: it is not a review of the code.
    real = [r for r in mine if visible(get(r, "body", str, "a CodeRabbit review")).strip()]
    unreviewed = None
    if not summary_reviewed(repo, pr, head, mine):
        if not real:
            unreviewed = "never reviewed"
        elif (commit := get(real[-1], "commit_id", str, "a CodeRabbit review")) != head:
            unreviewed = f"latest review is of {commit[:7]}"
    if unreviewed:
        # When GitHub received the push: a check suite from the Actions app,
        # created by GitHub. The committer date is set by whoever
        # commits, so a backdated commit could skip the wait (security review).
        # Only suites for this PR's head branch, and the newest of them: an
        # older suite for the same SHA on another branch must not make a head
        # that just became this PR's look old (security review).
        pushed = when(gh("api", f"repos/{repo}/commits/{head}/check-suites?per_page=100", "--jq",
                         f"[.check_suites[] | select(.app.id == {ACTIONS_APP} and .head_branch == "
                         f"{json.dumps(head_ref)}) | .created_at] | max").strip())
        if (age := now() - pushed) < QUIET:
            raise Refused(f"CodeRabbit has not reviewed the head {head[:7]} ({unreviewed}), pushed "
                          f"{int(age.total_seconds())} s ago; wait until CodeRabbit has had "
                          f"{int(QUIET.total_seconds() // 60)} minutes to review")
    if quiet:
        check_quiet(repo, pr, mine)
    return requests_changes(mine), unreviewed


def check_quiet(repo: str, pr: int, mine: list[dict]) -> None:
    """CodeRabbit has reviewed, posted and edited nothing for QUIET."""
    times = [when(r["submitted_at"]) for r in mine]
    for path in (f"repos/{repo}/pulls/{pr}/comments?per_page=100", f"repos/{repo}/issues/{pr}/comments?per_page=100"):
        for cm in items(path):
            if login(cm) == REVIEWER_REST:
                times += [when(cm.get("created_at")), when(cm.get("updated_at"))]
    # Only an unreviewed head can have no CodeRabbit activity at all: then it has been quiet.
    if times and (ago := now() - max(times)) < QUIET:
        raise Refused(f"CodeRabbit was active {int(ago.total_seconds())} s ago; "
                      f"re-run after {int(QUIET.total_seconds() // 60)} quiet minutes")


def check_mergeable(info: dict, unreviewed: str, allowed: tuple[str, ...] = ("CLEAN", "UNSTABLE")) -> None:
    """Owner decision O-2: an unreviewed head merges only if GitHub reports
    the PR mergeable: CLEAN, or UNSTABLE (a check outside the pipeline
    failed; the required checks were verified above, and O-1 lets it warn). BLOCKED is allowed before the gate's writes, which clear
    what blocks it: a request for changes, or settled threads unresolved."""
    if (state := info["merge_state"]) not in allowed:
        raise Refused(f"CodeRabbit has not reviewed the head {info['head'][:7]} ({unreviewed}), and GitHub "
                      f"reports the PR {state or 'with no merge state'}, not CLEAN or UNSTABLE (owner decision O-2)")


def o2_warning(head: str, unreviewed: str) -> str:
    return (f"WARNING: CodeRabbit has not reviewed the head {head[:7]} ({unreviewed}); "
            "merging under owner decision O-2 because GitHub reports the PR mergeable")


WALKTHROUGH = "<!-- walkthrough_start -->"
REVIEWED_RANGE = re.compile(r"^Reviewing files that changed from the base of the PR and "
                            r"between ([0-9a-f]{40}) and ([0-9a-f]{40})\.[ \t]*$", re.M)


def summary_reviewed(repo: str, pr: int, head: str, reviews: list[dict]) -> bool:
    """CodeRabbit's walkthrough records the commits it reviewed. An incremental
    review that finds nothing leaves only that record and an empty-body review
    stamped at the head (PR #17). It counts as a review of the head only when:
    the latest CodeRabbit walkthrough comment's own sentence, outside code
    fences and not quoted, records a range ending at the full head SHA, and a
    CodeRabbit review is stamped at the head to corroborate it."""
    walks = [cm for cm in items(f"repos/{repo}/issues/{pr}/comments?per_page=100")
             if login(cm) == REVIEWER_REST and isinstance(cm.get("body"), str) and WALKTHROUGH in cm["body"]]
    if not walks:
        return False
    # The sentence is anchored to the start of its line, so a quoted copy ("> …") never matches.
    ranges = REVIEWED_RANGE.findall(FENCE.sub("", max(walks, key=lambda cm: when(cm.get("updated_at")))["body"]))
    return bool(ranges) and ranges[-1][1] == head and any(r.get("commit_id") == head for r in reviews)


def visible(body: str, keep_markers: bool = False) -> str:
    """The comment's own visible text: no code fences, collapsed sections or
    quoted lines, and no HTML comments unless keep_markers."""
    body = FENCE.sub("", body)
    while (stripped := DETAILS.sub("", body)) != body:
        body = stripped
    body = body.split("<details", 1)[0]
    if not keep_markers:
        body = COMMENT.sub("", body)
    return "\n".join(line for line in body.splitlines() if not line.lstrip().startswith(">"))


def is_reviewer(actor: Any) -> bool:
    """CodeRabbit itself: its login as a Bot, not a user account of that name."""
    return isinstance(actor, dict) and actor.get("login") == REVIEWER and actor.get("__typename") == "Bot"


def last_words(thread: dict) -> list[tuple[int, dict, bool]]:
    """The comments (index, comment, by CodeRabbit) whose time, the later of
    written and last edited, is the thread's latest. An edit by anyone else
    makes a CodeRabbit comment someone else's word."""
    what = "a review thread"
    nodes = get(get(thread, "comments", dict, what), "nodes", list, what)
    events = []
    for i, cm in enumerate(nodes):
        t = when(get(cm, "createdAt", str, what))
        if cm.get("lastEditedAt") is not None:
            t = max(t, when(cm["lastEditedAt"]))
        get(cm, "body", str, what)
        events.append((t, i, cm, is_reviewer(cm.get("author")) and (cm.get("editor") is None
                                                                      or is_reviewer(cm["editor"]))))
    latest = max((e[0] for e in events), default=None)
    return [(i, cm, mine) for t, i, cm, mine in events if t == latest]


def judge_thread(thread: dict) -> bool:
    """True when the thread is settled: every latest word is CodeRabbit's and
    concedes. On its finding (the first comment), its own edit must end the
    visible text with its mark. A reply must be one whole concession and
    nothing else, or carry its top-level withdrawal marker and not object.
    Deliberately conservative: any other wording is open, and a person reads
    it. Resolution is not a word: the resolve command resolves every thread,
    objections included."""
    words = last_words(thread)
    for i, cm, mine in words:
        if not mine:
            return False
        if i == 0:
            lines = [ln.strip() for ln in visible(cm["body"]).splitlines() if ln.strip()]
            if not (cm.get("lastEditedAt") and is_reviewer(cm.get("editor"))
                    and lines and MARKED.fullmatch(lines[-1])):
                return False
        else:
            said = " ".join(visible(cm["body"]).split())
            withdrawn = WITHDRAWN in visible(cm["body"], keep_markers=True) and not OBJECTS.search(said)
            if not (withdrawn or CONCEDES.fullmatch(said)):
                return False
    return bool(words)


FOOTER_LINE = re.compile(r"-{3,}|<sub>.*</sub>")


def resolved_by_reviewer(body: str) -> bool:
    """CodeRabbit ends a reply with "Review thread resolved." when it resolves
    the thread on its own judgment (PR #19). The resolve command resolves
    threads without a per-thread reply, so this line, as the last visible
    line of CodeRabbit's reply apart from its separator and footer, is that
    judgment; anything after it, or a copy in a quote, fence or collapsed
    section, is not. CodeRabbit also writes it under a new defect (PR #15),
    so it settles nothing by itself: an operator who has read the reply
    accepts the thread with --accept, which requires this line."""
    lines = [ln.strip() for ln in visible(body).splitlines() if ln.strip()]
    while lines and FOOTER_LINE.fullmatch(lines[-1]):
        lines.pop()
    return bool(lines) and lines[-1] == "Review thread resolved."


def review_threads(repo: str, pr: int) -> list[dict]:
    owner, name = repo.split("/")
    what = "the review-thread query"
    out, cursor, seen = [], None, set()
    while True:
        args = ["api", "graphql", "-f", f"query={THREADS}", "-f", f"owner={owner}", "-f", f"name={name}",
                "-F", f"n={pr}"] + (["-f", f"after={cursor}"] if cursor else [])
        v = gh_json(*args)
        if not isinstance(v, dict) or v.get("errors"):
            raise Refused(f"{what} failed: {v.get('errors') if isinstance(v, dict) else v!r}")
        rt = get(get(get(get(v, "data", dict, what), "repository", dict, what), "pullRequest", dict, what),
                 "reviewThreads", dict, what)
        for t in get(rt, "nodes", list, what):
            comments = get(t, "comments", dict, what)
            if get(get(comments, "pageInfo", dict, what), "hasNextPage", bool, what):
                raise Refused(f"review thread {get(t, 'id', str, what)} has more than 100 comments; "
                              "the gate does not judge part of a thread")
            get(t, "isResolved", bool, what)
            out.append(t)
        page = get(rt, "pageInfo", dict, what)
        if not get(page, "hasNextPage", bool, what):
            return out
        cursor = get(page, "endCursor", str, what)
        if cursor in seen:
            raise Refused(f"{what} repeated the page cursor {cursor!r}")
        seen.add(cursor)


def thread_url(t: dict) -> str:
    nodes = t["comments"]["nodes"]
    return nodes[0]["url"] if nodes and isinstance(nodes[0].get("url"), str) else t["id"]


def deferral(repo: str, t: dict, issue: int) -> str:
    """A thread deferred to an issue, on CodeRabbit's own last word (it says
    nothing more is needed in this PR). Returns the record of it."""
    url = thread_url(t)
    words = last_words(t)
    said = " ".join(visible(words[-1][1]["body"]).split()) if words else ""
    if len(words) != 1 or words[0][0] == 0 or not words[0][2] or re.search(r"(?i)rate.limit", said):
        raise Refused(f"--defer: the last word in {url} is not a CodeRabbit reply that evaluated it; "
                      "a deferral rests on what CodeRabbit itself said")
    if not CONSENTS.search(said):
        raise Refused(f"--defer: CodeRabbit's last word in {url} does not say that no further change is needed "
                      "in this PR; a deferral needs its consent")
    if objection := next((s for s in re.split(r"(?<=[.!?;])\s+", said) if DEFER_OBJECTS.search(s)), None):
        raise Refused(f'--defer: CodeRabbit\'s last word in {url} objects as well as consenting: "{objection}"; '
                      "a deferral needs its consent and no objection")
    v = gh_json("issue", "view", str(issue), "--repo", repo, "--json", "number,state")
    if get(v, "number", int, f"issue #{issue}") != issue or get(v, "state", str, f"issue #{issue}") != "OPEN":
        raise Refused(f"--defer: issue #{issue} for {url} is not an open issue")
    quote = said if len(said) <= 240 else said[:237] + "..."
    return f'{url} deferred to #{issue}; CodeRabbit: "{quote}"'


def set_resolved(tid: str, resolved: bool) -> None:
    name = "resolveReviewThread" if resolved else "unresolveReviewThread"
    v = gh_json("api", "graphql", "-f", f"query={RESOLVE if resolved else UNRESOLVE}", "-f", f"id={tid}")
    what = f"{name} {tid}"
    if get(get(get(get(v, "data", dict, what), name, dict, what), "thread", dict, what),
           "isResolved", bool, what) is not resolved:
        raise Refused(f"{what} did not take effect")


def acceptance(t: dict) -> str:
    """A thread an operator has read and accepts as settled (--accept): only
    on CodeRabbit's own last reply, which must end with its own resolution.
    Returns the record of it, for the merge commit."""
    url = thread_url(t)
    words = last_words(t)
    if len(words) != 1 or words[0][0] == 0 or not words[0][2] or not resolved_by_reviewer(words[0][1]["body"]):
        raise Refused(f"--accept: the last word in {url} is not a CodeRabbit reply ending with its own "
                      "\"Review thread resolved.\"; an operator accepts only what CodeRabbit itself resolved")
    cm = words[0][1]
    said = " ".join(visible(cm["body"]).split())
    quote = said if len(said) <= 240 else said[:237] + "..."
    # The reply and its version, so that a later read can tell whether it is still the one accepted.
    reply = f'{get(cm, "url", str, url)} ({cm.get("lastEditedAt") or cm["createdAt"]})'
    return f'{url} accepted by the operator on CodeRabbit\'s own resolution in {reply}; CodeRabbit: "{quote}"'


def check_threads(repo: str, pr: int, dry_run: bool, deferrals: dict[int, int]) -> tuple[list[str], list[str]]:
    """Judge every thread. Open threads that are resolved are reopened, so
    GitHub's own rule blocks a merge from the web page too, and refuse.
    Returns the settled threads still to resolve, and the deferral records."""
    to_resolve, records, open_, named = [], [], [], set()
    for t in review_threads(repo, pr):
        url = thread_url(t)
        m = re.search(r"#discussion_r(\d+)$", url)
        key = int(m.group(1)) if m else None
        if key in deferrals:
            named.add(key)
            if judge_thread(t):
                raise Refused(f"--defer/--accept {key}: {url} is already settled; drop it")
            records.append(deferral(repo, t, deferrals[key]) if deferrals[key] else acceptance(t))
        elif not judge_thread(t):
            open_.append(t)
            continue
        if not t["isResolved"]:
            to_resolve.append(t["id"])
    if unknown := sorted(set(deferrals) - named):
        raise Refused(f"--defer {unknown[0]}: no review thread of PR #{pr} starts at discussion_r{unknown[0]}")
    if open_:
        if not dry_run:
            for t in open_:
                if t["isResolved"]:
                    set_resolved(t["id"], False)
        raise Refused(f"{len(open_)} review thread(s) open, without CodeRabbit's concession as the last word: "
                      + " ".join(thread_url(t) for t in open_))
    return to_resolve, records


def post_resolve(repo: str, pr: int) -> None:
    """Post the resolve command, then wait, bounded, until CodeRabbit's latest
    decisive review no longer requests changes. Called only once every thread
    verdict is clean: the command resolves every thread, objections included."""
    gh("pr", "comment", str(pr), "--repo", repo, "--body", RESOLVE_COMMAND)
    say(f"posted `{RESOLVE_COMMAND}`; waiting for CodeRabbit's approval")
    wait = float(os.environ.get("MERGEGATE_APPROVAL_WAIT", "900"))
    deadline = time.monotonic() + wait
    while requests_changes(coderabbit_reviews(repo, pr)):
        if time.monotonic() >= deadline:
            raise Refused(f"CodeRabbit did not approve within {wait:g} s of `{RESOLVE_COMMAND}`; "
                          "read its latest comments on the PR, then re-run")
        time.sleep(float(os.environ.get("MERGEGATE_POLL", "30")))


def verify_main(repo: str, pr: int) -> str:
    """Wait for main's CI on the merge commit; its recorded conclusion must
    be success. Returns the merge commit."""
    what = f"PR #{pr} after the merge"
    v = gh_json("pr", "view", str(pr), "--repo", repo, "--json", "state,mergeCommit")
    if (state := get(v, "state", str, what)) != "MERGED":
        raise Refused(f"PR #{pr} is {state} after the merge")
    sha = get(get(v, "mergeCommit", dict, what), "oid", str, what)
    if not SHA.match(sha):
        raise Refused(f"the merge commit is unreadable ({sha!r})")
    wait = float(os.environ.get("MERGEGATE_WAIT", "3600"))
    deadline = time.monotonic() + wait
    while True:
        run = ci_run(repo, sha)
        if run is not None and run["status"] == "completed":
            if run.get("conclusion") != "success":
                raise Refused(f"main's CI on the merge commit {sha[:7]} concluded {run.get('conclusion')} "
                              f"(run {run.get('databaseId')})")
            return sha
        if time.monotonic() >= deadline:
            raise Refused(f"main's CI on the merge commit {sha[:7]} did not finish within {wait:g} s; "
                          "the next gate run checks main before it merges anything")
        time.sleep(float(os.environ.get("MERGEGATE_POLL", "30")))


def say(msg: str) -> None:
    print(f"mergegate: {msg}", flush=True)


def verify(repo: str, pr: int, expected: list[str], deferrals: dict[int, int], dry_run: bool,
           again: str | None = None) -> tuple[dict, list[str], list[str], bool, str | None]:
    """Every read, in order. `again` is the head judged before the resolve
    command: the head must not have moved, and the quiet window is skipped,
    because CodeRabbit has just answered the command. Returns the PR, the
    settled threads to resolve, the deferral records, whether CodeRabbit's
    latest decisive review requests changes, and why the head is unreviewed
    (None if CodeRabbit reviewed it)."""
    info = check_pr(repo, pr)
    head = info["head"]
    if again and head != again:
        raise Refused("the head moved during the run; re-run")
    say(f"PR #{pr} is open and mergeable at {head[:7]}")
    if hits := high_stakes_hits(info.get("files") or []):
        say("WARNING: high-stakes paths changed and owner decision O-1 does not require a human "
            f"review: {', '.join(hits[:12])}" + ("…" if len(hits) > 12 else ""))
    required = check_ruleset(repo, expected)
    say(f"main's ruleset requires the {len(required)} expected checks and resolved threads")
    check_main_green(repo)
    say("main's CI passed on main's head")
    for w in check_checks(repo, head, required):
        say(f"WARNING: {w} (not a required check; it does not block)")
    say(f"every required check passed on {head[:7]}")
    changes_requested, unreviewed = check_review(repo, pr, head, quiet=not again, head_ref=info["head_ref"])
    quiet = "" if again else f" and has been quiet for {int(QUIET.total_seconds() // 60)} minutes"
    if unreviewed:
        check_mergeable(info, unreviewed, ("CLEAN", "UNSTABLE", "BLOCKED"))
        say(f"CodeRabbit has not reviewed {head[:7]} ({unreviewed}){quiet}; the head is at least "
            f"{int(QUIET.total_seconds() // 60)} minutes old; GitHub reports the PR {info['merge_state']}")
    else:
        say(f"CodeRabbit reviewed {head[:7]}{quiet}")
    to_resolve, deferred = check_threads(repo, pr, dry_run, deferrals)
    say(f"every review thread is settled ({len(deferred)} deferred)")
    for d in deferred:
        say(f"deferred: {d}")
    return info, to_resolve, deferred, changes_requested, unreviewed


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(prog="python3 -m tools.mergegate",
                                 description="Merge a pull request into main only if every gate passes.")
    ap.add_argument("--repo", required=True, help="OWNER/NAME")
    ap.add_argument("pr", type=int)
    ap.add_argument("--dry-run", action="store_true", help="read everything, write nothing, merge nothing")
    ap.add_argument("--accept", action="append", default=[], metavar="COMMENT",
                    help="settle the thread that starts at discussion_r<COMMENT>, which an operator has read, "
                         "on CodeRabbit's own last reply ending with its own resolution; recorded in the merge commit")
    ap.add_argument("--defer", action="append", default=[], metavar="COMMENT=ISSUE",
                    help="settle the thread that starts at discussion_r<COMMENT> by deferring it to open issue "
                         "#<ISSUE>, on CodeRabbit's own last word; recorded in the merge commit")
    args = ap.parse_args(argv)
    repo, pr = args.repo, args.pr
    failed = None
    try:
        if not REPO.match(repo):
            raise Refused(f"--repo {repo!r} is not OWNER/NAME")
        deferrals = {}
        for a in args.accept:
            if not a.isdigit():
                raise Refused(f"--accept {a!r} is not a comment number")
            deferrals[int(a)] = 0  # 0: accepted by the operator, not deferred to an issue
        for d in args.defer:
            if not (m := DEFER.match(d)):
                raise Refused(f"--defer {d!r} is not COMMENT=ISSUE (two numbers)")
            if int(m.group(2)) == 0:
                raise Refused(f"--defer {d!r}: issue 0 does not exist")
            if int(m.group(1)) in deferrals:
                raise Refused(f"--defer {d!r}: that thread is already named by --accept or --defer")
            deferrals[int(m.group(1))] = int(m.group(2))
        expected = expected_checks()
        info, to_resolve, deferred, changes_requested, unreviewed = verify(repo, pr, expected, deferrals,
                                                                           args.dry_run)
        head = info["head"]
        if changes_requested and args.dry_run:
            say(f"CodeRabbit still requests changes: would post `{RESOLVE_COMMAND}`, "
                "wait for its approval and verify again")
        elif changes_requested:
            if check_pr(repo, pr)["head"] != head:
                raise Refused("the head moved during the run; re-run")
            post_resolve(repo, pr)
            say("CodeRabbit no longer requests changes; verifying again")
            info, to_resolve, _, still, unreviewed = verify(repo, pr, expected, deferrals, False, again=head)
            if still:
                raise Refused(f"CodeRabbit requests changes again after `{RESOLVE_COMMAND}`; "
                              "read its latest review, then re-run after the quiet window")
        if check_pr(repo, pr)["head"] != head:
            raise Refused("the head moved during the run; re-run")
        if args.dry_run:
            if unreviewed and info["merge_state"] == "BLOCKED":
                say(f"GitHub reports the PR {info['merge_state']}: under owner decision O-2 the gate would merge "
                    "only if GitHub then reports it CLEAN or UNSTABLE, once its writes have cleared the block")
            elif unreviewed:
                say(o2_warning(head, unreviewed))
            say(f"would merge #{pr} at {head[:7]}")
            return 0
        for tid in to_resolve:
            set_resolved(tid, True)
        # GitHub resolves a thread by its ID alone: judge what the writes resolved, as it is now.
        # A deferred or accepted thread must still end with the word first judged: the operator
        # named that thread on that reply, not on one CodeRabbit has written since.
        if check_threads(repo, pr, False, deferrals)[1] != deferred:
            raise Refused("a deferred or accepted thread has a new last word since the gate first read it; "
                          "read it, then re-run")
        mine = coderabbit_reviews(repo, pr)
        if requests_changes(mine):
            raise Refused("CodeRabbit requested changes during the run; re-run")
        if not changes_requested:  # else the gate posted the resolve command, which CodeRabbit has just answered
            check_quiet(repo, pr, mine)
        body = f"Merged by tools/mergegate (ADR-0042) at {head[:7]}."
        if unreviewed:
            check_mergeable(check_pr(repo, pr), unreviewed)
            say(o2_warning(head, unreviewed))
            body += "\n\n" + o2_warning(head, unreviewed)
        if deferred:
            body += "\n\nDeferred review threads:\n" + "\n".join(f"- {d}" for d in deferred)
        try:
            gh("pr", "merge", str(pr), "--repo", repo, "--merge", "--match-head-commit", head,
               "--subject", f"Merge PR #{pr}: {info['title']}", "--body", body)
            say(f"merged #{pr} at {head[:7]}")
        except Refused as e:
            failed = e
    except Refused as e:
        print(f"mergegate: REFUSED: {e}", file=sys.stderr)
        return 2
    if failed:
        # A failed or lost answer does not prove that nothing merged: GitHub's own state decides.
        try:
            state = get(gh_json("pr", "view", str(pr), "--repo", repo, "--json", "state,mergeCommit"),
                        "state", str, f"PR #{pr}")
        except Refused as e:
            print(f"mergegate: MAY HAVE MERGED: {failed}; then the PR's state was unreadable: {e}", file=sys.stderr)
            return 3
        if state != "MERGED":
            print(f"mergegate: REFUSED: {failed}", file=sys.stderr)
            return 2
        say(f"GitHub reports #{pr} merged, although the merge command failed: {failed}")
    try:
        say(f"main's CI passed on {verify_main(repo, pr)[:7]}")
        return 0
    except Refused as e:
        print(f"mergegate: MERGED, BUT: {e}", file=sys.stderr)
        return 3
