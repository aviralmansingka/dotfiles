const fs = require('fs');
const path = require('path');
const { toHTML } = require(path.resolve(__dirname, '../../../../scripts/holo-shot'));
(async () => {
  const { chromium } = require('playwright');
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 3000, height: 2000 }, deviceScaleFactor: 2 });
  for (const f of process.argv.slice(2)) {
    await page.setContent(toHTML(fs.readFileSync(f, 'utf8')));
    await page.evaluate(() => document.fonts.ready);
    await page.locator('#term').screenshot({ path: f.replace(/\.ansi$/, '.png') });
  }
  await browser.close();
})();
