"use strict";

const $ = (selector) => document.querySelector(selector);
let chat = { messages: [] }; // also { about, waiting, draft, looked }; kept until the page is closed
const open = new Set(); // groups whose members are shown
let issues = []; // resources with a warning within the history, or shortly before
let connections = []; // of the service map
let usage = {}; // by model
let health = {}; // the summary of all open issues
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
const page = () => ({ "#issues": "issues", "#chat": "chat", "#usage": "usage" })[location.hash] ?? (/^#map(\/|$)/.test(location.hash) ? "map" : "funnel");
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

// filters are the parts of the funnel. Selecting one shows its resources.
const filters = {
  all: { name: "resources with warnings", color: "seen", test: () => true },
  attention: { name: "need attention", color: "flagged", test: flagged },
  investigated: { name: "investigated", color: "checked", test: (r) => flagged(r) && r.Finding },
  found: { name: "root cause found", color: "found", test: (r) => flagged(r) && r.Finding?.RootCause },
  dismissed: { name: "no action needed", color: "idle", test: (r) => r.Verdict && !flagged(r) },
  unchecked: { name: "waiting for a check", color: "idle", test: (r) => !r.Verdict },
  failed: { name: "failed, will retry", color: "bad", test: (r) => flagged(r) && !r.Finding && r.Failure },
  queued: { name: "not investigated yet", color: "idle", test: (r) => flagged(r) && !r.Finding && !r.Failure },
  unexplained: { name: "no cause found", color: "flagged", test: (r) => flagged(r) && r.Finding && !r.Finding.RootCause },
};
const outcomes = ["found", "unexplained", "failed", "queued", "unchecked", "dismissed"]; // each resource has exactly one
const steps = [
  { key: "all", by: "watcher", drops: ["dismissed", "unchecked"] },
  { key: "attention", by: "both models", drops: ["failed", "queued"] },
  { key: "investigated", by: "reasoning model", drops: ["unexplained"] },
  { key: "found", by: "reasoning model", drops: [] },
];

// recent returns the resources with a warning within the history.
const recent = () => issues.filter((r) => warningsSince(r, seconds() - history) > 0);
const warningsSince = (r, oldest) =>
  Object.entries(r.Activity).reduce((sum, [from, n]) => (from >= oldest ? sum + n : sum), 0);
const count = (key) => recent().filter(filters[key].test).length;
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

function funnel() {
  const share = (key) => (100 * count(key)) / Math.max(1, count("all"));
  return steps.flatMap(({ key, by, drops }, i) => {
    const meter = el("span", "meter " + filters[key].color);
    meter.style.width = share(key) + "%";
    if (count("all") <= 100) meter.style.backgroundSize = 100 / count(key) + "% 100%"; // one section per resource
    else meter.classList.add("solid");
    meter.hidden = count(key) === 0;
    const parts = [el("div", "step",
      filterButton(key, "label", el("strong", "", count(key).toLocaleString()), el("span", "", filters[key].name), el("div", "muted", by)),
      el("div", "track", meter),
      el("div", "drops", ...drops.filter(count).map((drop) =>
        filterButton(drop, "drop", el("strong", "", "-" + count(drop).toLocaleString()), " ", el("span", "", filters[drop].name)))))];
    if (i < steps.length - 1) {
      const slope = el("div", "slope");
      const from = share(key) / 2, to = share(steps[i + 1].key) / 2;
      slope.style.clipPath = `polygon(${50 - from}% 0, ${50 + from}% 0, ${50 + to}% 100%, ${50 - to}% 100%)`;
      parts.push(el("div", "joint", slope));
    }
    return parts;
  });
}

// why explains in one paragraph how a resource got its outcome.
function why(r) {
  if (r.Finding) return r.Finding.Text.split("\n")[0] || limitNote;
  if (r.Failure) return r.Failure;
  if (!r.Verdict) return "Not checked yet.";
  if (r.Reflection) return "The reflection loop says: " + r.Reflection;
  const v = r.Verdict;
  if (v.Assumed) return "The decision model has not answered yet, so this counts as an ongoing problem until it does.";
  return `The decision model says: ${v.Ongoing ? "still happening" : "not happening any more"}, `
    + `${v.Broken ? "resource broken" : "resource works"}, ${v.Harm ? "serious harm" : "no serious harm"}, ${v.Critical ? "affects users or other services" : "affects nothing else"}.`;
}

const outcomeOf = (r) => outcomes.find((key) => filters[key].test(r));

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

// openAt tells whether r had a warning in the 15 minutes before a time. Ongoing
// problems repeat theirs about every 5 minutes.
const openAt = (r, at) => Object.keys(r.Activity).some((from) => from <= at && Number(from) + bucket > at - 900);

const issueStates = {
  new: { name: "new", color: "bad" },
  open: { name: "open", color: "flagged" },
  quiet: { name: "went quiet", color: "found" },
};

// issueGroups returns the flagged resources, one group per issue, with their
// state compared to a time.
function issueGroups(then) {
  const now = seconds();
  return group(issues.filter(flagged), () => "").map((g) => {
    const isOpen = g.members.some((r) => openAt(r, now));
    const wasOpen = g.members.some((r) => openAt(r, then));
    return { ...g, wasOpen, state: !isOpen ? "quiet" : wasOpen ? "open" : "new" };
  });
}

function trend(groups, then) {
  const now = seconds();
  const affected = (at) => issues.filter((r) => flagged(r) && openAt(r, at)).length;
  const open = groups.filter((g) => g.state !== "quiet").length;
  const before = groups.filter((g) => g.wasOpen).length;
  const change = open - before || affected(now) - affected(then); // more copies of the same issue is worse too
  const word = change > 0 ? "Worse" : change < 0 ? "Better" : "No change";
  $("#events").replaceChildren(el("strong", "", String(open)), `open issue${open === 1 ? "" : "s"} on ${plural(affected(now), "resource")}`);
  $("#change").className = change > 0 ? "bad" : change < 0 ? "found" : "idle";
  $("#change").replaceChildren(el("strong", "", word),
    ` compared to ${minutes(now - then)} ago: ${plural(before, "open issue")} on ${plural(affected(then), "resource")} then. `
    + `${groups.filter((g) => g.state === "new").length} new, ${groups.filter((g) => g.state === "quiet").length} went quiet.`);

  const step = bucket * Math.ceil(history / bucket / 60); // at most 60 columns
  const columns = [];
  for (let at = now - history + step; at <= now + 1; at += step) {
    let count = 0;
    for (let t = at; t > at - step; t -= bucket) {
      count = Math.max(count, groups.filter((g) => g.members.some((r) => openAt(r, t))).length);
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

function showHealth(anyOpen) {
  $("#health").hidden = !anyOpen && !health.summary && !health.notes?.length;
  $("#health").replaceChildren(el("p", "prose", ...prose(health.summary || (anyOpen ? "The reflection loop has not written a summary yet." : "No open issues."))));
  if (health.summary) {
    $("#health").append(el("p", "muted", "Written by the reflection loop ", age(health.written_at), health.outdated ? ". The warnings have changed since." : "."));
  }
  if (health.notes?.length) {
    $("#health").append(el("h2", "", "What the agent remembers"), el("ul", "", ...health.notes.map((n) => el("li", "prose", ...prose(n.text)))));
  }
  if (health.failure) $("#health").append(el("p", "note", `The last try failed and will be repeated. ${health.failure}`));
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
      el("span", "muted", (severity ? ` · ${severity} severity` : "") + ` · ${plural(events, "event")}`)), el("div", "why", ...prose(why(first)))),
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
  for (const name of ["funnel", "issues", "map", "chat", "usage"]) $("#to-" + name).setAttribute("aria-current", at === name ? "page" : "false");
  $("#overview").hidden = at === "chat" || at === "usage" || at === "map";
  $("#map").hidden = at !== "map";
  $("#chat").hidden = at !== "chat";
  $("#usage").hidden = at !== "usage";
  $("#funnel").hidden = at === "issues";
  $("#trend").hidden = at !== "issues";
  if (at === "chat") return;
  call?.stop(); // never listen while the page does not show it
  if (at === "usage") return showUsage();
  if (at === "map") return showMap();

  const words = $("#search").value.toLowerCase().split(/\s+/);
  const matches = (r) => {
    const text = [r.Name, r.Namespace, r.Kind, r.Cluster, why(r), ...r.Warnings.map((w) => w.Reason)].join(" ").toLowerCase();
    return words.every((word) => text.includes(word));
  };
  let title, rows;
  if (at === "issues") {
    const then = Math.max(seconds() - history, knownSince);
    const groups = issueGroups(then);
    trend(groups, then);
    showHealth(groups.some((g) => g.state !== "quiet"));
    const found = groups.filter((g) => g.members.some(matches));
    title = plural(found.length, "issue");
    rows = sorted(found, Object.keys(issueStates)).flatMap((g) => row(g, issueStates));
  } else {
    const events = issues.reduce((sum, r) => sum + warningsSince(r, seconds() - history), 0);
    $("#events").replaceChildren(el("strong", "", events.toLocaleString()), `warning event${events === 1 ? "" : "s"} in the last ${minutes(history)}`);
    $("#funnel").replaceChildren(...funnel());
    const list = recent().filter(filters[currentFilter()].test).filter(matches);
    title = `${list.length.toLocaleString()} ${filters[currentFilter()].name}`;
    rows = sorted(group(list, outcomeOf), ["unexplained", "failed", "found", "queued", "unchecked", "dismissed"]).flatMap((g) => row(g, filters));
  }
  $("#table-title").textContent = title;
  $("#table").replaceChildren(...(rows.length ? rows : [el("p", "muted", "Nothing to show.")]));
  updateAges();
  if (focused) [...document.querySelectorAll("#overview [data-key]")].find((n) => n.dataset.key === focused)?.focus({ preventScroll: true });
}

const percent = (share) => (share > 0 && share < 0.01 ? "under 1" : Math.round(100 * share)) + "%";
const rate = (calls) => (calls >= 10 ? Math.round(calls) : calls >= 0.1 ? calls.toFixed(1) : "under 0.1") + "/s";
const traffic = (calls, failed) => (calls ? rate(calls) + (failed ? `, ${percent(failed)} fail` : "") : "no calls now");
const failing = (share) => share >= 0.05;

function showMap() {
  const focused = document.activeElement.closest("#map a")?.hash;
  const { nodes, links, columns, height } = layout(connections);
  const chosen = nodes.find((n) => n.key === location.hash);
  $("#map-title").textContent = nodes.length ? `${plural(nodes.length, "service")}, ${plural(links.length, "connection")}` : "No service map yet";
  $("#legend").hidden = !nodes.length;
  const step = columns > 1 ? Math.max(box.width + 50, ($("#canvas").clientWidth - box.width) / (columns - 1)) : 0;
  const svg = $("#canvas svg");
  $("#canvas nav").style.height = height + "px";
  $("#canvas nav").style.width = (columns - 1) * step + box.width + "px";
  svg.style.width = $("#canvas nav").style.width;
  svg.style.height = height + "px";
  svg.replaceChildren(...links.toSorted((a, b) => a.failed - b.failed).map((l) => { // failing ones on top
    l.line = document.createElementNS(svg.namespaceURI, "path");
    l.line.setAttribute("d", curve(l, step));
    l.line.setAttribute("class", !l.calls ? "silent" : failing(l.failed) ? "bad" : "");
    l.line.style.strokeWidth = Math.min(5, 1.5 + Math.log10(1 + l.calls));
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
    n.calls = n.in.reduce((sum, l) => sum + l.calls, 0);
    n.failed = n.calls ? n.in.reduce((sum, l) => sum + l.calls * l.failed, 0) / n.calls : 0;
    const bad = failing(n.failed) || n.issues.some((r) => r.Verdict.Severity === "high");
    n.link = el("a", bad ? "bad" : n.issues.length ? "flagged" : "",
      el("strong", "", n.service.Name),
      el("span", "", n.issues.length ? `${n.issues.length} open` : n.in.length ? traffic(n.calls, n.failed) : "calls others"));
    n.link.title = `${many ? n.service.Cluster + " / " : ""}${n.service.Namespace} / ${n.service.Name}`;
    n.link.href = n === chosen ? "#map" : n.key;
    if (n === chosen) n.link.setAttribute("aria-current", "true");
    n.link.style.left = n.column * step + "px";
    n.link.style.top = n.y + "px";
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
    el("h1", "", chosen.service.Name, el("span", "muted", ` in ${chosen.service.Namespace} on ${chosen.service.Cluster}`)),
    el("div", "sides", list("Called by", chosen.in, "from"), list("Calls", chosen.out, "to"),
      el("div", "", el("h2", "", "Open issues"), chosen.issues.length ? el("ul", "", ...chosen.issues.map((r) => {
        const link = el("a", "", r.Name);
        link.href = id(r);
        return el("li", "", link, " ", status(r));
      })) : el("p", "muted", "None."))),
  ] : [el("p", "muted", nodes.length ? "Select a service to see its calls and issues. Measured from real traffic of the last 24 hours, so rarely used connections can be missing."
    : "The agent has not read any connections. It needs --metrics-url.")]));
}

function showIssue() {
  const r = selected();
  $("#detail").hidden = !r;
  $("#overview").hidden = Boolean(r);
  $("#usage").hidden = $("#chat").hidden = $("#map").hidden = true;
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
    if (f.LimitReached) finding.append(el("p", "note", limitNote));
    if (f.Source !== r.Name) finding.append(el("p", "note", `Found on ${f.Source}, another copy or run with the same warnings.`));
  } else {
    finding.append(el("p", "muted", !r.Verdict ? "Waiting for the first check."
      : r.Verdict.Attention ? (r.Verdict.Severity === "high" ? "Investigating. " : "Waits for the reflection loop, because the severity is not high. ") + (r.Reflection ? "The reflection loop says: " + r.Reflection : "")
      : "Not investigated, because it does not need attention. " + why(r)));
  }
  if (flagged(r) && f && r.Reflection) finding.append(el("p", "note", "The reflection loop says: " + r.Reflection));
  if (r.Failure) finding.append(el("p", "note", `The last try failed and will be repeated. ${r.Failure}`));
  const look = el("button", "look", "Look into this");
  look.disabled = Boolean(chat.waiting);
  look.addEventListener("click", () => {
    chat.about = r;
    location.hash = "#chat";
    ask(`Look into ${r.Name}: what is wrong, what does it affect, and what should I do?`);
  });
  const parts = [
    el("h1", "", r.Name),
    el("p", "muted", status(r), ` · ${r.Kind} in ${r.Namespace || "cluster"} on ${r.Cluster}`),
    look,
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
  usage = data.Usage;
  connections = data.Connections ?? [];
  knownSince = Date.parse(data.KnownSince) / 1000 + 900 + bucket;
  const oldest = seconds() - history - 900 - bucket;
  issues = data.Issues.filter((r) => warningsSince(r, oldest) > 0);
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
