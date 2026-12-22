/**
 * WeKnora embed widget SDK — floating chat launcher.
 *
 * Programmatic:
 *   WeKnora.init({ channel, token, position, primaryColor, title, icon, baseUrl })
 *   WeKnora.open() | close() | toggle() | destroy()
 *   WeKnora.on('ready' | 'error', fn) | off(event, fn)
 *
 * `icon` accepts inline SVG markup or an image URL for the closed launcher;
 * the open-state close glyph is fixed by the SDK. Token endpoint failures are
 * emitted through the `error` event in addition to console logging.
 *
 * Host context & actions (postMessage to iframe):
 *   WeKnora.setContext({ userId, page, ... })
 *     Inject visitor/page context merged into each chat query.
 *   WeKnora.openWithQuery('How do I reset my password?')
 *     Opens the panel (if closed) and sends the query when the iframe is ready.
 *   WeKnora.setLocale('en-US')
 *     Switch embed UI language (zh-CN | zh-TW | en-US | ko-KR | ja-JP | ru-RU).
 *
 * Secure mode (recommended): instead of `token`, pass `tokenEndpoint` — a URL on
 * your own backend that returns { token: "ems_...", expiresIn: 1800 }. Your
 * backend mints that short-lived session token by exchanging the publish token
 * (kept server-side) against POST /api/v1/embed/:channel/exchange. The publish
 * token then never reaches the browser; the widget auto-refreshes before expiry.
 *
 * Legacy script-tag auto-init via data-* attributes on the script element
 * (data-channel + data-token, or data-channel + data-token-endpoint).
 */
(function (global) {
  'use strict';

  var HOST_SOURCE = 'weknora-host';
  var EMBED_SOURCE = 'weknora-embed';
  var POSITIONS = ['bottom-right', 'bottom-left', 'top-right', 'top-left'];
  var DEFAULT_POSITION = 'bottom-right';
  var DEFAULT_COLOR = '#07C05F';
  var DEFAULT_TITLE = 'AI Assistant';
  var DEFAULT_WIDTH = 400;
  var DEFAULT_HEIGHT = 600;
  var MAX_PENDING_QUEUE = 50;

  var instance = null;
  var listeners = {};

  function normalizePosition(pos) {
    if (!pos || POSITIONS.indexOf(pos) < 0) return DEFAULT_POSITION;
    return pos;
  }

  function positionStyles(position, kind) {
    var isLeft = position.indexOf('left') >= 0;
    var isTop = position.indexOf('top') >= 0;
    var horizontal = isLeft ? 'left:24px' : 'right:24px';
    if (kind === 'launcher') {
      return horizontal + ';' + (isTop ? 'top:24px' : 'bottom:24px');
    }
    return horizontal + ';' + (isTop ? 'top:88px' : 'bottom:88px');
  }

  function shallowMerge(base, patch) {
    var out = {};
    var key;
    if (base && typeof base === 'object') {
      for (key in base) {
        if (Object.prototype.hasOwnProperty.call(base, key)) out[key] = base[key];
      }
    }
    if (patch && typeof patch === 'object') {
      for (key in patch) {
        if (Object.prototype.hasOwnProperty.call(patch, key)) out[key] = patch[key];
      }
    }
    return out;
  }

  function emit(event, payload) {
    var handlers = listeners[event];
    if (!handlers) return;
    handlers.slice().forEach(function (fn) {
      try { fn(payload); } catch (e) { console.error('[WeKnora]', e); }
    });
  }

  function createWidget(opts) {
    var channelId = opts.channel || opts.channelId;
    // Insecure mode: a long-lived publish token is embedded in the page.
    var staticToken = opts.token;
    // Secure mode: the page never holds the publish token. Instead it points at
    // an endpoint on the integrator's own backend that mints a short-lived
    // session token (by server-side exchange of the publish token). The widget
    // fetches a fresh token here and refreshes it before expiry.
    var tokenEndpoint = opts.tokenEndpoint || opts.token_endpoint || '';
    if (!channelId || (!staticToken && !tokenEndpoint)) {
      console.warn('[WeKnora] channel and (token or tokenEndpoint) are required');
      return null;
    }

    var currentToken = staticToken || '';
    var tokenInFlight = null;
    var tokenEpoch = 0;
    // Monotonic identity epoch: bumped on explicit identity switch/logout or
    // destroy so queued context/queries for a previous user are never flushed
    // into the next user's session.
    var identityEpoch = 1;
    // Monotonic handshake epoch: correlates provide_token <-> ready messages
    // across identity switches and iframe reloads so late ready events from an
    // obsolete document/session are ignored.
    var handshakeEpoch = 1;
    var tokenDispatchedEpoch = 0;
    var refreshTimer = null;
    var pendingReadyWaiters = [];
    // Event-driven outbound queue flushed in FIFO order upon a matching ready
    // handshake. Each entry is { type, payload, epoch } where epoch === 0 marks
    // non-user-scoped UI preferences (set_locale).
    var pendingQueue = [];
    var lastLocale = '';
    var lastContext = null;

    function settleReadyWaiters(value, targetEpoch) {
      if (!pendingReadyWaiters.length) return;
      var remaining = [];
      var toResolve = [];
      for (var i = 0; i < pendingReadyWaiters.length; i++) {
        var waiter = pendingReadyWaiters[i];
        if (typeof targetEpoch === 'number' && waiter.epoch !== targetEpoch) {
          remaining.push(waiter);
        } else {
          toResolve.push(waiter);
        }
      }
      pendingReadyWaiters = remaining;
      toResolve.forEach(function (waiter) { waiter.resolve(value); });
    }

    function scheduleRefresh(expiresInSec) {
      if (!tokenEndpoint || destroyed) return;
      if (refreshTimer) clearTimeout(refreshTimer);
      var scheduledIdentity = identityEpoch;
      var ttl = Number(expiresInSec) > 0 ? Number(expiresInSec) : 1800;
      // Refresh at ~80% of the lifetime, never sooner than 30s.
      var delayMs = Math.max(Math.floor(ttl * 0.8), 30) * 1000;
      refreshTimer = setTimeout(function () {
        if (destroyed || scheduledIdentity !== identityEpoch) return;
        loadToken(true).then(function (tok) {
          if (tok && !destroyed && scheduledIdentity === identityEpoch) {
            sendTokenToIframe(tok, handshakeEpoch);
          }
        }).catch(function () { /* keep last token; next interaction retries */ });
      }, delayMs);
    }

    function fetchToken(epoch) {
      var req = fetch(tokenEndpoint, {
        method: 'GET',
        credentials: 'include',
        headers: { Accept: 'application/json' },
      })
        .then(function (res) {
          if (!res.ok) throw new Error('token endpoint HTTP ' + res.status);
          return res.json();
        })
        .then(function (data) {
          var d = data || {};
          var inner = d.data || d;
          var tok = inner.token || inner.session_token || '';
          var expiresIn = inner.expiresIn || inner.expires_in || 0;
          if (!tok) throw new Error('token endpoint returned no token');
          if (destroyed || epoch !== tokenEpoch) return '';
          currentToken = tok;
          scheduleRefresh(expiresIn);
          return tok;
        })
        .catch(function (e) {
          if (epoch === tokenEpoch) {
            console.error('[WeKnora] failed to load token', e);
            emit('error', {
              type: 'token',
              channelId: channelId,
              message: e && e.message ? e.message : String(e),
              error: e,
            });
          }
          throw e;
        })
        .then(
          function (tok) { if (tokenInFlight === req) tokenInFlight = null; return tok; },
          function (e) { if (tokenInFlight === req) tokenInFlight = null; throw e; }
        );
      tokenInFlight = req;
      return req;
    }

    // Returns a Promise resolving to a usable token. In static mode this is the
    // embedded publish token. In secure mode it fetches from tokenEndpoint.
    function loadToken(force) {
      if (staticToken) return Promise.resolve(staticToken);
      if (currentToken && !force) return Promise.resolve(currentToken);
      if (!force && tokenInFlight) return tokenInFlight;
      var epoch = force ? ++tokenEpoch : tokenEpoch;
      return fetchToken(epoch);
    }

    var position = normalizePosition(opts.position);
    var primaryColor = opts.primaryColor || opts.primary_color || DEFAULT_COLOR;
    var title = opts.title || DEFAULT_TITLE;
    // Optional closed-state launcher icon: inline SVG markup or an image URL.
    // The open-state close glyph stays owned by the SDK.
    var customIcon = typeof opts.icon === 'string' ? opts.icon.trim() : '';
    if (!customIcon && opts.scriptEl) {
      customIcon = String(opts.scriptEl.getAttribute('data-icon') || '').trim();
    }
    var customIconIsSvg = /^<svg[\s>]/i.test(customIcon);
    var customIconSize = Number(opts.iconSize) > 0 ? Number(opts.iconSize) : 26;
    var baseUrl = (opts.baseUrl || opts.base || '').replace(/\/$/, '');
    if (!baseUrl) {
      var script = document.currentScript;
      if (script && script.src) {
        baseUrl = script.src.replace(/\/weknora-widget\.js.*$/, '');
      } else {
        baseUrl = global.location ? global.location.origin : '';
      }
    }

    var panelWidth = Number(opts.width) > 0 ? Number(opts.width) : DEFAULT_WIDTH;
    var panelHeight = Number(opts.height) > 0 ? Number(opts.height) : DEFAULT_HEIGHT;
    var embedUrl = baseUrl + '/embed/' + encodeURIComponent(channelId);
    var embedOrigin = baseUrl;
    try {
      // Derive the exact origin (scheme + host + port) rather than trusting the
      // raw baseUrl string, so postMessage origin checks are precise.
      embedOrigin = new URL(embedUrl, global.location ? global.location.href : undefined).origin;
    } catch (e) {
      embedOrigin = baseUrl;
    }
    var destroyed = false;
    var panelOpen = false;
    var iframeReady = false;
    var iframeOrigin = '';
    var iframeStarted = false;

    var launcher = document.createElement('button');
    launcher.type = 'button';
    launcher.setAttribute('aria-label', title);
    launcher.style.cssText = [
      'position:fixed',
      'z-index:2147483000',
      'width:56px',
      'height:56px',
      'border-radius:50%',
      'border:none',
      'cursor:pointer',
      'font-size:24px',
      'box-shadow:0 4px 16px rgba(0,0,0,.18)',
      'background:' + primaryColor,
      'color:#fff',
      'opacity:0.92',
      'transition:opacity .2s',
      positionStyles(position, 'launcher'),
    ].join(';');

    function renderLauncherIcon(isOpen) {
      if (isOpen) {
        launcher.textContent = '✕';
        return;
      }
      if (!customIcon) {
        launcher.textContent = '💬';
        return;
      }
      launcher.textContent = '';
      var iconWrap = document.createElement('span');
      iconWrap.setAttribute('aria-hidden', 'true');
      iconWrap.style.cssText = 'display:flex;align-items:center;justify-content:center;width:100%;height:100%;pointer-events:none';
      if (customIconIsSvg) {
        iconWrap.innerHTML = customIcon;
        var svg = iconWrap.firstElementChild;
        if (svg && svg.style) {
          svg.style.width = customIconSize + 'px';
          svg.style.height = customIconSize + 'px';
          svg.style.display = 'block';
        }
      } else {
        var img = document.createElement('img');
        img.src = customIcon;
        img.alt = '';
        img.setAttribute('aria-hidden', 'true');
        img.style.cssText = 'width:' + customIconSize + 'px;height:' + customIconSize + 'px;display:block;object-fit:contain';
        iconWrap.appendChild(img);
      }
      launcher.appendChild(iconWrap);
    }

    renderLauncherIcon(false);

    var panel = document.createElement('div');
    panel.style.cssText = [
      'position:fixed',
      'z-index:2147482999',
      'width:' + panelWidth + 'px',
      'max-width:calc(100vw - 32px)',
      'height:' + panelHeight + 'px',
      'max-height:calc(100vh - 100px)',
      'border-radius:12px',
      'overflow:hidden',
      'box-shadow:0 8px 32px rgba(0,0,0,.2)',
      'display:none',
      'background:#fff',
      positionStyles(position, 'panel'),
    ].join(';');

    var iframe = document.createElement('iframe');
    iframe.style.cssText = 'width:100%;height:100%;border:none';
    iframe.setAttribute('allow', 'clipboard-write');
    var hostOrigin = '';
    try {
      hostOrigin = global.location ? global.location.origin : '';
    } catch (e) { hostOrigin = ''; }
    var crossOriginEmbed = hostOrigin && embedOrigin && hostOrigin !== embedOrigin;
    var sandboxAttr = String(opts.sandbox || opts.sandboxMode || '').trim();
    if (!sandboxAttr && opts.scriptEl) {
      sandboxAttr = String(opts.scriptEl.getAttribute('data-sandbox') || '').trim();
    }
    if (sandboxAttr === 'true' || sandboxAttr === '1') {
      sandboxAttr = 'allow-scripts allow-forms allow-popups allow-modals allow-same-origin';
    }
    if (!sandboxAttr && crossOriginEmbed) {
      sandboxAttr = 'allow-scripts allow-forms allow-popups allow-modals allow-same-origin';
    }
    if (sandboxAttr && sandboxAttr !== 'false' && sandboxAttr !== '0') {
      iframe.setAttribute('sandbox', sandboxAttr);
    }
    iframe.setAttribute('title', title);
    panel.appendChild(iframe);

    function isTrustedOrigin(origin) {
      if (!origin || origin === 'null') return false;
      return origin === embedOrigin;
    }

    function postToIframe(message) {
      if (destroyed || !iframe.contentWindow) return;
      // Always target the known embed origin; never fall back to '*' so the
      // publish token can't leak to an unexpected document.
      iframe.contentWindow.postMessage(message, embedOrigin || '/');
    }

    function sendTokenToIframe(tok, epoch) {
      if (!tok || destroyed || !iframe.contentWindow) return;
      var targetEpoch = typeof epoch === 'number' ? epoch : handshakeEpoch;
      tokenDispatchedEpoch = targetEpoch;
      postToIframe({
        source: HOST_SOURCE,
        type: 'provide_token',
        token: tok,
        channel_id: channelId,
        epoch: targetEpoch,
      });
    }

    function provideToken(expectedHandshakeEpoch) {
      var targetHandshake = typeof expectedHandshakeEpoch === 'number'
        ? expectedHandshakeEpoch
        : handshakeEpoch;
      var expectedIdentity = identityEpoch;
      loadToken(false).then(function (tok) {
        if (!tok || destroyed || targetHandshake !== handshakeEpoch || expectedIdentity !== identityEpoch) {
          return;
        }
        sendTokenToIframe(tok, targetHandshake);
      }).catch(function () { /* already logged; iframe stays awaiting */ });
    }

    function purgeStaleIdentityQueue() {
      pendingQueue = pendingQueue.filter(function (item) {
        return item.epoch === 0;
      });
    }

    function dropPendingQueries() {
      pendingQueue = pendingQueue.filter(function (item) {
        return item.type !== 'open_with_query';
      });
    }

    function requeueStickyStateForReload() {
      var prefix = [];
      var hasLocale = pendingQueue.some(function (item) { return item.type === 'set_locale'; });
      var hasContext = pendingQueue.some(function (item) {
        return item.type === 'set_context' && item.epoch === identityEpoch;
      });
      if (lastLocale && !hasLocale) {
        prefix.push({ type: 'set_locale', payload: { locale: lastLocale }, epoch: 0 });
      }
      if (lastContext && !hasContext) {
        prefix.push({ type: 'set_context', payload: shallowMerge(null, lastContext), epoch: identityEpoch });
      }
      if (prefix.length) {
        pendingQueue = prefix.concat(pendingQueue);
      }
    }

    function refreshToken() {
      if (destroyed) return Promise.resolve('');
      if (!tokenEndpoint) return Promise.resolve(currentToken);
      // Invalidate previous identity synchronously before fetching the next
      // token so logout or SPA account switching never leaves stale chat
      // visible or allows an older in-flight fetch/ready/query to leak.
      var switchEpoch = ++tokenEpoch;
      var nextIdentity = ++identityEpoch;
      var nextHandshake = ++handshakeEpoch;
      currentToken = '';
      tokenInFlight = null;
      tokenDispatchedEpoch = 0;
      lastContext = null;
      purgeStaleIdentityQueue();
      if (refreshTimer) {
        clearTimeout(refreshTimer);
        refreshTimer = null;
      }
      settleReadyWaiters('');
      if (iframeStarted) {
        iframeReady = false;
        postToIframe({
          source: HOST_SOURCE,
          type: 'reset_identity',
          channel_id: channelId,
          epoch: nextHandshake,
        });
      }
      return fetchToken(switchEpoch).then(function (tok) {
        if (
          destroyed
          || switchEpoch !== tokenEpoch
          || nextIdentity !== identityEpoch
          || nextHandshake !== handshakeEpoch
          || !tok
        ) {
          return '';
        }
        if (!iframeStarted || !iframe.contentWindow) return tok;
        return new Promise(function (resolve) {
          pendingReadyWaiters.push({ epoch: nextHandshake, resolve: resolve });
          sendTokenToIframe(tok, nextHandshake);
        });
      });
    }

    function postHostPayload(type, payload) {
      if (destroyed || !iframe.contentWindow) {
        return false;
      }
      postToIframe({ source: HOST_SOURCE, type: type, payload: payload || {} });
      return true;
    }

    function enqueuePending(type, payload) {
      if (type === 'set_locale') {
        for (var i = 0; i < pendingQueue.length; i++) {
          if (pendingQueue[i].type === 'set_locale') {
            pendingQueue[i].payload = { locale: payload.locale };
            return;
          }
        }
        pendingQueue.push({ type: 'set_locale', payload: { locale: payload.locale }, epoch: 0 });
        return;
      }

      if (type === 'set_context') {
        var tail = pendingQueue.length ? pendingQueue[pendingQueue.length - 1] : null;
        if (tail && tail.type === 'set_context' && tail.epoch === identityEpoch) {
          tail.payload = shallowMerge(tail.payload, payload);
          return;
        }
        pendingQueue.push({
          type: 'set_context',
          payload: shallowMerge(null, payload),
          epoch: identityEpoch,
        });
      } else {
        pendingQueue.push({
          type: type,
          payload: shallowMerge(null, payload),
          epoch: identityEpoch,
        });
      }

      while (pendingQueue.length > MAX_PENDING_QUEUE) {
        var dropIndex = -1;
        for (var j = 0; j < pendingQueue.length; j++) {
          if (pendingQueue[j].type === 'open_with_query') {
            dropIndex = j;
            break;
          }
        }
        pendingQueue.splice(dropIndex >= 0 ? dropIndex : 0, 1);
      }
    }

    function dispatchOrQueue(type, payload) {
      if (destroyed) return false;
      if (type === 'set_locale') {
        lastLocale = payload.locale;
      } else if (type === 'set_context') {
        lastContext = shallowMerge(lastContext, payload);
      }
      if (iframeReady && iframe.contentWindow && currentToken && tokenDispatchedEpoch === handshakeEpoch) {
        return postHostPayload(type, payload);
      }
      enqueuePending(type, payload);
      return true;
    }

    function flushPendingQueue() {
      if (destroyed || !iframeReady || !iframe.contentWindow || !currentToken || tokenDispatchedEpoch !== handshakeEpoch) {
        return;
      }
      if (!pendingQueue.length) return;
      var items = pendingQueue.splice(0, pendingQueue.length);
      for (var i = 0; i < items.length; i++) {
        var item = items[i];
        if (item.epoch !== 0 && item.epoch !== identityEpoch) continue;
        if (item.type === 'open_with_query' && !panelOpen) continue;
        postHostPayload(item.type, item.payload);
      }
    }

    function setContext(ctx) {
      if (destroyed) return;
      if (!ctx || typeof ctx !== 'object') {
        console.warn('[WeKnora] setContext expects an object');
        return;
      }
      dispatchOrQueue('set_context', ctx);
    }

    function openWithQuery(query) {
      if (destroyed) return;
      var text = String(query || '').trim();
      if (!text) {
        console.warn('[WeKnora] openWithQuery requires a non-empty query');
        return;
      }
      setOpen(true);
      dispatchOrQueue('open_with_query', { query: text });
    }

    function setLocale(locale) {
      if (destroyed) return;
      var loc = String(locale || '').trim();
      if (!loc) {
        console.warn('[WeKnora] setLocale requires a locale string');
        return;
      }
      dispatchOrQueue('set_locale', { locale: loc });
    }

    function onMessage(e) {
      if (destroyed) return;
      // Only trust messages coming from our own iframe window and origin.
      if (e.source !== iframe.contentWindow) return;
      if (!isTrustedOrigin(e.origin)) return;
      if (!e.data || e.data.source !== EMBED_SOURCE) return;
      if (e.data.channel_id && e.data.channel_id !== channelId) return;

      if (!iframeOrigin) {
        iframeOrigin = e.origin;
      }

      switch (e.data.type) {
        case 'unloading':
          if (iframeReady) {
            // The iframe document started unloading/reloading; mark unready right
            // away so openWithQuery calls before the new document boots are queued.
            iframeReady = false;
            handshakeEpoch++;
            tokenDispatchedEpoch = 0;
            requeueStickyStateForReload();
          }
          break;
        case 'bootstrap_request':
          if (iframeReady) {
            // The iframe document reloaded; invalidate readiness and bump the
            // handshake epoch so any in-flight ready from the previous frame is ignored.
            iframeReady = false;
            handshakeEpoch++;
            tokenDispatchedEpoch = 0;
            requeueStickyStateForReload();
          }
          provideToken(handshakeEpoch);
          break;
        case 'ready': {
          if (!currentToken) break;
          if (tokenDispatchedEpoch !== handshakeEpoch) break;
          var incomingEpoch = typeof e.data.epoch === 'number'
            ? e.data.epoch
            : (typeof e.data.rotation === 'number' ? e.data.rotation : null);
          if (incomingEpoch !== null && incomingEpoch !== handshakeEpoch) break;
          if (e.data.visitor_switched === true) {
            // Silent auto-refresh switched visitors in the iframe; drop the
            // previous visitor's sticky host context so future reloads cannot replay it.
            lastContext = null;
            pendingQueue = pendingQueue.filter(function (item) {
              return item.type === 'set_locale';
            });
          }
          iframeReady = true;
          launcher.style.opacity = '1';
          settleReadyWaiters(currentToken, handshakeEpoch);
          flushPendingQueue();
          emit('ready', { channelId: channelId });
          break;
        }
        case 'message_sent':
          emit('message_sent', {
            channelId: channelId,
            sessionId: e.data.session_id,
            query: e.data.query,
          });
          break;
        case 'message_received':
          emit('message_received', {
            channelId: channelId,
            sessionId: e.data.session_id,
            content: e.data.content,
          });
          break;
        default:
          break;
      }
    }

    function setOpen(next) {
      if (destroyed) return;
      panelOpen = !!next;
      if (panelOpen && !iframeStarted) {
        iframeStarted = true;
        iframe.src = embedUrl;
      }
      if (!panelOpen) {
        // Closing the panel cancels unsubmitted openWithQuery items on both
        // the host queue and any buffered iframe queue waiting on history load.
        dropPendingQueries();
        if (iframeReady && iframe.contentWindow) {
          postToIframe({
            source: HOST_SOURCE,
            type: 'cancel_pending_queries',
            channel_id: channelId,
          });
        }
      }
      panel.style.display = panelOpen ? 'block' : 'none';
      renderLauncherIcon(panelOpen);
      if (panelOpen) {
        emit('open', { channelId: channelId });
      } else {
        emit('close', { channelId: channelId });
      }
    }

    function open() { setOpen(true); }
    function close() { setOpen(false); }
    function toggle() { setOpen(!panelOpen); }

    function destroy() {
      if (destroyed) return;
      destroyed = true;
      tokenEpoch++;
      identityEpoch++;
      handshakeEpoch++;
      tokenDispatchedEpoch = 0;
      iframeReady = false;
      currentToken = '';
      tokenInFlight = null;
      pendingQueue = [];
      lastLocale = '';
      lastContext = null;
      settleReadyWaiters('');
      if (refreshTimer) {
        clearTimeout(refreshTimer);
        refreshTimer = null;
      }
      global.removeEventListener('message', onMessage);
      if (launcher.parentNode) launcher.parentNode.removeChild(launcher);
      if (panel.parentNode) panel.parentNode.removeChild(panel);
      listeners = {};
      if (instance === widget) instance = null;
    }

    launcher.addEventListener('click', toggle);
    iframe.addEventListener('load', function () {
      // Appending an iframe without src may still dispatch an about:blank load
      // event. Do not fetch or provide credentials until the user opens it.
      if (!iframeStarted || destroyed) return;
      // The embed page lives at embedOrigin; we cannot (and need not) read the
      // cross-origin contentWindow.location. Re-provide the token only if the
      // iframe has not already completed its bootstrap handshake.
      iframeOrigin = embedOrigin;
      if (!iframeReady) {
        provideToken(handshakeEpoch);
      }
    });

    document.body.appendChild(launcher);
    document.body.appendChild(panel);
    global.addEventListener('message', onMessage);

    var widget = {
      open: open,
      close: close,
      toggle: toggle,
      destroy: destroy,
      isOpen: function () { return panelOpen; },
      isReady: function () { return iframeReady; },
      setContext: setContext,
      openWithQuery: openWithQuery,
      setLocale: setLocale,
      refreshToken: refreshToken,
    };

    return widget;
  }

  var api = {
    init: function (opts) {
      if (instance) instance.destroy();
      instance = createWidget(opts || {});
      return instance;
    },
    open: function () { if (instance) instance.open(); },
    close: function () { if (instance) instance.close(); },
    toggle: function () { if (instance) instance.toggle(); },
    destroy: function () { if (instance) instance.destroy(); },
    on: function (event, handler) {
      if (!handler || typeof handler !== 'function') return;
      if (!listeners[event]) listeners[event] = [];
      listeners[event].push(handler);
    },
    off: function (event, handler) {
      if (!listeners[event]) return;
      if (!handler) {
        delete listeners[event];
        return;
      }
      listeners[event] = listeners[event].filter(function (fn) { return fn !== handler; });
    },
    setContext: function (ctx) { if (instance) instance.setContext(ctx); },
    openWithQuery: function (query) { if (instance) instance.openWithQuery(query); },
    setLocale: function (locale) { if (instance) instance.setLocale(locale); },
    refreshToken: function () { return instance ? instance.refreshToken() : Promise.resolve(''); },
  };

  global.WeKnora = api;

  var legacyScript = document.currentScript;
  if (legacyScript) {
    var legacyChannel = legacyScript.getAttribute('data-channel');
    var legacyToken = legacyScript.getAttribute('data-token');
    var legacyTokenEndpoint = legacyScript.getAttribute('data-token-endpoint');
    if (legacyChannel && (legacyToken || legacyTokenEndpoint)) {
      api.init({
        channel: legacyChannel,
        token: legacyToken,
        tokenEndpoint: legacyTokenEndpoint,
        scriptEl: legacyScript,
        position: legacyScript.getAttribute('data-position'),
        primaryColor: legacyScript.getAttribute('data-primary-color'),
        title: legacyScript.getAttribute('data-title'),
        icon: legacyScript.getAttribute('data-icon'),
        baseUrl: legacyScript.getAttribute('data-base-url'),
        width: legacyScript.getAttribute('data-width'),
        height: legacyScript.getAttribute('data-height'),
      });
    }
  }
})(typeof window !== 'undefined' ? window : this);
