import { readdirSync, readFileSync, realpathSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';
import { canonicalManifestPlugin } from './vite/canonical-manifest.mjs';

// Builds the precompiled frontend shipped in dist/ (embedded into the Go module). It compiles src/app.tsx,
// the same app as brume-laravel's stub, with the empty component registry (precompiled mode).
const frontend = dirname(fileURLToPath(import.meta.url));

/** Lazy chunks that bundle third-party packages, and the notice file each one gets. */
const chunkLicenseFiles = {
  'leaflet-canvas': 'licenses/map-chunk.txt',
  'markdown-render': 'licenses/markdown-chunk.txt',
};

/** The licence texts of every npm package among the module ids, sorted by name, as one text. */
function packageLicenses(moduleIds: string[]): string {
  const roots = new Map<string, string>();
  for (const id of moduleIds) {
    const match = /^(.*[\\/]node_modules[\\/](?:@[^\\/]+[\\/])?[^\\/]+)[\\/]/.exec(id.split('?')[0]);
    if (match) roots.set(realpathSync(match[1]), '');
  }
  const sections = [...roots.keys()]
    .filter((root) => !/[\\/]@brume-ui[\\/]/.test(root)) // our own packages are not third-party notices
    .map((root) => {
      const manifest = JSON.parse(readFileSync(resolve(root, 'package.json'), 'utf8')) as { name: string; version: string };
      const file = readdirSync(root).find((name) => /^licen[cs]e(\.(md|txt))?$/i.test(name));
      if (!file) throw new Error(`${manifest.name} has no licence file to emit.`);
      return { title: `${manifest.name}@${manifest.version}`, text: readFileSync(resolve(root, file), 'utf8').trim() };
    })
    .sort((a, b) => (a.title < b.title ? -1 : 1));
  return sections.map((section) => `== ${section.title} ==\n\n${section.text}\n`).join('\n');
}

/**
 * The fonts are SIL OFL 1.1, which requires the license to travel with the font files. Vite copies
 * the woff2 files but not the license texts next to them, so emit those into dist/ as well. The
 * lazy rich text editor chunk bundles Jodit (MIT), whose notice must travel with it too.
 */
function fontLicenses(): Plugin {
  const brumeReact = realpathSync(resolve(frontend, 'node_modules/@brume-ui/brume-react'));
  const nunito = dirname(
    createRequire(resolve(brumeReact, 'package.json')).resolve('@fontsource-variable/nunito/package.json'),
  );
  const jodit = dirname(createRequire(resolve(brumeReact, 'package.json')).resolve('jodit/package.json'));
  const licenses = {
    'licenses/jodit.txt': resolve(jodit, 'LICENSE.txt'),
    'licenses/jf-openhuninn.txt': resolve(brumeReact, 'dist/fonts/LICENSE-jf-openhuninn.txt'),
    'licenses/nunito.txt': resolve(nunito, 'LICENSE'),
  };
  return {
    name: 'brume:font-licenses',
    apply: 'build',
    generateBundle(_options, bundle) {
      for (const [fileName, path] of Object.entries(licenses)) {
        this.emitFile({ type: 'asset', fileName, source: readFileSync(path) });
      }
      // The map chunk (Leaflet) and the Markdown chunk (micromark and its extensions) bundle several npm
      // packages each: one notice file per chunk with the licence of every package that went into it.
      for (const [chunkName, fileName] of Object.entries(chunkLicenseFiles)) {
        const chunk = Object.values(bundle).find(
          (output) => output.type === 'chunk' && new RegExp(`^assets/${chunkName}-`).test(output.fileName),
        );
        if (chunk?.type !== 'chunk') throw new Error(`The ${chunkName} chunk is missing; its licences cannot be emitted.`);
        this.emitFile({ type: 'asset', fileName, source: packageLicenses(chunk.moduleIds) });
      }
    },
  };
}

export default defineConfig({
  // Root is frontend/, so the manifest key is `src/app.tsx` (assets.Entry in the Go package).
  root: frontend,
  // Relative, so CSS font urls resolve next to the CSS wherever the handler is mounted.
  base: './',
  publicDir: false,
  envDir: frontend,
  define: {
    'import.meta.env.VITE_BRUME_MODE': JSON.stringify('precompiled'),
  },
  plugins: [react(), tailwindcss(), fontLicenses(), canonicalManifestPlugin()],
  build: {
    // dist/ at the module root: go:embed cannot reach outside the package directory.
    outDir: resolve(frontend, '../dist'),
    emptyOutDir: true,
    manifest: true,
    // One bundle on purpose: menu icons are resolved by name, so the whole lucide set is included.
    chunkSizeWarningLimit: 1600,
    rolldownOptions: {
      input: 'src/app.tsx',
    },
  },
});
