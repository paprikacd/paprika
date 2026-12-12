// Local-only browser contract. Every URL is fulfilled from disk or aborted.
// No real Google or Flaggr endpoint receives data; this is not GA DebugView validation.
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || '../landing/node_modules/playwright');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const root = path.join(__dirname, '../landing');
const origin = 'https://paprikacd.github.io';

(async () => {
  const browser = await chromium.launch({ headless: true, ...(process.env.PLAYWRIGHT_CHANNEL ? { channel: process.env.PLAYWRIGHT_CHANNEL } : {}) });
  try {
    for (const width of [390, 1280]) {
      const page = await browser.newPage({ viewport: { width, height: 900 } });
      let gaRequests = 0;
      await page.route('**/*', async (route) => {
        const url = new URL(route.request().url());
        if (url.origin !== origin) {
          if (url.hostname === 'www.googletagmanager.com') gaRequests += 1;
          return route.abort();
        }
        if (url.pathname === '/paprika/analytics-config.js') {
          return route.fulfill({
            contentType: 'text/javascript',
            body: 'window.PAPRIKA_ANALYTICS={enabled:true,origin:"https://paprikacd.github.io",gaMeasurementId:"G-TEST1234",gaPrivacyReviewed:true,flaggrEnabled:true};',
          });
        }
        if (!url.pathname.startsWith('/paprika/')) return route.abort();
        const relative = url.pathname.slice('/paprika/'.length) || 'index.html';
        if (relative.includes('..')) return route.abort();
        const file = path.join(root, relative);
        if (!fs.existsSync(file) || !fs.statSync(file).isFile()) return route.abort();
        const contentType = relative.endsWith('.js') ? 'text/javascript' : relative.endsWith('.css') ? 'text/css' : relative.endsWith('.html') ? 'text/html' : 'application/octet-stream';
        return route.fulfill({ contentType, body: fs.readFileSync(file) });
      });

      await page.goto(origin + '/paprika/');
      const banner = page.locator('#paprika-cookie-banner');
      await banner.waitFor({ state: 'visible' });
      assert.equal(gaRequests, 0, 'Zero GA requests before opt-in');
      if (process.env.SCREENSHOT_DIR) {
        await page.screenshot({ path: path.join(process.env.SCREENSHOT_DIR, `paprika-cookie-banner-${width}.png`) });
      }

      // Decline hides banner and sends zero requests.
      await page.getByRole('button', { name: 'Decline', exact: true }).click();
      await banner.waitFor({ state: 'hidden' });
      assert.equal(gaRequests, 0);

      // Re-open via footer Cookie preferences and accept.
      await page.getByRole('button', { name: 'Cookie preferences', exact: true }).click();
      await banner.waitFor({ state: 'visible' });
      await page.getByRole('button', { name: 'Accept analytics', exact: true }).click();
      await page.waitForTimeout(60);
      assert.equal(gaRequests, 1);
      assert.equal(await page.evaluate(() => window.dataLayer.filter((e) => e[0] === 'event').length), 1);

      // Re-open and revoke consent -> reloads with analytics off.
      await page.getByRole('button', { name: 'Cookie preferences', exact: true }).click();
      await page.getByRole('button', { name: 'Turn analytics off', exact: true }).click();
      await page.waitForLoadState();
      assert.equal(gaRequests, 1);
      await page.close();
    }
    console.log('Browser PASS: mobile/desktop unified cookie banner, decline, accept, footer preferences, withdrawal/reload.');
  } finally {
    await browser.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
