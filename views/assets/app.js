(() => {
  'use strict';

  // WebKit throws once a page makes more than 100 history writes in 10 seconds.
  // A refused write only loses restoration state; it must never abort a
  // navigation or section change.
  const writeHistory = (method, state, title, url) => {
    try { history[method](state, title, url); return true; } catch { return false; }
  };

  // Posted and updated stamps (layouts.Stamp) arrive as exact UTC text. Within
  // the last day they read as viewer-local relative time ("3 hours ago"),
  // refreshed each minute; older, future and date-only stamps read as the
  // exact local date (and time). The exact local time is always in the title
  // and, for screen readers, after the relative text, so it never depends on
  // hover.
  const relative = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });
  const localizeStamp = node => {
    const at = new Date(node.dateTime);
    if (Number.isNaN(at.valueOf())) return;
    const dateOnly = node.dataset.stamp === 'date';
    const exact = at.toLocaleString(undefined, dateOnly ? { dateStyle: 'medium' } : { dateStyle: 'medium', timeStyle: 'short' });
    const ago = (Date.now() - at.valueOf()) / 1000;
    let label = exact;
    if (!dateOnly && ago >= -60 && ago < 86400) {
      label = ago < 60 ? relative.format(0, 'second')
        : ago < 3600 ? relative.format(-Math.floor(ago / 60), 'minute')
        : relative.format(-Math.floor(ago / 3600), 'hour');
    }
    node.title = exact;
    const spoken = label === exact ? label : `${label}, ${exact}`;
    if (node.dataset.stampText === spoken) return;
    node.dataset.stampText = spoken;
    if (label === exact) { node.textContent = label; return; }
    // Relative text is visible; the exact time follows for screen readers.
    const full = document.createElement('span');
    full.className = 'sr-only';
    full.textContent = `, ${exact}`;
    node.replaceChildren(label, full);
  };
  const localizeStamps = root => {
    if (root.matches?.('time[data-stamp]')) localizeStamp(root);
    root.querySelectorAll?.('time[data-stamp]').forEach(localizeStamp);
  };
  localizeStamps(document);
  // Every insertion path (htmx, section switches, enhanced posting) is covered
  // by watching for new elements rather than hooking each one.
  new MutationObserver(records => {
    for (const record of records) for (const node of record.addedNodes) if (node.nodeType === 1) localizeStamps(node);
  }).observe(document.body, { childList: true, subtree: true });
  setInterval(() => localizeStamps(document), 60000);

  const motionOK = () => matchMedia('(prefers-reduced-motion: no-preference)').matches;
  // Reads a shared easing token (--ease-out, --ease-standard) from app.css.
  const easing = name => getComputedStyle(document.documentElement).getPropertyValue(`--ease-${name}`).trim() || 'ease-out';
  // Plays a one-off entrance on content that just arrived. A delayed entrance
  // holds its first frame until it starts, so nothing shows early.
  const enter = (node, keyframes = { opacity: [0, 1] }, duration = 160, delay = 0, curve = easing('out')) => {
    if (node && motionOK()) node.animate?.(keyframes, { duration, delay, fill: 'backwards', easing: curve });
  };
  // A brief overshoot as a saved/interested icon fills in. The easing sits on
  // each segment with linear overall timing, so the peak lands at 40% of the
  // time rather than in the first frames.
  const pop = icon => enter(icon, [
    { scale: .85, easing: easing('out') },
    { scale: 1.12, offset: .4, easing: easing('standard') },
    { scale: 1 },
  ], 280, 0, 'linear');
  // Briefly highlights a post the reader was just taken to (CSS animates it).
  const arrive = post => {
    if (!post || !motionOK()) return;
    post.removeAttribute('data-arrived');
    void post.offsetWidth;
    post.setAttribute('data-arrived', '');
    post.addEventListener('animationend', () => post.removeAttribute('data-arrived'), { once: true });
  };
  // Rolls a confirmed Helpful count in from the direction it moved (CSS
  // animates it, fading only under reduced motion).
  const acknowledge = (button, action) => {
    if (!button) return;
    button.dataset.acknowledged = action === 'helpful' ? 'up' : 'down';
    button.addEventListener('animationend', () => delete button.dataset.acknowledged, { once: true });
  };
  // Slides nodes from where they were to where `update` put them (FLIP), with
  // composited translates only. A node's offset excludes that of its nearest
  // moving ancestor, so nested groups and items don't double up; repeated moves
  // start from the in-flight position.
  const flip = (nodes, update) => {
    if (!motionOK()) return update();
    const before = new Map(nodes.map(node => [node, node.getBoundingClientRect()]));
    for (const node of nodes) node.flipAnimation?.cancel();
    const result = update();
    const ease = easing('standard');
    const shift = new Map();
    for (const [node, was] of before) {
      if (!node.isConnected) continue;
      const now = node.getBoundingClientRect();
      shift.set(node, [was.left - now.left, was.top - now.top]);
    }
    for (const [node, [x, y]] of shift) {
      let parent = node.parentElement;
      while (parent && !shift.has(parent)) parent = parent.parentElement;
      const [dx, dy] = parent ? [x - shift.get(parent)[0], y - shift.get(parent)[1]] : [x, y];
      if (Math.abs(dx) < 1 && Math.abs(dy) < 1) continue;
      node.flipAnimation = node.animate?.({ translate: [`${dx}px ${dy}px`, '0 0'] }, { duration: 240, easing: ease });
    }
    return result;
  };
  // Slides a section nav's current-tab mark from the tab it marked before
  // `update` to the tab it marks after. Only the absolutely positioned mark's
  // left/right insets animate, so the tabs never lay out again and the rounded
  // segment keeps its corners (a scale would stretch them); the
  // server-rendered mark is already in place without this. A slide still in
  // flight starts the next one from where it visibly is, and is cancelled
  // before the destination is measured at rest.
  const slideTab = (nav, update) => {
    const before = motionOK() ? nav?.querySelector('.tab-mark') : null;
    const was = before?.getBoundingClientRect();
    before?.slide?.cancel();
    update();
    const mark = nav?.querySelector('.tab-mark');
    if (!was || !mark?.animate) return;
    mark.slide?.cancel();
    const now = mark.getBoundingClientRect();
    if (Math.abs(was.left - now.left) < 1 && Math.abs(was.right - now.right) < 1) return;
    const { left, right } = getComputedStyle(mark);
    mark.slide = mark.animate({
      left: [`${parseFloat(left) + was.left - now.left}px`, left],
      right: [`${parseFloat(right) + now.right - was.right}px`, right],
    }, { duration: 240, easing: easing('standard') });
  };
  // Shell layout switches (sidebar collapse, preview open/close) change grid
  // tracks instantly inside a same-document view transition, so snapshots move
  // on the compositor instead of the workspace laying out every frame. The root's
  // data-shell-transition (sidebar|preview) names the shell parts while the
  // latest transition runs. Resolves once the DOM is updated; without support or
  // with reduced motion it updates now.
  let shellTurn = 0;
  const shellTransition = (kind, update, closing = false) => {
    if (!document.startViewTransition || !motionOK()) {
      update();
      return Promise.resolve();
    }
    const root = document.documentElement;
    const turn = ++shellTurn;
    root.dataset.shellTransition = kind;
    // Collapsing and closing run shorter (app.css).
    root.toggleAttribute('data-shell-closing', closing);
    const transition = document.startViewTransition(update);
    const done = () => {
      if (turn !== shellTurn) return;
      delete root.dataset.shellTransition;
      root.removeAttribute('data-shell-closing');
    };
    transition.ready.catch(() => {});
    transition.finished.then(done, done);
    return transition.updateCallbackDone;
  };

  // Native timing forms are authoritative. Enhancement only reveals Custom and
  // previews the target; it never changes consent or promises a scheduled send.
  for (const form of document.querySelectorAll('[data-reminder-timing]')) {
    const choice = form.elements.timing;
    const custom = form.elements.lead_minutes;
    const field = form.querySelector('.reminder-custom');
    const preview = form.querySelector('[data-reminder-preview]');
    const update = () => {
      const isCustom = choice.value === 'custom';
      field.hidden = !isCustom;
      custom.disabled = !isCustom;
      custom.required = isCustom;
      const value = isCustom ? custom.value : choice.value;
      const lead = Number(value);
      if (!['30', '60', '1440', 'custom'].includes(choice.value) || !/^\d+$/.test(value) || !Number.isInteger(lead) || lead < 1 || lead > 10080) {
        preview.textContent = 'Choose 1–10080 whole minutes to preview the target.';
        return;
      }
      if (['cancelled', 'canceled', 'postponed'].includes(form.dataset.eventStatus)) {
        preview.textContent = 'The event is cancelled or postponed; delivery is withheld.';
        return;
      }
      if (!form.dataset.saleAt) {
        preview.textContent = 'Pending a known public-sale time; no target is scheduled yet.';
        return;
      }
      const sale = new Date(form.dataset.saleAt);
      const now = Date.now();
      if (sale.getTime() <= now) {
        preview.textContent = 'Public tickets are already on sale; no late reminder will be sent.';
        return;
      }
      const due = new Date(sale.getTime() - lead * 60000);
      if (due.getTime() <= now) {
        preview.textContent = 'This lead time has already elapsed. A future sale can be eligible immediately after saving, subject to preferences and fresh evidence.';
        return;
      }
      try {
        const time = new Intl.DateTimeFormat(undefined, {timeZone: form.dataset.timezone,
          year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', timeZoneName: 'short'}).format(due);
        preview.textContent = `Target: ${time} (${form.dataset.timezone}). Delivery depends on preferences, fresh event details and email service availability.`;
      } catch {
        preview.textContent = `Target: ${due.toISOString()} (UTC). Delivery depends on preferences, fresh event details and email service availability.`;
      }
    };
    choice.addEventListener('change', update);
    custom.addEventListener('input', update);
    update();
  }
  if (document.querySelector('.account-page')) {
    window.addEventListener('pageshow', event => {
      if (event.persisted) location.reload(); // Revalidate owner/session-specific forms.
    });
  }

  const filters = document.getElementById('filters');
  const category = document.getElementById('category');
  const genre = document.getElementById('genre');
  if (category && genre) {
    category.addEventListener('change', () => {
      const options = Array.from(document.querySelectorAll('[data-category-genres]'))
        .find(template => template.dataset.categoryGenres === category.value);
      genre.replaceChildren(new Option('All genres', ''));
      if (options) genre.append(options.content.cloneNode(true));
      genre.disabled = category.value === 'all';
      category.form.elements.genre_category_id.value = category.value;
    });
  }
  // Below the compact-shell threshold, Filters opens as a modal bottom sheet.
  // The disclosure holds an open, in-flow dialog, so without JavaScript or
  // showModal (and on wider screens) the same GET form fields show inline. The
  // modal brings Escape, inert surroundings and contained focus; closing returns
  // focus to whatever opened it and collapses the disclosure again.
  const sheet = filters?.querySelector('[data-filter-sheet]');
  const compact = matchMedia('(max-width: 61.999rem)');
  // On first visit the required city lives above the advanced filters and
  // must remain available for validation when that disclosure is open.
  const useSheet = () => Boolean(sheet?.showModal) && compact.matches && !sheet.closest('.first-city-search');
  let sheetOpener = null;
  // showModal needs the in-flow dialog closed first; that close's (queued)
  // event is not the reader closing the sheet.
  let reopening = false;
  // The opener is passed in because WebKit doesn't focus a pressed link or summary.
  const openSheet = opener => {
    if (sheet.matches(':modal')) return;
    sheetOpener = opener;
    filters.open = true;
    if (sheet.open) {
      reopening = true;
      sheet.close();
    }
    sheet.showModal();
    // The fields were hidden in the collapsed disclosure an instant ago, so
    // don't rely on showModal's own pick of a first control.
    sheet.querySelector('[data-filter-sheet-close]').focus();
  };
  if (sheet?.showModal) {
    const summary = filters.querySelector('summary');
    summary.addEventListener('click', event => {
      if (!useSheet()) return;
      event.preventDefault();
      openSheet(summary);
    });
    sheet.addEventListener('close', () => {
      if (reopening) {
        reopening = false;
        return;
      }
      // Restore the in-flow dialog that the modal close removed. Setting the
      // attribute, unlike show(), moves no focus.
      sheet.setAttribute('open', '');
      if (compact.matches) filters.open = false;
      (sheetOpener?.isConnected ? sheetOpener : summary).focus({ preventScroll: true });
      sheetOpener = null;
    });
    // The sheet has no padding of its own, so only a backdrop press targets it.
    sheet.addEventListener('click', event => {
      if (event.target === sheet && sheet.matches(':modal')) sheet.close();
    });
    sheet.querySelector('[data-filter-sheet-close]').addEventListener('click', () => sheet.close());
    compact.addEventListener('change', () => { if (sheet.matches(':modal')) sheet.close(); });
    // Returning to a page left by Apply filters shows its results, not the sheet.
    addEventListener('pageshow', event => { if (event.persisted && sheet.matches(':modal')) sheet.close(); });
  }
  document.addEventListener('click', event => {
    const link = event.target.closest('[data-open-filters]');
    if (!link || !filters) return;
    event.preventDefault();
    if (useSheet()) openSheet(link);
    else filters.open = true;
    const city = document.getElementById('city');
    city.focus();
    if (document.activeElement === city) return;
    // The inline disclosure's content stays unfocusable until it starts to
    // open; retry then, unless the reader has moved focus elsewhere meanwhile.
    const retry = () => {
      if (document.activeElement === link || document.activeElement === document.body) city.focus();
    };
    filters.addEventListener('toggle', () => requestAnimationFrame(retry), { once: true });
    filters.addEventListener('transitionend', retry, { once: true });
  });
  // The phone header's search shortcut is a link to Discover's keyword field.
  // On Discover it focuses the field in place, keeping the current filters; with
  // a preview covering the results it reopens those results at the field.
  const focusKeyword = () => {
    const keyword = document.getElementById('keyword');
    if (!keyword?.checkVisibility?.()) return false;
    keyword.focus({ preventScroll: true });
    // Bring the whole command bar, city included, below the sticky header.
    keyword.closest('form').scrollIntoView({ block: 'start' });
    keyword.select();
    return true;
  };
  document.addEventListener('click', event => {
    if (!event.target.closest('[data-header-search]')) return;
    const results = document.querySelector('main[data-results-url]')?.dataset.resultsUrl;
    if (focusKeyword()) event.preventDefault();
    else if (results) {
      event.preventDefault();
      location.assign(results + '#keyword');
    }
  });
  if (location.hash === '#keyword') focusKeyword();
  // The service worker only replaces failed page loads with an offline page.
  if ('serviceWorker' in navigator) {
    addEventListener('load', () => navigator.serviceWorker.register('/sw.js').catch(() => {}), { once: true });
  }
  // iPhone and iPad venue links open Apple Maps; others keep the Google Maps link.
  const appleMaps = /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  document.addEventListener('click', event => {
    const link = appleMaps && event.target.closest('[data-maps-query]');
    if (link) link.href = 'https://maps.apple.com/?q=' + encodeURIComponent(link.dataset.mapsQuery);
  });
  // Share uses the device sheet, falling back to copying the canonical link.
  document.addEventListener('click', async event => {
    const button = event.target.closest('[data-share-url]');
    if (!button) return;
    const url = new URL(button.dataset.shareUrl, location.href).href;
    const tell = (message, error = false) => {
      const target = button.closest('.share-action')?.querySelector('[data-share-feedback]');
      if (!target) return;
      target.dataset.error = String(error);
      target.textContent = message;
      enter(target);
    };
    if (navigator.share) {
      try {
        await navigator.share({ title: button.dataset.shareTitle, url });
        return;
      } catch (error) {
        // Dismissing the sheet is a choice, not a failure.
        if (error.name === 'AbortError') return;
      }
    }
    try {
      await navigator.clipboard.writeText(url);
      tell('Link copied.');
    } catch {
      tell("Couldn't copy the link.", true);
    }
  });
  // Copy buttons stay hidden without the Clipboard API; the field stays selectable.
  if (navigator.clipboard?.writeText) {
    for (const button of document.querySelectorAll('[data-copy-target]')) button.hidden = false;
  }
  document.addEventListener('click', async event => {
    const button = event.target.closest('[data-copy-target]');
    if (!button) return;
    const field = document.getElementById(button.dataset.copyTarget);
    const target = button.closest('[data-copy-scope]')?.querySelector('[data-copy-feedback]');
    const tell = message => {
      if (!target) return;
      // Clear first so a repeated copy is announced again.
      target.textContent = '';
      requestAnimationFrame(() => {
        target.textContent = message;
        enter(target);
      });
    };
    try {
      await navigator.clipboard.writeText(field.value);
      tell('Copied to your clipboard.');
    } catch {
      field.select();
      tell("Couldn't copy. The token is selected; copy it manually.");
    }
  });
  document.addEventListener('invalid', event => {
    if (sheet?.contains(event.target) && useSheet()) {
      openSheet(filters.querySelector('summary'));
      return;
    }
    const disclosure = event.target.closest('details');
    if (disclosure) disclosure.open = true;
  }, true);
  document.addEventListener('error', event => {
    if (event.target.matches?.('.event-image img')) event.target.hidden = true;
  }, true);
  // Result artwork that loads after the page (lazy or slow) fades over its
  // placeholder. Images already loaded before this script stay as they are.
  document.addEventListener('load', event => {
    if (event.target.matches?.('.event-row .event-image img')) enter(event.target, { opacity: [0, 1] }, 200);
  }, true);
  for (const image of document.querySelectorAll('.event-image img')) {
    if (image.complete && !image.naturalWidth) image.hidden = true;
  }
  // Off-screen result rows skip rendering (app.css), but only once they have
  // rendered at the current layout and fonts: a skipped row keeps its last real
  // size, so pixel scroll restores, the selected-row correction and FLIP moves
  // land exactly as when every row rendered. A list that changes width renders
  // every row again before its next paint, and they settle once remembered.
  let settleTurn = 0;
  const settleRows = () => {
    const turn = ++settleTurn;
    document.fonts.ready.then(() => requestAnimationFrame(() => requestAnimationFrame(() => {
      if (turn !== settleTurn) return;
      for (const row of document.querySelectorAll('.event-row:not([data-settled])')) row.dataset.settled = '';
    })));
  };
  const unsettleRows = () => {
    for (const row of document.querySelectorAll('.event-row[data-settled]')) delete row.dataset.settled;
    settleRows();
  };
  if (window.ResizeObserver) {
    const listWidths = new WeakMap();
    const lists = new ResizeObserver(entries => {
      for (const { target, contentRect } of entries) {
        if (listWidths.has(target) && listWidths.get(target) !== contentRect.width) unsettleRows();
        listWidths.set(target, contentRect.width);
      }
    });
    for (const list of document.querySelectorAll('.event-list')) lists.observe(list);
    settleRows();
    document.addEventListener('htmx:load', settleRows);
  }
  // Measure the navigation for scroll clearance. When enlarged text makes
  // the viewport short in practice, keep the event's chrome in flow.
  const bottomNav = document.querySelector('.bottom-nav');
  const root = document.documentElement;
  const flagShortViewport = () => {
    root.toggleAttribute('data-short-viewport', innerHeight < 32 * parseFloat(getComputedStyle(root).fontSize));
    root.toggleAttribute('data-tall-bottom-nav', (bottomNav?.offsetHeight || 0) > innerHeight * .18);
  };
  flagShortViewport();
  addEventListener('resize', flagShortViewport);
  if (bottomNav && window.ResizeObserver) {
    new ResizeObserver(() => {
      root.style.setProperty('--bottom-nav-block-size', bottomNav.offsetHeight + 'px');
      flagShortViewport();
    }).observe(bottomNav);
  }

  // Ordinary forms remain the fallback. Enhanced saves preserve selection,
  // filters, focus and loaded results while synchronizing every visible control.
  const saveFeedback = (message, id, origin, error = false, signIn = false) => {
    const forms = saveForms(id);
    forms.forEach((form, index) => {
      const target = form.closest('[data-event-actions]')?.querySelector('[data-save-feedback]');
      if (!target) return;
      target.hidden = false;
      target.textContent = message;
      if (signIn && form.dataset.signInUrl) {
        const link = document.createElement('a');
        link.href = form.dataset.signInUrl;
        link.className = 'text-link'; link.textContent = 'Sign in to continue';
        target.append(document.createTextNode(' '), link);
      }
      target.dataset.error = String(error);
      const announce = origin ? form === origin : index === 0;
      if (announce) target.setAttribute('role', 'status');
      else target.removeAttribute('role');
      target.setAttribute('aria-live', announce ? 'polite' : 'off');
    });
    if (!forms.length) {
      const target = document.getElementById('save-feedback');
      if (target) target.textContent = message;
    }
  };
  const saveForms = id => [...document.querySelectorAll('[data-save-form]')]
    .filter(form => !id || form.dataset.saveId === id);
  const updateSave = (id, saved, csrf) => {
    for (const form of saveForms(id)) {
      form.elements.action.value = saved ? 'remove' : 'save';
      if (csrf) form.elements.csrf_token.value = csrf;
      const button = form.querySelector('button');
      // The visible label is the state (Save / Saved); the accessible name, which
      // contains it, says what pressing does.
      const label = saved ? 'Remove from Saved' : 'Save';
      // A brief overshoot as the bookmark fills in.
      if (saved && button.dataset.saved !== 'true') pop(button.querySelector('.icon'));
      button.dataset.saved = String(saved);
      button.setAttribute('aria-label', label + ' — ' + form.dataset.eventName);
      // In Saved itself the button names the action; elsewhere, the state.
      const inSaved = new URL(form.elements.return_to.value, location.href).pathname === '/saved';
      button.querySelector('span').textContent = saved ? (inSaved ? 'Remove' : 'Saved') : 'Save';
    }
    for (const reminder of document.querySelectorAll('[data-reminder-id]')) {
      if (reminder.dataset.reminderId !== id) continue;
      // Revealed by the confirmed save; a reminder shown on load doesn't fade.
      if (saved && reminder.hidden) enter(reminder);
      reminder.hidden = !saved;
    }
  };
  let saveStateTurn = 0;
  const refreshSavedState = async () => {
    const ids = [...new Set(saveForms().map(form => form.dataset.saveId))];
    if (!ids.length) return;
    const turn = ++saveStateTurn;
    try {
      // Batch loaded rows; never make per-card SQL/provider requests.
      for (let offset = 0; offset < ids.length; offset += 100) {
        const params = new URLSearchParams();
        ids.slice(offset, offset + 100).forEach(id => params.append('event_id', id));
        const response = await fetch('/api/v1/me/saved-events/states?' + params);
        if (turn !== saveStateTurn) return;
        if (response.status === 401) {
          location.reload();
          return;
        }
        if (!response.ok) throw new Error('Saved state unavailable');
        const data = await response.json();
        if (turn !== saveStateTurn) return;
        ids.slice(offset, offset + 100).forEach(id => updateSave(id, Boolean(data.states[id]), data.csrf_token));
      }
    } catch {
      if (turn !== saveStateTurn) return;
      saveForms().forEach(form => { form.querySelector('button').disabled = true; });
      saveFeedback('Saved state is unavailable. Refresh this page to try again.');
    }
  };
  const saving = new Set();
  // Mirrored in interests.js, recommendations.js and discussions.js: a write
  // that outlasts a quick confirmation swaps its icon or label for a spinner,
  // and a dropped connection gets the same wording on every action.
  const showPending = button => {
    const timer = setTimeout(() => { button.dataset.pending = ''; }, 300);
    return () => { clearTimeout(timer); delete button.dataset.pending; };
  };
  // A Discover search is an ordinary full-page GET; if the next page is slow,
  // its submit button shows the same spinner. Nothing is disabled, so the
  // native submission (and a repeat) is unchanged, and a page restored from
  // the back/forward cache drops the spinner.
  let settleSearch = () => {};
  document.addEventListener('submit', event => {
    const form = event.target.closest('.search-form');
    if (!form || event.defaultPrevented) return;
    const button = event.submitter?.matches('button') ? event.submitter : form.querySelector('button[type="submit"]');
    if (!button) return;
    settleSearch();
    settleSearch = showPending(button);
  });
  window.addEventListener('pageshow', event => { if (event.persisted) settleSearch(); });
  const disconnected = error => error.name === 'TypeError' || !navigator.onLine;
  const connectionMessage = 'Couldn\'t connect. Check your connection and try again; repeating it is safe.';
  // Save privacy is explained on the first Save in this browser rather than
  // above every result list. Storage failure falls back to page memory.
  const savePrivacyKey = 'ticketopia-save-privacy-seen';
  let savePrivacySeen = false;
  const savedMessage = () => {
    let seen = savePrivacySeen;
    savePrivacySeen = true;
    try {
      seen = seen || localStorage.getItem(savePrivacyKey) === 'true';
      localStorage.setItem(savePrivacyKey, 'true');
    } catch { /* Page memory still prevents repeating it on this page. */ }
    return seen ? 'Event saved privately.' : 'Event saved privately. Only you can see your Saved events; saving doesn\'t publish interest or reserve tickets.';
  };
  // Enlarged labels can make the sticky navigation taller than the root's
  // ordinary scroll padding. Keep the restored action above its actual edge.
  // The intermediate rail starts at the top and covers no bottom edge.
  const collectionEdge = () => {
    const nav = document.querySelector('.bottom-nav')?.getBoundingClientRect();
    return nav?.width && nav.top > 0 ? nav.top : innerHeight;
  };
  const revealCollectionControl = target => {
    target.scrollIntoView({ block: 'nearest' });
    const edge = collectionEdge();
    const rect = target.getBoundingClientRect();
    if (rect.bottom > edge) scrollBy(0, rect.bottom - edge + 16);
  };
  const focusCollectionControl = target => {
    if (!target) return;
    // Skipped rows may hold stale placeholder sizes (as in revealRow); render
    // them first so the scroll below is measured against the real layout.
    unsettleRows();
    target.focus({ preventScroll: true });
    revealCollectionControl(target);
  };
  // Keep surviving collection rows mounted: removal should not refill the page,
  // reset its reading position, or discard focus elsewhere during a slow write.
  document.addEventListener('ticketopia:collection-action', event => {
    const { form, notice, selected = false } = event.detail;
    const row = form.closest('.event-row');
    const adjacent = row?.nextElementSibling || row?.previousElementSibling;
    const shouldFocus = row?.contains(document.activeElement) || document.activeElement === document.body;
    const anchorTop = adjacent?.getBoundingClientRect().top;
    const isSaved = location.pathname === '/saved';
    const control = isSaved ? '[data-save-form] button' : '.interest-button';
    const noticeTarget = document.querySelector(isSaved ? '#saved-notice' : '[data-interest-notice]');
    if (!selected && adjacent) {
      // Surviving rows slide into the gap, measured after scroll compensation
      // and the focus handoff so neither becomes part of the motion.
      const survivors = [...row.parentElement.children].filter(node => node !== row);
      let target = null;
      flip(survivors, () => {
        row.remove();
        if (noticeTarget) noticeTarget.textContent = notice;
        scrollBy(0, adjacent.getBoundingClientRect().top - anchorTop);
        if (shouldFocus) {
          const button = adjacent.querySelector(control);
          target = button?.disabled ? adjacent.querySelector('.event-link') : button;
          focusCollectionControl(target);
        }
      });
      // WebKit can shift the scroll position as the slide ends; once the rows
      // land, bring the focused action back above the navigation if it was
      // moved there, unless the person scrolled or acted in the meantime.
      if (target) {
        let interrupted = false;
        const interrupt = () => { interrupted = true; };
        const inputs = ['wheel', 'touchstart', 'pointerdown', 'keydown'];
        for (const type of inputs) addEventListener(type, interrupt, { capture: true, passive: true });
        Promise.allSettled(survivors.map(node => node.flipAnimation?.finished)).then(() => {
          for (const type of inputs) removeEventListener(type, interrupt, { capture: true });
          if (interrupted || document.activeElement !== target) return;
          const box = target.getBoundingClientRect();
          if (box.top < 0 || box.bottom > collectionEdge()) revealCollectionControl(target);
        });
      }
      return;
    }
    // The server owns empty/error guidance and pagination. Only reload when no
    // rows survive (or a stale collection row is explicitly saved again).
    writeHistory('replaceState', { ...history.state, ticketopiaCollectionAction: {
      path: location.pathname, notice, focus: selected ? row?.dataset.eventId : '',
      shouldFocus, scrollY,
    } }, '', location.href);
    location.reload();
  });
  const collectionAction = history.state?.ticketopiaCollectionAction;
  if (collectionAction?.path === location.pathname) {
    const state = { ...history.state };
    delete state.ticketopiaCollectionAction;
    writeHistory('replaceState', state, '', location.href);
    const isSaved = location.pathname === '/saved';
    const notice = document.querySelector(isSaved ? '#saved-notice' : '[data-interest-notice]');
    if (notice) notice.textContent = collectionAction.notice;
    requestAnimationFrame(() => {
      scrollTo(0, collectionAction.scrollY);
      if (!collectionAction.shouldFocus) return;
      const row = [...document.querySelectorAll('.event-row')].find(item => item.dataset.eventId === collectionAction.focus)
        || document.querySelector('.event-row');
      const target = row?.querySelector(isSaved ? '[data-save-form] button' : '.interest-button')
        || document.querySelector('[data-collection-recovery]')
        || document.querySelector('.destination-state a[href="/"], [data-interest-empty]')
        || document.querySelector('#main h1');
      if (target?.tagName === 'H1') target.tabIndex = -1;
      focusCollectionControl(target);
    });
  }
  document.addEventListener('submit', async event => {
    const form = event.target.closest('[data-save-form]');
    if (!form) return;
    event.preventDefault();
    const id = form.dataset.saveId;
    if (saving.has(id)) return;
    saving.add(id);
    ++saveStateTurn;
    const trigger = form.querySelector('button');
    const csrf = form.elements.csrf_token.value;
    const hadFocus = document.activeElement === trigger;
    const controls = saveForms(id);
    controls.forEach(item => { item.setAttribute('aria-busy', 'true'); item.querySelector('button').disabled = true; });
    saveFeedback('Updating your private save…', id, form);
    const settle = showPending(trigger);
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 12000);
    let signIn = false;
    try {
      const response = await fetch(form.getAttribute('action'), {
        method: 'POST', body: new URLSearchParams(new FormData(form)),
        headers: { Accept: 'application/json' }, signal: controller.signal,
      });
      const data = await response.json();
      signIn = response.status === 401;
      if (!response.ok) throw new Error(data.detail || 'Your save could not be updated. Try again.');
      if (!saveForms(id).some(item => item.elements.csrf_token.value === csrf)) return;
      updateSave(data.event_id, data.saved);
      saveFeedback(data.saved ? savedMessage() : 'Event removed from Saved.', id, form);
      if (location.pathname === '/saved') {
        document.dispatchEvent(new CustomEvent('ticketopia:collection-action', { detail: {
          form, selected: data.saved,
          notice: form.dataset.eventName + (data.saved ? ' saved privately.' : ' removed from Saved.'),
        } }));
      }
    } catch (error) {
      if (saveForms(id).some(item => item.elements.csrf_token.value === csrf)) saveFeedback(disconnected(error) ? connectionMessage : ['AbortError', 'SyntaxError'].includes(error.name) ? 'The save could not be confirmed. Try again; repeating it is safe.' : error.message, id, form, true, signIn);
    } finally {
      clearTimeout(timeout); settle();
      saving.delete(id);
      document.dispatchEvent(new Event('ticketopia:save-write-end'));
      controls.forEach(item => { item.removeAttribute('aria-busy'); item.querySelector('button').disabled = false; });
      if (hadFocus && trigger.isConnected && document.activeElement === document.body) trigger.focus({ preventScroll: true });
    }
  });
  window.addEventListener('pageshow', event => {
    // Revalidate credentials and private state when returning from browser cache.
    if (event.persisted) refreshSavedState();
  });

  // Sidebar collapse and navigation customization (desktop shell).
  const sidebar = document.querySelector('[data-sidebar]');
  if (sidebar) {
    const navOrder = sidebar.querySelector('[data-nav-order]');
    const status = sidebar.querySelector('[data-nav-status]');
    const collapseKey = 'ticketopia-sidebar-collapsed-v1';
    const orderKey = 'ticketopia-nav-order-v1';
    const announce = message => {
      if (status) status.textContent = message;
    };

    // The collapsed rail can't scroll its navigation without clipping the labels
    // beside it. When short windows or enlarged text leave its destinations no
    // room, flag it so CSS lets it grow and scroll with the page; a flagged rail
    // is its content's height, so it fits again once that is within the window.
    const desktopNav = sidebar.querySelector('.desktop-nav');
    const fitRail = () => {
      const collapsed = document.body.classList.contains('nav-collapsed');
      const overflowing = sidebar.hasAttribute('data-overflowing')
        ? sidebar.offsetHeight > innerHeight + 1
        : desktopNav.scrollHeight > desktopNav.clientHeight + 1;
      sidebar.toggleAttribute('data-overflowing', collapsed && overflowing);
    };
    if (desktopNav && window.ResizeObserver) {
      const railObserver = new ResizeObserver(fitRail);
      railObserver.observe(sidebar);
      railObserver.observe(desktopNav);
      addEventListener('resize', fitRail);
    }

    const toggle = sidebar.querySelector('[data-sidebar-toggle]');
    if (toggle) {
      toggle.hidden = false;
      let collapsed = false;
      try {
        collapsed = localStorage.getItem(collapseKey) === 'true';
      } catch { /* Collapse simply starts expanded when storage is unavailable. */ }
      const applyCollapse = value => {
        document.body.classList.toggle('nav-collapsed', value);
        toggle.setAttribute('aria-expanded', String(!value));
        const label = value ? 'Expand sidebar' : 'Collapse sidebar';
        toggle.setAttribute('aria-label', label);
        toggle.title = label;
      };
      applyCollapse(collapsed);
      toggle.addEventListener('click', () => {
        collapsed = !collapsed;
        shellTransition('sidebar', () => applyCollapse(collapsed), collapsed);
        try {
          localStorage.setItem(collapseKey, String(collapsed));
        } catch { /* The toggle still works for this page view. */ }
        announce(collapsed ? 'Sidebar collapsed.' : 'Sidebar expanded.');
      });
      // Escape dismisses a collapsed-rail label without moving the pointer or
      // focus; it returns once the link is neither hovered nor focused.
      document.addEventListener('keydown', event => {
        if (event.key !== 'Escape' || !document.body.classList.contains('nav-collapsed')) return;
        for (const link of sidebar.querySelectorAll('.nav-link:is(:hover, :focus-visible)')) {
          if ('tipDismissed' in link.dataset) continue;
          link.dataset.tipDismissed = '';
          const restore = () => {
            if (link.matches(':hover, :focus')) return;
            delete link.dataset.tipDismissed;
            link.removeEventListener('pointerleave', restore);
            link.removeEventListener('focusout', restore);
          };
          link.addEventListener('pointerleave', restore);
          link.addEventListener('focusout', restore);
        }
      });
    }

    if (navOrder) {
      const groupElements = () => [...navOrder.querySelectorAll('[data-nav-group]')];
      const itemElements = group => [...group.querySelectorAll('[data-nav-item]')];
      const initialDefault = {
        groups: groupElements().map(group => group.dataset.navGroup),
        items: Object.fromEntries(groupElements().map(group => [group.dataset.navGroup, itemElements(group).map(item => item.dataset.navItem)])),
      };
      // Keep surviving choices in order and append newly introduced destinations.
      // Duplicate or non-string IDs indicate a corrupt preference, not an order.
      const reconcileIDs = (saved, defaults) => {
        if (!Array.isArray(saved) || saved.some(id => typeof id !== 'string') || new Set(saved).size !== saved.length) return null;
        const known = saved.filter(id => defaults.includes(id));
        return [...known, ...defaults.filter(id => !known.includes(id))];
      };
      const readOrder = () => {
        let saved;
        try {
          saved = JSON.parse(localStorage.getItem(orderKey));
        } catch {
          return null;
        }
        if (!saved || !saved.items || typeof saved.items !== 'object' || Array.isArray(saved.items)) return null;
        const groups = reconcileIDs(saved.groups, initialDefault.groups);
        if (!groups) return null;
        const items = {};
        for (const group of initialDefault.groups) {
          items[group] = reconcileIDs(saved.items[group] ?? [], initialDefault.items[group]);
          if (!items[group]) return null;
        }
        return { groups, items };
      };
      const applyOrder = order => {
        const groupsById = Object.fromEntries(groupElements().map(group => [group.dataset.navGroup, group]));
        for (const id of order.groups) navOrder.append(groupsById[id]);
        for (const id of order.groups) {
          const itemsById = Object.fromEntries(itemElements(groupsById[id]).map(item => [item.dataset.navItem, item]));
          for (const itemId of order.items[id]) groupsById[id].append(itemsById[itemId]);
        }
      };
      const currentOrder = () => ({
        groups: groupElements().map(group => group.dataset.navGroup),
        items: Object.fromEntries(groupElements().map(group => [group.dataset.navGroup, itemElements(group).map(item => item.dataset.navItem)])),
      });
      const persistOrder = () => {
        try {
          localStorage.setItem(orderKey, JSON.stringify(currentOrder()));
          return true;
        } catch {
          return false;
        }
      };
      const savedOrder = readOrder();
      if (savedOrder) applyOrder(savedOrder);

      // Reordered items and sections slide to their new places.
      const navNodes = (except = null) => [...navOrder.querySelectorAll('[data-nav-group], [data-nav-item]')]
        .filter(node => !except?.contains(node));
      const moveItem = (item, direction) => {
        const sibling = direction === 'up' ? item.previousElementSibling : item.nextElementSibling;
        if (!sibling || !sibling.matches('[data-nav-item]')) {
          announce('Already at the ' + (direction === 'up' ? 'top' : 'bottom') + ' of this section.');
          return;
        }
        flip(navNodes(), () => {
          if (direction === 'up') item.parentElement.insertBefore(item, sibling);
          else item.parentElement.insertBefore(sibling, item);
        });
        announce(item.querySelector('.nav-label').textContent + ' moved ' + direction + '.');
      };
      const moveGroup = (group, direction) => {
        const sibling = direction === 'up' ? group.previousElementSibling : group.nextElementSibling;
        if (!sibling || !sibling.matches('[data-nav-group]')) {
          announce('This section is already ' + (direction === 'up' ? 'first' : 'last') + '.');
          return;
        }
        flip(navNodes(), () => {
          if (direction === 'up') navOrder.insertBefore(group, sibling);
          else navOrder.insertBefore(sibling, group);
        });
        announce(group.querySelector('.nav-group-label').textContent + ' section moved ' + direction + '.');
      };
      sidebar.addEventListener('click', event => {
        const itemButton = event.target.closest('[data-move-item]');
        if (itemButton) {
          moveItem(itemButton.closest('[data-nav-item]'), itemButton.dataset.moveItem);
          itemButton.focus({ preventScroll: true });
          return;
        }
        const groupButton = event.target.closest('[data-move-group]');
        if (groupButton) {
          moveGroup(groupButton.closest('[data-nav-group]'), groupButton.dataset.moveGroup);
          groupButton.focus({ preventScroll: true });
        }
      });

      const customize = sidebar.querySelector('[data-nav-customize]');
      const actions = sidebar.querySelector('[data-nav-customize-actions]');
      if (customize && actions) {
        customize.hidden = false;
        let customizing = false;
        let snapshot = null;
        const setCustomizing = value => {
          customizing = value;
          sidebar.dataset.customizing = String(value);
          customize.setAttribute('aria-pressed', String(value));
          actions.hidden = !value;
          if (toggle) toggle.disabled = value;
          if (value) navOrder.setAttribute('tabindex', '0');
          else navOrder.removeAttribute('tabindex');
          for (const handle of sidebar.querySelectorAll('[data-nav-drag], [data-nav-group-drag]')) {
            handle.draggable = value;
          }
        };
        customize.addEventListener('click', () => {
          if (customizing) return;
          snapshot = currentOrder();
          setCustomizing(true);
          // The Customize control hides while editing; the mode's heading
          // takes focus so keyboard and screen reader users land in it.
          sidebar.querySelector('.nav-edit-title')?.focus();
          announce('Customizing navigation. Use the move buttons or drag items to reorder.');
        });
        actions.querySelector('[data-nav-customize-done]').addEventListener('click', () => {
          const saved = persistOrder();
          setCustomizing(false);
          announce(saved ? 'Navigation order saved in this browser.' : 'Navigation reordered for this page. Browser storage is unavailable, so it cannot be remembered.');
          customize.focus();
        });
        const cancelCustomization = (restoreFocus = true) => {
          if (snapshot) flip(navNodes(), () => applyOrder(snapshot));
          setCustomizing(false);
          announce('Navigation changes canceled.');
          if (restoreFocus) customize.focus();
        };
        actions.querySelector('[data-nav-customize-cancel]').addEventListener('click', () => cancelCustomization());
        actions.querySelector('[data-nav-customize-reset]').addEventListener('click', () => {
          flip(navNodes(), () => applyOrder(initialDefault));
          announce('Default order restored. Choose Done to save, or Cancel to keep your previous order.');
        });
        sidebar.addEventListener('keydown', event => {
          if (customizing && event.key === 'Escape') {
            event.preventDefault();
            cancelCustomization();
          }
        });
        matchMedia('(min-width: 72rem)').addEventListener('change', event => {
          if (!event.matches && customizing) cancelCustomization(false);
        });

        let dragged = null;
        const clearDropMarks = () => {
          for (const el of sidebar.querySelectorAll('.drop-before, .drop-after')) {
            el.classList.remove('drop-before', 'drop-after');
          }
        };
        sidebar.addEventListener('dragstart', event => {
          if (!customizing) {
            event.preventDefault();
            return;
          }
          const itemHandle = event.target.closest('[data-nav-drag]');
          const groupHandle = event.target.closest('[data-nav-group-drag]');
          if (!itemHandle && !groupHandle) {
            event.preventDefault();
            return;
          }
          dragged = itemHandle
            ? { type: 'item', el: itemHandle.closest('[data-nav-item]') }
            : { type: 'group', el: groupHandle.closest('[data-nav-group]') };
          dragged.el.classList.add('nav-dragging');
          event.dataTransfer.effectAllowed = 'move';
          event.dataTransfer.setData('text/plain', 'ticketopia-navigation');
          try {
            event.dataTransfer.setDragImage(dragged.el, 16, 16);
          } catch { /* A default drag image is fine. */ }
        });
        sidebar.addEventListener('dragover', event => {
          if (!dragged) return;
          const selector = dragged.type === 'item' ? '[data-nav-item]' : '[data-nav-group]';
          const over = event.target.closest(selector);
          clearDropMarks();
          if (!over || over === dragged.el) return;
          if (dragged.type === 'item' && over.parentElement !== dragged.el.parentElement) return;
          if (dragged.type === 'group' && over.parentElement !== navOrder) return;
          event.preventDefault();
          event.dataTransfer.dropEffect = 'move';
          const rect = over.getBoundingClientRect();
          const before = event.clientY < rect.top + rect.height / 2;
          over.classList.add(before ? 'drop-before' : 'drop-after');
        });
        sidebar.addEventListener('drop', event => {
          if (!dragged) return;
          const selector = dragged.type === 'item' ? '[data-nav-item]' : '[data-nav-group]';
          const over = event.target.closest(selector);
          if (over && over !== dragged.el && over.parentElement === dragged.el.parentElement && (over.classList.contains('drop-before') || over.classList.contains('drop-after'))) {
            event.preventDefault();
            const before = over.classList.contains('drop-before');
            // The dropped element lands where the pointer left it; neighbours slide.
            flip(navNodes(dragged.el), () => over.parentElement.insertBefore(dragged.el, before ? over : over.nextElementSibling));
            const name = dragged.type === 'item'
              ? dragged.el.querySelector('.nav-label').textContent
              : dragged.el.querySelector('.nav-group-label').textContent + ' section';
            announce(name + ' moved.');
          }
          clearDropMarks();
        });
        sidebar.addEventListener('dragend', () => {
          if (dragged) dragged.el.classList.remove('nav-dragging');
          dragged = null;
          clearDropMarks();
        });
      }
    }
  }

  for (const name of ['htmx:responseError', 'htmx:sendError', 'htmx:timeout']) {
    document.body.addEventListener(name, event => {
      if (event.target.matches('[data-sale-timing]')) {
        event.target.querySelector('[data-sale-result]').textContent = 'Sale timing could not be loaded. Reopen to retry, or view the venue page.';
        return;
      }
      if (!event.target.closest('#pagination')) return;
      const message = document.getElementById('load-error');
      if (message) message.textContent = 'More events could not be loaded. Please try again shortly.';
    });
  }
  document.body.addEventListener('htmx:beforeRequest', event => {
    if (event.target.matches('[data-sale-timing]')) {
      if (!event.target.open || event.target.querySelector('[data-venue-sale-summary]')) {
        event.preventDefault();
      } else {
        event.target.querySelector('[data-sale-result]').textContent = 'Loading sale timing…';
      }
      return;
    }
    if (!event.target.closest('#pagination')) return;
    const message = document.getElementById('load-error');
    if (message) message.textContent = '';
  });

  const detect = document.getElementById('detect-city');
  if (detect) {
    const feedback = document.getElementById('location-feedback');
    const key = 'ticketopia-browser-city-v1';
    const valid = value => value && typeof value.city === 'string' && value.city.trim().length > 0 && new TextEncoder().encode(value.city.trim()).length <= 120 && /^[A-Z]{2}$/.test(value.country_code);
    document.getElementById('browser-location').hidden = false;
    detect.addEventListener('click', async () => {
      detect.disabled = true;
      detect.textContent = 'Detecting city…';
      feedback.textContent = 'Estimating your city from your public IP address.';
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), 4000);
      try {
        let city;
        try {
          const cached = JSON.parse(localStorage.getItem(key));
          if (valid(cached) && cached.expires > Date.now() && cached.expires <= Date.now() + 86400000) city = cached;
        } catch { /* Location still works when storage is unavailable. */ }
        if (!city) {
          const response = await fetch('https://ipwho.is/?fields=success,city,country_code', { signal: controller.signal, credentials: 'omit', referrerPolicy: 'no-referrer' });
          if (!response.ok) throw new Error('Lookup unavailable');
          city = await response.json();
          if (!city.success || !valid(city)) throw new Error('City unavailable');
          try {
            localStorage.setItem(key, JSON.stringify({ city: city.city.trim(), country_code: city.country_code, expires: Date.now() + 86400000 }));
          } catch { /* An editable city does not require persistence. */ }
        }
        document.getElementById('city').value = city.city.trim();
        detect.form.elements.country.value = city.country_code;
        feedback.textContent = 'Estimated city: ' + city.city.trim() + ', ' + city.country_code + '. You can change it before searching.';
        document.getElementById('city').focus();
      } catch {
        feedback.textContent = "We couldn't detect your city. Enter a city above to find events.";
      } finally {
        clearTimeout(timeout);
        detect.disabled = false;
        detect.textContent = 'Detect my city';
      }
    });
  }

  // Carry the originating history entry through full-page event section links.
  // The one-use handoff is accepted only by the exact next same-origin page.
  const returnKey = 'ticketopia-event-return-v1';
  const stageReturn = (url, journey) => {
    try {
      sessionStorage.setItem(returnKey, JSON.stringify({ from: location.href, to: url.href, journey }));
    } catch { /* The normal return link still preserves filters without storage. */ }
  };
  const collectionPaths = new Set(['/me', '/saved', '/me/interests', '/radar', '/happening-now']);
  const isCollectionPath = path => collectionPaths.has(path) || path === '/community' || path === '/community/discussions' || /^\/users\/[^/]+$/.test(path);
  const validJourney = journey => {
    try {
      const origin = new URL(journey.origin);
      return origin.origin === location.origin && (origin.pathname === '/' || isCollectionPath(origin.pathname)) && Number.isInteger(journey.steps) && journey.steps > 0 && journey.steps < history.length;
    } catch { return false; }
  };

  const workspace = document.querySelector('[data-results-url]');
  // One request generation owns full selections and narrow same-event reads.
  let request;
  let generation = 0;
  let renderedURL = location.href;
  const sectionNames = { overview: 'Overview', discussion: 'Questions & tips', community: 'Recommendations' };
  const sectionHost = () => document.querySelector('[data-event-shell]');
  const sectionRegion = () => sectionHost()?.querySelector('[data-event-section-region]');
  const sectionStatus = () => sectionHost()?.querySelector('[data-section-status]');
  const revealEventFocus = target => {
    if (!(target instanceof HTMLElement) || target !== document.activeElement || !target.matches(':focus-visible') ||
        !sectionHost()?.contains(target) || matchMedia('(min-width: 62rem)').matches) return;
    const rect = target.getBoundingClientRect();
    const header = document.querySelector('.compact-header');
    const sticks = element => element && getComputedStyle(element).position === 'sticky';
    const top = sticks(header) ? Math.max(0, header.getBoundingClientRect().bottom) : 0;
    if (rect.top < top || rect.bottom > innerHeight) target.scrollIntoView({ block: 'center' });
  };
  // Inside the scrolling desktop preview, move only the panel. scrollIntoView
  // would also scroll the document, carrying the results beside it along.
  const scrollWithin = (target, block) => {
    const panel = target.closest('#event-context');
    if (!panel || panel.scrollHeight <= panel.clientHeight || !/(auto|scroll)/.test(getComputedStyle(panel).overflowY)) return target.scrollIntoView({ block });
    const rect = target.getBoundingClientRect(), bounds = panel.getBoundingClientRect();
    const top = rect.top - bounds.top - (parseFloat(getComputedStyle(target).scrollMarginBlockStart) || 0);
    if (block === 'center') panel.scrollTop += rect.top - bounds.top - (bounds.height - rect.height) / 2;
    else if (block === 'start' || top < 0) panel.scrollTop += top;
    else if (rect.bottom > bounds.bottom) panel.scrollTop += rect.bottom - bounds.bottom;
  };
  let restoringSectionFocus = false;
  document.addEventListener('focusin', event => {
    if (!restoringSectionFocus) requestAnimationFrame(() => revealEventFocus(event.target));
  });
  addEventListener('resize', () => requestAnimationFrame(() => revealEventFocus(document.activeElement)));
  const rememberSection = () => {
    const region = sectionRegion();
    if (!region || renderedURL !== location.href) return;
    const active = document.activeElement;
    writeHistory('replaceState', { ...history.state, ticketopiaSection: {
      url: location.href, documentScroll: scrollY,
      scroll: document.getElementById('event-context')?.scrollTop || 0,
      section: active?.dataset.eventSection || '',
      draft: active?.closest('[data-discussion-draft]')?.dataset.discussionDraft || '',
      recommendation: Boolean(active?.closest('[data-recommendation-form]')),
      focus: sectionHost().contains(active) ? active.id : '',
    } }, '', location.href);
  };
  // Record once reading settles, not every frame: continuous scrolling would
  // otherwise exhaust WebKit's history-write budget. Navigation, section
  // changes and pagehide still record immediately.
  let settleTimer;
  const recordSectionPosition = () => {
    clearTimeout(settleTimer);
    settleTimer = setTimeout(rememberSection, 200);
  };
  addEventListener('scroll', recordSectionPosition, true);
  document.addEventListener('focusin', recordSectionPosition);
  addEventListener('pagehide', rememberSection);
  // Reconcile server facts/permissions without unmounting unchanged controls.
  // Native disclosure state belongs to the reader, not to each fragment read.
  const reconcile = (old, fresh) => {
    if (old.isEqualNode(fresh) && !old.querySelector?.('input[type="hidden"]')) {
      // Enhanced actions change live hidden-input values without changing their
      // serialized attributes. Fresh return/CSRF/action values still win.
      if (old.matches?.('input[type="hidden"]')) old.value = fresh.value;
      return;
    }
    if (old.nodeType !== fresh.nodeType || old.nodeName !== fresh.nodeName) {
      old.replaceWith(fresh.cloneNode(true));
      return;
    }
    if (old.nodeType === Node.TEXT_NODE) { old.textContent = fresh.textContent; return; }
    if (old.nodeType !== Node.ELEMENT_NODE) return;
    for (const attr of [...old.attributes]) {
      if (old.matches('details') && attr.name === 'open') continue;
      // An image that failed to load stays hidden while its source is the same;
      // no new request would fire to hide it again. A new source may load.
      if (attr.name === 'hidden' && old.matches('img') && old.getAttribute('src') === fresh.getAttribute('src')) continue;
      if (!fresh.hasAttribute(attr.name)) old.removeAttribute(attr.name);
    }
    for (const attr of fresh.attributes) {
      if (old.matches('details') && attr.name === 'open') continue;
      if (old.getAttribute(attr.name) !== attr.value) old.setAttribute(attr.name, attr.value);
    }
    if (old.matches('input[type="hidden"]')) old.value = fresh.value;
    const children = [...fresh.childNodes];
    for (let i = 0; i < children.length; i++) {
      if (!old.childNodes[i]) old.append(children[i].cloneNode(true));
      else reconcile(old.childNodes[i], children[i]);
    }
    while (old.childNodes.length > children.length) old.lastChild.remove();
  };
  let recommendTurn = 0;
  const openRecommendation = host => {
    const editor = host.querySelector('[data-recommendation-editor]');
    if (editor) editor.open = true;
    const target = editor?.querySelector('textarea') || host.querySelector('[data-event-recommendations] a[href^="/auth/sign-in"]');
    if (!target) return;
    // A disclosure that is still growing open can refuse focus; retry each
    // frame briefly, but stop as soon as the person moves focus elsewhere,
    // closes the disclosure, or another Recommend starts.
    const turn = ++recommendTurn;
    const started = performance.now();
    // Focus may move only from nowhere, the editor, or the control that asked
    // for Recommend (often hidden once the section loads).
    const unclaimed = active => !active || active === document.body || editor?.contains(active) || active.matches('[data-event-section]');
    const attempt = () => {
      if (turn !== recommendTurn || !target.isConnected || (editor && !editor.open)) return;
      if (!unclaimed(document.activeElement)) return;
      target.focus();
      if (document.activeElement !== target && performance.now() - started < 500) requestAnimationFrame(attempt);
    };
    attempt();
  };
  const sectionError = (region, section, url, next, retry, retain) => {
    const message = sectionStatus();
    message.classList.remove('sr-only');
    message.textContent = sectionNames[section] + ' didn’t load.' + (retain ? ' Still showing ' + sectionNames[region.dataset.section] + '.' : '');
    const button = document.createElement('button');
    button.type = 'button'; button.className = 'button-quiet'; button.textContent = 'Retry';
    button.dataset.sectionRetry = ''; button.addEventListener('click', retry);
    const link = document.createElement('a');
    link.href = url.href; link.className = 'text-link'; link.textContent = 'Open ' + sectionNames[section];
    const actions = document.createElement('span');
    actions.className = 'event-section-recovery';
    actions.append(button, link);
    message.append(actions);
    if (!retain) {
      region.querySelector('[data-section-body]').replaceChildren();
      region.dataset.section = section;
      region.dataset.sectionThread = '';
      region.dataset.actionReturn = next.pathname + next.search;
      for (const input of sectionHost().querySelectorAll('input[name="return_to"]')) input.value = region.dataset.actionReturn;
      if (region.dataset.presentation === 'context') {
        sectionHost().dataset.contextSection = section;
        sectionHost().dataset.contextThread = '';
      }
      // No fresh nav arrived, so move the mark here as the server would render it.
      const nav = sectionHost().querySelector('.event-section-nav');
      slideTab(nav, () => {
        const mark = nav?.querySelector('.tab-mark') || Object.assign(document.createElement('span'), { className: 'tab-mark' });
        mark.setAttribute('aria-hidden', 'true');
        mark.remove();
        for (const item of sectionHost().querySelectorAll('[data-event-section]')) {
          if (item.dataset.eventSection !== section) { item.removeAttribute('aria-current'); continue; }
          item.setAttribute('aria-current', 'page');
          item.append(mark);
        }
      });
    }
  };
  // WebKit does not focus links on mouse click, so remember the clicked section
  // link rather than trusting document.activeElement.
  let clickedSection = null;
  document.addEventListener('click', event => { clickedSection = event.target.closest?.('[data-event-section]') || null; }, true);
  document.addEventListener('click', event => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const jump = event.target.closest?.('[data-event-jump]');
    if (!jump) return;
    const target = document.getElementById(jump.hash.slice(1));
    if (!target) return;
    // A reading shortcut should not add a step to section or results history.
    event.preventDefault();
    target.focus({ preventScroll: true });
    scrollWithin(target, 'start');
    revealEventFocus(target);
  });
  const selectionParams = ['selected_event', 'section', 'recommend', 'selected_thread', 'reply_to', 'discussion_cursor', 'discussion_post', 'discussion_from'];
  const selectionHistoryURL = next => {
    if (!workspace) return next;
    // Load more can finish during a panel/section request. Keep its current,
    // normalized results URL and cursor, merging only the requested selection.
    const current = new URL(location.href);
    for (const key of selectionParams) {
      current.searchParams.delete(key);
      for (const value of next.searchParams.getAll(key)) current.searchParams.append(key, value);
    }
    current.hash = next.hash;
    return current;
  };
  // A private write that ends while a section read is in flight can leave that
  // fragment older than the confirmed state (a plan, save or post). Such a read
  // is repeated rather than reconciling its controls over the newer ones.
  // switchSection's own viewer-changed reconcile is not a write.
  // Counts visibility changes either way: a read that started hidden, or saw the
  // tab hide or return, is not trusted to show the viewer's private plans.
  let visibilityChanges = 0;
  document.addEventListener('visibilitychange', () => { visibilityChanges++; });
  let sectionWritesEnded = 0;
  for (const type of ['ticketopia:save-write-end', 'ticketopia:activity-write-end', 'ticketopia:discussion-saved']) {
    document.addEventListener(type, () => { sectionWritesEnded++; });
  }
  const switchSection = async (url, next, push = true, recommend = false, confirmation = null, force = false) => {
    const host = sectionHost();
    const region = sectionRegion();
    const section = url.pathname.includes('/discussions') ? 'discussion' : url.searchParams.get('section') || 'overview';
    const panel = region.dataset.presentation === 'context';
    const activated = clickedSection?.isConnected ? clickedSection : document.activeElement;
    const retryHadFocus = activated?.matches('[data-section-retry]') && activated === document.activeElement;
    clickedSection = null;
    const saved = !push && !confirmation && history.state?.ticketopiaSection?.url === location.href ? history.state.ticketopiaSection : null;
    request?.abort();
    const turn = ++generation;
    const writes = sectionWritesEnded;
    const shownSince = document.hidden ? -1 : visibilityChanges;
    if (!force && push && region.dataset.section === section && !region.dataset.sectionThread && !url.pathname.includes('/discussions') && !region.querySelector('[data-section-retry]') && (!recommend || new URL(location.href).searchParams.get('recommend') === 'true')) {
      region.removeAttribute('aria-busy');
      sectionStatus().textContent = '';
      if (recommend) openRecommendation(host);
      return;
    }
    if (push) rememberSection();
    // Existing draft mechanisms also retain programmatic reply/key changes and
    // in-memory drafts when browser storage is blocked.
    document.dispatchEvent(new Event('ticketopia:remember-drafts'));
    request = new AbortController();
    const currentRequest = request;
    const timeout = setTimeout(() => currentRequest.abort(), 12000);
    const message = sectionStatus();
    const previousSection = region.dataset.section;
    message.classList.remove('sr-only');
    // A write's confirmation was already announced by the form; stay quiet.
    const retained = region.querySelector('[data-section-body]').firstElementChild;
    const context = retained ? ' Still showing ' + sectionNames[previousSection] + '.' : '';
    message.textContent = confirmation ? '' : 'Loading ' + sectionNames[section] + '.' + context;
    if (retryHadFocus) {
      message.tabIndex = -1;
      message.focus({ preventScroll: true });
    }
    region.setAttribute('aria-busy', 'true');
    try {
      const headers = { 'X-Ticketopia-Section': 'true' };
      if (panel) headers['X-Ticketopia-Panel'] = 'true';
      const response = await fetch(url, { signal: currentRequest.signal, headers, credentials: 'same-origin' });
      if (turn !== generation || !host.isConnected) return;
      if (response.status === 401 || response.redirected) {
        withholdPlans(host);
        // The session is gone: pending private reads (interest states) are void.
        document.dispatchEvent(new Event('ticketopia:viewer-changed'));
        for (const form of host.querySelectorAll('[data-save-form], [data-interest-form], [data-discussion-form], [data-recommendation-form]')) {
          const link = document.createElement('a');
          link.href = url.href; link.className = 'text-link'; link.textContent = 'Reload to check your account';
          form.replaceWith(link);
        }
        host.querySelectorAll('[data-reminder-id]').forEach(link => link.remove());
      }
      if (!response.ok || response.redirected || !response.headers.get('Content-Type')?.includes('text/html')) throw new Error('Section unavailable');
      const parsed = new DOMParser().parseFromString(await response.text(), 'text/html');
      if (turn !== generation || !host.isConnected) return;
      if (writes !== sectionWritesEnded) return switchSection(url, next, push, recommend, confirmation, true);
      const fresh = parsed.body.querySelector(':scope > [data-event-section-region]');
      const metadata = parsed.body.querySelector(':scope > template[data-event-shell-state]');
      const shell = metadata?.content.querySelector('[data-event-shell]');
      const thread = url.pathname.includes('/discussions/') ? decodeURIComponent(url.pathname.split('/')[4]) : '';
      if (parsed.body.children.length !== 2 || !fresh || !shell?.hasAttribute('data-viewer-key') || fresh.dataset.eventId !== host.dataset.eventShell || shell.dataset.eventShell !== host.dataset.eventShell || fresh.dataset.section !== section || fresh.dataset.presentation !== region.dataset.presentation || fresh.dataset.sectionThread !== thread || !fresh.dataset.actionReturn || fresh.querySelector('script')) throw new Error('Unrecognized section');
      for (const selector of ['[data-shell-facts]', '.event-primary-actions', '.event-section-nav', '.event-participation', '.event-provenance']) {
        const old = host.querySelector(selector), replacement = shell.querySelector(selector);
        if (!old || !replacement) throw new Error('Missing event controls');
      }
      // Reconcile all sensitive state, including signed-out controls, fresh CSRF,
      // permissions and warnings. No private fragment HTML enters browser storage.
      if (host.dataset.viewerKey !== shell.dataset.viewerKey) {
        ++saveStateTurn;
        document.dispatchEvent(new Event('ticketopia:viewer-changed'));
        // Loaded result rows belong to the previous session too. Withhold their
        // private controls until an ordinary, fresh results read reconciles them.
        for (const group of document.querySelectorAll('[data-event-actions], [data-interest-details]')) {
          if (host.contains(group)) continue;
          const reload = document.createElement('a');
          reload.href = workspace?.dataset.resultsUrl || location.href;
          reload.className = 'text-link'; reload.textContent = 'Reload account controls';
          group.replaceChildren(reload);
        }
      }
      host.dataset.viewerKey = shell.dataset.viewerKey;
      slideTab(host.querySelector('.event-section-nav'), () => {
        for (const selector of ['[data-shell-facts]', '.event-primary-actions', '.event-section-nav', '.event-participation', '.event-provenance']) reconcile(host.querySelector(selector), shell.querySelector(selector));
      });
      if (!panel) reconcile(host.querySelector('.event-identity > .event-image'), shell.querySelector('.event-image'));
      const body = region.querySelector('[data-section-body]');
      body.replaceChildren(...fresh.querySelector('[data-section-body]').childNodes);
      // Only a reader-chosen section/thread fades in, not restores or refreshes.
      if (push && !confirmation) enter(body);
      Object.assign(region.dataset, fresh.dataset);
      if (panel) {
        host.dataset.contextSection = section;
        host.dataset.contextThread = thread;
      }
      if (push) {
        const state = { ...history.state };
        delete state.ticketopiaSection; delete state.ticketopiaPanel;
        if (validJourney(state.ticketopiaReturn)) state.ticketopiaReturn = { ...state.ticketopiaReturn, steps: state.ticketopiaReturn.steps + 1 };
        writeHistory('pushState', state, '', selectionHistoryURL(next));
      }
      renderedURL = location.href;
      guardHiddenPlans(host, shownSince);
      window.htmx?.process(host);
      document.dispatchEvent(new Event('ticketopia:section-loaded'));
      message.classList.add('sr-only');
      message.textContent = confirmation ? '' : sectionNames[section] + ' loaded.';
      await new Promise(resolve => requestAnimationFrame(() => {
        if (turn !== generation) { resolve(); return; }
        if (retryHadFocus && document.activeElement !== message) {
          rememberSection();
          resolve();
          return;
        }
        if (saved && !retryHadFocus) {
          const context = document.getElementById('event-context');
          if (context) context.scrollTop = saved.scroll;
          scrollTo(0, saved.documentScroll);
          let target = [...host.querySelectorAll('[data-discussion-draft]')].find(form => form.dataset.discussionDraft === saved.draft)?.querySelector('textarea');
          if (saved.recommendation) target = host.querySelector('[data-recommendation-form] textarea');
          target ||= [...host.querySelectorAll('[data-event-section]')].find(link => link.dataset.eventSection === saved.section);
          target ||= saved.focus ? document.getElementById(saved.focus) : null;
          if (target) {
            for (let disclosure = target.closest('details'); disclosure; disclosure = disclosure.parentElement.closest('details')) {
              disclosure.open = true;
            }
            restoringSectionFocus = true;
            try { target.focus({ preventScroll: true }); }
            finally { restoringSectionFocus = false; }
          }
        } else if (recommend) openRecommendation(host);
        else if (confirmation) {
          const post = [...region.querySelectorAll('.discussion-post')].find(item => item.id === 'post-' + confirmation.post);
          let target = post;
          if (confirmation.action === 'helpful' || confirmation.action === 'unhelpful') acknowledge(target = post?.querySelector('.helpful-button'), confirmation.action);
          else if (confirmation.action === 'same_question' || confirmation.action === 'not_same_question') target = post?.querySelector('.same-question-button') || post;
          else if (confirmation.action === 'edit') target = post?.querySelector('.discussion-more > summary');
          if (target) { if (target === post) target.tabIndex = -1; target.focus({ preventScroll: true }); }
          if (confirmation.action === 'create' || confirmation.action === 'edit') arrive(post);
          if (confirmation.action !== 'create') {
            if (panel) document.getElementById('event-context').scrollTop = confirmation.scroll;
            scrollTo(0, confirmation.documentScroll);
          }
        } else if (url.hash === '#discussion-composer') (region.querySelector('#discussion-composer textarea') || region.querySelector('#discussion-composer a[href^="/auth/sign-in"]'))?.focus();
        else if (url.hash.startsWith('#post-') && region.querySelector(url.hash)) {
          const post = region.querySelector(url.hash);
          post.tabIndex = -1;
          post.focus({ preventScroll: true });
          scrollWithin(post, 'center');
        } else {
          // Persistent links usually keep focus themselves, but WebKit leaves
          // focus on the nearest focusable container (the scrollable panel) or
          // the body. Do not reclaim it after the reader has already moved to
          // a newly loaded control.
          const unclaimed = document.activeElement === document.body || (document.activeElement !== activated && document.activeElement?.contains(activated));
          if (activated.isConnected && host.contains(activated) && unclaimed) activated.focus({ preventScroll: true });
          const nav = host.querySelector('.event-section-nav');
          const rect = nav.getBoundingClientRect();
          const bounds = panel && matchMedia('(min-width: 62rem)').matches ? document.getElementById('event-context').getBoundingClientRect() : { top: 0, bottom: innerHeight };
          if (rect.bottom < bounds.top || rect.top > bounds.bottom) scrollWithin(nav, 'nearest');
          if (push) revealEventFocus(document.activeElement);
        }
        if (retryHadFocus && document.activeElement === message) {
          const current = host.querySelector('.event-section-nav [aria-current="page"]');
          current?.focus({ preventScroll: true });
          revealEventFocus(current);
        }
        rememberSection();
        resolve();
      }));
    } catch {
      if (turn !== generation || !host.isConnected) return;
      sectionError(region, section, url, next, () => switchSection(url, next, push, recommend, confirmation, true), push || Boolean(confirmation));
      if (retryHadFocus && document.activeElement === message) message.querySelector('[data-section-retry]')?.focus();
    } finally {
      clearTimeout(timeout);
      if (turn === generation) region.removeAttribute('aria-busy');
    }
  };
  // The viewer's private plans: same-night notes and the Your plans stage. They
  // are withheld until a fresh read confirms the same viewer. Reports whether
  // anything was shown.
  const withholdPlans = root => {
    const shown = root.querySelector('[data-same-night], [data-plans-status]:not([hidden])') !== null;
    root.querySelectorAll('[data-same-night]').forEach(note => note.remove());
    root.querySelectorAll('[data-plans-status]').forEach(status => { status.hidden = true; });
    return shown;
  };
  // Event content can land after the tab hid, or after it hid and came back,
  // in which time another tab may have switched accounts. Each read records the
  // hide count when it starts; content whose read spanned a hide has its plans
  // withheld until a fresh foreground read confirms the viewer.
  const recheckPlans = () => {
    const host = sectionHost();
    if (!host || !sectionRegion()) return;
    // A hidden tab keeps the flag; the read starts when the tab returns.
    if (document.hidden) { host.dataset.recheckPlans = ''; return; }
    delete host.dataset.recheckPlans;
    withholdPlans(host);
    const current = new URL(location.href);
    const sectionURL = host.querySelector('[data-context-thread-url]')?.dataset.contextThreadUrl ||
      host.querySelector('[data-event-section][aria-current="page"]')?.href;
    switchSection(workspace && sectionURL ? new URL(sectionURL, current) : current, current, false, false, null, true);
  };
  // shownSince is the visibility-change count when a visible read started, or -1.
  const guardHiddenPlans = (host, shownSince) => {
    if (!host || (!document.hidden && shownSince === visibilityChanges) || !withholdPlans(host)) return;
    host.dataset.recheckPlans = '';
    // Already back in the foreground: re-read now rather than on the next return.
    if (!document.hidden) setTimeout(recheckPlans);
  };
  // An event page rendered in a background tab never saw a hide: treat its
  // first showing like a return.
  if (document.hidden) guardHiddenPlans(sectionHost(), -1);
  // interests.js: a confirmed response spanned a hide. Recheck now, or on return.
  document.addEventListener('ticketopia:recheck-plans', event => {
    const host = event.target.closest?.('[data-event-shell]');
    if (!host) return;
    host.dataset.recheckPlans = '';
    if (!document.hidden) setTimeout(recheckPlans);
  });
  addEventListener('pagehide', event => {
    if (event.persisted) withholdPlans(document);
  });
  // A different tab can switch accounts while this document stays alive.
  // Withhold the old plans before showing it again, even if revalidation fails.
  document.addEventListener('visibilitychange', () => {
    const host = sectionHost();
    if (!host || !sectionRegion()) return;
    if (document.hidden) {
      if (withholdPlans(host)) host.dataset.recheckPlans = '';
      return;
    }
    if (host.hasAttribute('data-recheck-plans') || host.querySelector('[data-same-night]')) recheckPlans();
  });
  if (!workspace) {
    if (isCollectionPath(location.pathname)) {
      document.addEventListener('click', event => {
        if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        const link = event.target.closest('[data-event-link]');
        if (!link) return;
        // Artwork links leave the tab order, so they restore focus to the title.
        writeHistory('replaceState', { ...history.state, ticketopiaCollection: {
          url: location.href, scroll: scrollY, focus: link.dataset.id,
          linkIndex: [...document.querySelectorAll('[data-event-link]:not([tabindex="-1"])')].filter(item => item.dataset.id === link.dataset.id).indexOf(link),
        } }, '', location.href);
        stageReturn(new URL(link.href), { origin: location.href, steps: 1 });
      });
      window.addEventListener('pageshow', event => {
        const filters = document.querySelector('[data-interest-stage-filter]');
        const stage = filters?.dataset.interestStageFilter ? filters.querySelector('[aria-current="page"]') : null;
        // Filtered lists reload if the browser restores the old document.
        // Consume the return handoff on the fresh list.
        if (stage && event.persisted) return;
        let returnedToStage = false;
        if (stage) {
          try {
            const pending = JSON.parse(sessionStorage.getItem(returnKey));
            returnedToStage = pending?.to === location.href && pending.journey?.restoreInterestStage === true;
            if (returnedToStage) sessionStorage.removeItem(returnKey);
          } catch { /* History restoration still works without storage. */ }
        }
        const saved = history.state?.ticketopiaCollection;
        if (saved?.url !== location.href) {
          if (returnedToStage) stage.focus();
          return;
        }
        requestAnimationFrame(() => {
          scrollTo(0, saved.scroll);
          const links = [...document.querySelectorAll('[data-event-link]:not([tabindex="-1"])')].filter(link => link.dataset.id === saved.focus);
          const eventLink = links[saved.linkIndex] || links.find(link => link.matches('.event-link')) || links[0];
          if (eventLink) {
            eventLink.focus({ preventScroll: true });
          } else {
            // The event can move to another stage while its details are open.
            stage?.focus();
          }
        });
      });
    }
    const back = document.querySelector('[data-return-results]');
    if (!back) return;
    try {
      const pending = JSON.parse(sessionStorage.getItem(returnKey));
      sessionStorage.removeItem(returnKey);
      const source = pending?.from ? new URL(pending.from) : null;
      if (source) source.hash = ''; // Browsers omit fragments from the referrer.
      if (source?.href === document.referrer && pending.to === location.href && validJourney(pending.journey)) {
        writeHistory('replaceState', { ...history.state, ticketopiaReturn: pending.journey }, '', location.href);
      }
    } catch { /* Direct links and unavailable storage use the server return URL. */ }
    if (!validJourney(history.state?.ticketopiaReturn) && document.referrer) {
      const immediate = { origin: document.referrer, steps: 1 };
      if (validJourney(immediate)) writeHistory('replaceState', { ...history.state, ticketopiaReturn: immediate }, '', location.href);
    }
    back.addEventListener('click', event => {
      const journey = history.state?.ticketopiaReturn;
      if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || !validJourney(journey)) return;
      event.preventDefault();
      const origin = new URL(journey.origin);
      if (origin.pathname === '/me/interests' && origin.searchParams.has('stage')) {
        stageReturn(origin, { restoreInterestStage: true });
      }
      history.go(-journey.steps);
    });
    document.addEventListener('submit', event => {
      const form = event.target;
      const journey = history.state?.ticketopiaReturn;
      if (!form.matches('.attendance-form') || !validJourney(journey)) return;
      const origin = new URL(journey.origin);
      if (origin.pathname !== '/me/interests' || !origin.searchParams.has('stage')) return;
      // The native POST redirects to the event, adding a history entry.
      const target = new URL(form.elements.return_to.value, location.origin);
      if (target.origin === location.origin && target.pathname === location.pathname) {
        stageReturn(target, { ...journey, steps: journey.steps + 1 });
      }
    });
    document.addEventListener('click', event => {
      if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const link = event.target.closest('a[href]');
      if (!link) return;
      const url = new URL(link.href);
      const host = sectionHost();
      if (host && host.contains(link) && link.matches('[data-panel-link]') && url.origin === location.origin && url.pathname === location.pathname) {
        event.preventDefault();
        switchSection(url, url, true, url.searchParams.get('recommend') === 'true');
        return;
      }
      if (url.href === location.href) {
        event.preventDefault();
        return;
      }
      const journey = history.state?.ticketopiaReturn;
      if (url.origin === location.origin && url.pathname.startsWith('/events/') && validJourney(journey)) stageReturn(url, { ...journey, steps: journey.steps + 1 });
    });
    addEventListener('popstate', () => {
      if (!sectionRegion()) return;
      const url = new URL(location.href);
      switchSection(url, url, false, url.searchParams.get('recommend') === 'true', null, true);
    });
    addEventListener('pageshow', event => {
      if (event.persisted && sectionRegion()) {
        const url = new URL(location.href);
        switchSection(url, url, false, url.searchParams.get('recommend') === 'true', null, true);
      }
    });
    document.addEventListener('ticketopia:discussion-saved', event => {
      // Expanded conversations refresh themselves (discussions.js).
      if (!sectionRegion()?.contains(event.target) || event.target.closest('[data-inline-replies]')) return;
      const url = new URL(location.href);
      const target = new URL(event.detail.location, location.origin);
      if (event.detail.action === 'create' && target.pathname.includes('/discussions/')) return;
      event.preventDefault();
      switchSection(url, url, false, false, { ...event.detail, documentScroll: scrollY }, true);
    });
    return;
  }

  const context = document.getElementById('event-context');
  const previewTemplate = name => document.getElementById('preview-' + name + '-template').content.cloneNode(true);
  const status = document.getElementById('selection-status');
  const desktop = matchMedia('(min-width: 62rem)');
  let lastFocusID = new URL(location.href).searchParams.get('selected_event') || '';
  let resultsScroll = history.state?.ticketopiaResults?.scroll ?? scrollY;

  const rememberPanel = () => {
    const active = document.activeElement;
    writeHistory('replaceState', { ...history.state, ticketopiaPanel: {
      url: location.href, scroll: context.scrollTop, documentScroll: scrollY,
      draft: active?.closest('[data-discussion-draft]')?.dataset.discussionDraft || '',
    } }, '', location.href);
  };
  const restorePanel = saved => {
    context.scrollTop = saved.scroll;
    if (!desktop.matches) scrollTo(0, saved.documentScroll);
    const draft = [...context.querySelectorAll('[data-discussion-draft]')].find(form => form.dataset.discussionDraft === saved.draft);
    if (draft) {
      for (let disclosure = draft.closest('details'); disclosure; disclosure = disclosure.parentElement.closest('details')) {
        disclosure.open = true;
      }
      draft.querySelector('textarea')?.focus({ preventScroll: true });
    }
  };

  const markSelection = id => {
    for (const row of document.querySelectorAll('.event-row')) {
      const selected = row.dataset.eventId === id;
      row.dataset.selected = String(selected);
      const title = row.querySelector('.event-link');
      if (selected) title?.setAttribute('aria-current', 'true');
      else title?.removeAttribute('aria-current');
    }
    workspace.classList.toggle('has-selection', Boolean(id));
  };
  const selectedRow = () => document.querySelector('.event-row[data-selected="true"]');
  // Opening or closing the desktop preview reflows the results (cards become
  // rows), stranding the selected row. Called in the same task as the reflow, the
  // correction lands before paint, so nothing visibly jumps or animates. Rows
  // that stayed fully visible are left alone unless `center` is requested, and a
  // row taller than the viewport aligns its start with the root scroll padding.
  // Skipped rows still have their pre-reflow size, so every row renders first.
  const revealRow = (row, center) => {
    if (!row) return;
    unsettleRows();
    const rect = row.getBoundingClientRect();
    // The scroll padding clears a stuck agenda heading; a row under it isn't visible.
    const inset = parseFloat(getComputedStyle(document.documentElement).scrollPaddingBlockStart) || 0;
    if (!center && rect.top >= inset && rect.bottom <= innerHeight) return;
    scrollTo(0, scrollY + rect.top - Math.max(inset, (innerHeight - rect.height) / 2));
  };
  const detailURL = (id, section = 'overview', recommend = false) => {
    const url = new URL('/events/' + encodeURIComponent(id), location.origin);
    url.searchParams.set('return_to', workspace.dataset.resultsUrl);
    if (section !== 'overview') url.searchParams.set('section', section);
    if (recommend) url.searchParams.set('recommend', 'true');
    return url;
  };
  const fetchPanel = (url, controller) => {
    const response = fetch(url, { signal: controller.signal, headers: { 'X-Ticketopia-Panel': 'true' } });
    response.catch(() => {});
    return response;
  };
  // Pressing a result starts its preview request, which the click that follows
  // adopts (full pages get the same head start from speculation rules). A press
  // that becomes a scroll or a long-press cancels it; one left unclaimed is
  // dropped by the next selection. Every scroll that begins on a result is also
  // a touch press, so touch waits for a short hold or the release (still before
  // the click); the pointercancel that starts panning usually comes first.
  const touchHold = 100;
  let pressed = null;
  let touch = null;
  const clearTouch = () => {
    clearTimeout(touch?.timer);
    touch = null;
  };
  const dropPressed = () => {
    pressed?.controller.abort();
    pressed = null;
  };
  // Private writes can stale an unclaimed panel, including one fetched while
  // the write was pending. Drop at both boundaries, even on uncertain failures,
  // and after a browser-cache restore. A claimed panel compares writesEnded
  // instead: select refetches it when a write finished during its request.
  let writesEnded = 0;
  const invalidatePress = () => { clearTouch(); dropPressed(); };
  document.addEventListener('submit', invalidatePress, true);
  for (const type of ['ticketopia:save-write-end', 'ticketopia:activity-write-end', 'ticketopia:discussion-saved', 'ticketopia:viewer-changed']) {
    document.addEventListener(type, () => { writesEnded++; invalidatePress(); });
  }
  window.addEventListener('pageshow', event => { if (event.persisted) invalidatePress(); });
  // A press prefetch began before select records the hide count.
  document.addEventListener('visibilitychange', () => { if (document.hidden) invalidatePress(); });
  const freshPress = href => pressed?.href === href && performance.now() - pressed.at < 5000;
  const takePressed = url => {
    const claimed = freshPress(url.href) ? pressed : null;
    if (claimed) pressed = null;
    else dropPressed();
    return claimed;
  };
  const startPress = link => {
    const href = new URL(link.href);
    const id = link.dataset.id || decodeURIComponent(href.pathname.split('/').pop());
    if (sectionHost()?.dataset.eventShell === id) return;
    const url = detailURL(id, href.searchParams.get('section') || 'overview', href.searchParams.get('recommend') === 'true');
    if (freshPress(url.href)) return;
    dropPressed();
    const controller = new AbortController();
    pressed = { href: url.href, at: performance.now(), writes: writesEnded, controller, response: fetchPanel(url, controller) };
  };
  const releaseTouch = () => {
    const link = touch?.link;
    clearTouch();
    if (link) startPress(link);
  };
  document.addEventListener('pointerdown', event => {
    if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = event.target.closest('[data-event-link]');
    if (!link || link.closest('[data-thread-link]')) return;
    clearTouch();
    if (event.pointerType !== 'touch') return startPress(link);
    touch = { id: event.pointerId, link, timer: setTimeout(releaseTouch, touchHold) };
  });
  document.addEventListener('pointerup', event => {
    if (touch?.id === event.pointerId) releaseTouch();
  });
  document.addEventListener('pointercancel', () => {
    clearTouch();
    dropPressed();
  });
  // #pagination names the cursor of its last rendered page. The URL mirrors it
  // as through=, so reload and Back get every loaded page, with current private
  // state, in the first response; history itself keeps only position and focus.
  // Selection URLs are built from location.href and carry it along.
  const syncThrough = () => {
    const here = new URL(location.href);
    let cursor = document.getElementById('pagination')?.dataset.pageCursor || '';
    if (cursor === here.searchParams.get('cursor')) cursor = '';
    // Any URLSearchParams write re-encodes the query, so only write a change.
    if (cursor === (here.searchParams.get('through') || '')) return;
    let url = here;
    if (cursor) {
      // The cursor is bound to the normalized filters, including a remembered
      // or located city and default dates, so the URL spells them out.
      url = new URL(workspace.dataset.resultsUrl, location.origin);
      for (const [key, value] of here.searchParams) if (selectionParams.includes(key)) url.searchParams.append(key, value);
      url.searchParams.set('through', cursor);
    } else url.searchParams.delete('through');
    const current = renderedURL === location.href;
    // Panel and section positions are keyed to this entry's URL; keep them.
    const state = { ...history.state };
    for (const key of ['ticketopiaPanel', 'ticketopiaSection']) {
      if (state[key]?.url === location.href) state[key] = { ...state[key], url: url.href };
    }
    writeHistory('replaceState', state, '', url);
    if (current) renderedURL = location.href;
  };
  // A stale or capped through renders fewer pages; correct the URL to match.
  syncThrough();
  // Rows appended by Load more (out-of-band, before the new #pagination loads)
  // settle in as one batch; rows already read don't move.
  let rowsBeforePage = null;
  let pageHadFocus = false;
  // Whether that focus showed a ring (keyboard), which the next row inherits.
  let pageFocusVisible = false;
  // A page that continues the last calendar stretch repeats its agenda
  // heading; keep the one already shown. Results are date-sorted whenever
  // headings exist, so a key seen again is a continuation. Rows arrive by an
  // out-of-band swap, so this runs on the mutation itself, before paint.
  const agenda = document.getElementById('event-list');
  // The same pre-paint pass starts the new page's entrance, so rows never show
  // at rest first. The first few cascade so the page's start reads; the rest
  // arrive with the last of them rather than lengthening a long page. When a
  // visible focus ring will move into the new rows, they all enter at once, so
  // the focused row is never held transparent.
  const cascade = [0, 40, 70, 90];
  let pageEntered = 0;
  if (agenda && window.MutationObserver) {
    new MutationObserver(records => {
      let shown = null;
      for (const item of agenda.querySelectorAll(':scope > .event-group')) {
        if (item.dataset.eventGroup === shown) item.remove();
        else shown = item.dataset.eventGroup;
      }
      if (rowsBeforePage === null) return;
      for (const record of records) for (const node of record.addedNodes) {
        if (node.nodeType !== 1 || !node.isConnected) continue;
        const delay = pageFocusVisible ? 0 : cascade[Math.min(pageEntered++, cascade.length - 1)];
        enter(node, { opacity: [0, 1], translate: ['0 .375rem', '0 0'] }, 200, delay);
      }
    }).observe(agenda, { childList: true });
  }
  document.addEventListener('htmx:beforeRequest', event => {
    if (!event.target.closest?.('#pagination')) return;
    rowsBeforePage = document.getElementById('event-list')?.children.length ?? null;
    pageHadFocus = Boolean(document.activeElement?.closest('#pagination'));
    pageFocusVisible = pageHadFocus && document.activeElement.matches(':focus-visible');
    pageEntered = 0;
  });
  document.addEventListener('htmx:load', event => {
    if (event.target.id !== 'pagination') return;
    syncThrough();
    const list = document.getElementById('event-list');
    const rows = rowsBeforePage === null ? [] : [...list?.children || []].slice(rowsBeforePage);
    rowsBeforePage = null;
    // The swap removed the pressed Load more; continue from the first new
    // event rather than dropping keyboard focus to the page.
    if (pageHadFocus && (!document.activeElement || document.activeElement === document.body)) {
      (rows.find(item => item.matches('.event-row'))?.querySelector('.event-link') || event.target.querySelector('a[href], button:not([hidden])'))?.focus();
    }
    pageHadFocus = false;
    pageFocusVisible = false;
  });
  // Same-document Back/Forward keeps the loaded rows, so the entry it lands
  // on must name them too. Registered before restoreSelection reads the URL.
  addEventListener('popstate', syncThrough);
  const rememberResults = () => {
    if (!document.getElementById('event-list')) return;
    writeHistory('replaceState', { ...history.state, ticketopiaResults: {
      url: workspace.dataset.resultsUrl,
      scroll: desktop.matches || !workspace.classList.contains('has-selection') ? scrollY : resultsScroll,
      focus: lastFocusID,
    } }, '', location.href);
  };
  const leaveResults = link => {
    rememberPanel();
    rememberResults();
    const url = new URL(link.href);
    url.searchParams.set('return_to', workspace.classList.contains('has-selection') ? location.pathname + location.search : workspace.dataset.resultsUrl);
    link.href = url.href;
    stageReturn(url, { origin: location.href, steps: 1 });
  };
  const restoreResults = event => {
    // A back/forward-cache restore keeps the live results; the persisted
    // pageshow handlers revalidate their private state.
    if (event.persisted) return;
    const saved = history.state?.ticketopiaResults;
    const list = document.getElementById('event-list');
    if (!list || !saved || saved.url !== workspace.dataset.resultsUrl) return;
    requestAnimationFrame(() => {
      if (workspace.classList.contains('has-selection') && !desktop.matches) return;
      scrollTo(0, saved.scroll);
      const row = [...list.children].find(item => item.dataset.eventId === saved.focus);
      row?.querySelector('.event-link')?.focus({ preventScroll: true });
    });
  };
  window.addEventListener('pageshow', restoreResults);

  const showError = (id, url, retry) => {
    context.replaceChildren(previewTemplate('error'));
    const title = [...workspace.querySelectorAll('.event-row h3 .event-link')].find(link => link.dataset.id === id)?.textContent.trim();
    if (title) {
      const name = context.querySelector('[data-preview-event-name]');
      name.textContent = title;
      name.hidden = false;
    }
    const button = context.querySelector('[data-preview-retry]');
    button.hidden = false;
    button.addEventListener('click', retry);
    const link = context.querySelector('[data-preview-open]');
    link.href = url.href;
  };
  const select = async (id, section, push = true, recommend = false, conversation = null, confirmation = null) => {
    const shownSince = document.hidden ? -1 : visibilityChanges;
    const next = new URL(location.href);
    next.searchParams.set('selected_event', id);
    if (section !== 'overview') next.searchParams.set('section', section);
    else next.searchParams.delete('section');
    if (recommend) next.searchParams.set('recommend', 'true');
    else next.searchParams.delete('recommend');
    for (const key of ['selected_thread', 'reply_to', 'discussion_cursor', 'discussion_post', 'discussion_from']) next.searchParams.delete(key);
    if (conversation) {
      const parts = conversation.pathname.split('/');
      if (parts[4]) next.searchParams.set('selected_thread', decodeURIComponent(parts[4]));
      if (conversation.searchParams.has('reply_to')) next.searchParams.set('reply_to', conversation.searchParams.get('reply_to'));
      if (conversation.searchParams.has('cursor')) next.searchParams.set('discussion_cursor', conversation.searchParams.get('cursor'));
      // A selected contribution (such as the first new reply) survives Back/Forward and reload.
      if (conversation.searchParams.has('post_id')) next.searchParams.set('discussion_post', conversation.searchParams.get('post_id'));
      if (conversation.searchParams.has('from')) next.searchParams.set('discussion_from', conversation.searchParams.get('from'));
    }
    const url = conversation || detailURL(id, section, recommend);
    url.searchParams.set('return_to', workspace.dataset.resultsUrl);
    if (sectionHost()?.dataset.eventShell === id) {
      if (push) { rememberPanel(); rememberResults(); }
      await switchSection(url, next, push, recommend, confirmation, !push || Boolean(confirmation));
      markSelection(new URL(location.href).searchParams.get('selected_event'));
      return;
    }
    const panelHadFocus = context.contains(document.activeElement);
    const savedPanel = !push && history.state?.ticketopiaPanel?.url === location.href ? history.state.ticketopiaPanel : null;
    request?.abort();
    const early = takePressed(url);
    request = early?.controller || new AbortController();
    const currentRequest = request;
    const turn = ++generation;
    if (push) {
      if (desktop.matches || !workspace.classList.contains('has-selection')) resultsScroll = scrollY;
      rememberPanel();
      rememberResults();
    }
    // Reveal the initial/different-event loading and recovery surface on compact
    // layouts; its URL is still committed only after a validated response.
    const opening = !workspace.classList.contains('has-selection');
    // A superseded open leaves the selection to whichever select/close followed.
    const reveal = () => {
      if (turn !== generation) return;
      markSelection(id);
      if (push && desktop.matches) revealRow(selectedRow(), opening);
      context.replaceChildren(previewTemplate('loading'));
    };
    const shown = push && opening && desktop.matches ? shellTransition('preview', reveal) : (reveal(), Promise.resolve());
    context.setAttribute('aria-busy', 'true');
    status.textContent = 'Loading event preview.';
    const timeout = setTimeout(() => currentRequest.abort(), 12000);
    try {
      let writes = early ? early.writes : writesEnded;
      const pending = early?.response || fetchPanel(url, currentRequest);
      await shown;
      let response = await pending;
      // Writes ending after insertion update the panel's controls in place.
      while (writes !== writesEnded) {
        writes = writesEnded;
        response = await fetchPanel(url, currentRequest);
      }
      if (!response.ok || response.redirected) throw new Error('Event unavailable');
      const html = await response.text();
      if (turn !== generation) return;
      const parsed = new DOMParser().parseFromString(html, 'text/html');
      const fresh = parsed.body.querySelector(':scope > [data-event-shell]');
      if (parsed.body.children.length !== 1 || fresh?.dataset.eventShell !== id || fresh.dataset.contextSection !== section) throw new Error('Unrecognized event');
      if (push) {
        const state = { ...history.state };
        delete state.ticketopiaPanel; delete state.ticketopiaSection;
        writeHistory('pushState', state, '', selectionHistoryURL(next));
      }
      renderedURL = location.href;
      markSelection(id);
      context.replaceChildren(fresh);
      guardHiddenPlans(fresh, shownSince);
      window.htmx?.process(context);
      context.scrollTop = 0;
      const heading = context.querySelector('.context-heading h2');
      heading.setAttribute('tabindex', '-1');
      if (confirmation) {
        const post = [...context.querySelectorAll('.discussion-post')].find(item => item.id === 'post-' + confirmation.post);
        let target = heading;
        if (confirmation.action === 'helpful' || confirmation.action === 'unhelpful') {
          const helpful = post?.querySelector('.helpful-button');
          acknowledge(helpful, confirmation.action);
          target = helpful || heading;
        }
        else if (confirmation.action === 'same_question' || confirmation.action === 'not_same_question') target = post?.querySelector('.same-question-button') || heading;
        else if (confirmation.action === 'edit') target = post?.querySelector('.discussion-more > summary') || heading;
        else if (confirmation.action === 'remove' && post) { post.tabIndex = -1; target = post; }
        if (confirmation.action === 'create' || confirmation.action === 'edit') arrive(post);
        if (confirmation.action !== 'create') {
          context.scrollTop = confirmation.scroll;
          if (!desktop.matches) scrollTo(0, confirmation.documentScroll);
        }
        target.focus({ preventScroll: true });
      } else if (savedPanel) {
        restorePanel(savedPanel);
      } else if (conversation?.hash === '#discussion-composer') {
        const composer = context.querySelector('#discussion-composer textarea')
          || context.querySelector('#discussion-composer a[href^="/auth/sign-in"]')
          || heading;
        composer.focus();
      } else if (conversation?.hash.startsWith('#post-') && context.querySelector(conversation.hash)) {
        // A selected contribution, such as the first new reply: focus and show it.
        const post = context.querySelector(conversation.hash);
        post.tabIndex = -1;
        post.focus({ preventScroll: true });
        scrollWithin(post, 'center');
      } else if (recommend) openRecommendation(context);
      // A chosen event takes focus on every layout so screen readers land on what
      // was selected; history restores keep focus where the browser left it.
      else if (push || panelHadFocus || !desktop.matches) {
        if (!desktop.matches) scrollTo(0, 0);
        (desktop.matches ? context : heading).focus({ preventScroll: true });
      }
      status.textContent = confirmation?.notice || 'Event preview loaded: ' + context.querySelector('.context-heading h2').textContent;
    } catch {
      if (turn === generation) {
        showError(id, url, () => select(id, section, push, recommend, conversation, confirmation));
        if (panelHadFocus || !desktop.matches) context.querySelector('[data-preview-retry]')?.focus();
        status.textContent = 'Event preview could not be loaded.';
      }
    } finally {
      clearTimeout(timeout);
      if (turn === generation) context.removeAttribute('aria-busy');
    }
  };
  const closeContext = (push = true) => {
    const turn = ++generation;
    request?.abort();
    context.removeAttribute('aria-busy');
    if (push) {
      rememberSection();
      rememberPanel();
      const url = new URL(location.href);
      url.searchParams.delete('selected_event');
      url.searchParams.delete('section');
      url.searchParams.delete('recommend');
      for (const key of ['selected_thread', 'reply_to', 'discussion_cursor', 'discussion_post', 'discussion_from']) url.searchParams.delete(key);
      writeHistory('pushState', { ...history.state }, '', url);
    }
    renderedURL = location.href;
    status.textContent = 'Event preview closed.';
    const viewed = selectedRow();
    const close = () => {
      if (turn !== generation) return;
      markSelection('');
      context.replaceChildren(previewTemplate('empty'));
      const trigger = [...document.querySelectorAll('.event-link')].find(link => link.dataset.id === lastFocusID);
      trigger?.focus({ preventScroll: true });
      // Hidden results may not have kept their rows' sizes.
      if (!desktop.matches) {
        unsettleRows(); scrollTo(0, resultsScroll);
        // A reflow while they were hidden (text size, rotation) can leave that
        // offset away from the result. The focused title must clear the sticky
        // header and floating navigation; scroll-padding accounts for both.
        if (trigger) {
          const box = trigger.getBoundingClientRect();
          const css = getComputedStyle(document.documentElement);
          const top = parseFloat(css.scrollPaddingBlockStart) || 0;
          const bottom = innerHeight - (parseFloat(css.scrollPaddingBlockEnd) || 0);
          if (box.top < top || box.bottom > bottom) trigger.scrollIntoView({ block: 'nearest' });
        }
      } else if (push) revealRow(viewed, false);
    };
    if (push && desktop.matches) shellTransition('preview', close, true);
    else close();
  };
  document.addEventListener('click', event => {
    if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const close = event.target.closest('[data-close-context]');
    if (close) {
      event.preventDefault();
      closeContext();
      return;
    }
    const thread = event.target.closest('#event-context [data-thread-link], .event-row [data-thread-link]');
    // Inside an expanded conversation only Open full conversation leaves it;
    // replies, Reply and paging stay in place (discussions.js).
    if (thread && (!thread.closest('[data-inline-replies]') || thread.matches('.inline-full'))) {
      event.preventDefault();
      const url = new URL(thread.href);
      if (thread.closest('.event-row')) lastFocusID = decodeURIComponent(url.pathname.split('/')[2]);
      select(decodeURIComponent(url.pathname.split('/')[2]), 'discussion', true, false, url);
      return;
    }
    const link = event.target.closest('[data-event-link], #event-context [data-panel-link]');
    if (!link) {
      const open = event.target.closest('#event-context a');
      if (open) {
        const url = new URL(open.href);
        if (url.origin === location.origin && url.pathname.startsWith('/events/')) leaveResults(open);
      }
      return;
    }
    const url = new URL(link.href);
    const id = link.dataset.id || decodeURIComponent(url.pathname.split('/').pop());
    lastFocusID = id;
    event.preventDefault();
    select(id, url.searchParams.get('section') || 'overview', true, url.searchParams.get('recommend') === 'true');
  });
  const restoreSelection = () => {
    const params = new URL(location.href).searchParams;
    const id = params.get('selected_event');
    let conversation = null;
    if (id && (params.has('selected_thread') || params.has('discussion_cursor'))) {
      conversation = new URL('/events/' + encodeURIComponent(id) + '/discussions' + (params.has('selected_thread') ? '/' + encodeURIComponent(params.get('selected_thread')) : ''), location.origin);
      if (params.has('reply_to')) conversation.searchParams.set('reply_to', params.get('reply_to'));
      if (params.has('discussion_cursor')) conversation.searchParams.set('cursor', params.get('discussion_cursor'));
      if (params.has('discussion_from')) conversation.searchParams.set('from', params.get('discussion_from'));
      if (params.has('discussion_post')) {
        conversation.searchParams.set('post_id', params.get('discussion_post'));
        conversation.hash = 'post-' + params.get('discussion_post');
      }
    }
    if (id) select(id, params.get('section') || 'overview', false, params.get('recommend') === 'true', conversation);
    else closeContext(false);
  };
  addEventListener('popstate', restoreSelection);
  addEventListener('pagehide', () => { rememberPanel(); rememberResults(); });
  document.addEventListener('ticketopia:discussion-saved', event => {
    // Expanded conversations refresh themselves (discussions.js).
    if (!context.contains(event.target) || event.target.closest('[data-inline-replies]')) return;
    event.preventDefault();
    const url = new URL(event.detail.location, location.origin);
    const confirmation = { ...event.detail, scroll: context.scrollTop, documentScroll: scrollY };
    if (url.pathname.includes('/discussions')) select(decodeURIComponent(url.pathname.split('/')[2]), 'discussion', event.detail.action === 'create', false, url, confirmation);
    else restoreSelection();
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted && workspace.classList.contains('has-selection')) restoreSelection();
    else if (workspace.classList.contains('has-selection') && history.state?.ticketopiaPanel?.url === location.href) {
      requestAnimationFrame(() => restorePanel(history.state.ticketopiaPanel));
    }
  });
  desktop.addEventListener('change', () => {
    if (!workspace.classList.contains('has-selection')) return;
    if (!desktop.matches) {
      resultsScroll = scrollY;
      scrollTo(0, 0);
      if (!context.contains(document.activeElement)) context.focus({ preventScroll: true });
    } else {
      // The compact offset predates the desktop reflow; follow the row instead.
      const row = selectedRow();
      if (row) revealRow(row, false);
      else { unsettleRows(); scrollTo(0, resultsScroll); }
    }
  });
})();
