/* PayMatch — the local interface.
 *
 * Every rule lives in the Go package behind /api: matching, statuses, the
 * personal rules and every message. This file asks and draws. Amounts arrive
 * as integer minor units (paise, centavos) and are printed with integer
 * arithmetic; amounts typed into the sale form are sent as text and parsed
 * exactly on the server.
 *
 * Everything is built with createElement and textContent: a payer name or a
 * note is whatever a statement said, and it goes into the page as text only. */
(function () {
  "use strict";

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (k) {
      if (params[k] !== undefined && params[k] !== null && params[k] !== "") parts.push(encodeURIComponent(k) + "=" + encodeURIComponent(params[k]));
    });
    return parts.length ? "?" + parts.join("&") : "";
  }

  function api(method, path, body, contentType) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = contentType || "application/json";
      options.body = contentType ? body : JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) {
          var e = new Error((payload && payload.error) || ("the tool returned " + response.status));
          e.payload = payload;
          throw e;
        }
        return payload;
      });
    });
  }

  /* ---------- money and time ---------- */

  var state = null;

  function money(minor) {
    var cur = state ? state.settings.currency : "INR";
    var neg = minor < 0;
    if (neg) minor = -minor;
    var whole = String(Math.floor(minor / 100));
    var frac = String(minor % 100);
    if (frac.length < 2) frac = "0" + frac;
    var head = whole.length > 3 ? whole.slice(0, -3) : "";
    var tail = whole.length > 3 ? whole.slice(-3) : whole;
    var step = cur === "INR" ? 2 : 3;
    var groups = [];
    while (head.length > step) { groups.unshift(head.slice(-step)); head = head.slice(0, -step); }
    if (head) groups.unshift(head);
    groups.push(tail);
    return (neg ? "-" : "") + (cur === "PHP" ? "₱" : "₹") + groups.join(",") + "." + frac;
  }

  function when(at, hasTime) {
    var day = String(at).slice(0, 10);
    return hasTime ? day + " " + String(at).slice(11, 16) : day;
  }

  var flagText = {
    "failed": ["failed", "red"], "pending": ["pending", "amber"], "pending-overdue": ["pending, overdue", "red"],
    "unknown-status": ["unknown status", "amber"], "superseded": ["earlier status", ""],
    "duplicate-settlement": ["duplicate credit", "amber"], "reversed": ["reversed", "amber"],
    "disputed": ["disputed", "amber"], "possible-double-payment": ["paid twice?", "amber"],
    "amount-differs": ["amount differs", "amber"], "no-payment": ["no payment", "red"],
    "failed-attempt": ["payment failed", "red"], "unexplained": ["no sale", "amber"]
  };
  var classText = { "shop": ["shop", "green"], "personal": ["personal", ""], "unexplained": ["unexplained", "amber"], "not-received": ["not received", "red"] };

  function chip(pair) { return el("span", "chip " + (pair[1] || ""), pair[0]); }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  function show(name) {
    tabs.forEach(function (b) {
      var on = b.getAttribute("data-tab") === name;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      byId("panel-" + b.getAttribute("data-tab")).hidden = !on;
    });
    if (name === "sales") loadSales();
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { show(b.getAttribute("data-tab")); }); });

  /* ---------- state and settings ---------- */

  function period() { return { from: byId("from").value, to: byId("to").value || byId("from").value }; }

  function applyState(s) {
    state = s;
    byId("data-file").textContent = s.dataFile;
    byId("s-cur").textContent = s.settings.currency === "PHP" ? "₱" : "₹";
    var st = s.settings;
    byId("set-market").value = st.market;
    byId("set-order").value = st.dateOrder;
    byId("set-business").value = st.business || "";
    byId("set-window").value = st.matchWindowMinutes;
    byId("set-double").value = st.doublePayMinutes;
    byId("set-pending").value = st.pendingFollowUpDays;
    byId("set-payers").value = (st.personalPayers || []).join("\n");
    byId("set-keywords").value = (st.personalKeywords || []).join("\n");
    byId("data-summary").textContent = s.payments + " statement rows and " + s.sales + " sales" +
      (s.firstDay ? ", from " + s.firstDay + " to " + s.lastDay : "") + ", in " + s.dataFile + ".";
  }

  function loadState() { return api("GET", "api/state").then(applyState); }

  function lines(id) {
    return byId(id).value.split("\n").map(function (v) { return v.trim(); }).filter(Boolean);
  }

  byId("set-market").addEventListener("change", function () {
    byId("set-order").value = byId("set-market").value === "PH" ? "MDY" : "DMY";
  });

  byId("settings-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var market = byId("set-market").value;
    api("PUT", "api/settings", {
      business: byId("set-business").value.trim(),
      market: market,
      currency: market === "PH" ? "PHP" : "INR",
      dateOrder: byId("set-order").value,
      matchWindowMinutes: parseInt(byId("set-window").value, 10) || 0,
      doublePayMinutes: parseInt(byId("set-double").value, 10) || 0,
      pendingFollowUpDays: parseInt(byId("set-pending").value, 10) || 0,
      personalPayers: lines("set-payers"),
      personalKeywords: lines("set-keywords")
    }).then(function (s) { applyState(s); flash("Settings saved.", "ok"); return reconcile(); }).catch(fail);
  });

  /* ---------- reconcile ---------- */

  function tile(label, value, tone, sub) {
    var c = el("div", "c " + (tone || ""));
    c.appendChild(el("div", "l", label));
    c.appendChild(el("div", "n", value));
    if (sub) c.appendChild(el("div", "s", sub));
    return c;
  }

  function reconcile() {
    var p = period();
    byId("export").setAttribute("href", "api/reconcile.csv" + query(p));
    return api("GET", "api/reconcile" + query(p)).then(draw).catch(fail);
  }

  function draw(rep) {
    var t = rep.totals;
    var counts = byId("counts");
    clear(counts);
    counts.appendChild(tile("Digital sales", money(t.digitalSales), "grey", t.digitalSalesCount + " sales"));
    counts.appendChild(tile("Paid and settled", money(t.matchedSales), "green", t.matchedCount + " matched"));
    counts.appendChild(tile("Not paid", money(t.unpaidSales), t.unpaidCount ? "red" : "green", t.unpaidCount + " sales"));
    counts.appendChild(tile("Unexplained in", money(t.unexplained), t.unexplained ? "amber" : "green", "no sale, no rule"));
    counts.appendChild(tile("Personal in", money(t.personal), "grey", "kept out of takings"));
    counts.appendChild(tile("Failed · pending", money(t.failed) + " · " + money(t.pending), t.pending ? "amber" : "grey", "never counted"));
    counts.appendChild(tile("Cash sales", money(t.cashSales), "grey", "what the drawer should hold"));
    if (t.reversed || t.duplicateCredits || t.disputed) {
      counts.appendChild(tile("Reversed · duplicate", money(t.reversed) + " · " + money(t.duplicateCredits), "amber",
        t.disputed ? money(t.disputed) + " disputed" : "not counted"));
    }
    byId("result-empty").hidden = rep.payments.length + rep.sales.length + t.cashSales > 0;

    var ex = byId("exceptions");
    clear(ex);
    if (!rep.exceptions.length) ex.appendChild(el("li", "none", "Nothing to check in this period."));
    rep.exceptions.forEach(function (e) {
      var li = el("li");
      li.appendChild(chip(flagText[e.kind] || [e.kind, e.severity === "bad" ? "red" : "amber"]));
      var body = el("div");
      body.appendChild(el("span", "when", e.at));
      body.appendChild(el("span", "", e.message));
      li.appendChild(body);
      var acts = el("div", "acts");
      if (e.paymentId && (e.kind === "unexplained" || e.kind === "possible-double-payment")) {
        acts.appendChild(overrideButton(e.paymentId, "personal", "Mark personal"));
        acts.appendChild(overrideButton(e.paymentId, "shop", "Mark shop"));
      }
      li.appendChild(acts);
      ex.appendChild(li);
    });

    var stb = byId("sales-table").tBodies[0];
    clear(stb);
    rep.sales.forEach(function (s) {
      var tr = el("tr");
      tr.appendChild(el("td", "mono", when(s.at, s.hasTime)));
      tr.appendChild(el("td", "num", money(s.amount)));
      tr.appendChild(el("td", "mono", s.ref || ""));
      var paid = el("td", "mono", s.paymentId ? s.paymentId : "");
      if (s.paymentId) paid.appendChild(el("span", "sub2", s.matchedBy + (s.minutesApart >= 0 ? ", " + s.minutesApart + " min apart" : "")));
      tr.appendChild(paid);
      var f = el("td");
      if (!s.flags.length) f.appendChild(chip(["paid", "green"]));
      s.flags.forEach(function (fl) { f.appendChild(chip(flagText[fl] || [fl, ""])); });
      tr.appendChild(f);
      stb.appendChild(tr);
    });

    var ptb = byId("payments-table").tBodies[0];
    clear(ptb);
    rep.payments.forEach(function (p) {
      var tr = el("tr", p.flags.indexOf("superseded") >= 0 ? "muted" : "");
      var w = el("td", "mono", when(p.at, p.hasTime));
      w.appendChild(el("span", "sub2", p.id));
      tr.appendChild(w);
      tr.appendChild(el("td", "num", money(p.amount)));
      var from = el("td", "", p.counterparty || "—");
      if (p.source) from.appendChild(el("span", "sub2", p.source));
      tr.appendChild(from);
      tr.appendChild(el("td", "mono", p.ref || ""));
      var st = el("td", "", p.status);
      p.flags.forEach(function (fl) { if (fl !== "unexplained") st.appendChild(el("span", "sub2", (flagText[fl] || [fl])[0])); });
      tr.appendChild(st);
      var pile = el("td");
      pile.appendChild(chip(classText[p.class] || [p.class, ""]));
      tr.appendChild(pile);
      tr.appendChild(el("td", "", p.reason));
      var acts = el("td", "acts");
      if (p.received) {
        if (p.class !== "personal") acts.appendChild(overrideButton(p.id, "personal", "Personal"));
        if (p.class !== "shop") acts.appendChild(overrideButton(p.id, "shop", "Shop"));
        if (/by you$/.test(p.reason)) acts.appendChild(overrideButton(p.id, "", "Undo"));
      }
      tr.appendChild(acts);
      ptb.appendChild(tr);
    });

    var dtb = byId("days-table").tBodies[0];
    clear(dtb);
    rep.days.forEach(function (d) {
      var tr = el("tr");
      tr.appendChild(el("td", "mono", d.day));
      [d.digitalSales, d.shopReceived, d.unpaidSales, d.personal, d.unexplained, d.cashSales].forEach(function (v) {
        tr.appendChild(el("td", "num", money(v)));
      });
      tr.appendChild(el("td", "num", d.exceptions));
      dtb.appendChild(tr);
    });
  }

  function overrideButton(id, cls, label) {
    var b = el("button", "mini", label);
    b.type = "button";
    b.addEventListener("click", function () {
      api("PUT", "api/override", { paymentId: id, class: cls }).then(function () {
        flash(cls ? "Marked " + id + " as " + cls + "." : "Handed " + id + " back to the rules.", "ok");
        return reconcile();
      }).catch(fail);
    });
    return b;
  }

  byId("run").addEventListener("click", function () { flash(""); reconcile(); if (!byId("panel-sales").hidden) loadSales(); });

  /* ---------- imports ---------- */

  function readFile(input) {
    return new Promise(function (resolve, reject) {
      var file = input.files && input.files[0];
      if (!file) { reject(new Error("Choose a file first.")); return; }
      var reader = new FileReader();
      reader.onload = function () { resolve({ name: file.name, text: String(reader.result) }); };
      reader.onerror = function () { reject(new Error("Could not read " + file.name + ".")); };
      reader.readAsText(file);
    });
  }

  function showImport(box, res, what) {
    clear(box);
    var head = what === "statement" && res.merge
      ? res.rows + " rows read: " + res.merge.added + " added, " + res.merge.updated + " updated, " + res.merge.skipped + " already in the book."
      : res.rows + " sales read and added.";
    box.appendChild(el("p", "", res.error ? res.error : head));
    var mapping = res.mapping || {};
    var keys = Object.keys(mapping);
    if (keys.length) {
      var dl = el("dl");
      keys.forEach(function (k) { dl.appendChild(el("dt", "", k)); dl.appendChild(el("dd", "", mapping[k])); });
      box.appendChild(el("p", "", "Columns read as:"));
      box.appendChild(dl);
    }
    if (res.warnings && res.warnings.length) {
      var ul = el("ul");
      res.warnings.forEach(function (w) { ul.appendChild(el("li", "", w)); });
      box.appendChild(ul);
    }
  }

  function postStatement(text, source) {
    return api("POST", "api/statement" + query({ source: source }), text, "text/csv");
  }
  function postSales(text) { return api("POST", "api/sales", text, "text/csv"); }

  function importErr(box, what) {
    return function (err) {
      if (err.payload) showImport(box, { error: err.message, mapping: err.payload.mapping, warnings: err.payload.warnings, rows: 0 }, what);
      fail(err);
    };
  }

  byId("stmt-go").addEventListener("click", function () {
    var box = byId("stmt-result");
    readFile(byId("stmt-file")).then(function (f) {
      return postStatement(f.text, byId("stmt-source").value.trim() || f.name);
    }).then(function (res) {
      showImport(box, res, "statement");
      flash("Statement imported.", "ok");
      return loadState().then(reconcile);
    }).catch(importErr(box, "statement"));
  });

  byId("sales-go").addEventListener("click", function () {
    var box = byId("sales-result");
    readFile(byId("sales-file")).then(function (f) { return postSales(f.text); }).then(function (res) {
      showImport(box, res, "sales");
      flash("Sales imported.", "ok");
      return loadState().then(reconcile);
    }).catch(importErr(box, "sales"));
  });

  function loadExample(market) {
    var lower = market.toLowerCase();
    var s = state.settings;
    var settings = {
      business: s.business, market: market, currency: market === "PH" ? "PHP" : "INR",
      dateOrder: market === "PH" ? "MDY" : "DMY",
      matchWindowMinutes: s.matchWindowMinutes, doublePayMinutes: s.doublePayMinutes,
      pendingFollowUpDays: s.pendingFollowUpDays,
      personalPayers: s.personalPayers.concat([market === "PH" ? "MAMA" : "SUNITA"]).filter(function (v, i, a) { return a.indexOf(v) === i; }),
      personalKeywords: s.personalKeywords
    };
    var text = function (path) { return fetch(path).then(function (r) { if (!r.ok) throw new Error("could not load " + path); return r.text(); }); };
    api("PUT", "api/settings", settings).then(applyState)
      .then(function () { return text("examples/statement-" + lower + ".csv"); })
      .then(function (csv) { return postStatement(csv, "example " + market); })
      .then(function (res) { showImport(byId("stmt-result"), res, "statement"); return text("examples/sales-" + lower + ".csv"); })
      .then(postSales)
      .then(function (res) {
        showImport(byId("sales-result"), res, "sales");
        byId("from").value = "2026-12-01";
        byId("to").value = "2026-12-01";
        flash("Example loaded for 1 December 2026. The settings now use " + (market === "PH" ? "pesos and month-first dates" : "rupees and day-first dates") + ".", "ok");
        show("result");
        return loadState().then(reconcile);
      }).catch(fail);
  }
  byId("example-in").addEventListener("click", function () { loadExample("IN"); });
  byId("example-ph").addEventListener("click", function () { loadExample("PH"); });

  /* ---------- sales ---------- */

  var editing = "";

  function loadSales() {
    return api("GET", "api/sales" + query(period())).then(function (list) {
      var tb = byId("sales-list").tBodies[0];
      clear(tb);
      if (!list.length) {
        var tr = el("tr");
        var td = el("td", "", "No sales recorded in this period.");
        td.colSpan = 6;
        tr.appendChild(td);
        tb.appendChild(tr);
      }
      list.forEach(function (s) {
        var tr = el("tr");
        tr.appendChild(el("td", "mono", when(s.at, s.hasTime)));
        tr.appendChild(el("td", "num", money(s.amount)));
        tr.appendChild(el("td", "", s.method === "cash" ? "Cash" : "UPI / e-wallet"));
        tr.appendChild(el("td", "mono", s.ref || ""));
        tr.appendChild(el("td", "", s.note || ""));
        var acts = el("td", "acts");
        var edit = el("button", "mini", "Edit");
        edit.type = "button";
        edit.addEventListener("click", function () { startEdit(s); });
        var del = el("button", "mini danger", "Delete");
        del.type = "button";
        del.addEventListener("click", function () {
          api("DELETE", "api/sale" + query({ id: s.id })).then(function () { flash("Sale deleted.", "ok"); loadSales(); reconcile(); }).catch(fail);
        });
        acts.appendChild(edit);
        acts.appendChild(del);
        tr.appendChild(acts);
        tb.appendChild(tr);
      });
    }).catch(fail);
  }

  function startEdit(s) {
    editing = s.id;
    byId("s-date").value = String(s.at).slice(0, 10);
    byId("s-time").value = s.hasTime ? String(s.at).slice(11, 16) : "";
    byId("s-amount").value = (Math.floor(s.amount / 100)) + "." + ("0" + (s.amount % 100)).slice(-2);
    byId("s-method").value = s.method;
    byId("s-ref").value = s.ref || "";
    byId("s-note").value = s.note || "";
    byId("s-cancel").hidden = false;
    byId("s-save").textContent = "Save changes";
  }
  function resetForm() {
    editing = "";
    ["s-time", "s-amount", "s-ref", "s-note"].forEach(function (id) { byId(id).value = ""; });
    byId("s-cancel").hidden = true;
    byId("s-save").textContent = "Save sale";
  }
  byId("s-cancel").addEventListener("click", resetForm);

  byId("sale-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("PUT", "api/sale", {
      id: editing, date: byId("s-date").value, time: byId("s-time").value, amount: byId("s-amount").value.trim(),
      method: byId("s-method").value, ref: byId("s-ref").value.trim(), note: byId("s-note").value.trim()
    }).then(function (saved) {
      flash("Saved sale " + saved.id + " of " + money(saved.amount) + ".", "ok");
      resetForm();
      byId("s-amount").focus();
      return Promise.all([loadSales(), reconcile(), loadState()]);
    }).catch(fail);
  });

  /* ---------- delete days ---------- */

  byId("del-go").addEventListener("click", function () {
    var from = byId("del-from").value, to = byId("del-to").value;
    if (!from || !to) { flash("Choose both dates to delete.", "bad"); return; }
    if (!window.confirm("Delete every statement row and sale from " + from + " to " + to + "? This cannot be undone.")) return;
    api("DELETE", "api/days" + query({ from: from, to: to })).then(function (r) {
      flash("Deleted " + r.payments + " statement rows and " + r.sales + " sales.", "ok");
      return loadState().then(reconcile);
    }).catch(fail);
  });

  /* ---------- start ---------- */

  loadState().then(function () {
    byId("from").value = state.lastDay || state.today;
    byId("to").value = state.lastDay || state.today;
    byId("s-date").value = state.today;
    return reconcile();
  }).catch(fail);
})();
