(() => {
  'use strict';

  const termEl = document.getElementById('terminal');
  const statusEl = document.getElementById('matrix-status');
  const statusTextEl = document.getElementById('matrix-status-text');
  const reconnectBtn = document.getElementById('matrix-reconnect');

  if (!termEl || typeof window.Terminal !== 'function') {
    return;
  }

  const wsPath = termEl.dataset.wsPath || '/ws';
  const textEncoder = new TextEncoder();
  const colorSchemeQuery = window.matchMedia
    ? window.matchMedia('(prefers-color-scheme: dark)')
    : null;

  const term = new window.Terminal({
    allowProposedApi: true,
    cursorBlink: false,
    macOptionIsMeta: true,
    scrollback: 0,
    convertEol: false,
    fontFamily: '"JetBrains Mono", "Fira Code", "Cascadia Code", Menlo, Monaco, Consolas, monospace',
    fontSize: 14,
  });

  let fitAddon = null;
  if (window.FitAddon && typeof window.FitAddon.FitAddon === 'function') {
    fitAddon = new window.FitAddon.FitAddon();
    term.loadAddon(fitAddon);
  }
  if (window.WebLinksAddon && typeof window.WebLinksAddon.WebLinksAddon === 'function') {
    term.loadAddon(new window.WebLinksAddon.WebLinksAddon());
  }
  if (window.Unicode11Addon && typeof window.Unicode11Addon.Unicode11Addon === 'function') {
    term.loadAddon(new window.Unicode11Addon.Unicode11Addon());
    if (term.unicode) {
      term.unicode.activeVersion = '11';
    }
  }

  term.open(termEl);
  if (fitAddon) {
    fitAddon.fit();
  }

  let ws = null;
  let exited = false;
  let resizeRaf = 0;

  function applyThemePreference(dark) {
    document.documentElement.dataset.theme = dark ? 'dark' : 'light';
  }

  function sendControl(msg) {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(msg));
    }
  }

  function getCellDimensions() {
    try {
      const dims = term._core &&
        term._core._renderService &&
        term._core._renderService.dimensions &&
        term._core._renderService.dimensions.css &&
        term._core._renderService.dimensions.css.cell;
      if (dims) {
        return {
          cellWidth: Math.round(dims.width || 0),
          cellHeight: Math.round(dims.height || 0),
        };
      }
    } catch (_) {
      // Ignore private xterm.js render service access errors across versions.
    }
    return { cellWidth: 0, cellHeight: 0 };
  }

  function sendResize() {
    if (fitAddon) {
      try {
        fitAddon.fit();
      } catch (_) {
        // Ignore transient fit errors while container is hidden.
      }
    }
    const cell = getCellDimensions();
    sendControl({
      type: 'resize',
      cols: term.cols,
      rows: term.rows,
      cellWidth: cell.cellWidth,
      cellHeight: cell.cellHeight,
    });
  }

  function scheduleResize() {
    if (resizeRaf) {
      cancelAnimationFrame(resizeRaf);
    }
    resizeRaf = requestAnimationFrame(() => {
      resizeRaf = 0;
      sendResize();
    });
  }

  function sendTheme(dark) {
    applyThemePreference(dark);
    sendControl({ type: 'theme', dark: Boolean(dark) });
  }

  function showStatus(text) {
    if (statusTextEl) {
      statusTextEl.textContent = text;
    }
    if (statusEl) {
      statusEl.hidden = false;
    }
  }

  function hideStatus() {
    if (statusEl) {
      statusEl.hidden = true;
    }
  }

  function handleControlMessage(raw) {
    let msg;
    try {
      msg = JSON.parse(raw);
    } catch (_) {
      return;
    }
    if (!msg || typeof msg.type !== 'string') {
      return;
    }

    switch (msg.type) {
      case 'title':
        if (typeof msg.title === 'string') {
          document.title = msg.title;
        }
        break;
      case 'clipboard':
        if (typeof msg.text === 'string' && navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(msg.text).catch(() => {});
        }
        break;
      case 'ping':
        sendControl({ type: 'pong' });
        break;
      case 'exit': {
        exited = true;
        const code = typeof msg.code === 'number' ? msg.code : 0;
        const detail = msg.reason ? `${msg.reason} (code ${code})` : `Session ended (code ${code})`;
        showStatus(detail);
        break;
      }
      default:
        break;
    }
  }

  function connect() {
    if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
      return;
    }
    exited = false;
    hideStatus();

    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const wsUrl = `${proto}//${window.location.host}${wsPath}${window.location.search}`;
    const socket = new WebSocket(wsUrl);
    socket.binaryType = 'arraybuffer';
    ws = socket;

    socket.onopen = () => {
      if (ws !== socket) {
        return;
      }
      hideStatus();
      sendResize();
      if (colorSchemeQuery) {
        sendTheme(colorSchemeQuery.matches);
      }
      term.focus();
    };

    socket.onmessage = (event) => {
      if (ws !== socket) {
        return;
      }
      if (typeof event.data === 'string') {
        handleControlMessage(event.data);
        return;
      }
      if (event.data instanceof ArrayBuffer) {
        term.write(new Uint8Array(event.data));
      }
    };

    socket.onclose = (event) => {
      if (ws !== socket) {
        return;
      }
      if (!exited) {
        const reason = event.reason ? `Connection closed: ${event.reason}` : 'Connection closed';
        showStatus(reason);
      }
    };

    socket.onerror = () => {
      if (ws !== socket) {
        return;
      }
      if (!exited) {
        showStatus('WebSocket connection error');
      }
    };
  }

  term.onData((data) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(textEncoder.encode(data));
    }
  });

  term.onBinary((data) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      const bytes = new Uint8Array(data.length);
      for (let i = 0; i < data.length; i++) {
        bytes[i] = data.charCodeAt(i) & 0xff;
      }
      ws.send(bytes);
    }
  });

  if (typeof window.ResizeObserver === 'function') {
    const observer = new window.ResizeObserver(scheduleResize);
    observer.observe(termEl);
  }
  window.addEventListener('resize', scheduleResize);

  if (colorSchemeQuery) {
    applyThemePreference(colorSchemeQuery.matches);
    const onThemeChange = (e) => sendTheme(e.matches);
    if (typeof colorSchemeQuery.addEventListener === 'function') {
      colorSchemeQuery.addEventListener('change', onThemeChange);
    } else if (typeof colorSchemeQuery.addListener === 'function') {
      colorSchemeQuery.addListener(onThemeChange);
    }
  }

  if (reconnectBtn) {
    reconnectBtn.addEventListener('click', () => {
      if (ws) {
        try {
          ws.close();
        } catch (_) {}
        ws = null;
      }
      term.reset();
      connect();
    });
  }

  connect();
})();
