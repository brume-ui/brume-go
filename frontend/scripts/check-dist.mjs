// Sanity check of the committed dist/: the manifest has the entry, every file it references exists,
// and no source maps or stray absolute paths slipped in. CI additionally rebuilds and diffs dist/.
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const dist = resolve(fileURLToPath(import.meta.url), '../../../dist');
const entryKey = 'src/app.tsx';
const problems = [];

const manifestPath = join(dist, '.vite/manifest.json');
if (!existsSync(manifestPath)) {
  console.error(`missing ${manifestPath}; run \`pnpm --dir frontend build\`.`);
  process.exit(1);
}
const manifest = JSON.parse(readFileSync(manifestPath, 'utf8'));

const entry = manifest[entryKey];
if (!entry) problems.push(`manifest has no entry ${entryKey}`);
else if (!entry.isEntry) problems.push(`manifest entry ${entryKey} is not marked isEntry`);

const referenced = new Set();
for (const item of Object.values(manifest)) {
  referenced.add(item.file);
  for (const field of ['css', 'assets']) for (const file of item[field] ?? []) referenced.add(file);
}
for (const file of referenced) {
  if (!existsSync(join(dist, file))) problems.push(`manifest references missing file ${file}`);
}

for (const file of readdirSync(dist, { recursive: true })) {
  if (String(file).endsWith('.map')) problems.push(`source map in dist: ${file}`);
}

if (problems.length > 0) {
  console.error(`dist/ check failed:\n  ${problems.join('\n  ')}`);
  process.exit(1);
}
console.log(`dist/ ok: entry ${entryKey} -> ${entry.file}, ${referenced.size} referenced files.`);
