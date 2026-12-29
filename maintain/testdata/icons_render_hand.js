// Draws frontend/'s icons from icon.svg, beside this file: make icons.

const fs = require('fs');
const path = require('path');
// Playwright is the smoke test's, where make tools installs it.
const { chromium } = require('../smoke/node_modules/playwright');

const source = fs.readFileSync(path.join(__dirname, 'icon.svg'), 'utf8');
const frontend = path.join(__dirname, '..', 'frontend');

// whole is the icon as it is drawn: the ground to the edges, which a phone cuts to its own corners.
const whole = () => {};

// A launcher cuts a maskable icon to any shape that keeps the circle four fifths as wide: the mark is drawn within it.
const maskable = (svg) => svg.querySelector('#mark').setAttribute('transform', 'translate(8 8) scale(.7) translate(-8 -8)');

// A tab shows the favicon on a colour of its own, so its ground has corners of its own.
const tab = (svg) => svg.querySelector('#ground').setAttribute('rx', '3');

async function png(page, size, shape) {
  await page.setViewportSize({ width: size, height: size });
  await page.setContent('<style>html, body { margin: 0; } svg { display: block; }</style>' + source);
  await page.evaluate(`(${shape})(document.querySelector('svg'))`);

  return page.screenshot({ omitBackground: true });
}

// ico is an icon file holding each PNG whole, which its directory names by size.
function ico(pngs) {
  const directory = Buffer.alloc(6 + 16 * pngs.length);
  directory.writeUInt16LE(1, 2);
  directory.writeUInt16LE(pngs.length, 4);

  let at = directory.length;
  pngs.forEach(({ size, bytes }, i) => {
    const entry = 6 + 16 * i;
    directory.writeUInt8(size, entry);
    directory.writeUInt8(size, entry + 1);
    directory.writeUInt16LE(1, entry + 4);
    directory.writeUInt16LE(32, entry + 6);
    directory.writeUInt32LE(bytes.length, entry + 8);
    directory.writeUInt32LE(at, entry + 12);
    at += bytes.length;
  });

  return Buffer.concat([directory, ...pngs.map((p) => p.bytes)]);
}

(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage();
  const write = (name, bytes) => fs.writeFileSync(path.join(frontend, name), bytes);

  write('android-chrome-192x192.png', await png(page, 192, whole));
  write('android-chrome-512x512.png', await png(page, 512, whole));
  write('android-chrome-maskable-512x512.png', await png(page, 512, maskable));
  write('apple-touch-icon.png', await png(page, 180, whole));

  const sizes = [];
  for (const size of [16, 32, 48]) sizes.push({ size, bytes: await png(page, size, tab) });
  write('favicon.ico', ico(sizes));

  await browser.close();
})();
