(function () {
  "use strict";

  var bucketId = document.body.dataset.bucket;
  var baseURL  = document.body.dataset.base;

  var listEl    = document.getElementById("reqList");
  var emptyEl   = document.getElementById("reqEmpty");
  var inspector = document.getElementById("inspector");
  var statusEl  = document.getElementById("vStatus");
  var countEl   = document.getElementById("vCount");
  var toast     = document.getElementById("toast");
  var requests  = []; // newest first
  var selectedId = null;

  function setConnection(state) {
    statusEl.setAttribute("data-connection", state);
    statusEl.querySelector(".status-text").textContent =
      state === "live" ? "Ao vivo" :
      state === "connecting" ? "Conectando..." :
      "Reconectando...";
  }

  function toastMsg(msg) {
    toast.textContent = msg;
    toast.classList.add("show");
    clearTimeout(toastMsg._t);
    toastMsg._t = setTimeout(function () { toast.classList.remove("show"); }, 1800);
  }

  function fmtTime(iso) {
    var d = new Date(iso);
    var pad = function (n) { return String(n).padStart(2, "0"); };
    return pad(d.getHours()) + ":" + pad(d.getMinutes()) + ":" + pad(d.getSeconds());
  }

  function escapeHTML(s) {
    return String(s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  function highlightJSON(json) {
    // Tokens-only highlighter using a single regex pass.
    return escapeHTML(json).replace(
      /("(\\u[a-fA-F0-9]{4}|\\[^u]|[^\\"])*"(?:\s*:)?|\b(true|false|null)\b|-?\d+(\.\d+)?([eE][+\-]?\d+)?)/g,
      function (m) {
        var cls = "tok-number";
        if (/^"/.test(m)) {
          cls = /:$/.test(m) ? "tok-key" : "tok-string";
        } else if (/true|false/.test(m)) {
          cls = "tok-bool";
        } else if (/null/.test(m)) {
          cls = "tok-null";
        }
        return '<span class="' + cls + '">' + m + "</span>";
      }
    );
  }

  function tryPretty(body) {
    if (!body) return null;
    try {
      var parsed = JSON.parse(body);
      return JSON.stringify(parsed, null, 2);
    } catch (_) { return null; }
  }

  function renderList() {
    if (!requests.length) {
      listEl.hidden = true;
      emptyEl.hidden = false;
      return;
    }
    emptyEl.hidden = true;
    listEl.hidden = false;
    listEl.innerHTML = requests.map(function (r) {
      var path = r.path || "/";
      return '<li data-id="' + r.id + '" aria-selected="' + (r.id === selectedId) + '" tabindex="0">' +
        '<span class="method method-' + r.method + '">' + escapeHTML(r.method) + '</span>' +
        '<span class="req-path" title="' + escapeHTML(path) + '">' + escapeHTML(path) + '</span>' +
        '<span class="req-ts">' + fmtTime(r.received_at) + '</span>' +
      '</li>';
    }).join("");
  }

  function renderInspector() {
    var req = requests.find(function (r) { return r.id === selectedId; });
    if (!req) {
      inspector.innerHTML = '<div class="inspector-empty">Selecione um request à esquerda pra ver os detalhes</div>';
      return;
    }

    var headerRows = Object.keys(req.headers).sort().map(function (k) {
      return "<tr><th>" + escapeHTML(k) + "</th><td>" + escapeHTML(req.headers[k].join(", ")) + "</td></tr>";
    }).join("");

    var pretty = tryPretty(req.body);
    var isJSON = pretty !== null;
    var bodyFormatted = isJSON ? highlightJSON(pretty) : escapeHTML(req.body || "");

    var bodyHTML = req.body === "" ?
      '<div class="body-box"><p class="body-empty">Sem corpo (body vazio)</p></div>' :
      '<div class="body-box"><pre id="bodyPre">' + bodyFormatted + '</pre></div>';

    var toggle = isJSON ?
      '<div class="format-toggle" role="group">' +
        '<button type="button" data-fmt="pretty" aria-pressed="true">JSON</button>' +
        '<button type="button" data-fmt="raw" aria-pressed="false">Raw</button>' +
      '</div>' : '';

    inspector.innerHTML =
      '<div class="insp-head">' +
        '<span class="method method-' + req.method + '">' + escapeHTML(req.method) + '</span>' +
        '<span class="path">' + escapeHTML(req.path || "/") + (req.query ? "?" + escapeHTML(req.query) : "") + '</span>' +
        '<span class="insp-meta">' +
          '<span>IP: <b>' + escapeHTML(req.remote_ip) + '</b></span>' +
          '<span>Recebido às <b>' + fmtTime(req.received_at) + '</b></span>' +
          '<span>Body: <b>' + req.body_size + ' B</b>' + (req.truncated ? " (truncado)" : "") + '</span>' +
        '</span>' +
      '</div>' +
      '<div class="insp-section">' +
        '<h3>Headers (' + Object.keys(req.headers).length + ')</h3>' +
        '<table class="headers-table"><tbody>' + headerRows + '</tbody></table>' +
      '</div>' +
      '<div class="insp-section">' +
        '<div class="body-actions">' +
          '<h3>Body</h3>' +
          toggle +
        '</div>' +
        bodyHTML +
      '</div>';

    if (isJSON) {
      inspector.querySelectorAll(".format-toggle button").forEach(function (btn) {
        btn.addEventListener("click", function () {
          var mode = btn.dataset.fmt;
          inspector.querySelectorAll(".format-toggle button").forEach(function (b) {
            b.setAttribute("aria-pressed", b === btn ? "true" : "false");
          });
          var pre = document.getElementById("bodyPre");
          pre.innerHTML = mode === "raw" ? escapeHTML(req.body) : highlightJSON(pretty);
        });
      });
    }
  }

  function updateCount() {
    countEl.textContent = requests.length;
  }

  function addRequest(req) {
    // Dedup: a resync pode trazer um request que já vimos via SSE.
    if (requests.some(function (r) { return r.id === req.id; })) return;
    requests.unshift(req);
    if (requests.length > 100) requests.length = 100;
    if (!selectedId) selectedId = req.id;
    renderList();
    renderInspector();
    updateCount();
  }

  function resync() {
    // Re-busca a lista completa. Usado no load inicial e em cada reconexão
    // da SSE: se o stream caiu, o que chegou no meio aparece aqui.
    return fetch(baseURL + "/b/" + bucketId + "/requests")
      .then(function (r) { return r.ok ? r.json() : []; })
      .then(function (data) {
        var current = new Set(requests.map(function (r) { return r.id; }));
        var newOnes = (data || []).filter(function (r) { return !current.has(r.id); });
        if (!newOnes.length) return;
        // Server devolve newest first; prepend sem perder ordem.
        requests = newOnes.concat(requests).slice(0, 100);
        if (!selectedId && requests.length) selectedId = requests[0].id;
        renderList(); renderInspector(); updateCount();
      });
  }

  // --- event wiring ---

  listEl.addEventListener("click", function (e) {
    var li = e.target.closest("li[data-id]");
    if (!li) return;
    selectedId = li.dataset.id;
    listEl.querySelectorAll("li").forEach(function (el) {
      el.setAttribute("aria-selected", el.dataset.id === selectedId);
    });
    renderInspector();
  });

  // Copy URL
  var copyBtn = document.getElementById("copyUrlBtn");
  if (copyBtn) {
    copyBtn.addEventListener("click", function () {
      var url = document.getElementById("endpointUrl").value;
      navigator.clipboard.writeText(url).then(
        function () { toastMsg("URL copiada"); },
        function () { toastMsg("Não deu pra copiar"); }
      );
    });
  }

  // Clear requests
  var clearBtn = document.getElementById("clearBtn");
  if (clearBtn) {
    clearBtn.addEventListener("click", function () {
      if (!requests.length) return;
      if (!confirm("Apagar todas as requests deste endpoint?")) return;
      fetch(baseURL + "/b/" + bucketId + "/clear", { method: "POST" })
        .then(function () {
          requests = []; selectedId = null;
          renderList(); renderInspector(); updateCount();
          toastMsg("Requests apagadas");
        });
    });
  }

  // Delete bucket
  var delBtn = document.getElementById("deleteBtn");
  if (delBtn) {
    delBtn.addEventListener("click", function () {
      if (!confirm("Apagar este endpoint? A URL deixa de funcionar imediatamente.")) return;
      fetch(baseURL + "/b/" + bucketId, { method: "DELETE" })
        .then(function () { window.location.href = "/"; });
    });
  }

  // --- initial load + SSE ---

  setConnection("connecting");
  resync();

  function connectSSE() {
    var es = new EventSource(baseURL + "/b/" + bucketId + "/stream");
    es.onopen = function () {
      setConnection("live");
      // Depois de (re)conectar, re-busca o que pode ter chegado durante a janela
      // em que o stream estava fechado. Dedup em addRequest evita duplicatas.
      resync();
    };
    es.addEventListener("request", function (ev) {
      try { addRequest(JSON.parse(ev.data)); } catch (_) {}
    });
    es.addEventListener("closed", function () {
      setConnection("down");
      es.close();
      inspector.innerHTML = '<div class="inspector-empty">Esse endpoint expirou. <a href="/">Criar um novo →</a></div>';
    });
    es.onerror = function () {
      setConnection("connecting");
      // EventSource retries automatically; o resync no próximo onopen cobre o gap.
    };
  }
  connectSSE();
})();
