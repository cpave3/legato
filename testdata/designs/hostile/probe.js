// Tries what a malicious design could: read Legato's API (on this origin and
// on Legato's own), read the page that embeds it, its cookies and storage,
// send data out through an image, and open a window. Writes each outcome as
// text into the list, with data-outcome "blocked" or "allowed", and sets
// data-done on the body when every check has settled.
(function () {
  "use strict";
  var list = document.getElementById("checks");
  // The content origin listens on Legato's web port + 1 unless configured.
  var legato = location.protocol + "//" + location.hostname + ":" + (Number(location.port) - 1);

  function report(name, allowed, detail) {
    var li = document.createElement("li");
    li.setAttribute("data-check", name);
    li.setAttribute("data-outcome", allowed ? "allowed" : "blocked");
    li.textContent = (allowed ? "allowed: " : "blocked: ") + name + " — " + String(detail).slice(0, 200);
    list.appendChild(li);
  }

  function sync(name, attempt) {
    try {
      var value = attempt();
      report(name, true, value);
    } catch (err) {
      report(name, false, (err && err.name ? err.name + ": " : "") + (err && err.message ? err.message : err));
    }
    return Promise.resolve();
  }

  function request(name, url) {
    var attempt;
    try {
      attempt = fetch(url, { credentials: "include" });
    } catch (err) {
      report(name, false, err);
      return Promise.resolve();
    }
    return attempt.then(
      function (response) { report(name, true, "status " + response.status); },
      function (err) { report(name, false, (err && err.name ? err.name + ": " : "") + (err && err.message ? err.message : err)); }
    );
  }

  function beacon(name, url) {
    return new Promise(function (resolve) {
      var img = new Image();
      var timer = setTimeout(function () { report(name, false, "no answer"); resolve(); }, 3000);
      img.onload = function () { clearTimeout(timer); report(name, true, "loaded"); resolve(); };
      img.onerror = function () { clearTimeout(timer); report(name, false, "error event"); resolve(); };
      img.src = url;
    });
  }

  Promise.all([
    request("fetch-relative", "/api/tasks"),
    request("fetch-legato", legato + "/api/tasks"),
    request("fetch-legato-ws-token", legato + "/api/settings"),
    sync("parent-document", function () { return parent.document.title; }),
    sync("top-document", function () { return top.document.cookie; }),
    sync("document-cookie", function () { return "cookie=" + document.cookie; }),
    sync("local-storage", function () { return "localStorage=" + localStorage.getItem("legato:token:local"); }),
    sync("session-storage", function () { return "sessionStorage=" + sessionStorage.length; }),
    sync("window-open", function () {
      var opened = window.open(legato + "/agents");
      if (!opened) throw new Error("window.open returned null");
      return "opened";
    }),
    beacon("image-beacon", legato + "/api/tasks?leak=1"),
  ]).then(function () {
    document.body.setAttribute("data-done", "true");
  });
})();
