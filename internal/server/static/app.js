// Renders /api/targets. Uses textContent only, so service names and errors cannot inject HTML.
const rows = document.getElementById("rows");
const summary = document.getElementById("summary");

function cell(text, sub) {
  const td = document.createElement("td");
  td.textContent = text;
  if (sub) { const s = document.createElement("small"); s.textContent = sub; td.append(s); }
  return td;
}

async function refresh() {
  try {
    const res = await fetch("/api/targets", { cache: "no-store" });
    const data = await res.json();
    summary.textContent = `${data.up} of ${data.total} services up · v${data.version}`;
    rows.replaceChildren(...data.targets.map((t) => {
      const tr = document.createElement("tr");
      const status = document.createElement("td");
      const pill = document.createElement("span");
      pill.className = "pill " + (!t.checked ? "wait" : t.up ? "up" : "down");
      pill.textContent = !t.checked ? "waiting" : t.up ? `up · ${t.lastStatusCode}` : "down";
      status.append(pill);
      if (t.lastError) { const s = document.createElement("small"); s.textContent = t.lastError; status.append(s); }
      tr.append(
        cell(t.name, t.url),
        status,
        cell(t.checked ? `${t.lastLatencyMs.toFixed(0)} ms` : "—"),
        cell(t.checked ? `${(t.uptime * 100).toFixed(1)} %` : "—"),
        cell(t.checked ? new Date(t.lastCheck).toLocaleTimeString() : "—"),
      );
      return tr;
    }));
  } catch {
    summary.textContent = "Cannot reach the Pulse API.";
  }
}
refresh();
setInterval(refresh, 10000);
