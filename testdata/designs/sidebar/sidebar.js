// The sample's behaviour: pick a page in the sidebar, collapse it on the
// desktop, and open the menu on a phone.
(function () {
  var title = document.getElementById("title");
  document.querySelectorAll(".item[data-page]").forEach(function (item) {
    item.addEventListener("click", function () {
      document.querySelectorAll(".item.active").forEach(function (other) { other.classList.remove("active"); });
      item.classList.add("active");
      title.textContent = item.getAttribute("data-page");
      setMenu(false);
    });
  });

  var collapse = document.getElementById("collapse");
  if (collapse) collapse.addEventListener("click", function () {
    document.getElementById("sidebar").classList.toggle("collapsed");
  });

  var menu = document.getElementById("menu");
  var drawer = document.getElementById("drawer");
  var scrim = document.getElementById("scrim");
  function setMenu(open) {
    if (!menu) return;
    drawer.classList.toggle("open", open);
    scrim.classList.toggle("open", open);
    menu.setAttribute("aria-expanded", String(open));
  }
  if (menu) {
    menu.addEventListener("click", function () { setMenu(!drawer.classList.contains("open")); });
    scrim.addEventListener("click", function () { setMenu(false); });
  }
})();
