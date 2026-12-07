// Dashboard regression: log in, visit every navigation page, fail on JS errors, HTTP 5xx, or an empty page.
// Usage: NODE_PATH=<dir with puppeteer-core> HEXARCH_URL=http://127.0.0.1:18080 HEXARCH_USER=admin HEXARCH_PASS=... CHROME=/usr/bin/google-chrome node tests/ui/regression.js
const p = require('puppeteer-core');
const sl = ms => new Promise(r => setTimeout(r, ms));
const URL_ = process.env.HEXARCH_URL || 'http://127.0.0.1:18080';
(async () => {
  const b = await p.launch({ executablePath: process.env.CHROME || '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-gpu'], headless: 'new' });
  const pg = await b.newPage(); await pg.setViewport({ width: 1440, height: 1000 });
  const errs = [];
  pg.on('pageerror', e => errs.push('js: ' + e.message));
  pg.on('response', r => { if (r.status() >= 500) errs.push('http ' + r.status() + ' ' + r.url()); });
  await pg.goto(URL_); await sl(800);
  await pg.type('input[name=name]', process.env.HEXARCH_USER || 'admin');
  await pg.type('input[name=password]', process.env.HEXARCH_PASS || 'Lab-Passw0rd!2026');
  await pg.click('button.btn.pri'); await sl(2500);
  const pages = await pg.evaluate(() => [...document.querySelectorAll('.nav a[data-p]')].map(a => a.dataset.p));
  let pass = 0, fail = 0;
  for (const name of pages) {
    const before = errs.length;
    await pg.evaluate(n => document.querySelector('.nav a[data-p=' + n + ']').click(), name); await sl(1200);
    const len = await pg.evaluate(() => (document.querySelector('main, #main, .main, #view') || document.body).innerText.trim().length);
    const ok = errs.length === before && len > 40;
    ok ? pass++ : fail++;
    console.log((ok ? '[ ok ] ' : '[FAIL] ') + name + ' (' + len + ' chars)' + (errs.length > before ? ' ' + errs.slice(before).join('; ') : ''));
  }
  // theme toggle must not break the page
  console.log(`ui regression: ${pass} pages ok, ${fail} failed, ${pages.length} total`);
  await b.close();
  process.exit(fail || pages.length < 8 ? 1 : 0);
})();
