import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';

const distDir = path.resolve(process.cwd(), '../static/dist');
const indexPath = path.join(distDir, 'index.html');

function fail(msg) {
  console.error(`[check:dist] FAIL: ${msg}`);
  process.exit(1);
}

if (!fs.existsSync(indexPath)) {
  fail(`missing ${indexPath}; run "npm run build" first`);
}

const indexHtml = fs.readFileSync(indexPath, 'utf8');
if (indexHtml.trim().length === 0) {
  fail('dist/index.html is empty');
}

// Strict CSP verification: no inline <script>, no <style>, no style="" attributes.
const inlineScriptRe = /<script(?![^>]*\bsrc=)[^>]*>/i;
if (inlineScriptRe.test(indexHtml)) {
  fail('dist/index.html contains an inline <script> tag (violates default-src \'self\')');
}
if (/<style\b/i.test(indexHtml)) {
  fail('dist/index.html contains an inline <style> tag (violates default-src \'self\')');
}
if (/\sstyle\s*=/i.test(indexHtml)) {
  fail('dist/index.html contains an inline style="" attribute');
}

const assetsDir = path.join(distDir, 'assets');
if (!fs.existsSync(assetsDir)) {
  fail('dist/assets directory is missing');
}

const files = fs.readdirSync(assetsDir);
const jsFiles = files.filter((f) => f.endsWith('.js'));
const cssFiles = files.filter((f) => f.endsWith('.css'));

if (jsFiles.length === 0) {
  fail('no .js bundle found in dist/assets');
}
if (cssFiles.length === 0) {
  fail('no .css bundle found in dist/assets');
}

const refRe = /(?:src|href)=["']\/?(assets\/[^"']+)["']/g;
for (const match of indexHtml.matchAll(refRe)) {
  const rel = match[1];
  const full = path.join(distDir, rel);
  if (!fs.existsSync(full)) {
    fail(`referenced asset missing: ${rel}`);
  }
}

let totalRaw = 0;
let totalGzip = 0;
for (const f of [...jsFiles, ...cssFiles]) {
  const buf = fs.readFileSync(path.join(assetsDir, f));
  const gz = zlib.gzipSync(buf, { level: 9 });
  totalRaw += buf.length;
  totalGzip += gz.length;
  console.log(
    `[check:dist] asset ${f}: ${(buf.length / 1024).toFixed(2)} KB raw (${(gz.length / 1024).toFixed(2)} KB gzip)`
  );
}

console.log(
  `[check:dist] OK: ${jsFiles.length} JS + ${cssFiles.length} CSS files, total ${(totalRaw / 1024).toFixed(2)} KB raw (${(totalGzip / 1024).toFixed(2)} KB gzip)`
);
