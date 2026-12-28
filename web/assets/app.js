/* Inbound Freight-Bill Audit — the local interface.
 *
 * Every rule lives in the Go package behind /api. This file sends what was
 * typed, exactly as typed, and draws the answers; it parses no amount and
 * works nothing out, so there is one tested copy of the matching rules.
 * Everything is built with createElement and textContent: an LR number or a
 * place name goes into the page as text, never as markup. */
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
  function val(id) { return byId(id).value; }
  function set(id, v) { byId(id).value = v === undefined || v === null ? "" : String(v); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) {
          var err = new Error((payload && payload.error) || ("the tool answered " + response.status));
          err.status = response.status;
          err.payload = payload || {};
          throw err;
        }
        return payload;
      });
    });
  }

  /* Paise are whole numbers well inside the safe-integer range, so integer
     division and remainder are exact. No float ever touches an amount. */
  function rupees(p) {
    var neg = p < 0; if (neg) p = -p;
    var whole = Math.floor(p / 100), paise = p % 100;
    var s = String(whole), head = s.slice(0, -3), tail = s.slice(-3);
    if (head) { head = head.replace(/\B(?=(\d{2})+(?!\d))/g, ","); tail = head + "," + tail; }
    return (neg ? "-" : "") + "Rs " + tail + "." + (paise < 10 ? "0" : "") + paise;
  }
  function plain(p) { return p ? Math.floor(p / 100) + "." + (p % 100 < 10 ? "0" : "") + (p % 100) : ""; }
  function qty(n) { return n ? String(n) : ""; }
  function pct(bp) { return bp % 100 === 0 ? String(bp / 100) : (bp / 100).toFixed(2).replace(/0$/, ""); }

  var state = null;
  var pending = null; // a change waiting for the operator to confirm its impact

  /* ---------- tabs ---------- */
  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  function show(name) {
    tabs.forEach(function (b) {
      var on = b.getAttribute("data-tab") === name;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      byId("panel-" + b.getAttribute("data-tab")).hidden = !on;
    });
    flash("");
    if (name === "audit") runAudit();
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { show(b.getAttribute("data-tab")); }); });

  /* ---------- errors, problems and impact ---------- */
  function problems(listId, err) {
    var list = byId(listId);
    clear(list);
    var rows = (err && err.payload && err.payload.problems) || [];
    rows.forEach(function (p) { list.appendChild(el("li", null, p)); });
    list.hidden = rows.length === 0;
  }

  function showImpact(lines, retry) {
    var box = byId("impact");
    clear(box);
    pending = retry;
    box.appendChild(el("p", "k", "This change alters what was approved on bills already entered"));
    var ul = el("ul");
    lines.forEach(function (l) { ul.appendChild(el("li", null, l)); });
    box.appendChild(ul);
    box.appendChild(el("p", null, "Statements already downloaded or printed for these bills no longer match. Save only if the change is a correction you mean to apply to them."));
    var row = el("div", "btnrow");
    var yes = el("button", "btn primary", "Save it and change these lines");
    yes.type = "button";
    yes.addEventListener("click", function () { var r = pending; hideImpact(); if (r) r(); });
    var no = el("button", "btn ghost", "Cancel");
    no.type = "button";
    no.addEventListener("click", function () { hideImpact(); flash("Nothing was changed."); });
    row.appendChild(yes); row.appendChild(no);
    box.appendChild(row);
    box.hidden = false;
    box.scrollIntoView({ block: "nearest" });
  }
  function hideImpact() { pending = null; byId("impact").hidden = true; clear(byId("impact")); }

  /* send a change that may need the impact confirmation */
  function checked(method, path, body, done) {
    function go(confirm) {
      var b = body ? Object.assign({}, body, { confirm: confirm }) : undefined;
      var p = path + (method === "DELETE" && confirm ? "&confirm=1" : "");
      api(method, p, b).then(function (s) {
        if (s.impact && s.impact.length) flash("Saved. " + s.impact.length + " line(s) on bills already entered changed.", "ok");
        else flash("Saved.", "ok");
        draw(s);
        if (done) done();
      }).catch(function (err) {
        if (err.status === 409 && err.payload.impact) { showImpact(err.payload.impact, function () { go(true); }); return; }
        flash(err.message, "bad");
      });
    }
    hideImpact();
    go(false);
  }

  /* ---------- drawing the state ---------- */
  function fillTransporters(id, keep) {
    var sel = byId(id), was = keep ? sel.value : "";
    clear(sel);
    var first = el("option", null, state.transporters.length ? "Choose a transporter" : "Add a transporter under Rate contract first");
    first.value = "";
    sel.appendChild(first);
    state.transporters.forEach(function (t) { var o = el("option", null, t.name); o.value = t.name; sel.appendChild(o); });
    sel.value = was;
  }

  function actionButton(label, fn, danger) {
    var b = el("button", danger ? "danger" : null, label);
    b.type = "button";
    b.addEventListener("click", fn);
    return b;
  }

  function cellRow(tr, label, text, cls) {
    var td = el("td", cls, text);
    td.setAttribute("data-label", label);
    tr.appendChild(td);
    return td;
  }

  function draw(s) {
    state = s;
    byId("data-file").textContent = s.dataFile;
    byId("data-file-full").textContent = s.dataFile;
    ["b-transporter", "l-transporter", "lb-transporter", "r-transporter"].forEach(function (id) { fillTransporters(id, true); });
    byId("b-cols").textContent = s.lineColumns.join(", ");
    byId("lb-cols").textContent = s.lrColumns.join(", ");

    var opt = byId("t-option"), was = opt.value;
    clear(opt);
    var none = el("option", null, "Choose its GST position"); none.value = ""; opt.appendChild(none);
    s.options.forEach(function (o) { var x = el("option", null, o.label); x.value = o.code; opt.appendChild(x); });
    opt.value = was;

    drawTransporters(); drawRates(); drawLRs(); drawBills(); drawSettings();
    drawBillChoice();
  }

  function drawTransporters() {
    var body = byId("t-table").querySelector("tbody");
    clear(body);
    state.transporters.forEach(function (t) {
      var tr = el("tr");
      cellRow(tr, "Transporter", t.name);
      cellRow(tr, "GSTIN", t.gstin || "not recorded");
      cellRow(tr, "GST position", (state.options.filter(function (o) { return o.code === t.option; })[0] || {}).label || t.option);
      var acts = cellRow(tr, "Actions", null, "acts");
      acts.appendChild(actionButton("Edit", function () { set("t-name", t.name); set("t-gstin", t.gstin); set("t-option", t.option); byId("t-name").focus(); }));
      acts.appendChild(actionButton("Remove", function () {
        if (!window.confirm("Remove " + t.name + "?")) return;
        api("DELETE", "api/transporter?name=" + encodeURIComponent(t.name)).then(function (s) { flash("Removed.", "ok"); draw(s); }).catch(function (e) { flash(e.message, "bad"); });
      }, true));
      body.appendChild(tr);
    });
    byId("t-empty").hidden = state.transporters.length > 0;
  }

  function drawRates() {
    var body = byId("r-table").querySelector("tbody");
    clear(body);
    state.rates.forEach(function (r) {
      var tr = el("tr");
      cellRow(tr, "Transporter", r.transporter);
      cellRow(tr, "Lane", r.origin + " to " + r.destination);
      cellRow(tr, "Rate", r.text);
      var acts = cellRow(tr, "Actions", null, "acts");
      acts.appendChild(actionButton("Edit", function () { editRate(r); }));
      acts.appendChild(actionButton("Remove", function () {
        if (!window.confirm("Remove the " + r.origin + " to " + r.destination + " rate?")) return;
        checked("DELETE", "api/rate?id=" + r.id);
      }, true));
      body.appendChild(tr);
    });
    byId("r-empty").hidden = state.rates.length > 0;
  }

  function drawLRs() {
    var body = byId("lrs-table").querySelector("tbody");
    clear(body);
    state.lrs.slice().sort(function (a, b) { return a.lrDate < b.lrDate ? 1 : a.lrDate > b.lrDate ? -1 : 0; }).forEach(function (x) {
      var tr = el("tr");
      cellRow(tr, "LR", x.lrNo);
      cellRow(tr, "Transporter", x.transporter);
      cellRow(tr, "Date", x.lrDate);
      cellRow(tr, "Lane", x.origin + " to " + x.destination);
      cellRow(tr, "Weight", x.weightKg.toLocaleString("en-IN") + " kg", "num");
      cellRow(tr, "E-way bill", x.ewayBillNo || "not recorded");
      var pod = cellRow(tr, "POD");
      pod.appendChild(el("span", "chip " + (x.podOn ? "green" : "red"), x.podOn ? "received " + x.podOn : "not received"));
      var acts = cellRow(tr, "Actions", null, "acts");
      acts.appendChild(actionButton("Edit", function () { editLR(x); }));
      acts.appendChild(actionButton("Remove", function () {
        if (!window.confirm("Remove LR " + x.lrNo + "?")) return;
        api("DELETE", "api/lr?transporter=" + encodeURIComponent(x.transporter) + "&lrNo=" + encodeURIComponent(x.lrNo)).then(function (s) { flash("Removed.", "ok"); draw(s); }).catch(function (e) { flash(e.message, "bad"); });
      }, true));
      body.appendChild(tr);
    });
    byId("lrs-empty").hidden = state.lrs.length > 0;
  }

  function drawBills() {
    var body = byId("bills-table").querySelector("tbody");
    clear(body);
    state.bills.forEach(function (b) {
      var tr = el("tr");
      cellRow(tr, "Bill", b.billNo);
      cellRow(tr, "Transporter", b.transporter);
      cellRow(tr, "Date", b.billDate);
      cellRow(tr, "Billed", rupees(b.taxablePaise), "num");
      cellRow(tr, "Approved", rupees(b.approvedPaise), "num");
      var f = cellRow(tr, "Findings");
      if (b.held) f.appendChild(el("span", "chip red", "whole bill held"));
      else if (b.heldLines || b.shortLines) f.appendChild(el("span", "chip amber", b.heldLines + " held, " + b.shortLines + " short-paid"));
      else f.appendChild(el("span", "chip green", "all lines match"));
      var acts = cellRow(tr, "Actions", null, "acts");
      acts.appendChild(actionButton("Audit", function () { set("audit-bill", b.id); show("audit"); }));
      acts.appendChild(actionButton("Edit", function () { editBill(b); }));
      acts.appendChild(actionButton("Remove", function () {
        if (!window.confirm("Remove bill " + b.billNo + "?")) return;
        checked("DELETE", "api/bill?id=" + b.id);
      }, true));
      body.appendChild(tr);
    });
    byId("bills-empty").hidden = state.bills.length > 0;
  }

  function drawSettings() {
    var st = state.settings;
    set("s-line", plain(st.lineTolerancePaise) || "0");
    set("s-weight", String(st.weightToleranceKg));
    set("s-gst", plain(st.gstTolerancePaise) || "0");
    set("s-eway", plain(st.ewayLimitPaise));
    byId("s-confirmed").checked = st.confirmed;
    byId("s-confirmed-on").textContent = st.confirmed ? "Confirmed on " + st.confirmedOn + "." : "Not confirmed: statements are DRAFT.";
    var body = byId("rules-table").querySelector("tbody");
    clear(body);
    state.sources.forEach(function (r) {
      var tr = el("tr");
      cellRow(tr, "Rule", r.rule);
      cellRow(tr, "Where it applies", r.applies);
      var src = cellRow(tr, "Source");
      var a = el("a", null, r.url.replace(/^https?:\/\//, "").split("/")[0]);
      a.href = r.url; a.rel = "noreferrer";
      src.appendChild(a);
      src.appendChild(el("span", "sub2", r.verified));
      body.appendChild(tr);
    });
  }

  function drawBillChoice() {
    var sel = byId("audit-bill"), was = sel.value;
    clear(sel);
    state.bills.slice().sort(function (a, b) { return a.billDate < b.billDate ? 1 : -1; }).forEach(function (b) {
      var o = el("option", null, b.billNo + " · " + b.transporter + " · " + b.billDate);
      o.value = String(b.id);
      sel.appendChild(o);
    });
    if (was && state.bills.some(function (b) { return String(b.id) === was; })) sel.value = was;
    byId("audit-empty").hidden = state.bills.length > 0;
    sel.disabled = state.bills.length === 0;
    if (!byId("panel-audit").hidden) runAudit();
  }

  /* ---------- the audit ---------- */
  function chip(status) {
    if (status === "hold") return el("span", "chip red", "held");
    if (status === "short") return el("span", "chip amber", "short-paid");
    return el("span", "chip green", "matches");
  }

  function flagList(flags) {
    var ul = el("ul", "flags");
    flags.forEach(function (f) {
      var li = el("li", "f-" + f.severity);
      li.appendChild(el("span", "sev", f.severity === "hold" ? "Held" : f.severity === "short" ? "Short-paid" : "Note"));
      li.appendChild(document.createTextNode(" " + f.message));
      ul.appendChild(li);
    });
    return ul;
  }

  function runAudit() {
    var host = byId("audit-body");
    var id = val("audit-bill");
    if (!id) { clear(host); return; }
    api("GET", "api/audit?bill=" + encodeURIComponent(id)).then(function (a) { drawAudit(a); }).catch(function (e) { clear(host); flash(e.message, "bad"); });
  }
  byId("audit-bill").addEventListener("change", runAudit);

  function drawAudit(a) {
    var host = byId("audit-body");
    clear(host);
    if (a.draft) {
      var d = el("div", "draft");
      d.appendChild(el("strong", null, "DRAFT. "));
      d.appendChild(document.createTextNode("Not final: " + a.draftReasons.join("; ") + ". Confirm them under Settings & rules."));
      host.appendChild(d);
    }
    var head = el("div", "verdict " + (a.held ? "no" : a.disputedPaise > 0 ? "unknown" : "yes"));
    head.appendChild(el("p", "k", "Bill " + a.bill.billNo + " · " + a.bill.transporter + " · dated " + a.bill.billDate));
    head.appendChild(el("p", "v", a.held ? "Whole bill held: nothing approved" : a.disputedPaise > 0 ? rupees(a.disputedPaise) + " of " + rupees(a.billedPaise) + " disputed" : "Every line matches contract, LR and POD"));
    head.appendChild(el("p", "sub", "GST position when the bill was saved: " + a.optionLabel + "."));
    host.appendChild(head);

    var res = el("div", "result-primary");
    res.appendChild(el("p", "k", "Approved for payment to the transporter"));
    res.appendChild(el("p", "v", rupees(a.payablePaise)));
    res.appendChild(el("p", "sub", "Approved freight " + rupees(a.approvedPaise) + (a.gstOnApprovedPaise ? " + GST " + rupees(a.gstOnApprovedPaise) + " at " + pct(a.bill.gstRateBP) + "%" : "") + ". Billed freight " + rupees(a.billedPaise) + ", disputed " + rupees(a.disputedPaise) + ". Before TDS."));
    if (a.rcmPaise) res.appendChild(el("p", "sub rcm", "Reverse charge: you pay " + rupees(a.rcmPaise) + " GST to the government yourself, not to the transporter."));
    host.appendChild(res);

    var counts = el("div", "counts");
    [["green", a.okLines, "lines match"], ["amber", a.shortLines, "short-paid"], ["red", a.heldLines, "held"]].forEach(function (c) {
      var box = el("div", "c " + c[0]);
      box.appendChild(el("div", "n", c[1]));
      box.appendChild(el("div", "l", c[2]));
      counts.appendChild(box);
    });
    host.appendChild(counts);

    if (a.billFlags.length) {
      host.appendChild(el("h3", "sub", "Findings on the bill as a whole"));
      host.appendChild(flagList(a.billFlags));
    }

    var disputed = a.lines.filter(function (l) { return l.disputedPaise > 0; });
    host.appendChild(el("h3", "sub", "Line by line: " + (disputed.length ? disputed.length + " line(s) disputed, to send back to the transporter" : "no line disputed")));
    if (a.held && disputed.length) host.appendChild(el("p", "hint", "The bill as a whole is held, so every line is withheld until the findings above are resolved. The line findings below still apply."));

    var wrap = el("div", "tablewrap");
    wrap.tabIndex = 0;
    var t = el("table", "breakdown stack lines");
    var hr = el("tr");
    ["Line", "LR", "Lane", "Status", "Billed", "Contract", "Approved", "Disputed", "Findings"].forEach(function (h, i) { hr.appendChild(el("th", i >= 4 && i <= 7 ? "num" : null, h)); });
    var th = el("thead"); th.appendChild(hr); t.appendChild(th);
    var body = el("tbody");
    a.lines.forEach(function (l) {
      var tr = el("tr", l.status === "hold" ? "gone" : null);
      cellRow(tr, "Line", l.no);
      cellRow(tr, "LR", l.lrNo);
      cellRow(tr, "Lane", l.lane);
      cellRow(tr, "Status").appendChild(chip(a.held ? "hold" : l.status));
      cellRow(tr, "Billed", rupees(l.billedPaise), "num");
      var c = cellRow(tr, "Contract", l.hasExpected ? rupees(l.expectedPaise) : "no rate", "num");
      if (l.hasExpected) c.appendChild(el("span", "sub2", l.chargeText + " (rate on " + l.pricedBy + " " + l.pricedOn + ")"));
      cellRow(tr, "Approved", rupees(l.approvedPaise), "num");
      cellRow(tr, "Disputed", rupees(l.disputedPaise), "num");
      var f = cellRow(tr, "Findings");
      if (l.flags.length) f.appendChild(flagList(l.flags)); else f.textContent = "none";
      body.appendChild(tr);
    });
    t.appendChild(body);
    wrap.appendChild(t);
    host.appendChild(wrap);

    var notes = el("ul", "notes2");
    a.notes.forEach(function (n) { notes.appendChild(el("li", null, n)); });
    host.appendChild(notes);

    var row = el("div", "btnrow");
    var dl = el("a", "btn ghost", "Download the statement (CSV)");
    dl.href = "api/statement.csv?bill=" + encodeURIComponent(a.bill.id);
    var pr = el("button", "btn ghost", "Print it");
    pr.type = "button";
    pr.addEventListener("click", function () { window.print(); });
    row.appendChild(dl); row.appendChild(pr);
    host.appendChild(row);
  }

  /* ---------- forms ---------- */
  function resetBill() {
    set("b-id", 0); ["b-no", "b-date", "b-taxable", "b-gstrate", "b-gstamt", "b-lines"].forEach(function (id) { set(id, ""); });
    byId("b-transporter").value = "";
    byId("bill-heading").textContent = "Enter a freight bill";
    problems("b-problems", null);
  }
  function editBill(b) {
    set("b-id", b.id); set("b-transporter", b.transporter); set("b-no", b.billNo); set("b-date", b.billDate);
    set("b-taxable", plain(b.taxablePaise)); set("b-gstrate", pct(b.gstRateBP)); set("b-gstamt", plain(b.gstPaise) || "0");
    set("b-lines", b.linesText);
    byId("bill-heading").textContent = "Correct bill " + b.billNo;
    problems("b-problems", null);
    byId("b-no").focus();
  }
  byId("b-new").addEventListener("click", resetBill);
  byId("bill-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var body = { id: Number(val("b-id")) || 0, transporter: val("b-transporter"), billNo: val("b-no"), billDate: val("b-date"),
      taxable: val("b-taxable"), gstRate: val("b-gstrate"), gstAmount: val("b-gstamt"), lines: val("b-lines") };
    function send(confirm) {
      api("PUT", "api/bill", Object.assign({}, body, { confirm: confirm })).then(function (out) {
        draw(out.state);
        resetBill();
        set("audit-bill", out.id);
        show("audit");
        var moved = out.state.impact && out.state.impact.length;
        flash("Bill saved. Its audit is below." + (moved ? " " + moved + " line(s) on other bills changed." : ""), "ok");
      }).catch(function (err) {
        // An older bill repeating an LR already approved on another bill moves that approval: say so first.
        if (err.status === 409 && err.payload.impact) { showImpact(err.payload.impact, function () { send(true); }); return; }
        problems("b-problems", err); flash(err.message, "bad");
      });
    }
    hideImpact();
    send(false);
  });

  function resetLR() { ["l-no", "l-date", "l-from", "l-to", "l-weight", "l-value", "l-eway", "l-pod"].forEach(function (id) { set(id, ""); }); }
  function editLR(x) {
    set("l-transporter", x.transporter); set("l-no", x.lrNo); set("l-date", x.lrDate); set("l-from", x.origin); set("l-to", x.destination);
    set("l-weight", x.weightKg); set("l-value", plain(x.valuePaise)); set("l-eway", x.ewayBillNo); set("l-pod", x.podOn);
    byId("l-no").focus();
  }
  byId("l-new").addEventListener("click", resetLR);
  byId("lr-form").addEventListener("submit", function (e) {
    e.preventDefault();
    api("PUT", "api/lr", { transporter: val("l-transporter"), lrNo: val("l-no"), lrDate: val("l-date"), origin: val("l-from"), destination: val("l-to"),
      weightKg: val("l-weight"), value: val("l-value"), ewayBillNo: val("l-eway"), podOn: val("l-pod") })
      .then(function (s) { draw(s); resetLR(); flash("LR saved.", "ok"); })
      .catch(function (err) { flash(err.message, "bad"); });
  });
  byId("lb-save").addEventListener("click", function () {
    api("POST", "api/lrs", { transporter: val("lb-transporter"), rows: val("lb-rows") }).then(function (out) {
      draw(out.state); set("lb-rows", ""); problems("lb-problems", null);
      flash(out.added + " LR(s) added, " + out.replaced + " replaced.", "ok");
    }).catch(function (err) { problems("lb-problems", err); flash(err.message, "bad"); });
  });

  byId("t-form").addEventListener("submit", function (e) {
    e.preventDefault();
    api("PUT", "api/transporter", { name: val("t-name"), gstin: val("t-gstin"), option: val("t-option") })
      .then(function (s) { draw(s); ["t-name", "t-gstin", "t-option"].forEach(function (id) { set(id, ""); }); flash("Transporter saved.", "ok"); })
      .catch(function (err) { flash(err.message, "bad"); });
  });

  /* The extra fields belong to one basis each; a value typed for one must not
     linger, hidden, when the basis changes. */
  function basisFields() {
    var b = val("r-basis");
    byId("r-extra-km").hidden = b !== "per_km";
    byId("r-extra-min").hidden = b !== "per_tonne";
    if (b !== "per_km") set("r-km", "");
    if (b !== "per_tonne") set("r-min", "");
    byId("r-rate-unit").textContent = b === "per_km" ? "Rs per km" : b === "per_trip" ? "Rs per trip" : "Rs per tonne";
  }
  byId("r-basis").addEventListener("change", basisFields);
  function resetRate() {
    set("r-id", 0); ["r-from", "r-to", "r-rate", "r-km", "r-min", "r-vfrom", "r-vto"].forEach(function (id) { set(id, ""); });
    byId("r-transporter").value = ""; set("r-basis", "per_tonne"); basisFields();
    byId("rate-heading").textContent = "Lane rates";
  }
  function editRate(r) {
    set("r-id", r.id); set("r-transporter", r.transporter); set("r-from", r.origin); set("r-to", r.destination); set("r-basis", r.basis); basisFields();
    set("r-rate", plain(r.ratePaise)); set("r-km", qty(r.distanceKm)); set("r-min", qty(r.minChargeKg)); set("r-vfrom", r.validFrom); set("r-vto", r.validTo);
    byId("rate-heading").textContent = "Correct the " + r.origin + " to " + r.destination + " rate";
    byId("r-from").focus();
  }
  byId("r-new").addEventListener("click", resetRate);
  byId("r-form").addEventListener("submit", function (e) {
    e.preventDefault();
    checked("PUT", "api/rate", { id: Number(val("r-id")) || 0, transporter: val("r-transporter"), origin: val("r-from"), destination: val("r-to"), basis: val("r-basis"),
      rate: val("r-rate"), distanceKm: val("r-km"), minChargeKg: val("r-min"), validFrom: val("r-vfrom"), validTo: val("r-vto") }, resetRate);
  });

  byId("s-form").addEventListener("submit", function (e) {
    e.preventDefault();
    checked("PUT", "api/settings", { lineTolerance: val("s-line"), weightToleranceKg: val("s-weight"), gstTolerance: val("s-gst"), ewayLimit: val("s-eway"), confirmed: byId("s-confirmed").checked });
  });

  basisFields();
  api("GET", "api/state").then(draw).catch(function (e) { flash("Could not load the register: " + e.message, "bad"); });
})();
