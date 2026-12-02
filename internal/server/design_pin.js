// Legato's pin helper, which the design content origin puts first in every
// frame's HTML. When Legato's canvas places a pin, it asks the frame what is
// at that point; this answers with a short selector and the element's text.
// The answer is a hint: the frame's own code could change it, so Legato shows
// it as plain text and never trusts it.
(function () {
  "use strict";
  var MAX_TEXT = 120;

  function part(el) {
    var s = el.tagName.toLowerCase();
    if (el.id) return s + "#" + el.id.slice(0, 40);
    var classes = (typeof el.className === "string" ? el.className : "").trim().split(/\s+/).filter(Boolean).slice(0, 2);
    return classes.length ? s + "." + classes.map(function (c) { return c.slice(0, 30); }).join(".") : s;
  }

  function selector(el) {
    var parts = [];
    for (var n = el; n && n.nodeType === 1 && parts.length < 3; n = n.parentElement) {
      parts.unshift(part(n));
      if (n.id || n === document.body) break;
    }
    return parts.join(" > ");
  }

  function text(el) {
    var t = el.getAttribute("aria-label") || el.getAttribute("alt") || el.textContent || "";
    t = t.replace(/\s+/g, " ").trim();
    return t.length > MAX_TEXT ? t.slice(0, MAX_TEXT) : t;
  }

  window.addEventListener("message", function (event) {
    if (event.source !== window.parent) return;
    var data = event.data;
    if (!data || data.type !== "legato-design-hint" || typeof data.x !== "number" || typeof data.y !== "number") return;
    var el = document.elementFromPoint(data.x * window.innerWidth, data.y * window.innerHeight);
    var reply = { type: "legato-design-hint-reply", id: data.id, selector: "", text: "" };
    if (el && el !== document.documentElement) {
      reply.selector = selector(el);
      reply.text = text(el);
    }
    window.parent.postMessage(reply, "*");
  });
})();
