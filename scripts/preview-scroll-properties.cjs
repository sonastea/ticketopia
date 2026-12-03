// Run against the read-only scripts/css-preview fixture server.
const assert = require('node:assert/strict');
const playwright = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const base = process.env.CSS_BASE_URL || 'http://127.0.0.1:18088';
const engine = process.env.BROWSER_ENGINE || 'chromium';
const seed = Number(process.env.PROPERTY_SEED ?? 20261203);
const runs = Number(process.env.PROPERTY_RUNS ?? 25);
const report = {seed, runs, engine, properties: {}, errors: []};

const events = ['ticketmaster:CSS_0', 'ticketmaster:CSS_1'];
const sections = ['overview', 'discussion', 'community'];
const modes = ['desktop', 'compact', 'page'];
const inputs = ['pointer', 'keyboard'];
const jump = '[data-event-jump]';
const nav = '[data-event-section]';
const summary = 'details > summary:first-of-type';
const replies = '[data-replies-toggle]';
// Only local controls: no close, external links, or event/page navigation.
const selectors = [jump, nav, summary, replies];
const minWidth = mode => mode === 'desktop' ? 992 : 320;
const maxWidth = mode => mode === 'compact' ? 991 : 1920;
const minHeight = mode => mode === 'desktop' ? 560 : 390;

function mulberry32(state) {
  return () => {
    let n = state = (state + 0x6D2B79F5) >>> 0;
    n = Math.imul(n ^ (n >>> 15), n | 1);
    n ^= n + Math.imul(n ^ (n >>> 7), n | 61);
    return ((n ^ (n >>> 14)) >>> 0) / 0x100000000;
  };
}

const frames = page => page.evaluate(() => new Promise(resolve =>
  requestAnimationFrame(() => requestAnimationFrame(resolve))));

async function settled(page) {
  await frames(page);
  await page.waitForFunction(() => {
    const shell = document.querySelector('[data-event-shell]');
    if (!shell?.querySelector('[data-event-section-region]') ||
        document.querySelector('#event-context[aria-busy], [data-event-section-region][aria-busy], [data-inline-replies][aria-busy]')) return false;
    return !document.getAnimations().some(animation => {
      if (!animation.pending && animation.playState !== 'running') return false;
      const effect = animation.effect, target = effect?.target;
      return effect?.pseudoElement?.startsWith('::view-transition') ||
        target?.type?.startsWith('::view-transition') || animation.animationName?.includes('view-transition') ||
        (target instanceof Node && shell.contains(target) && Number.isFinite(effect.getComputedTiming().endTime));
    });
  });
  await frames(page);
}

async function load(page, {mode, width, height, event, section}) {
  await page.setViewportSize({width, height});
  const url = new URL(mode === 'page' ? `/events/${event}` : '/', base);
  if (mode !== 'page') url.searchParams.set('selected_event', event);
  if (section !== 'overview') url.searchParams.set('section', section);
  const response = await page.goto(url.href);
  assert.ok(response?.ok(), `Fixture did not load: ${url.href}`);
  await page.evaluate(() => document.fonts.ready.then(() => {}));
  await settled(page);
  const region = page.locator('[data-event-section-region]');
  assert.equal(await region.getAttribute('data-event-id'), event);
  assert.equal(await region.getAttribute('data-section'), section);
}

async function catalog(page) {
  const cases = [];
  for (const event of events) for (const section of sections) {
    await load(page, {mode: 'desktop', width: 1440, height: 900, event, section});
    const controls = await page.locator('#event-context').evaluate((panel, selectors) =>
      selectors.flatMap(selector => [...panel.querySelectorAll(selector)].flatMap((node, index) => {
        for (let details = node.closest('details:not([open])'); details;
          details = details.parentElement.closest('details:not([open])')) {
          if (!details.querySelector(':scope > summary')?.contains(node)) return [];
        }
        if (!node.getClientRects().length || getComputedStyle(node).visibility !== 'visible' ||
            node.closest('[hidden], [inert]') || node.matches(':disabled')) return [];
        const name = (node.getAttribute('aria-label') || node.innerText).trim().replace(/\s+/g, ' ');
        return [{selector, index, name, href: node.getAttribute('href')}];
      })), selectors);
    assert.equal(controls.filter(control => control.selector === jump).length, 2, 'Both jump links must be exercised');
    assert.equal(controls.filter(control => control.selector === nav).length, sections.length, 'All section links must be exercised');
    cases.push(...controls.map(control => ({event, section, control})));
  }
  return cases;
}

async function snapshot(page, mode, hash) {
  return page.evaluate(({mode, hash}) => {
    const panel = document.querySelector('#event-context');
    const root = document.scrollingElement;
    const bounds = {top: 0, bottom: root.clientHeight, left: 0, right: root.clientWidth};
    if (mode === 'desktop') {
      const rect = panel.getBoundingClientRect();
      const top = rect.top + panel.clientTop, left = rect.left + panel.clientLeft;
      bounds.top = Math.max(bounds.top, top);
      bounds.bottom = Math.min(bounds.bottom, top + panel.clientHeight);
      bounds.left = Math.max(bounds.left, left);
      bounds.right = Math.min(bounds.right, left + panel.clientWidth);
    } else {
      const header = document.querySelector('.compact-header');
      if (header && getComputedStyle(header).position === 'sticky') {
        bounds.top = Math.max(bounds.top, header.getBoundingClientRect().bottom);
      }
    }
    const target = hash && document.getElementById(decodeURIComponent(hash.slice(1)));
    const active = document.activeElement;
    return {scrollY, panelTop: panel?.scrollTop ?? 0, bounds, url: location.href,
      section: document.querySelector('[data-event-section-region]').dataset.section,
      clicked: window.previewScrollClicked === true, focused: active.id || active.tagName,
      targetFocused: Boolean(target && target === active), rect: target ? target.getBoundingClientRect().toJSON() : null};
  }, {mode, hash});
}

async function activate(page, control, input, key) {
  await control.evaluate(node => {
    window.previewScrollClicked = false;
    node.addEventListener('click', () => { window.previewScrollClicked = true; }, {once: true});
  });
  if (input === 'pointer') {
    const box = await control.boundingBox();
    assert.ok(box, 'Pointer control has no box');
    const point = {x: box.x + box.width / 2, y: box.y + box.height / 2};
    assert.ok(await control.evaluate((node, {x, y}) => node.contains(document.elementFromPoint(x, y)), point),
      `Pointer setup did not expose the control centre: ${JSON.stringify(point)}`);
    await page.mouse.click(point.x, point.y);
  } else {
    await control.evaluate(node => node.focus({preventScroll: true}));
    await page.keyboard.press(key);
  }
  await settled(page);
}

async function probe(page, spec, isolation) {
  await load(page, spec);
  await page.evaluate(({mode, fraction, pixels, panelFraction}) => {
    const root = document.scrollingElement;
    scrollTo({top: pixels ?? Math.round((root.scrollHeight - root.clientHeight) * fraction), behavior: 'instant'});
    if (mode === 'desktop') {
      const panel = document.querySelector('#event-context');
      const style = getComputedStyle(panel);
      if (style.position !== 'sticky' || !/^(auto|scroll)$/.test(style.overflowY)) {
        throw new Error('Desktop fixture does not have a sticky scrolling preview');
      }
      panel.scrollTop = Math.round((panel.scrollHeight - panel.clientHeight) * panelFraction);
    }
  }, spec);
  await settled(page);
  const {mode, input, key, control: {selector, index, href}} = spec;
  const control = page.locator(mode === 'page' ? '[data-event-shell]' : '#event-context').locator(selector).nth(index);
  const hash = selector === jump ? new URL(href, base).hash : null;
  const state = () => snapshot(page, mode, hash);
  const initial = await state();
  let revealedDocument = false;
  if (input === 'pointer') {
    // Reveal by scrolling the reading surface, never using locator.click().
    revealedDocument = await control.evaluate((node, {desktop, bounds: {top, bottom}}) => {
      const visible = (low, high) => {
        const rect = node.getBoundingClientRect(), centre = (rect.top + rect.bottom) / 2;
        return {centre, inside: centre >= low + 1 && centre <= high - 1};
      };
      let {centre, inside} = visible(top, bottom);
      if (inside) return false;
      if (!desktop) { scrollBy({top: centre - (top + bottom) / 2, behavior: 'instant'}); return true; }
      node.closest('#event-context').scrollTop += centre - (top + bottom) / 2;
      // Before the preview sticks, part of it can sit below the window, so a
      // person scrolls the page to reach its end. Do the same, then measure.
      ({centre, inside} = visible(0, innerHeight));
      if (inside) return false;
      scrollBy({top: centre - innerHeight / 2, behavior: 'instant'});
      return true;
    }, {desktop: mode === 'desktop', bounds: initial.bounds});
    await settled(page);
  }
  const before = await state();
  if (mode === 'desktop' && !revealedDocument) assert.equal(before.scrollY, initial.scrollY, 'Setup scrolled the results');
  const expectedSection = await control.getAttribute('data-event-section');
  await activate(page, control, input, key);
  const after = await state();
  const result = {initialScroll: initial.scrollY, before, after};
  const reason = !after.clicked ? 'Control did not receive activation' : '';
  if (isolation) {
    result['preview isolation'] = reason || (before.scrollY !== after.scrollY ? 'Activation scrolled the results' :
      expectedSection && after.section !== expectedSection ? `Section did not switch to ${expectedSection}` : '');
    return result;
  }

  const {rect, bounds} = after;
  // CSS client dimensions round to integer pixels; DOMRects do not.
  const clipped = !rect || rect.top < bounds.top - 0.5 || rect.bottom > bounds.bottom + 0.5 ||
    rect.left < bounds.left - 0.5 || rect.right > bounds.right + 0.5;
  result['jump landing'] = reason || (after.url !== before.url ? 'Jump changed the URL' :
    !after.targetFocused ? 'Jump did not focus its href target' : clipped ? 'Jump target is clipped' : '');
  // After the first jump, a pointer reveal could move the reading position.
  // Activate the same link again with the keyboard without revealing it first.
  await activate(page, control, 'keyboard', 'Enter');
  const repeated = result.repeated = await state();
  result.idempotence = reason || (!repeated.clicked ? 'Second jump did not receive activation' :
    repeated.scrollY !== after.scrollY ? 'Second jump moved the document' :
    repeated.panelTop !== after.panelTop ? 'Second jump moved the preview' : '');
  return result;
}

async function shrink(page, property, spec, result) {
  let best = {spec: {...spec, pixels: result.initialScroll}, result};
  const isolation = property === 'preview isolation';
  // Try the lower bound first, then bisect. Revisit scroll after resizing.
  for (const [key, min] of [['pixels', 0], ['width', minWidth(spec.mode)], ['height', minHeight(spec.mode)], ['pixels', 0]]) {
    let low = min - 1;
    while (best.spec[key] > min && best.spec[key] - low > 1) {
      const value = low === min - 1 ? min : Math.floor((low + best.spec[key]) / 2);
      const candidate = {...best.spec, [key]: value};
      let measured;
      try { measured = await probe(page, candidate, isolation); }
      catch { /* A candidate without usable setup is not the same failure. */ }
      if (measured?.[property] === result[property]) best = {spec: candidate, result: measured};
      else low = value;
    }
  }
  return best;
}

function counterexample(property, {spec, result}) {
  const {width, height, fraction, ...details} = spec;
  const {before, after, repeated, initialScroll} = result;
  const [start, end] = property === 'idempotence' ? [after, repeated] : [before, after];
  return {seed, viewport: {width, height}, ...details, initialScroll, reason: result[property],
    scrollY: {before: start.scrollY, after: end.scrollY, delta: end.scrollY - start.scrollY},
    panelScrollTop: {before: start.panelTop, after: end.panelTop, delta: end.panelTop - start.panelTop},
    ...(property === 'jump landing' ? {focused: after.focused, targetRect: after.rect,
      visibleBounds: after.bounds, urlBefore: before.url, urlAfter: after.url} : {})};
}

async function main() {
  assert.ok(Number.isInteger(seed) && seed >= 0 && seed <= 0xFFFFFFFF, 'PROPERTY_SEED must be an unsigned 32-bit integer');
  assert.ok(Number.isSafeInteger(runs) && runs > 0, 'PROPERTY_RUNS must be a positive integer');
  console.log(`PROPERTY_SEED=${seed} PROPERTY_RUNS=${runs}`);
  const random = mulberry32(seed);
  const integer = (min, max) => min + Math.floor(random() * (max - min + 1));
  const pick = list => list[integer(0, list.length - 1)];
  const scrollFraction = () => pick([0, 1, random(), random(), random()]);
  const sample = list => Array.from({length: runs}, () => pick(list));
  const browser = await playwright[engine].launch({headless: true,
    executablePath: engine === 'chromium' ? process.env.CHROMIUM_EXECUTABLE : undefined});
  try {
    const context = await browser.newContext({serviceWorkers: 'block'});
    await context.route('**/*', route => {
      const req = route.request();
      if (['GET', 'HEAD'].includes(req.method())) return route.continue();
      report.errors.push(`Blocked unexpected write: ${req.method()} ${req.url()}`);
      return route.abort();
    });
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    page.on('pageerror', error => report.errors.push(error.message));
    const all = await catalog(page);
    const jumps = all.filter(row => row.control.selector === jump);
    const generate = (row, mode, input, edge) => ({...row, mode, input,
      width: edge?.[0] ?? integer(minWidth(mode), maxWidth(mode)),
      height: edge?.[1] ?? integer(minHeight(mode), 1200),
      fraction: edge?.[2] ?? scrollFraction(), panelFraction: scrollFraction(),
      key: input === 'keyboard' && [summary, replies].includes(row.control.selector) && random() < 0.5 ? 'Space' : 'Enter'});
    // Cover each named control and event/section pair, then sample the catalog.
    const coverage = new Set(events.flatMap(event => sections.map(section =>
      pick(all.filter(row => row.event === event && row.section === section)))));
    const controlKey = row => `${row.control.selector}:${row.control.name}`;
    for (const key of new Set(all.map(controlKey))) {
      if (![...coverage].some(row => controlKey(row) === key)) coverage.add(pick(all.filter(row => controlKey(row) === key)));
    }
    const isolationCases = [...coverage, ...sample(all)].flatMap((row, i) => inputs.map(input =>
      generate(row, 'desktop', input, [[992, 560, 0], [1920, 1200, 1]][i])));
    const jumpCases = modes.flatMap(mode => [...new Set(jumps.map(row => row.control.href))].flatMap((href, i) =>
      inputs.map(input => generate(pick(jumps.filter(row => row.control.href === href)), mode, input,
        i ? [maxWidth(mode), 1200, 1] : [minWidth(mode), minHeight(mode), 0]))));
    jumpCases.push(...sample(jumps).map(row => generate(row, pick(modes), pick(inputs))));

    const firstFailures = {};
    async function check(spec, properties) {
      let result;
      try { result = await probe(page, spec, properties[0] === 'preview isolation'); }
      catch (error) { report.errors.push({case: spec, error: error.message}); return; }
      for (const property of properties) {
        const tally = report.properties[property] ??= {passed: 0, failed: 0};
        if (result[property]) {
          tally.failed++;
          firstFailures[property] ??= {spec, result};
        } else tally.passed++;
      }
    }
    for (const spec of isolationCases) await check(spec, ['preview isolation']);
    for (const spec of jumpCases) await check(spec, ['jump landing', 'idempotence']);
    for (const [property, {spec, result}] of Object.entries(firstFailures)) {
      report.properties[property].counterexample = counterexample(property, await shrink(page, property, spec, result));
    }
  } finally {
    await browser.close();
  }
}

main().catch(error => { report.errors.push(error.message); }).finally(() => {
  console.log(JSON.stringify(report, null, 2));
  if (report.errors.length || Object.values(report.properties).some(property => property.failed)) process.exitCode = 1;
});
