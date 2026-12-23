// Renders /api/targets. Uses textContent only, so service names and errors cannot inject HTML.
const SHOWN = 60; // newest checks drawn per service (phones show half, see style.css)
const services = document.getElementById("services");
const banner = document.getElementById("banner");
const version = document.getElementById("version");

function el(tag, className, ...children) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  node.append(...children);
  return node;
}

function setBanner(kind, text) {
  banner.className = `banner ${kind}`;
  // Only touch the text when it changes, so screen readers are not interrupted every 10 seconds.
  if (banner.textContent !== text) banner.textContent = text;
}

const time = (iso) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });

function historyBars(checks) {
  const recent = checks.slice(-SHOWN);
  const bars = el("div", "bars");
  bars.setAttribute("aria-hidden", "true"); // the sentence below says the same in words
  for (let i = recent.length; i < SHOWN; i++) bars.append(el("i", "none"));
  for (const c of recent) {
    const bar = el("i", c.up ? "up" : "down");
    bar.title = `${time(c.at)}: ${c.up ? `up, ${c.latencyMs.toFixed(0)} ms` : "down"}`;
    bars.append(bar);
  }
  return bars;
}

function describe(t) {
  if (!t.checked) return "Waiting for the first check";
  const failed = t.history.filter((c) => !c.up).length;
  const n = t.history.length;
  if (n === 1) return failed ? "The first check failed" : "The first check passed";
  return failed ? `${failed} of the last ${n} checks failed` : `All of the last ${n} checks passed`;
}

function service(t) {
  const state = !t.checked ? "wait" : t.up ? "up" : "down";
  const link = el("a", "", t.url);
  link.href = t.url;
  link.rel = "noopener";
  const item = el("li", "service",
    el("div", "head", el("div", "", el("h2", "", t.name), link), el("span", `pill ${state}`, { wait: "Waiting", up: "Up", down: "Down" }[state])),
    historyBars(t.history),
    el("p", "facts",
      el("span", "", describe(t)),
      ...(t.checked ? [el("span", "", `${(t.uptime * 100).toFixed(1)}% uptime`), el("span", "", `${t.lastLatencyMs.toFixed(0)} ms`), el("span", "", `Checked ${time(t.lastCheck)}`)] : [])));
  if (t.lastError) item.append(el("p", "error", t.lastError));
  return item;
}

async function refresh() {
  try {
    const res = await fetch("/api/targets", { cache: "no-store" });
    if (!res.ok) throw new Error(`status ${res.status}`);
    const data = await res.json();
    const down = data.targets.filter((t) => t.checked && !t.up).length;
    const waiting = data.targets.filter((t) => !t.checked).length;
    if (down) setBanner("down", `${down} of ${data.total} services ${down === 1 ? "is" : "are"} down`);
    else if (waiting) setBanner("wait", "Running the first checks…");
    else setBanner("up", "All services are up");
    version.textContent = `Version ${data.version}.`;
    // Problems first, then by name.
    services.replaceChildren(...data.targets.sort((a, b) => Number(a.up) - Number(b.up)).map(service));
  } catch {
    setBanner("wait", "Cannot reach the Pulse API. Trying again…");
  }
}
refresh();
setInterval(() => { if (!document.hidden) refresh(); }, 10000);
document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
