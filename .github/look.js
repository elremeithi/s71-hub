// Temporary: one look at the public sign-in page, printed into the log as pictures.
const pw = require('playwright-core');
(async () => {
  for (const [name, width, height, touch] of [['pc', 1280, 800, false], ['tablet', 1280, 800, true], ['upright', 800, 1280, true]]) {
    const b = await pw.chromium.launch({ executablePath: process.env.CHROME });
    const c = await b.newContext({ viewport: { width, height }, deviceScaleFactor: touch ? 2 : 1, hasTouch: touch, isMobile: touch });
    const p = await c.newPage();
    await p.goto('http://127.0.0.1:8193/');
    await p.fill('input[type=password]', 'look-password-1');
    await p.click('button');
    await p.waitForTimeout(15000);
    console.log(name, JSON.stringify(await p.evaluate(() => Object.values(client.id_to_window).map((x) => [x.title, x.w, x.h]))));
    const j = (await p.screenshot({ type: 'jpeg', quality: 45, scale: 'css' })).toString('base64');
    console.log('IMG ' + name);
    for (let i = 0; i < j.length; i += 4000) console.log('B64 ' + j.slice(i, i + 4000));
    console.log('END');
    await b.close();
  }
})();
