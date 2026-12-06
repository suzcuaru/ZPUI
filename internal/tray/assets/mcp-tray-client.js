/* mcp-tray-client.js — MCP-режим для панели трея (тонкий клиент ZPUI-Tray.exe).
 *
 * Режимы панели:
 *   - host-push: панель открыта внутри ZPUI (WebView2 c window.chrome.webview) —
 *     состояние пушит хост, этот скрипт НЕ вмешивается.
 *   - mcp: отдельный процесс (ZPUI-Tray.exe) — здесь этот скрипт сам опрашивает
 *     MCP-сервер ZPUI и раздаёт действия.
 *
 * Подключение (go-агент в index.html):
 *   <script src="mcp-tray-client.js"></script>
 * Скрипт сам определяет режим и в mcp-режиме стартует цикл опроса.
 *
 * Контракт с панелью:
 *   window.__panel.apply(state)    — применить состояние (тот же объект, что
 *                                    пушит хост; tray_get_state отдаёт тот же
 *                                    JSON — трансформация не нужна);
 *   window.__panel.offline?.()     — опционально: MCP недоступен (ZPUI закрыт);
 *   window.__trayMcp.action(name, arg) — действие из панели: уходит в
 *                                    tool tray_action с arguments {name, arg};
 *   window.__trayMcp.mode()        — 'host' | 'mcp';
 *   window.__trayMcp.getState()    — разовый опрос (Promise состояния | null).
 *
 * Конфигурация точки MCP (приоритет: query ?mcpPort=&mcpToken= →
 * window.__TRAY_MCP = {port, token} → дефолты). ВАЖНО: MCP требует Bearer-ключ
 * (32 hex) — cmd/trayapp должен пробросить токен одним из этих способов.
 * Дефолт порта 8930; сервер мог сдвинуть порт — передавайте актуальный.
 * Панель Tray.exe грузится через Wails, а там window.chrome.webview ЕСТЬ
 * (им пользуется IPC самого Wails) — поэтому Tray.exe пробрасывает ещё и
 * mode:'mcp' в window.__TRAY_MCP: явное указание режима старше детекта.
 *
 * Офлайн/бэкофф: неуспешный цикл увеличивает паузу 200мс → ×1.6 → до 5с
 * (успех сбрасывает на 200мс); переходы online/offline диспатчатся панельным
 * колбэкам и событию document 'traymcp-status'.
 */
(function () {
  'use strict';

  if (window.__trayMcpLoaded) return;
  window.__trayMcpLoaded = true;

  var POLL_MS = 200;
  var POLL_MAX = 5000;
  var POLL_FACTOR = 1.6;

  function queryParam(name) {
    try {
      return new URLSearchParams(window.location.search).get(name);
    } catch (e) {
      return null;
    }
  }

  var cfg = window.__TRAY_MCP || {};
  var PORT = parseInt(queryParam('mcpPort') || cfg.port || 8930, 10) || 8930;
  var TOKEN = queryParam('mcpToken') || cfg.token || '';
  var ENDPOINT = 'http://127.0.0.1:' + PORT + '/mcp';

  // Явная подсказка режима (window.__TRAY_MCP.mode) старше детекта: в Wails-
  // хосте Tray.exe window.chrome.webview есть, как и в host-режиме ZPUI.
  var isHost = cfg.mode !== 'mcp' && !!(window.chrome && window.chrome.webview);
  var nextId = 1;
  var timer = null;
  var delay = POLL_MS;
  var online = null; // null = ещё не определяли
  var statusCbs = [];

  function emitStatus(st) {
    if (st === online) return;
    online = st;
    for (var i = 0; i < statusCbs.length; i++) {
      try { statusCbs[i](st); } catch (e) { /* панельный колбэк не роняет цикл */ }
    }
    try { document.dispatchEvent(new CustomEvent('traymcp-status', { detail: { status: st } })); } catch (e) {}
  }

  function rpc(method, params) {
    // MCP: stateless JSON-RPC 2.0 (Mcp-Session-Id не используется), Bearer-ключ
    // обязателен; ответ может прийти и SSE-Event'ом — читаем как текст и
    // вытаскиваем data:-строку, если это не чистый JSON.
    var body = JSON.stringify({ jsonrpc: '2.0', id: nextId++, method: method, params: params });
    var headers = { 'Content-Type': 'application/json' };
    if (TOKEN) headers.Authorization = 'Bearer ' + TOKEN;
    return fetch(ENDPOINT, { method: 'POST', headers: headers, body: body }).then(function (res) {
      if (!res.ok) throw new Error('mcp http ' + res.status);
      return res.text();
    }).then(function (text) {
      var payload = text;
      if (text.charAt(0) !== '{') {
        var m = text.match(/data:(.*)/);
        if (!m) throw new Error('mcp: пустой ответ');
        payload = m[1];
      }
      var msg = JSON.parse(payload);
      if (msg.error) throw new Error(msg.error.message || 'mcp rpc error');
      return msg.result;
    });
  }

  function extractState(result) {
    // tools/call отдаёт content[]; tray_get_state кладёт JSON состояния в
    // первый text-блок — разворачиваем в объект для __panel.apply.
    if (!result) return null;
    if (result.content && result.content.length > 0 && typeof result.content[0].text === 'string') {
      try { return JSON.parse(result.content[0].text); } catch (e) { return result; }
    }
    return result;
  }

  function callTool(name, args) {
    return rpc('tools/call', { name: name, arguments: args || {} });
  }

  function getState() {
    return callTool('tray_get_state').then(extractState).catch(function () { return null; });
  }

  function applyState(st) {
    if (!st) return false;
    if (window.__panel && typeof window.__panel.apply === 'function') {
      window.__panel.apply(st);
      return true;
    }
    return false;
  }

  function loop() {
    if (isHost) return;
    callTool('tray_get_state').then(function (result) {
      var st = extractState(result);
      applyState(st);
      emitStatus('online');
      delay = POLL_MS;
      timer = window.setTimeout(loop, delay);
    }).catch(function () {
      // Офлайн (ZPUI закрыт / ключ сменили): панель сама решает, как показать.
      emitStatus('offline');
      if (window.__panel && typeof window.__panel.offline === 'function') {
        try { window.__panel.offline(); } catch (e) {}
      }
      delay = Math.min(POLL_MAX, Math.round(delay * POLL_FACTOR));
      timer = window.setTimeout(loop, delay);
    });
  }

  window.__trayMcp = {
    mode: function () { return isHost ? 'host' : 'mcp'; },
    endpoint: function () { return ENDPOINT; },
    onStatus: function (cb) {
      if (typeof cb === 'function') statusCbs.push(cb);
      if (online !== null) cb(online);
    },
    getState: getState,
    action: function (name, arg) {
      var args = { name: String(name || '') };
      if (arg !== undefined) args.arg = arg;
      return callTool('tray_action', args).then(extractState);
    },
    stop: function () {
      if (timer) { window.clearTimeout(timer); timer = null; }
    },
  };

  if (!isHost) {
    timer = window.setTimeout(loop, POLL_MS);
  }
})();
