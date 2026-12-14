import { createHash } from 'node:crypto';
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';

// Both modern and legacy bundles must be available on the first offline launch.
const files = ['/manifest.webmanifest', '/icons/apple-touch-icon.png'];
const manifest = JSON.parse(readFileSync('dist/manifest.webmanifest', 'utf8'));
files.push(...manifest.icons.map((icon) => icon.src));
for (const name of readdirSync('dist/assets').sort()) {
  if (/-[\w-]{8}\.(js|css)$/.test(name)) files.push('/assets/' + name);
}
const worker = readFileSync('dist/sw.js', 'utf8');
const hash = createHash('sha256').update(worker);
for (const path of ['/index.html', ...files]) hash.update(path).update(readFileSync('dist' + path));
writeFileSync(
  'dist/sw.js',
  worker
    .replace('__VERSION__', hash.digest('hex').slice(0, 16))
    .replace('[/* files */]', JSON.stringify(files)),
);
