// Every page reports what is done in it to /log as { page, type, trusted, ... }: the truth
// the tests compare with, whatever an agent says. ?run= names a run.
const run = new URLSearchParams(location.search).get("run") || "";
function log(type, extra, event) {
  return fetch("/log", {
    method: "POST",
    keepalive: true,
    body: JSON.stringify({ host: run, page: document.title, type, trusted: event ? event.isTrusted : null, hidden: document.hidden, ...extra }),
  });
}
log("load", { url: location.href });
