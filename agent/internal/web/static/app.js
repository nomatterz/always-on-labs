"use strict";

const $ = (selector) => document.querySelector(selector);
let chat = { messages: [] }; // also { about, waiting, draft, looked }; kept until the page is closed
const open = new Set(); // groups whose members are shown
let issues = []; // resources with a warning within the history, or shortly before
let events = []; // the last warnings as they came in, the newest first
let earlier = []; // issues that only the memory still knows, the newest of each cluster first
let connections = []; // of the service map
let usage = {}; // by model
let health = {}; // what the reflection loop concluded
let reflections = {}; // when the reflection loop ran
let history = 3600; // seconds
let knownSince = 0; // Unix time; which issues were open before is not known
let overviewHash = "#"; // where the back link goes

// el builds an element. Text from clusters and models is only ever added as
// text, never as HTML.
function el(tag, className, ...children) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  node.append(...children);
  return node;
}

// prose turns `code` spans into elements.
const prose = (text) => text.split("`").map((part, i) => (i % 2 ? el("code", "", part) : part));

const id = (r) => "#" + [r.Cluster, r.Namespace, r.Kind, r.Name].map(encodeURIComponent).join("/");
const lastSeen = (r) => r.Warnings.map((w) => w.LastSeen).reduce((a, b) => (Date.parse(a) > Date.parse(b) ? a : b));
const selected = () => issues.find((r) => id(r) === location.hash);
const flagged = (r) => r.Verdict?.Attention;
const page = () => ({ "#events": "events", "#issues": "issues", "#chat": "chat", "#schedules": "schedules", "#usage": "usage" })[location.hash] ?? (/^#map(\/|$)/.test(location.hash) ? "map" : "activity");
const seconds = () => Date.now() / 1000;
const minutes = (s) => (s < 3570 ? Math.round(s / 60) + " min" : Number((s / 3600).toFixed(1)) + " h");
const plural = (n, word) => `${n.toLocaleString()} ${word}${n === 1 ? "" : "s"}`;
const times = (n) => (n === 1 ? "once" : n + " times");

function age(iso) {
  const node = el("time");
  node.dateTime = iso;
  node.title = new Date(iso).toLocaleString();
  return node;
}

function updateAges() {
  for (const node of document.querySelectorAll("time")) {
    const s = Math.max(0, (Date.now() - Date.parse(node.dateTime)) / 1000);
    node.textContent = s < 60 ? "just now"
      : s < 3600 ? Math.floor(s / 60) + " min ago"
      : s < 86400 ? Math.floor(s / 3600) + " h ago"
      : Math.floor(s / 86400) + " d ago";
  }
}

function status(r) {
  if (!r.Verdict) return el("span", "", "Checking");
  if (!r.Verdict.Attention) return el("span", "", "No action needed");
  return el("span", "status " + (r.Verdict.Severity === "high" ? "bad" : "flagged"), { low: "Low", medium: "Medium", high: "High" }[r.Verdict.Severity] + " severity" + (r.Verdict.Because ? `, because ${r.Verdict.Because}` : ""));
}

function toolCalls(f) {
  return el("ul", "tools", ...(f.ToolCalls ?? []).map((call) => el("li", "", call)));
}

const limitNote = "Stopped at the call limit, so this can be incomplete.";

const urgent = (r) => flagged(r) && r.Verdict.Severity === "high"; // investigated at once
const investigated = (r) => r.Finding || r.Failure; // or at least tried
const pending = (r) => !investigated(r) && (urgent(r) || r.Requested);

// filters are the parts of the rows. Selecting one shows its problems. Hatched parts
// are not done yet.
const filters = {
  all: { name: "problems", color: "seen", test: () => true },
  attention: { name: "need attention", color: "flagged", test: flagged },
  unchecked: { name: "waiting for a check", color: "idle hatched", test: (r) => !r.Verdict },
  dismissed: { name: "no action needed", color: "idle", test: (r) => r.Verdict && !flagged(r) },
  found: { name: "root cause found", color: "found", test: (r) => r.Finding?.RootCause },
  unexplained: { name: "no cause found", color: "flagged", test: (r) => r.Finding && !r.Finding.RootCause },
  failed: { name: "failed, will retry", color: "bad", test: (r) => !r.Finding && r.Failure },
  queued: { name: "waiting or running", color: "idle hatched", test: pending },
  yours: { name: "left to you", color: "idle", test: (r) => flagged(r) && !investigated(r) && !pending(r) },
};
// The parts of a row. A problem is in the first one that fits any of its resources.
const rows = {
  decisions: ["attention", "unchecked", "dismissed"],
  investigations: ["found", "unexplained", "failed", "queued", "yours"],
};
const outcomes = [...rows.investigations, "unchecked", "dismissed"]; // what the table says about a problem

// recent returns the resources with a warning within the history.
const recent = () => issues.filter((r) => warningsSince(r, seconds() - history) > 0);
const warningsSince = (r, oldest) =>
  Object.entries(r.Activity).reduce((sum, [from, n]) => (from >= oldest ? sum + n : sum), 0);
// problems returns the resources with recent warnings, all copies of a pod as one, with
// the first of parts that fits.
const problems = (parts) => group(recent(), () => "").map((g) => {
  const state = parts.find((key) => g.members.some(filters[key].test));
  return { ...g, state, members: [...g.members].sort((a, b) => Boolean(filters[state]?.test(b)) - Boolean(filters[state]?.test(a))) };
});
const currentFilter = () => {
  const key = location.hash.replace("#show/", "");
  return Object.hasOwn(filters, key) ? key : "all";
};

function filterButton(key, className, ...children) {
  const button = el("button", `${className} ${filters[key].color}`, ...children);
  button.dataset.key = key;
  button.setAttribute("aria-pressed", String(key === currentFilter()));
  button.addEventListener("click", () => { location.hash = key === "all" ? "" : "show/" + key; });
  return button;
}

// activityRow shows what one component did. Its bar has a segment for each part, and
// has its own scale, because the rows count different things.
function activityRow(who, number, unit, segments, parts, ...notes) {
  const bar = el("div", "segments", ...segments.map(({ size, color, title }) => {
    const segment = el("span", color);
    segment.style.flexGrow = size;
    segment.title = title;
    return segment;
  }));
  bar.setAttribute("aria-hidden", "true"); // the parts say the same
  return el("section", "step",
    el("div", "", el("h2", "", who), el("strong", "number", number.toLocaleString()), " " + unit),
    el("div", "", segments.length ? bar : "", el("p", "muted", ...notes)),
    el("div", "parts", ...parts));
}

function activity(events) {
  const countOf = (row) => {
    const counts = Object.fromEntries(rows[row].map((key) => [key, 0]));
    for (const { state } of problems(rows[row])) if (state) counts[state]++;
    return counts;
  };
  const total = (counts) => Object.values(counts).reduce((a, b) => a + b, 0);
  const parts = (counts) => Object.entries(counts).filter(([, n]) => n).map(([key, n]) =>
    filterButton(key, "part", el("strong", "", n.toLocaleString()), " ", el("span", "", filters[key].name)));
  const segments = (counts) => Object.entries(counts).filter(([, n]) => n).map(([key, n]) =>
    ({ size: n, color: filters[key].color, title: `${n} ${filters[key].name}` }));

  const all = problems([]).map((g) => ({ name: g.members.length > 1 ? g.members[0].Group : g.members[0].Name, resources: g.members.length,
    size: g.members.reduce((sum, r) => sum + warningsSince(r, seconds() - history), 0) })).sort((a, b) => b.size - a.size);
  const noisy = all.length > 50 ? [{ size: 1, color: "seen", title: "" }] // more would be too thin to see
    : all.map(({ name, size }) => ({ size, color: "seen", title: `${name}: ${plural(size, "event")}` }));
  const decided = countOf("decisions"), looked = countOf("investigations");
  const flaggedNow = problems(["attention"]).filter((g) => g.state);
  const severe = flaggedNow.filter((g) => g.members.some(urgent)).length;

  const runs = [];
  if (reflections.Runs) runs.push("last run ", age(reflections.Last));
  else runs.push("no run in this time");
  if (health.failure) runs.push(" · the last try failed and will be repeated");
  else if (reflections.Runs && Date.parse(reflections.Next) > 0) runs.push(` · next in ${minutes(Math.max(60, Date.parse(reflections.Next) / 1000 - seconds()))}`);
  if (health.patterns?.length) runs.push(` · keeps ${plural(health.patterns.length, "pattern")}`);

  return [
    activityRow("Watcher", events, events === 1 ? "warning event" : "warning events", noisy,
      all.length ? [filterButton("all", "part", el("strong", "", all.length.toLocaleString()), " ", el("span", "", all.length === 1 ? "problem" : "problems"))] : [],
      all.length ? `on ${plural(recent().length, "resource")}${all.length > 1 ? " · one segment for each problem, the noisiest first" : ""}` : "nothing to do"),
    activityRow("Decision model", total(decided) - decided.unchecked, "checked", segments(decided), parts(decided),
      severe ? `${severe} of high severity, investigated at once` : ""),
    activityRow("Investigator", total(looked) - looked.yours, total(looked) - looked.yours === 1 ? "problem to investigate" : "problems to investigate", segments(looked), parts(looked),
      looked.yours ? "high severity at once, others when you ask for it" : ""),
    activityRow("Reflection loop", reflections.Runs, reflections.Runs === 1 ? "run" : "runs", [], [], ...runs),
  ];
}

// why explains in one paragraph how a resource got its outcome.
function why(r) {
  if (r.Finding) return r.Finding.Text.split("\n")[0] || limitNote;
  if (r.Resolved) return r.Resolution + ".";
  if (r.Failure) return r.Failure;
  if (!r.Verdict) return "Not checked yet.";
  const v = r.Verdict;
  if (v.Assumed) return "The decision model has not answered yet, so this counts as an ongoing problem until it does.";
  return `The decision model says: ${v.Ongoing ? "still happening" : "not happening any more"}, `
    + `${v.Broken ? "resource broken" : "resource works"}, ${v.Harm ? "serious harm" : "no serious harm"}, ${v.Critical ? "affects users or other services" : "affects nothing else"}.`;
}

// group puts copies of a pod with the same state together.
function group(list, stateOf) {
  const byKey = new Map();
  for (const r of list) {
    const state = stateOf(r);
    const key = JSON.stringify([r.Cluster, r.Namespace, r.Kind, r.Group, state]);
    if (!byKey.has(key)) byKey.set(key, { key, state, members: [] });
    byKey.get(key).members.push(r);
  }
  return [...byKey.values()];
}

// sorted puts groups in the order of states, the largest first within each.
const sorted = (groups, states) =>
  groups.sort((a, b) => states.indexOf(a.state) - states.indexOf(b.state) || b.members.length - a.members.length);

const bucket = 300; // seconds; the agent counts warnings per 5 minutes

// lastSign is when r last had a warning or was seen broken. For a resolved one, that is the
// end: after a restart, the agent can notice much later that it is over.
const lastSign = (r) => Math.max(Date.parse(lastSeen(r)), Date.parse(r.Broken) || 0) / 1000;

// openAt tells whether r was open at a time: it had a warning in the 15 minutes before, or
// was still broken, and was not over. Ongoing problems repeat their warnings about every 5 minutes.
const openAt = (r, at) => (r.Resolved ? at <= lastSign(r) : at < lastSign(r) + 900)
  && (Object.keys(r.Activity).some((from) => from <= at && Number(from) + bucket > at - 900) || at >= Date.parse(lastSeen(r)) / 1000);
// openIn tells whether r was open at any time in the bucket before a time, so that the
// chart also shows an issue that was soon over.
const openIn = (r, at) => {
  const end = lastSign(r);
  return openAt(r, r.Resolved && end > at - bucket && end < at ? end : at);
};
const isOver = (g) => g.state === "quiet" || g.state === "resolved";

const issueStates = {
  new: { name: "new", color: "bad" },
  open: { name: "open", color: "flagged" },
  quiet: { name: "went quiet", color: "idle" },
  resolved: { name: "resolved", color: "found" },
};

// issueGroups returns the flagged resources, one group per issue, with their
// state compared to a time.
function issueGroups(then) {
  const now = seconds();
  return group(issues.filter(flagged), () => "").map((g) => {
    const isOpen = g.members.some((r) => openAt(r, now));
    const wasOpen = g.members.some((r) => openAt(r, then));
    return { ...g, wasOpen, state: !isOpen ? (g.members.every((r) => r.Resolved) ? "resolved" : "quiet") : wasOpen ? "open" : "new" };
  });
}

function trend(groups, then) {
  const now = seconds();
  const affected = (at) => issues.filter((r) => flagged(r) && openAt(r, at)).length;
  const open = groups.filter((g) => !isOver(g)).length;
  const past = (from, to) => earlier.filter((e) => Date.parse(e.First) / 1000 <= to && Date.parse(e.Last) / 1000 >= from);
  const before = groups.filter((g) => g.wasOpen).length + past(then, then).length;
  const affectedThen = affected(then) + past(then, then).length;
  const ended = past(then, now);
  const change = open - before || affected(now) - affectedThen; // more copies of the same issue is worse too
  const word = change > 0 ? "Worse" : change < 0 ? "Better" : "No change";
  $("#headline").replaceChildren(el("strong", "", String(open)), `open issue${open === 1 ? "" : "s"} on ${plural(affected(now), "resource")}`);
  $("#change").className = change > 0 ? "bad" : change < 0 ? "found" : "idle";
  $("#change").replaceChildren(el("strong", "", word),
    ` compared to ${minutes(now - then)} ago: ${plural(before, "open issue")} on ${plural(affectedThen, "resource")} then. `
    + `${groups.filter((g) => g.state === "new").length} new, ${groups.filter((g) => g.state === "resolved").length + ended.filter((e) => e.End).length} resolved, ${groups.filter((g) => g.state === "quiet").length + ended.filter((e) => !e.End).length} went quiet.`);

  const step = bucket * Math.ceil(history / bucket / 60); // at most 60 columns
  const columns = [];
  for (let at = now - history + step; at <= now + 1; at += step) {
    let count = 0;
    if (at + step > now + 1) count = open; // the last column is now, like the number above
    else for (let t = at; t > at - step; t -= bucket) {
      count = Math.max(count, groups.filter((g) => g.members.some((r) => openIn(r, t))).length + past(t - bucket, t).length);
    }
    columns.push({ at, count, known: at >= knownSince });
  }
  const highest = Math.max(5, ...columns.map((c) => c.count));
  const tick = [1, 2, 5].flatMap((n) => [n, 10 * n, 100 * n, 1000 * n]).sort((a, b) => a - b).find((n) => highest / n <= 5) ?? highest;
  const top = tick * Math.ceil(highest / tick);
  $("#chart").setAttribute("aria-label", "Open issues over time: " + columns.map((c) => (c.known ? c.count : "unknown")).join(", "));
  const ticks = Array.from({ length: top / tick + 1 }, (_, i) => {
    const line = el("div", "tick", el("span", "", (i * tick).toLocaleString()));
    line.style.bottom = (100 * i * tick) / top + "%";
    return line;
  });
  $("#chart").replaceChildren(...ticks, ...columns.map(({ at, count, known }) => {
    const bar = el("span");
    bar.style.height = known ? (100 * count) / top + "%" : 0;
    if (top <= 30) bar.style.backgroundSize = "100% " + 100 / Math.max(1, count) + "%"; // one section per issue
    else bar.className = "solid";
    const column = el("div", known ? "column" : "column unknown", bar);
    column.title = new Date(at * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) + ": "
      + (known ? plural(count, "open issue") : "not known, the agent was not running");
    return column;
  }));
  $("#from").textContent = minutes(history) + " ago";
}

// showHealth shows what matters most now, and which patterns fit the open issues.
function showHealth(groups) {
  const again = patternsOf(groups.flatMap((g) => g.members));
  $("#health").hidden = !groups.length && !health.headline;
  const lines = [];
  const add = (name, ...content) => lines.push(el("dt", "muted", name), el("dd", "", ...content));
  if (health.resources?.length) {
    add("Where", ...health.resources.map((res) => {
      const members = issues.filter((r) => r.Cluster === res.Cluster && r.Namespace === res.Namespace && r.Kind === res.Kind && r.Group === res.Name);
      const worst = members.find((r) => openAt(r, seconds()));
      const name = el(members.length ? "a" : "span", "", `${res.Namespace || "cluster"}/${res.Kind}/${res.Name}`);
      if (members.length) name.href = id(worst ?? members[0]);
      return el("div", "", name, el("span", "muted", worst ? (worst.Verdict?.Severity ? `, ${worst.Verdict.Severity} severity` : "") : ", over now"));
    }));
  }
  if (health.first_step) add("Do first", ...prose(health.first_step));
  if (again.length) add("Seen before", ...again.map((p) => fold("again " + p.key, [titleOf(p), el("span", "muted", `, ${plural(p.issues.length, "issue")}`)], () => [el("p", "muted", ...prose(p.text))])));
  $("#health").replaceChildren(
    el("p", health.headline ? "lead" : "", ...prose(health.headline || (groups.length ? "The reflection loop has not reviewed this yet." : "No open issues."))),
    el("dl", "", ...lines));
  if (health.headline) {
    $("#health").append(el("p", "muted", "Written by the reflection loop ", age(health.written_at), health.outdated ? ". The warnings have changed since." : "."));
  }
  if (health.failure) $("#health").append(el("p", "note", `The last try failed and will be repeated. ${health.failure}`));
}

// titleOf names a pattern. Those from older versions have no title.
const titleOf = (p) => p.title || p.key.replaceAll("-", " ");

// byFrequency has the patterns with the most issues first.
const byFrequency = () => (health.patterns ?? []).toSorted((a, b) => b.issues.length - a.issues.length);

// patternsOf returns the patterns with an earlier or current issue of the same workload.
const patternsOf = (resources) => {
  const names = new Set(resources.map((r) => `${r.Cluster} ${r.Namespace}/${r.Kind}/${r.Workload} `));
  return byFrequency().filter((p) => p.issues.some((issue) => names.has(issue.slice(0, -16))));
};

// showPatterns lists what the reflection loop found in past issues, folded.
function showPatterns(words) {
  const found = byFrequency().filter((p) => {
    const text = [titleOf(p), p.text, ...p.issues].join(" ").toLowerCase();
    return words.every((word) => text.includes(word));
  });
  $("#patterns").hidden = page() !== "issues" || !found.length;
  $("#patterns").replaceChildren(fold("patterns", [el("h2", "", `${plural(found.length, "pattern")} in past issues`)], () => found.map((p) => {
    // An issue is its cluster, resource and start in UTC, see Entry.id in package memory.
    const seen = p.issues.map((issue) => ({ resource: issue.slice(0, -17), start: issue.slice(-16).replace(" ", "T") + ":00Z" }));
    const byResource = [...Map.groupBy(seen, (s) => s.resource)];
    const latest = seen.map((s) => s.start).reduce((a, b) => (a > b ? a : b));
    return fold("pattern " + p.key, [
      el("span", "", titleOf(p), el("div", "muted", byResource.map(([name]) => name.slice(name.indexOf(" ") + 1)).join(", "))),
      el("span", "", plural(seen.length, "issue")), el("span", "muted", age(latest)),
    ], () => [
      el("p", "prose", ...prose(p.text)),
      el("ul", "prose muted", ...byResource.map(([name, list]) => el("li", "", name + ": "
        + list.map((s) => new Date(s.start).toLocaleString([], { dateStyle: "medium", timeStyle: "short" })).join(" · ")))),
    ]);
  })));
}

const facts = new Map(); // what the memory says about an issue, once it was opened

// showEarlier lists the resources with issues in the memory, the latest first. The facts
// about an issue are only read when it is opened.
function showEarlier(words) {
  const byResource = Map.groupBy(earlier, (e) => e.Cluster + " " + e.Resource);
  const found = [...byResource].filter(([name]) => words.every((word) => name.toLowerCase().includes(word)));
  const most = 100; // lines, more are too many to read
  $("#earlier").hidden = page() !== "issues" || !found.length;
  $("#earlier").replaceChildren(el("h2", "", `${plural(found.length, "resource")} with earlier issues`), ...found.slice(0, most).map(([name, list]) =>
    fold(name, [el("span", "", list[0].Resource, el("div", "muted", "on " + list[0].Cluster)), el("span", "", plural(list.length, "issue")), el("span", "muted", age(list[0].Last))], () =>
      list.slice(0, most).map((e) => {
        const key = name + e.First;
        const line = [el("span", "", new Date(e.First).toLocaleString([], { dateStyle: "medium", timeStyle: "short" })), el("span", "", e.Reasons.join(", "), el("div", "muted", e.End || "no more warnings seen")), el("span", "muted", age(e.Last))];
        return fold(key, line, () => {
          const text = el("p", "prose", facts.get(key) ?? "Loading…");
          if (!facts.has(key)) readFacts(e).then((read) => { facts.set(key, read); text.textContent = read; }, (err) => { text.textContent = err.message; });
          return [text];
        });
      }))),
  ...(found.length > most ? [el("p", "muted", `${found.length - most} more. Search to find them.`)] : []));
}

async function readFacts(e) {
  if (e.NoFacts) {
    const issue = `${e.Cluster} ${e.Resource} ${e.First.slice(0, 16).replace("T", " ")}`;
    const found = (health.patterns ?? []).filter((p) => p.issues.includes(issue));
    return found.length ? "The facts became part of a pattern: " + found.map((p) => p.text).join("\n") : "The reflection loop dropped the facts, as they were not worth keeping.";
  }
  const res = await fetch("api/earlier?" + new URLSearchParams({ cluster: e.Cluster, resource: e.Resource, first: e.First }));
  if (!res.ok) throw new Error("The memory cannot be read now. Close and open this to try again.");
  return (await res.json()) || "The memory has no more facts about this issue.";
}

// fold is a line that shows its content while it is open.
function fold(key, line, content) {
  const summary = el("summary", "", ...line);
  summary.dataset.key = key;
  const node = el("details", "", summary);
  const update = () => node.replaceChildren(summary, ...(node.open ? content() : []));
  node.open = open.has(key);
  update();
  node.addEventListener("toggle", () => {
    if (node.open === open.has(key)) return; // it was built open
    if (node.open) open.add(key);
    else open.delete(key);
    update();
    updateAges();
  });
  return node;
}

// eventRow shows one event, and what the agent did about its resource r.
function eventRow(e, r) {
  const outcome = filters[outcomes.find((key) => r && filters[key].test(r))];
  const line = el("a", "row " + (outcome?.color ?? "idle"),
    el("strong", "", e.Count + "\u00d7"),
    el("div", "", e.Name, el("div", "muted", `${e.Kind} in ${e.Namespace || "cluster"} on ${e.Cluster}`)),
    el("div", "", el("div", "", e.Reason, " \u00b7 ", el("span", "status", outcome?.name ?? "over")), el("div", "why muted", e.Note)),
    el("div", "muted", age(e.LastSeen)));
  line.href = id(e);
  line.dataset.key = JSON.stringify([id(e), e.Reason, e.LastSeen]);
  return line;
}

function row({ key, state, members }, look) {
  const [first] = members;
  const single = members.length === 1;
  const severity = ["high", "medium", "low"].find((s) => members.some((r) => flagged(r) && r.Verdict.Severity === s));
  const events = members.reduce((sum, r) => sum + warningsSince(r, seconds() - history), 0);
  const newest = members.map(lastSeen).reduce((a, b) => (Date.parse(a) > Date.parse(b) ? a : b));
  const line = el(single ? "a" : "button", "row " + look[state].color,
    el("strong", "", String(members.length)),
    el("div", "", single ? first.Name : first.Group, el("div", "muted", `${first.Kind} in ${first.Namespace || "cluster"} on ${first.Cluster}`)),
    el("div", "", el("div", "", el("span", "status", look[state].name),
      el("span", "muted", (severity ? ` · ${severity} severity` : "") + ` · ${plural(events, "event")}` + (look !== issueStates && members.every((r) => r.Resolved) ? " · resolved" : ""))), el("div", "why", ...prose(why(first)))),
    el("div", "muted", age(newest)));
  line.dataset.key = key;
  if (single) {
    line.href = id(first);
    return [line];
  }
  line.setAttribute("aria-expanded", String(open.has(key)));
  line.addEventListener("click", () => {
    if (!open.delete(key)) open.add(key);
    showOverview();
  });
  return open.has(key) ? [line, el("ul", "members", ...members.map((r) => {
    const link = el("a", "", r.Name);
    link.href = id(r);
    return el("li", "", link, el("span", "muted", ` ${times(r.Count)}, `, age(lastSeen(r))));
  }))] : [line];
}

function showUsage() {
  const line = (label, used, limit) => {
    const bar = el("meter");
    Object.assign(bar, { max: limit || 1, value: limit ? used : 0, high: 0.8 * limit || 1 });
    bar.setAttribute("aria-label", label);
    return el("div", "usage-line", el("span", "muted", label), bar,
      el("span", limit && used >= limit ? "status bad" : "", `${used.toLocaleString()} ${limit ? "of " + limit.toLocaleString() : "(no limit)"}`));
  };
  const models = Object.entries(usage).sort(([a], [b]) => a.localeCompare(b));
  $("#models").replaceChildren(...(models.length ? models : [["No model was called yet today."]]).map(([name, m]) => el("section", "",
    el("h2", "", name),
    ...(m ? [
      line("Requests today", m.requests, m.limit.requests_per_day),
      line("Requests in the last minute", m.requests_in_minute, m.limit.requests_per_minute),
      line("Tokens in the last minute", m.tokens_in_minute, m.limit.tokens_per_minute),
      el("p", "muted", `Tokens today: ${m.input_tokens.toLocaleString()} in, ${m.output_tokens.toLocaleString()} out`),
    ] : []))));
}

function showOverview() {
  const focused = document.activeElement.dataset.key;
  const at = page();
  for (const name of ["activity", "events", "issues", "map", "schedules", "chat", "usage"]) $("#to-" + name).setAttribute("aria-current", at === name ? "page" : "false");
  $("#overview").hidden = ["chat", "schedules", "usage", "map"].includes(at);
  $("#map").hidden = at !== "map";
  $("#chat").hidden = at !== "chat";
  $("#schedules").hidden = at !== "schedules";
  $("#usage").hidden = at !== "usage";
  $("#activity").hidden = at !== "activity";
  $("#trend").hidden = at !== "issues";
  if (at === "chat") return;
  call?.stop(); // never listen while the page does not show it
  if (at === "schedules") return;
  if (at === "usage") return showUsage();
  if (at === "map") return showMap();

  const words = $("#search").value.toLowerCase().split(/\s+/);
  const matches = (r) => {
    const text = [r.Name, r.Namespace, r.Kind, r.Cluster, why(r), ...r.Warnings.map((w) => w.Reason)].join(" ").toLowerCase();
    return words.every((word) => text.includes(word));
  };
  let title, lines;
  if (at === "issues") {
    const then = Math.max(seconds() - history, knownSince);
    const groups = issueGroups(then);
    trend(groups, then);
    showHealth(groups.filter((g) => !isOver(g)));
    const found = groups.filter((g) => g.members.some(matches));
    title = plural(found.length, "issue");
    lines = sorted(found, Object.keys(issueStates)).flatMap((g) => row(g, issueStates));
  } else if (at === "events") {
    const byId = new Map(issues.map((r) => [id(r), r]));
    const found = events.filter((e) => words.every((word) => [e.Name, e.Namespace, e.Kind, e.Cluster, e.Reason, e.Note].join(" ").toLowerCase().includes(word)));
    $("#headline").replaceChildren(`Warning events of the last ${minutes(history)}, as the agent got them`);
    title = `${plural(found.reduce((sum, e) => sum + e.Count, 0), "event")}, repeats on one line`;
    lines = found.map((e) => eventRow(e, byId.get(id(e))));
  } else {
    const events = issues.reduce((sum, r) => sum + warningsSince(r, seconds() - history), 0);
    $("#headline").replaceChildren(`What the agent did in the last ${minutes(history)}`);
    $("#activity").replaceChildren(...activity(events));
    const filter = currentFilter();
    const inRow = Object.values(rows).find((parts) => parts.includes(filter)) ?? [];
    const shown = new Set(problems(inRow).filter((g) => filter === "all" || g.state === filter).map((g) => g.key));
    const list = problems(outcomes).filter((g) => shown.has(g.key) && g.members.some(matches));
    title = list.length === 1 && filter === "all" ? "1 problem" : `${list.length.toLocaleString()} ${filters[filter].name}`;
    lines = sorted(list, ["unexplained", "failed", "found", "queued", "yours", "unchecked", "dismissed"]).flatMap((g) => row(g, filters));
  }
  showPatterns(words);
  showEarlier(words);
  $("#table-title").textContent = title;
  $("#table").replaceChildren(...(lines.length ? lines : [el("p", "muted", "Nothing to show.")]));
  updateAges();
  if (focused) [...document.querySelectorAll("#overview [data-key]")].find((n) => n.dataset.key === focused)?.focus({ preventScroll: true });
}

const percent = (share) => (share > 0 && share < 0.01 ? "under 1" : Math.round(100 * share)) + "%";
const rate = (calls) => (calls >= 10 ? Math.round(calls) : calls >= 0.1 ? calls.toFixed(1) : "under 0.1") + "/s";
const traffic = (calls, failed) => (calls ? rate(calls) + (failed ? `, ${percent(failed)} fail` : "") : "no calls now");
const failing = (share) => share >= 0.05;

function showMap() {
  const focused = document.activeElement.closest("#map a")?.hash;
  const canvas = $("#canvas"), svg = $("#canvas svg");
  canvas.style.minHeight = "";
  const { nodes, links, height } = layout(connections, Math.max(280, canvas.clientWidth), canvas.clientHeight);
  canvas.style.minHeight = height + "px";
  const chosen = nodes.find((n) => n.key === location.hash);
  $("#map-title").textContent = nodes.length ? `${plural(nodes.length, "service")}, ${plural(links.length, "connection")}` : "No service map yet";
  $("#legend").hidden = !nodes.length;
  for (const n of nodes) {
    n.calls = n.in.reduce((sum, l) => sum + l.calls, 0);
    n.failed = n.calls ? n.in.reduce((sum, l) => sum + l.calls * l.failed, 0) / n.calls : 0;
    n.radius = Math.min(10, 5 + 2.5 * Math.log10(1 + n.calls));
  }
  svg.replaceChildren(...links.toSorted((a, b) => a.failed - b.failed).map((l) => { // failing ones on top
    l.line = document.createElementNS(svg.namespaceURI, "g");
    l.line.setAttribute("class", !l.calls ? "silent" : failing(l.failed) ? "bad" : "");
    connection(l).forEach((d, i) => {
      const path = document.createElementNS(svg.namespaceURI, "path");
      path.setAttribute("d", d);
      path.setAttribute("class", i ? "arrow" : "");
      l.line.append(path);
    });
    return l.line;
  }));

  const highlight = (n) => {
    const near = new Set([n]);
    for (const l of links) {
      const on = n && (l.from === n || l.to === n);
      l.line.classList.toggle("on", Boolean(on));
      l.line.classList.toggle("dim", Boolean(n && !on));
      if (on) near.add(l.from).add(l.to);
    }
    for (const m of nodes) m.link.classList.toggle("dim", Boolean(n && !near.has(m)));
  };
  const many = new Set(nodes.map((n) => n.service.Cluster)).size > 1;
  for (const n of nodes) {
    n.issues = issues.filter((r) => flagged(r) && r.On && serviceId(r.On) === n.key && openAt(r, seconds()));
    const bad = failing(n.failed) || n.issues.some((r) => r.Verdict.Severity === "high");
    n.state = n.issues.length ? plural(n.issues.length, "open issue") : n.in.length ? traffic(n.calls, n.failed) : "calls others";
    n.link = el("a", bad ? "bad" : n.issues.length ? "flagged" : "", el("i"), el("span", "", n.service.Name));
    n.link.title = `${many ? n.service.Cluster + " / " : ""}${n.service.Namespace} / ${n.service.Name}: ${n.state}`;
    n.link.setAttribute("aria-label", n.link.title);
    n.link.href = n === chosen ? "#map" : n.key;
    if (n === chosen) n.link.setAttribute("aria-current", "true");
    n.link.style.left = n.x + "px";
    n.link.style.top = n.y + "px";
    n.link.style.setProperty("--radius", n.radius + "px");
    n.link.addEventListener("mouseenter", () => highlight(n));
    n.link.addEventListener("mouseleave", () => highlight(chosen));
  }
  $("#canvas nav").replaceChildren(...nodes.map((n) => n.link));
  highlight(chosen);
  if (focused) nodes.find((n) => n.link.hash === focused || n.key === focused)?.link.focus({ preventScroll: true });

  const list = (title, found, other) => el("div", "", el("h2", "", title), found.length ? el("ul", "", ...found.map((l) => {
    const link = el("a", "", l[other].service.Name);
    link.href = l[other].key;
    return el("li", "", link, el("span", failing(l.failed) ? "status bad" : "muted", " " + traffic(l.calls, l.failed)));
  })) : el("p", "muted", "Nothing seen in the last 24 hours."));
  $("#service").replaceChildren(...(chosen ? [
    el("h1", "", chosen.service.Name),
    el("p", "", el("span", "muted", "Namespace "), chosen.service.Namespace),
    el("p", "", el("span", "muted", "Cluster "), chosen.service.Cluster),
    ...(chosen.in.length || chosen.issues.length ? [el("p", "", el("span", "muted", "Now "), el("span", chosen.link.className ? "status " + chosen.link.className : "", chosen.state))] : []),
    el("div", "sides", list("Called by", chosen.in, "from"), list("Calls", chosen.out, "to"),
      el("div", "", el("h2", "", "Open issues"), chosen.issues.length ? el("ul", "", ...chosen.issues.map((r) => {
        const link = el("a", "", r.Name);
        link.href = id(r);
        return el("li", "", link, " ", status(r));
      })) : el("p", "muted", "None."))),
  ] : [el("p", "muted", nodes.length ? "Click a dot to see its calls and issues. Measured from real traffic of the last 24 hours, so rarely used connections can be missing."
    : "The agent has not read any connections. It needs --metrics-url.")]));
}

function showIssue() {
  const r = selected();
  $("#detail").hidden = !r;
  $("#overview").hidden = Boolean(r);
  $("#usage").hidden = $("#schedules").hidden = $("#chat").hidden = $("#map").hidden = true;
  if (!r) {
    overviewHash = location.hash || "#";
    return showOverview();
  }
  call?.stop(); // never listen while the page does not show it
  $("#back").href = overviewHash;

  const f = r.Finding;
  const finding = el("section", "", el("h2", "", "Finding"));
  if (f) {
    finding.append(el("p", "prose", ...prose(f.Text || "No answer yet.")));
    if (f.Why) finding.append(el("p", "note", `Investigated because ${f.Why}.`));
    if (f.LimitReached) finding.append(el("p", "note", limitNote));
    if (f.Source !== r.Name) finding.append(el("p", "note", `Found on ${f.Source}, another copy or run with the same warnings.`));
  } else {
    finding.append(el("p", "muted", !r.Verdict ? "Waiting for the first check."
      : pending(r) ? "Investigating."
      : flagged(r) ? "Not investigated, because the severity is not high."
      : "Not investigated, because it does not need attention. " + why(r)));
  }
  if (r.Failure) finding.append(el("p", "note", `The last try failed and will be repeated. ${r.Failure}`));
  const start = el("button", "look", "Investigate");
  start.addEventListener("click", async () => {
    start.disabled = true;
    const { Cluster, Namespace, Kind, Name } = r;
    const res = await fetch("api/investigate", { method: "POST", body: JSON.stringify({ Cluster, Namespace, Kind, Name }) }).catch(() => ({}));
    if (!res.ok) return start.replaceWith(el("p", "note", "Could not start it. Reload the page and try again."));
    r.Requested = true; // until the next poll says so
    if (location.hash === id(r)) showIssue();
  });
  const look = el("button", "look", "Ask about this");
  look.disabled = Boolean(chat.waiting);
  look.addEventListener("click", () => {
    chat.about = r;
    location.hash = "#chat";
  });
  const parts = [
    el("h1", "", r.Name),
    el("p", "muted", status(r), ` · ${r.Kind} in ${r.Namespace || "cluster"} on ${r.Cluster}`),
    ...(r.Resolved ? [el("p", "note", `Resolved ${new Date(r.Resolved).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}: ${r.Resolution}.`)] : []),
    el("p", "actions", ...(r.Verdict && !investigated(r) && !pending(r) ? [start, " "] : []), look),
    finding,
    el("section", "", el("h2", "", "Warnings"), el("ul", "warnings", ...r.Warnings.map((w) =>
      el("li", "", el("strong", "", w.Reason), el("span", "muted", ` · ${times(w.Count)}, `, age(w.LastSeen)), el("div", "", w.Note))))),
  ];
  if (f?.ToolCalls?.length) parts.push(el("section", "", el("h2", "", "What the agent looked at"), toolCalls(f)));
  $("#issue").replaceChildren(...parts);
}

// markdown builds elements for the parts of Markdown that the model is asked to use.
function markdown(text) {
  const inline = (line) => line.split(/(`[^`]+`|\*\*[^*]+\*\*)/).map((part) =>
    /^`[^`]+`$/.test(part) ? el("code", "", part.slice(1, -1)) : /^\*\*[^*]+\*\*$/.test(part) ? el("strong", "", part.slice(2, -2)) : part);
  const nodes = [];
  let code = null, list = null;
  for (const line of text.split("\n")) {
    if (line.trim().startsWith("```")) {
      if (!code) nodes.push(code = el("pre"));
      else code = null;
      list = null;
      continue;
    }
    if (code) {
      code.append(line + "\n");
      continue;
    }
    const item = line.match(/^\s*([-*]|\d+\.)\s+(.*)/);
    if (item) {
      const tag = /\d/.test(item[1]) ? "ol" : "ul";
      if (list?.localName !== tag) nodes.push(list = el(tag));
      list.append(el("li", "", ...inline(item[2])));
    } else if (line.trim()) {
      const heading = line.match(/^#+\s+(.*)/);
      nodes.push(heading ? el("h2", "", ...inline(heading[1])) : el("p", "", ...inline(line)));
      list = null;
    }
  }
  return nodes;
}

function showChat() {
  const nodes = chat.messages.map((m) => {
    const node = el("div", "message " + m.kind, ...(m.kind === "answer" ? markdown(m.text) : [m.text]));
    if (m.finding?.LimitReached) node.append(el("p", "note", limitNote));
    if (m.finding?.ToolCalls) node.append(el("details", "", el("summary", "muted", "What the agent looked at"), toolCalls(m.finding)));
    return node;
  });
  const { turn } = chat;
  if (turn?.question) nodes.push(el("div", "message question", turn.question));
  if (turn?.answer) nodes.push(el("div", "message answer", ...markdown(turn.answer)));
  else if (turn?.tools.length) nodes.push(el("div", "message muted", "Looking at " + turn.tools.at(-1)));
  if (chat.draft) nodes.push(el("div", "message answer", ...markdown(chat.draft)));
  else if (chat.waiting) nodes.push(el("div", "message muted", chat.looked ? "Looking at " + chat.looked : "Thinking."));
  $("#messages").replaceChildren(...nodes);
  $("#about").hidden = !chat.about;
  $("#about strong").textContent = chat.about?.Name ?? "";
  $("form > button").disabled = $("#talk").disabled = Boolean(chat.waiting);
  $("#talk").textContent = call ? call.state + ". Stop" : "Talk";
  $("#talk").className = call ? "on" : "";
}

// showSchedules lists what the agent will do and did at a time that somebody asked for. all is
// null without Temporal.
function showSchedules(all) {
  $("#schedules form").hidden = !all;
  const at = (iso) => {
    const time = new Date(iso);
    const today = time.toDateString() === new Date().toDateString();
    return time.toLocaleString([], { hour: "2-digit", minute: "2-digit", ...(today ? {} : { month: "short", day: "numeric" }) });
  };
  if (!all?.length) return $("#scheduled").replaceChildren(el("p", "muted", all ? "Nothing is scheduled." : "Schedules need Temporal: deploy the agent with make durable."));
  $("#scheduled").replaceChildren(...all.map((s) => {
    const goesOn = s.State === "waiting" || s.State === "running";
    const facts = [{ waiting: "Next at " + at(s.Due), running: s.Problem ? "Late, will be tried again" : "Assessing now", over: "Over", failed: "Failed", cancelled: "Cancelled" }[s.State]];
    if (s.Every && goesOn) facts.push(s.Until ? "until " + at(s.Until) : "until you cancel it");
    if (s.Finding && s.Checked !== s.Finding.At) facts.push(`nothing changed since ${at(s.Finding.At)}, checked at ${at(s.Checked)}`);
    if (goesOn) facts.push(`at most about ${s.MaxCalls} model calls${s.Every ? " a day" : ""}`);
    const node = el("section", "", el("h2", "", s.Every ? "Status every " + minutes(s.Every / 1e9) : "Status at " + at(s.Due)), el("p", "muted", facts.join(" · ")));
    if (s.Problem) node.append(el("p", "note", (s.State === "waiting" ? "The last time failed: " : "") + s.Problem));
    if (s.Finding) node.append(el("details", "", el("summary", "", "Result of " + at(s.Finding.At)), el("div", "message answer", ...markdown(s.Finding.Text || "I found no answer."))));
    if (goesOn) {
      const cancel = el("button", "look", "Cancel");
      cancel.addEventListener("click", async () => {
        cancel.disabled = true;
        const problem = await send("api/schedules/cancel", { ID: s.ID });
        if (problem) cancel.replaceWith(el("p", "note", problem));
      });
      node.append(cancel);
    }
    return node;
  }));
}

// send returns what went wrong, or "".
async function send(path, body) {
  const res = await fetch(path, { method: "POST", body: JSON.stringify(body) }).catch(() => undefined);
  return !res ? "The connection was lost." : res.ok ? "" : res.text();
}

// postResults makes new results a part of the chat, so that one can ask about them. It returns
// whether it could.
const posted = new Set();
function postResults(all) {
  const news = all.filter((s) => s.Finding && !posted.has(s.ID + s.Finding.At)).sort((a, b) => Date.parse(a.Finding.At) - Date.parse(b.Finding.At));
  if (news.length && (chat.waiting || call)) return false; // not in the middle of an answer
  for (const { ID, Finding } of news) {
    posted.add(ID + Finding.At);
    chat.messages.push({ kind: "question", text: "Status at " + new Date(Finding.At).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) },
      { kind: "answer", text: Finding.Text || "I found no answer.", finding: Finding });
  }
  if (news.length) showChat();
  return true;
}

let shownSchedules;
async function pollSchedules() {
  if (page() === "chat" || page() === "schedules") {
    const text = await fetch("api/schedules").then((res) => (res.ok ? res.text() : undefined)).catch(() => undefined);
    if (text && text !== shownSchedules) { // else leave the page alone, so text stays selectable
      const all = JSON.parse(text);
      showSchedules(all);
      if (postResults(all ?? [])) shownSchedules = text;
    }
  }
  setTimeout(pollSchedules, 3000);
}

$("#schedules form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.target;
  $("#schedules form .note").textContent = await send("api/schedules", { Minutes: form.minutes.valueAsNumber, Repeat: form.repeat.checked, Hours: form.repeat.checked && form.hours.valueAsNumber || 0 });
});

// about returns what the agent has to know about the chat: the issue and the last five
// answers, as older ones cost tokens and help little.
function about({ about: r, messages }) {
  return {
    Resource: r && { Cluster: r.Cluster, Namespace: r.Namespace, Kind: r.Kind, Name: r.Name },
    Chat: messages.slice(messages.length % 2 ? -11 : -10).map((m) => m.text), // starts with a question
  };
}

let call = null; // the spoken conversation, if there is one

function talk() {
  if (call) return call.stop();
  const spoken = chat; // it goes on in this chat, also if a new one replaces it on the page
  let last; // answer of this conversation
  const newTurn = () => { spoken.turn = { question: "", answer: "", tools: [] }; };
  const finishTurn = () => {
    const { question, answer, tools } = spoken.turn;
    if (!question && last) { // it goes on after a tool call
      if (answer) last.text += "\n" + answer;
      if (tools.length) last.finding.ToolCalls = [...last.finding.ToolCalls ?? [], ...tools];
    } else if (question || answer) {
      last = { kind: "answer", text: answer || "(no answer)", finding: { ToolCalls: tools.length ? tools : null } };
      spoken.messages.push({ kind: "question", text: question || "(not understood)" }, last);
    }
    newTurn();
  };
  spoken.messages = spoken.messages.filter((m) => m.kind !== "error");
  newTurn();
  const self = call = { state: "" };
  self.stop = startCall(about(spoken), {
    state(state) {
      if (state === self.state) return;
      self.state = state;
      showChat();
    },
    part(part) {
      spoken.turn.question += part.Question ?? "";
      spoken.turn.answer += part.Answer ?? "";
      if (part.ToolCall) spoken.turn.tools.push(part.ToolCall);
      if (part.Done && spoken.turn.answer) finishTurn(); // without an answer, the model is still busy with tools
      showChat();
      $("form").scrollIntoView({ block: "nearest" });
    },
    end(error) {
      finishTurn();
      spoken.turn = undefined;
      if (error) spoken.messages.push({ kind: "error", text: error });
      call = null;
      showChat();
    },
  }).stop;
}

async function ask(text) {
  if (!text || chat.waiting) return;
  call?.stop();
  const asked = chat; // a new chat can replace it while this one waits
  const update = () => {
    if (chat !== asked) return;
    showChat();
    if (page() === "chat") $("form").scrollIntoView({ block: "nearest" });
  };
  asked.messages = asked.messages.filter((m) => m.kind !== "error");
  asked.messages.push({ kind: "question", text });
  asked.waiting = true;
  update();
  try {
    const res = await fetch("api/chat", { method: "POST", body: JSON.stringify(about(asked)) });
    if (!res.ok) throw new Error(await res.text());
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    let rest = "", finding;
    for (let { value, done } = await reader.read(); !done; { value, done } = await reader.read()) {
      const lines = (rest + value).split("\n");
      rest = lines.pop();
      for (const part of lines.map((line) => JSON.parse(line))) {
        if (part.Error) throw new Error(part.Error);
        if (part.Answer) finding = part.Answer;
        asked.draft = part.Text;
        asked.looked = part.ToolCall;
      }
      if (!finding) update();
    }
    if (!finding) throw new Error("The connection was lost.");
    asked.messages.push({ kind: "answer", text: finding.Text || "I found no answer.", finding });
  } catch (err) {
    asked.messages.pop(); // the question goes back into the form
    asked.messages.push({ kind: "error", text: err.message });
    if (chat === asked && !$("form").question.value) $("form").question.value = text;
  }
  asked.waiting = asked.draft = asked.looked = undefined;
  update();
}

function show() {
  showIssue();
  showChat();
  updateAges();
}

function load(data) {
  history = data.HistorySeconds;
  health = data.Health;
  reflections = data.Reflections;
  usage = data.Usage;
  connections = data.Connections ?? [];
  earlier = data.Earlier ?? [];
  events = data.Events ?? [];
  knownSince = Date.parse(data.KnownSince) / 1000 + 900 + bucket;
  const oldest = seconds() - history - 900 - bucket;
  issues = data.Issues.filter((r) => warningsSince(r, oldest) > 0 || r.Broken && Date.parse(r.Broken) / 1000 > oldest);
  const clusters = new Set(issues.map((r) => r.Cluster)).size;
  $("#clusters").textContent = clusters > 1 ? clusters + " clusters" : issues[0]?.Cluster ?? "";
  showIssue();
}

let previous;
async function poll() {
  try {
    const res = await fetch("api/issues");
    if (!res.ok) throw new Error(res.statusText);
    const body = await res.text();
    $("#connection").textContent = "live";
    $("#connection").className = "found";
    const state = body + Math.floor(seconds() / 60);
    if (state !== previous) { // leave the page alone while nothing changes, so text stays selectable
      previous = state;
      load(JSON.parse(body));
      $("#talk").hidden = !JSON.parse(body).Voice;
    }
    updateAges();
  } catch {
    $("#connection").textContent = "connection lost, retrying";
    $("#connection").className = "bad";
  }
  setTimeout(poll, 5000);
}

$("form").addEventListener("submit", (event) => {
  event.preventDefault();
  const text = $("form").question.value.trim();
  if (chat.waiting) return;
  $("form").reset();
  ask(text);
});
$("#about button").addEventListener("click", () => { chat.about = undefined; showChat(); });
$("#talk").addEventListener("click", talk);
$("#clear").addEventListener("click", () => { call?.stop(); chat = { messages: [] }; showChat(); });
addEventListener("hashchange", ({ oldURL }) => {
  const stay = page() === "map" && new URL(oldURL).hash.startsWith("#map");
  show();
  if (!stay) scrollTo(0, 0);
});
addEventListener("resize", () => { if (page() === "map") showMap(); });
$("#search").addEventListener("input", showOverview);
poll();
pollSchedules();
