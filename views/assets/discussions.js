(() => {
  const prefix = 'ticketopia:discussion:';
  const initialized = new WeakSet();
  const memory = new Map();
  const attempts = new WeakMap();
  const confirmedForms = new WeakSet();
  const labels = new WeakMap();
  const motionOK = () => matchMedia('(prefers-reduced-motion: no-preference)').matches;
  // Mirrors the easing helper in app.js.
  const easing = name => getComputedStyle(document.documentElement).getPropertyValue(`--ease-${name}`).trim() || 'ease-out';
  // Briefly highlights a post the reader was just taken to (CSS animates it).
  const arrive = post => {
    if (!post || !motionOK()) return;
    post.removeAttribute('data-arrived');
    void post.offsetWidth;
    post.setAttribute('data-arrived', '');
    post.addEventListener('animationend', () => post.removeAttribute('data-arrived'), {once: true});
  };
  // Mirrors acknowledge in app.js: rolls a confirmed Helpful count into place.
  const acknowledge = (button, action) => {
    if (!button) return;
    button.dataset.acknowledged = action === 'helpful' ? 'up' : 'down';
    button.addEventListener('animationend', () => delete button.dataset.acknowledged, {once: true});
  };
  // Mirrors app.js: a write still pending after 300ms swaps the submitter's
  // label for a same-size ring (styled in app.css).
  const showPending = button => {
    const timer = setTimeout(() => { button.dataset.pending = ''; }, 300);
    return () => { clearTimeout(timer); delete button.dataset.pending; };
  };
  // On desktop Discover the event preview scrolls on its own beside the
  // results. Moving within it must scroll only the panel: native focus
  // scrolling also moves the document whenever the panel can't center the
  // target. The event page and phones keep normal document scrolling.
  const panelScroller = element => {
    const context = element?.closest('#event-context');
    return context && context.scrollHeight > context.clientHeight && getComputedStyle(context).overflowY === 'auto' ? context : null;
  };
  const scrollBlock = (element, delta) => {
    const context = panelScroller(element);
    if (context) context.scrollTop += delta;
    else window.scrollBy(0, delta);
  };
  const focusInView = element => {
    if (!element) return;
    const context = panelScroller(element);
    if (!context) { element.focus(); return; }
    element.focus({preventScroll: true});
    const rect = element.getBoundingClientRect();
    const frame = context.getBoundingClientRect();
    const top = Math.max(frame.top, 0), bottom = Math.min(frame.bottom, innerHeight);
    const delta = rect.top < top ? rect.top - top : rect.bottom > bottom ? Math.min(rect.bottom - bottom, rect.top - top) : 0;
    if (delta) context.scrollTop += delta;
  };
  const uncertain = 'This post may already be published. Your draft and reply target are kept. Retry this unchanged draft to confirm it without posting twice.';
  function load(key) {
    if (memory.has(key)) return memory.get(key);
    try { return JSON.parse(sessionStorage.getItem(key)); } catch (_) { return null; }
  }
  // Page memory updates on every keystroke; browser storage is written at most
  // every 400ms while typing and flushed when the page is hidden or left.
  const unsaved = new Map();
  let persistTimer = 0;
  function persist() {
    clearTimeout(persistTimer); persistTimer = 0;
    for (const [key, value] of unsaved) {
      try { sessionStorage.setItem(key, JSON.stringify(value)); } catch (_) { /* In-page drafting still works. */ }
    }
    unsaved.clear();
  }
  function store(form, value, later) {
    const key = prefix + form.dataset.discussionDraft;
    memory.set(key, value); unsaved.set(key, value);
    if (!later) persist();
    else if (!persistTimer) persistTimer = setTimeout(persist, 400);
  }
  function clear(form) {
    const key = prefix + form.dataset.discussionDraft;
    memory.set(key, null); unsaved.delete(key);
    try { sessionStorage.removeItem(key); } catch (_) {}
  }
  function feedback(form, message) {
    const status = form.querySelector('[data-composer-status]');
    // The region stays present (empty when quiet) so new messages are announced.
    if (status) status.textContent = message;
  }
  function sync(form) {
    const attempt = attempts.get(form);
    // Read-only retains focus and selection/copy while pending; keyboard behavior
    // still depends on the phone/browser and needs physical-device verification.
    form.elements.body.readOnly = Boolean(attempt) || form.dataset.pending === 'true';
    const discard = form.querySelector('[data-discussion-discard]');
    const submit = form.querySelector('button[type="submit"]');
    if (submit) {
      if (!labels.has(submit)) labels.set(submit, submit.textContent);
      submit.textContent = attempt?.uncertain ? 'Retry unchanged contribution' : labels.get(submit);
    }
    const dirty = form.elements.post_id.value ? form.elements.body.value !== form.elements.body.defaultValue : Boolean(form.elements.body.value);
    if (discard) discard.hidden = Boolean(attempt) || form.dataset.pending === 'true' || !dirty;
    // Starters only help an empty field; they never publish anything.
    const starters = form.querySelector('[data-composer-starters]');
    if (starters) starters.hidden = Boolean(form.elements.body.value) || form.elements.body.readOnly;
  }
  function saveDraft(form, later) {
    if (!form.isConnected || !form.dataset.discussionDraft || confirmedForms.has(form)) return;
    const attempt = attempts.get(form);
    if (form.elements.post_id.value && form.elements.body.value === form.elements.body.defaultValue) {
      clear(form); sync(form); return;
    }
    store(form, {body: form.elements.body.value, key: form.elements.idempotency_key.value, parent: form.elements.parent_id.value, attempt}, later);
    sync(form);
  }
  function save(form) { saveDraft(form, false); }
  function restore() {
    document.querySelectorAll('[data-discussion-draft]').forEach(form => {
      if (initialized.has(form)) return;
      initialized.add(form);
      const draft = load(prefix + form.dataset.discussionDraft);
      if (draft && typeof draft.body === 'string' && draft.body.length <= 16000) {
        form.elements.body.value = draft.body;
        if (/^[A-Za-z0-9_-]{16,128}$/.test(draft.key)) form.elements.idempotency_key.value = draft.key;
        if (draft.body && draft.body !== form.elements.body.defaultValue) feedback(form, 'Draft restored for this contribution. Nothing is published until you submit.');
        // Never restore a retry into a different target or edit action.
        if (draft.attempt && draft.attempt.action === 'create' && !form.elements.post_id.value && draft.parent === form.elements.parent_id.value && draft.attempt.parent_id === draft.parent && draft.attempt.body === draft.body && draft.attempt.idempotency_key === draft.key) {
          attempts.set(form, {...draft.attempt, uncertain: true});
          feedback(form, uncertain);
        }
      }
      sync(form);
    });
    scheduleLive();
  }
  // Live replies (PRODUCT.md, approved 2026-11-22). While the viewer takes part
  // in an open conversation and its tab is visible, check for other people's
  // new replies: every ten seconds while active, every thirty after two idle
  // minutes, and not at all after ten idle minutes or while hidden. Any
  // interaction resumes checking. Each check lists replies from just before
  // the page's as_of; those already on the page are skipped by ID.
  const IDLE_SLOW = 2 * 60000, IDLE_STOP = 10 * 60000, CHECK_TIMEOUT = 10000;
  const live = {timer: 0, active: Date.now(), request: null, element: null, announced: 0, notBefore: 0, writing: ''};
  const liveElement = () => document.querySelector('[data-live-replies]');
  // Typing in a conversation's composer counts as taking part, and survives
  // that conversation refreshing; another conversation starts over.
  const liveTaking = element => element.hasAttribute('data-live-engaged') || live.writing === element.dataset.liveReplies;
  function stopLive() {
    clearTimeout(live.timer); live.timer = 0;
    live.request?.abort(); live.request = null;
  }
  function scheduleLive(delay) {
    const element = liveElement();
    if (element !== live.element) {
      // A refreshed or different conversation: drop the old one's check and count.
      live.request?.abort(); live.request = null;
      live.element = element; live.announced = 0;
    }
    clearTimeout(live.timer); live.timer = 0;
    if (!element || document.hidden || live.request || !liveTaking(element)) return;
    const idle = Date.now() - live.active;
    if (idle > IDLE_STOP) return;
    // Jitter spreads many open conversations across each interval; a server's
    // Retry-After holds however the check was rescheduled.
    const pace = (idle > IDLE_SLOW ? 30000 : 10000) * (0.8 + Math.random() * 0.4);
    const wait = Math.max(delay ?? pace, live.notBefore - Date.now(), 0);
    live.timer = setTimeout(checkLive, wait);
  }
  async function checkLive() {
    live.timer = 0;
    const element = liveElement();
    // Recheck everything that may have changed while waiting.
    if (!element || element !== live.element || document.hidden || !liveTaking(element) || Date.now() - live.active > IDLE_STOP || live.request) return;
    const controller = live.request = new AbortController();
    const timeout = setTimeout(() => controller.abort(), CHECK_TIMEOUT);
    const url = new URL(element.dataset.liveReplies, location.origin);
    url.searchParams.set('since', element.dataset.liveSince);
    let retry;
    try {
      const response = await fetch(url, {credentials: 'same-origin', headers: {Accept: 'application/json'}, signal: controller.signal});
      if ([400, 401, 403, 404].includes(response.status)) {
        // Signed out, a stale page or a gone thread: stop; reloading still works.
        element.removeAttribute('data-live-replies');
        showNewReplies(element, null);
        return;
      }
      if (response.status === 429 || response.status >= 500) {
        retry = 1000 * Math.max(15, Number(response.headers.get('Retry-After')) || 30);
        live.notBefore = Date.now() + retry;
      } else {
        const result = await response.json();
        if (element.isConnected && Array.isArray(result.replies) && Array.isArray(result.recent)) showNewReplies(element, result);
      }
    } catch (_) {
      // A timeout, an abort for a refreshed conversation or a network failure.
      if (!element.isConnected || element !== liveElement()) return;
      retry = 30000;
    } finally {
      clearTimeout(timeout);
      if (live.request === controller) live.request = null;
    }
    if (element.isConnected) scheduleLive(retry);
  }
  // Shows, updates or (with no unseen replies) withdraws the control.
  function showNewReplies(element, result) {
    const link = element.querySelector('[data-live-replies-show]');
    // Recent replies (the overlap before as_of) may already be on the page;
    // later ones can't be, but are checked the same way.
    const unseen = [...(result?.recent || []), ...(result?.replies || [])].filter(reply => !document.getElementById('post-' + reply.id));
    const status = element.querySelector('[data-live-replies-status]');
    if (unseen.length === 0) {
      link.hidden = true;
      if (live.announced) { live.announced = 0; status.textContent = ''; }
      return;
    }
    const count = unseen.length + (result.more ? '+' : '');
    // The replies from the oldest unseen one, selected: a fresh read holding
    // it and those after it, whose as_of moves past what this offered.
    // reply_to keeps the draft's target.
    const target = new URL(element.dataset.liveThread, location.origin);
    target.searchParams.delete('cursor');
    target.searchParams.set('from', unseen[0].id);
    target.searchParams.set('post_id', unseen[0].id);
    target.hash = 'post-' + unseen[0].id;
    link.href = target.pathname + target.search + target.hash;
    element.querySelector('[data-live-replies-label]').textContent = unseen.length === 1 && !result.more ? 'Show 1 new reply' : `Show ${count} new replies`;
    link.hidden = false;
    if (count !== live.announced) {
      live.announced = count;
      status.textContent = unseen.length === 1 && !result.more ? '1 new reply in this conversation' : `${count} new replies in this conversation`;
    }
  }
  const liveActivity = event => {
    live.active = Date.now();
    const element = liveElement();
    if (!element) return;
    if (event.type === 'input' && event.target.closest?.('[data-discussion-draft]') && live.writing !== element.dataset.liveReplies) {
      live.writing = element.dataset.liveReplies;
      scheduleLive();
    } else if (!live.timer && !live.request) scheduleLive();
  };
  // Captured, so scrolling Discover's event panel counts as well as the page.
  for (const type of ['pointerdown', 'keydown', 'input', 'scroll']) document.addEventListener(type, liveActivity, {capture: true, passive: true});
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) stopLive();
    else { live.active = Date.now(); scheduleLive(500); }
  });
  window.addEventListener('pagehide', stopLive);
  document.addEventListener('input', event => {
    const form = event.target.closest('[data-discussion-draft]');
    if (form) { confirmedForms.delete(form); saveDraft(form, true); keepComposerVisible(); }
  });
  document.addEventListener('visibilitychange', () => { if (document.hidden) persist(); });
  // A starter fills the empty field with editable text and moves focus there,
  // as typing would; the input event saves it like any other draft.
  document.addEventListener('click', event => {
    const starter = event.target.closest('[data-composer-starter]');
    if (!starter) return;
    const form = starter.closest('[data-discussion-draft]');
    if (!form || form.elements.body.value || form.elements.body.readOnly) return;
    form.elements.body.value = starter.dataset.composerStarter;
    form.elements.body.focus();
    form.elements.body.setSelectionRange(form.elements.body.value.length, form.elements.body.value.length);
    form.elements.body.dispatchEvent(new Event('input', {bubbles: true}));
  });
  document.addEventListener('click', event => {
    const button = event.target.closest('[data-discard-draft]');
    if (!button) return;
    const form = button.closest('[data-discussion-draft]');
    if (attempts.has(form) || form.dataset.pending === 'true') return;
    clear(form);
    form.elements.body.value = form.elements.post_id.value ? form.elements.body.defaultValue : '';
    if (!form.elements.post_id.value) form.elements.idempotency_key.value = crypto.randomUUID().replaceAll('-', '');
    form.querySelector('[data-discussion-discard]').open = false;
    form.querySelector('[data-discussion-error]').hidden = true;
    feedback(form, 'Draft discarded. Published contributions are unchanged.');
    sync(form);
    form.elements.body.focus();
  });
  document.addEventListener('toggle', event => {
    if (event.target.matches('.discussion-more') && !event.target.open) {
      event.target.querySelectorAll('details[open]').forEach(disclosure => { disclosure.open = false; });
      return;
    }
    if (!event.target.matches('.discussion-editor')) return;
    if (event.target.open) {
      document.querySelectorAll('.discussion-editor[open]').forEach(other => {
        if (other !== event.target) { other.querySelectorAll('[data-discussion-draft]').forEach(save); other.open = false; }
      });
    }
    const reply = document.querySelector('.discussion-reply-composer');
    if (reply) reply.hidden = Boolean(document.querySelector('.discussion-editor[open]'));
  }, true);

  // Normal document scrolling remains the fallback. Only the focused writing
  // group is nudged when the visual viewport (including a keyboard) changes.
  let viewportFrame, viewportBlockSize;
  function keepComposerVisible() {
    if (viewportFrame) return;
    viewportFrame = requestAnimationFrame(() => {
      viewportFrame = 0;
      const viewport = window.visualViewport;
      // Typing never resizes the viewport. Writing the variable only when it
      // changes keeps keystrokes from invalidating style before the reads below.
      const blockSize = (viewport?.height || innerHeight) + 'px';
      if (blockSize !== viewportBlockSize) {
        viewportBlockSize = blockSize;
        document.documentElement.style.setProperty('--discussion-viewport-block-size', blockSize);
      }
      const textarea = document.activeElement;
      const form = textarea?.closest('.discussion-composer');
      if (!form || textarea.tagName !== 'TEXTAREA') return;
      const toolbar = form.querySelector('.discussion-composer-actions');
      const rect = textarea.getBoundingClientRect();
      const end = toolbar.getBoundingClientRect().bottom;
      // The compact header can stick over the top of the page while scrolling.
      const header = document.querySelector('.compact-header');
      const headerEdge = header && getComputedStyle(header).position === 'sticky' ? Math.max(0, header.getBoundingClientRect().bottom) : 0;
      const viewportTop = viewport?.offsetTop || 0;
      const top = Math.max(viewportTop, headerEdge) + 8;
      let bottom = viewportTop + (viewport?.height || innerHeight) - 8;
      const nav = document.querySelector('.bottom-nav')?.getBoundingClientRect();
      if (nav?.height && nav.top > top && nav.top < bottom) bottom = nav.top - 8;
      // At enlarged text/very short heights, prioritize the field; controls are
      // still reachable by ordinary scrolling, never pinned over the reader.
      const last = end - rect.top <= bottom - top ? end : rect.bottom;
      const delta = rect.top < top ? rect.top - top : last > bottom ? last - bottom : 0;
      if (!delta) return;
      scrollBlock(form, delta);
    });
  }
  window.visualViewport?.addEventListener('resize', keepComposerVisible);
  window.addEventListener('resize', keepComposerVisible);
  document.addEventListener('focusin', keepComposerVisible);

  // Standalone conversations refresh in place just like contextual discussions.
  const page = document.querySelector('.discussion-page[data-discussion-viewer]');
  function revealDisclosures(target) {
    for (let disclosure = target?.closest('details'); disclosure; disclosure = disclosure.parentElement.closest('details')) {
      disclosure.open = true;
    }
  }
  let readTurn = 0;
  let readController;
  function rememberConversation() {
    if (!page) return;
    const active = document.activeElement;
    history.replaceState({...history.state, ticketopiaConversation: {
      scroll: scrollY, draft: active?.closest('[data-discussion-draft]')?.dataset.discussionDraft,
      post: active?.closest('.discussion-post')?.id,
    }}, '', location.href);
  }
  async function readConversation(url, {push = false, confirmation, saved} = {}) {
    const turn = ++readTurn;
    readController?.abort();
    readController = new AbortController();
    const controller = readController;
    const timeout = setTimeout(() => controller.abort(), 12000);
    const status = page.querySelector('[data-conversation-status]');
    const content = page.querySelector('[data-conversation-content]');
    const position = scrollY;
    if (push) rememberConversation();
    document.querySelectorAll('[data-discussion-draft]').forEach(save);
    // After a write, its confirmation was already announced; stay quiet.
    status.textContent = confirmation ? '' : 'Loading conversation…';
    content.setAttribute('aria-busy', 'true');
    try {
      const response = await fetch(url, {credentials: 'same-origin', signal: controller.signal});
      if (!response.ok || response.redirected) throw new Error('Conversation unavailable');
      const parsed = new DOMParser().parseFromString(await response.text(), 'text/html');
      if (turn !== readTurn) return;
      const fresh = parsed.querySelector('.discussion-page[data-discussion-viewer]');
      if (!fresh || fresh.dataset.discussionViewer !== page.dataset.discussionViewer || !fresh.querySelector('[data-conversation-content]') || fresh.querySelector('[data-conversation-content] script')) throw new Error('Reload to check your account');
      // Keep input entered while a read was in flight, not just its start snapshot.
      document.querySelectorAll('[data-discussion-draft]').forEach(save);
      const open = content.querySelector('.discussion-editor[open] [data-discussion-draft]')?.dataset.discussionDraft;
      content.replaceChildren(...fresh.querySelector('[data-conversation-content]').childNodes);
      // A reader-chosen conversation fades in; refreshes after a write don't.
      if (push && !confirmation && motionOK()) content.animate({opacity: [0, 1]}, {duration: 160, easing: easing('out')});
      if (push) {
        const state = {...history.state, ticketopiaConversation: null};
        const journey = state.ticketopiaReturn;
        // Match the shared shell's return hierarchy: same-thread history entries
        // still count toward the original collection, not just native documents.
        if (journey && Number.isInteger(journey.steps) && journey.steps > 0 && journey.steps < history.length) {
          state.ticketopiaReturn = {...journey, steps: journey.steps + 1};
        }
        history.pushState(state, '', url);
      }
      else if (confirmation) history.replaceState(history.state, '', url);
      restore();
      if (open && confirmation?.action !== 'edit') {
        revealDisclosures([...content.querySelectorAll('[data-discussion-draft]')].find(form => form.dataset.discussionDraft === open));
      }
      status.textContent = confirmation ? '' : 'Conversation loaded.';
      status.classList.add('sr-only');
      let target;
      if (saved) {
        target = [...content.querySelectorAll('[data-discussion-draft]')].find(form => form.dataset.discussionDraft === saved.draft)?.querySelector('textarea');
        target ||= saved.post ? document.getElementById(saved.post)?.querySelector('button[aria-pressed]') : null;
        revealDisclosures(target);
        scrollTo(0, saved.scroll);
      } else if (confirmation) {
        const post = document.getElementById('post-' + confirmation.post);
        const marked = {helpful: '.helpful-button', unhelpful: '.helpful-button', same_question: '.same-question-button', not_same_question: '.same-question-button'}[confirmation.action];
        target = marked ? post?.querySelector(marked)
          : confirmation.action === 'edit' ? post?.querySelector('.discussion-more > summary') : post;
        if (confirmation.action === 'helpful' || confirmation.action === 'unhelpful') acknowledge(target, confirmation.action);
        if (confirmation.action !== 'create') scrollTo(0, position);
        if (confirmation.action === 'create' || confirmation.action === 'edit') arrive(post);
      } else if (url.hash === '#discussion-composer') target = content.querySelector('#discussion-composer textarea, #discussion-composer a');
      else if (url.hash.startsWith('#post-')) arrive(target = document.getElementById(url.hash.slice(1)));
      else { target = content.querySelector('h2'); scrollTo(0, 0); }
      if (target) {
        if (target.matches('article, h2')) target.tabIndex = -1;
        target.focus({preventScroll: Boolean(saved || (confirmation && confirmation.action !== 'create'))});
      }
      rememberConversation();
    } catch (_) {
      if (turn !== readTurn) return;
      status.classList.remove('sr-only');
      status.textContent = (confirmation?.notice ? confirmation.notice + ' ' : '') + 'The conversation could not refresh. Your other drafts are kept. ';
      const retry = document.createElement('button');
      retry.type = 'button'; retry.className = 'button-quiet'; retry.textContent = 'Retry conversation';
      retry.addEventListener('click', () => readConversation(url, {push, confirmation, saved}));
      const native = document.createElement('a');
      native.href = url.href; native.className = 'text-link'; native.textContent = 'Open conversation';
      status.append(retry, document.createTextNode(' '), native);
    } finally {
      clearTimeout(timeout);
      if (turn === readTurn) content.removeAttribute('aria-busy');
    }
  }
  if (page) {
    document.addEventListener('click', event => {
      if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const link = event.target.closest('[data-thread-link]');
      if (!link || !page.contains(link)) return;
      const url = new URL(link.href);
      if (url.origin !== location.origin || url.pathname !== location.pathname) return;
      event.preventDefault();
      readConversation(url, {push: true});
    });
    window.addEventListener('popstate', () => readConversation(new URL(location.href), {saved: history.state?.ticketopiaConversation}));
    window.addEventListener('pagehide', rememberConversation);
    window.addEventListener('pagehide', () => { ++readTurn; readController?.abort(); });
    document.addEventListener('ticketopia:discussion-saved', event => {
      if (!page.contains(event.target)) return;
      const url = new URL(event.detail.location);
      if (url.pathname !== location.pathname) return;
      event.preventDefault();
      readConversation(url, {confirmation: event.detail});
    });
  }
  // Questions & tips on an event expand their replies in place, as comment
  // threads do: the toggle loads replies and a reply box beneath the question
  // (InlineReplies), Show more appends, Reply on a reply loads its reply box,
  // and a write refreshes only what it changed. The reply box itself is never
  // replaced by a refresh, so a write in flight keeps its form. Responses
  // arriving after a newer request, or after the region left the page, are
  // dropped. Without script, the link beside the toggle opens the conversation.
  const inlineTurns = new WeakMap();
  const composerTurns = new WeakMap();
  const nextTurn = (map, region) => { const turn = (map.get(region) || 0) + 1; map.set(region, turn); return turn; };
  const inlinePending = region => Boolean(region.querySelector('[data-inline-composer] [data-discussion-form][data-pending="true"]'));
  function enhanceInlineReplies() {
    document.querySelectorAll('[data-replies-toggle][hidden]').forEach(toggle => {
      toggle.hidden = false;
      toggle.parentElement.querySelector('[data-replies-fallback]')?.setAttribute('hidden', '');
    });
  }
  // Progress and failures are announced outside the busy region.
  function inlineStatus(region) {
    let status = region.previousElementSibling;
    if (!status?.matches('[data-inline-status]')) {
      status = document.createElement('p');
      status.className = 'sr-only'; status.setAttribute('role', 'status'); status.dataset.inlineStatus = '';
      region.before(status);
    }
    return status;
  }
  async function fetchInline(url) {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 12000);
    try {
      const response = await fetch(url, {credentials: 'same-origin', signal: controller.signal});
      if (!response.ok || response.redirected) throw new Error('unavailable');
      const fresh = new DOMParser().parseFromString(await response.text(), 'text/html').querySelector('.inline-replies-content[data-inline-src]');
      if (!fresh || fresh.querySelector('script')) throw new Error('unavailable');
      return fresh;
    } finally { clearTimeout(timeout); }
  }
  const inlineSource = region => new URL(region.querySelector('[data-inline-src]').dataset.inlineSrc, location.origin);
  const toggleFor = region => document.querySelector(`[data-replies-toggle][aria-controls="${region.id}"]`);
  function syncInlineCount(region, count) {
    const content = region.querySelector('[data-reply-count]');
    if (!Number.isInteger(count)) count = Number(content?.dataset.replyCount);
    if (!Number.isInteger(count)) return;
    if (content) content.dataset.replyCount = String(count);
    const label = toggleFor(region)?.querySelector('[data-replies-label]');
    if (label) label.textContent = count === 0 ? 'Reply' : count === 1 ? '1 reply' : `${count} replies`;
  }
  function inlineFailure(region, src) {
    const message = document.createElement('p');
    message.className = 'field-note'; message.textContent = 'Replies couldn’t load. ';
    const retry = document.createElement('button');
    retry.type = 'button'; retry.className = 'button-quiet'; retry.textContent = 'Retry';
    retry.addEventListener('click', () => openInline(region, src, false));
    const native = document.createElement('a');
    native.className = 'text-link'; native.textContent = 'Open conversation';
    native.href = new URL(src, location.origin).pathname.replace(/\/inline$/, '');
    message.append(retry, document.createTextNode(' '), native);
    region.replaceChildren(message);
  }
  async function openInline(region, src, startWriting) {
    if (region.dataset.loaded || region.dataset.loading) return;
    region.dataset.loading = 'true';
    const turn = nextTurn(inlineTurns, region);
    const status = inlineStatus(region);
    status.textContent = 'Loading replies…';
    region.setAttribute('aria-busy', 'true');
    try {
      const fresh = await fetchInline(src);
      if (!region.isConnected || inlineTurns.get(region) !== turn) return;
      region.replaceChildren(fresh);
      region.dataset.loaded = 'true';
      syncInlineCount(region);
      restore();
      const count = Number(fresh.dataset.replyCount);
      status.textContent = count === 0 ? 'No replies yet.' : count === 1 ? '1 reply shown.' : `${count} replies.`;
      if (region.hidden) return;
      if (motionOK()) region.animate({opacity: [0, 1]}, {duration: 160, easing: easing('out')});
      // An empty conversation opens straight into its reply box.
      if (startWriting && count === 0) focusInView(region.querySelector('[data-inline-composer] textarea'));
    } catch (_) {
      if (!region.isConnected || inlineTurns.get(region) !== turn) return;
      inlineFailure(region, src);
      status.textContent = 'Replies couldn’t load.';
    } finally {
      delete region.dataset.loading;
      region.removeAttribute('aria-busy');
    }
  }
  // Loads the reply box for a target (or the conversation's own when target
  // is empty), unless a write from the current one is still in flight.
  async function retargetInline(region, target) {
    if (inlinePending(region)) return;
    const turn = nextTurn(composerTurns, region);
    const src = inlineSource(region);
    if (target) src.searchParams.set('reply_to', target);
    document.querySelectorAll('[data-discussion-draft]').forEach(save);
    try {
      const fresh = await fetchInline(src);
      const current = region.querySelector('[data-inline-composer]');
      if (!region.isConnected || composerTurns.get(region) !== turn || !current || inlinePending(region)) return;
      current.replaceWith(fresh.querySelector('[data-inline-composer]'));
      restore();
      if (!region.hidden) focusInView(region.querySelector('[data-inline-composer] textarea, [data-inline-composer] a:not([data-inline-top])'));
    } catch (_) {
      if (region.isConnected && composerTurns.get(region) === turn) inlineStatus(region).textContent = 'That reply box couldn’t open. Try again.';
    }
  }
  document.addEventListener('click', async event => {
    if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const toggle = event.target.closest('[data-replies-toggle]');
    if (toggle) {
      const region = document.getElementById(toggle.getAttribute('aria-controls'));
      if (!region) return;
      const open = toggle.getAttribute('aria-expanded') !== 'true';
      toggle.setAttribute('aria-expanded', String(open));
      region.hidden = !open;
      if (!open) { region.querySelectorAll('[data-discussion-draft]').forEach(save); return; }
      if (!region.dataset.loaded) openInline(region, toggle.dataset.repliesSrc, true);
      else if (Number(region.querySelector('[data-reply-count]')?.dataset.replyCount) === 0) focusInView(region.querySelector('[data-inline-composer] textarea'));
      return;
    }
    const region = event.target.closest('[data-inline-replies]');
    if (!region) return;
    const more = event.target.closest('[data-inline-more]');
    if (more) {
      event.preventDefault();
      if (more.dataset.busy) return;
      more.dataset.busy = 'true'; more.setAttribute('aria-busy', 'true');
      const status = inlineStatus(region);
      try {
        const fresh = await fetchInline(more.dataset.inlineMore);
        const list = region.querySelector('[data-inline-list]');
        if (!region.isConnected || !more.isConnected || !list) return;
        const added = [...(fresh.querySelector('[data-inline-list]')?.children ?? [])];
        // A reply already shown out of order (just published) moves to its place.
        for (const post of added) list.querySelector(`[id="${CSS.escape(post.id)}"]`)?.remove();
        list.append(...added);
        const next = fresh.querySelector('[data-inline-more]');
        if (next) more.replaceWith(next); else more.remove();
        status.textContent = added.length === 1 ? '1 more reply shown.' : `${added.length} more replies shown.`;
        if (added[0]) { added[0].tabIndex = -1; focusInView(added[0]); }
      } catch (_) {
        if (more.isConnected) more.textContent = 'Couldn’t load more replies. Try again';
        status.textContent = 'More replies couldn’t load.';
      } finally {
        delete more.dataset.busy; more.removeAttribute('aria-busy');
      }
      return;
    }
    const reply = event.target.closest('.discussion-reply-action');
    if (reply) {
      // Reply to a reply loads the reply box for that target, keeping the
      // replies already shown; each target keeps its own draft.
      event.preventDefault();
      retargetInline(region, new URL(reply.href).searchParams.get('reply_to') || '');
      return;
    }
    if (event.target.closest('[data-inline-top]')) {
      event.preventDefault();
      retargetInline(region, '');
    }
  });
  // A write inside an expanded conversation refreshes what it changed (the
  // shell skips these): a new reply is added, a changed one replaced in
  // place, keeping every page already shown and the reply box as it is.
  document.addEventListener('ticketopia:discussion-saved', async event => {
    const region = event.target.closest('[data-inline-replies]');
    if (!region) return;
    event.preventDefault();
    const {action, post} = event.detail;
    const turn = nextTurn(inlineTurns, region);
    const src = inlineSource(region);
    if (post) src.searchParams.set('post_id', post);
    const status = inlineStatus(region);
    try {
      const fresh = await fetchInline(src);
      if (!region.isConnected || inlineTurns.get(region) !== turn) return;
      syncInlineCount(region, Number(fresh.dataset.replyCount));
      const changed = post ? fresh.querySelector(`[id="post-${CSS.escape(post)}"]`) : null;
      let list = region.querySelector('[data-inline-list]');
      if (!list && fresh.querySelector('[data-inline-list]')) {
        // The first reply: take the fresh list, keeping the current reply box.
        list = fresh.querySelector('[data-inline-list]');
        region.querySelector('[data-inline-composer]').before(list);
      } else if (changed) {
        const shown = list.querySelector(`[id="post-${CSS.escape(post)}"]`);
        if (shown) shown.replaceWith(changed);
        else if (action === 'create') list.append(changed);
      }
      restore();
      const target = post && document.getElementById('post-' + post);
      if (!target || !region.contains(target) || region.hidden) return;
      const marked = {helpful: '.helpful-button', unhelpful: '.helpful-button', same_question: '.same-question-button', not_same_question: '.same-question-button'}[action];
      const focus = marked ? target.querySelector(marked) : target;
      if (!focus) return;
      if (action === 'helpful' || action === 'unhelpful') acknowledge(focus, action);
      if (action === 'create' || action === 'edit') arrive(target);
      if (focus.matches('article')) focus.tabIndex = -1;
      if (action === 'create') focusInView(focus);
      else focus.focus({preventScroll: true});
    } catch (_) {
      if (region.isConnected && inlineTurns.get(region) === turn) status.textContent = 'Your change was saved, but the conversation couldn’t refresh. Reopen it to see the latest.';
    }
  });

  document.addEventListener('submit', async event => {
    const form = event.target.closest('[data-discussion-form]');
    if (!form || !window.fetch || !event.submitter) return;
    event.preventDefault();
    if (form.dataset.pending === 'true') return;
    const submitter = event.submitter;
    const submittedTurn = readTurn;
    const data = new URLSearchParams(new FormData(form));
    data.set('action', submitter.value);
    const draft = Boolean(form.dataset.discussionDraft);
    if (draft && submitter.value === 'create') {
      const attempt = attempts.get(form) || {action: 'create', body: data.get('body'), idempotency_key: data.get('idempotency_key'), parent_id: data.get('parent_id')};
      attempts.set(form, attempt);
      for (const name of ['action', 'body', 'idempotency_key', 'parent_id']) data.set(name, attempt[name]);
    }
    if (draft) save(form);
    const error = form.querySelector('[data-discussion-error]');
    if (error) error.hidden = true;
    form.dataset.pending = 'true'; form.setAttribute('aria-busy', 'true'); submitter.disabled = true;
    const settle = showPending(submitter);
    if (draft) sync(form);
    const status = document.querySelector('[data-discussion-status]');
    // Progress and confirmation go to the page-wide status: the busy form's own
    // region could be held back by assistive technology until the write ends.
    if (status) status.textContent = !draft ? 'Saving contribution…' : submitter.value === 'create' ? 'Publishing contribution…' : 'Saving changes…';
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 12000);
    let responseStatus = 0;
    let serverError = false;
    try {
      const response = await fetch(form.getAttribute('action'), {method: 'POST', credentials: 'same-origin', headers: {'Accept': 'application/json', 'Content-Type': 'application/x-www-form-urlencoded'}, body: data, signal: controller.signal});
      responseStatus = response.status;
      const result = await response.json();
      if (!response.ok) {
        serverError = typeof result.detail === 'string';
        throw new Error(result.detail || 'The change could not be confirmed.');
      }
      const target = new URL(result.location, location.origin);
      if (typeof result.location !== 'string' || target.origin !== location.origin || !target.pathname.startsWith('/events/')) throw new Error('Refresh this conversation to see the saved change.');
      if (draft) {
        const latest = load(prefix + form.dataset.discussionDraft);
        if (latest?.body === data.get('body') && latest?.key === data.get('idempotency_key')) clear(form);
        attempts.delete(form);
        confirmedForms.add(form);
        if (submitter.value === 'create') {
          form.elements.body.value = '';
          form.elements.idempotency_key.value = crypto.randomUUID().replaceAll('-', '');
        }
        // The page-wide status announces the confirmation; clear any earlier
        // composer message (such as a restored draft).
        feedback(form, '');
      }
      if (status) status.textContent = result.notice;
      if (form.isConnected && (!page || submittedTurn === readTurn)) {
        const post = submitter.value === 'create' ? target.searchParams.get('post_id') || target.hash.replace('#post-', '') : form.elements.post_id.value;
        const confirmed = new CustomEvent('ticketopia:discussion-saved', {bubbles: true, cancelable: true, detail: {location: target.href, notice: result.notice, action: submitter.value, post}});
        if (form.dispatchEvent(confirmed)) location.assign(target.href);
      }
    } catch (failure) {
      // A structured rejection (except key conflict) proves this attempt did not
      // create a post. Transport/5xx/malformed results keep its immutable payload.
      const rejected = serverError && responseStatus >= 400 && responseStatus < 500 && responseStatus !== 409;
      if (rejected && !attempts.get(form)?.uncertain) attempts.delete(form);
      else if (attempts.has(form)) attempts.get(form).uncertain = true;
      if (form.isConnected && error) {
        error.textContent = rejected ? failure.message : attempts.has(form) ? uncertain : (draft
          ? 'The change couldn’t be confirmed. Your draft is kept; try again.'
          : 'The change couldn’t be confirmed. Refresh to see your latest choice, then try again.');
        error.hidden = false;
        if (responseStatus === 401 || responseStatus === 409) {
          const link = document.createElement('a');
          link.href = responseStatus === 401 ? '/auth/sign-in?return_to=' + encodeURIComponent(form.elements.return_to.value) : form.elements.return_to.value;
          link.className = 'text-link'; link.textContent = responseStatus === 401 ? ' Sign in to continue' : ' Check conversation';
          error.append(link);
        }
      }
      // The inline alert owns failure copy; do not repeat it in a second visible
      // status paragraph. Restored uncertain drafts use the status on reload.
      if (draft) feedback(form, '');
      if (status) status.textContent = 'The change could not be confirmed.';
    } finally {
      clearTimeout(timeout); settle();
      form.dataset.pending = 'false'; form.removeAttribute('aria-busy'); submitter.disabled = false;
      if (draft) save(form);
    }
  });
  const focusComposer = () => {
    if (location.hash === '#discussion-composer' && (!document.activeElement || document.activeElement === document.body)) document.querySelector('#discussion-composer textarea')?.focus();
  };
  document.addEventListener('DOMContentLoaded', () => {
    restore(); keepComposerVisible(); enhanceInlineReplies();
    focusComposer();
    // A cross-document view transition drops focus set while the page loads
    // (arriving from Answer or Reply), so place it again once it finishes.
    // This deferred script runs after pagereveal, so read the active one.
    document.activeViewTransition?.finished.then(focusComposer, focusComposer);
  });
  document.addEventListener('htmx:afterSwap', () => { restore(); enhanceInlineReplies(); });
  document.addEventListener('ticketopia:remember-drafts', () => document.querySelectorAll('[data-discussion-draft]').forEach(save));
  document.addEventListener('ticketopia:section-loaded', () => { restore(); enhanceInlineReplies(); });
  window.addEventListener('pagehide', () => document.querySelectorAll('[data-discussion-draft]').forEach(save));
  // Only added subtrees that contain a draft form trigger the document scan.
  const addsDraft = record => [...record.addedNodes].some(node => node.nodeType === Node.ELEMENT_NODE
    && (node.matches('[data-discussion-draft]') || node.querySelector('[data-discussion-draft]')));
  const addsToggle = record => [...record.addedNodes].some(node => node.nodeType === Node.ELEMENT_NODE
    && (node.matches('[data-replies-toggle]') || node.querySelector('[data-replies-toggle]')));
  new MutationObserver(records => {
    if (records.some(addsToggle)) enhanceInlineReplies();
    if (records.some(addsDraft)) restore();
    // A closed or replaced panel stops its conversation's check at once.
    else if (live.element && !live.element.isConnected) scheduleLive();
  }).observe(document.documentElement, {childList: true, subtree: true});
  window.addEventListener('pageshow', event => {
    if (event.persisted && page) readConversation(new URL(location.href), {saved: history.state?.ticketopiaConversation});
    else restore();
  });
})();
