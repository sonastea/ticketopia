const assert = require('node:assert/strict');
const path = require('node:path');
const playwright = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const base = process.env.SAVED_BASE_URL;
const engine = process.env.BROWSER_ENGINE || 'chromium';

(async () => {
  const browser = await playwright[engine].launch({ executablePath: engine === 'chromium' ? process.env.CHROMIUM_EXECUTABLE : undefined });
  try {
    for (const [width, zoom, javaScriptEnabled] of [[1440, false, true], [390, false, true], [320, true, false]]) {
      const context = await browser.newContext({ viewport: { width, height: 844 }, javaScriptEnabled, reducedMotion: 'reduce' });
      await context.addCookies([{ name: 'ticketopia_session', value: process.env.SAVED_FIXTURE_TOKEN, url: base }]);
      const page = await context.newPage();
      await page.goto(base + '/saved');
      if (zoom) await page.evaluate(() => { document.documentElement.style.fontSize = '200%'; });
      const notice = page.locator('.saved-update');
      assert.equal(await notice.count(), 1);
      assert.ok(await notice.getByText('Venue changed: North Hall → East Hall').isVisible());
      assert.ok(await notice.getByText('Changed since you saved').isVisible());
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      const link = notice.getByRole('link', { name: /Event history for/ });
      assert.ok((await link.boundingBox()).height >= 44);
      await link.focus();
      assert.ok(await link.evaluate(el => {
        const { x, y, width, height } = el.getBoundingClientRect();
        return el.contains(document.elementFromPoint(x + width / 2, y + height / 2));
      }), 'Focused history link clears the navigation');
      if (process.env.SAVED_UPDATES_SCREENSHOTS) {
        await page.screenshot({ path: path.join(process.env.SAVED_UPDATES_SCREENSHOTS, `${engine}-${width}.png`) });
      }
      if (javaScriptEnabled && process.env.AXE_SCRIPT) {
        assert.deepEqual(await require('./axe-scan.cjs')(page, process.env.AXE_SCRIPT), []);
      }
      if (engine === 'chromium' && width === 390) {
        await page.emulateMedia({ forcedColors: 'active' });
        await page.keyboard.press('Tab');
        await link.focus();
        assert.equal(await link.evaluate(el => getComputedStyle(el).outlineStyle), 'solid');
      }
      await link.press('Enter');
      await page.waitForURL(url => url.hash === '#event-history');
      await page.locator('details[open] #event-history').waitFor();
      assert.ok(await page.getByText('Moved from North Hall', { exact: true }).isVisible());
      await context.addCookies([{ name: 'ticketopia_session', value: process.env.SAVED_OTHER_TOKEN, url: base }]);
      await page.goto(base + '/saved');
      assert.equal(await page.locator('.saved-update').count(), 0);
      await context.close();
      console.log(`${engine} ${width}px${zoom ? ' at 200% without JavaScript' : ''}: notice, history link and account isolation passed`);
    }
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
