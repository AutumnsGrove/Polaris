import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import { shellConformance } from '@autumnsgrove/shell/conformance';
import { policy } from './shell';

import manifestText from '../../static/manifest.webmanifest?raw';
import appHtml from '../app.html?raw';
import faviconSvg from '../../static/favicon.svg?raw';

// The masters live outside web/, which Vite's server.fs.allow (rightly) refuses to import from; reading
// them directly keeps that allowlist from widening to the whole repo just for a test. (A plain path, not
// `new URL(..., import.meta.url)`: Vite rewrites that form into an asset import and denies it all the same.)
const master = (name: string) => readFileSync(join(import.meta.dirname, '../../../design/icon', name), 'utf8');
const masterSvg = master('polaris.svg');
const maskableSvg = master('polaris-maskable.svg');

// The house icon rule (homelab project-start §2.16, issue #243): every icon the manifest names exists at
// the size it claims, maskable art has its own entries, and the one file iOS reads for the Home Screen is
// linked from the head. Modelled on Harbor's web/src/lib/pwa.test.ts. The service-worker half of that rule
// is issue #244's and is pinned below.

const manifest = JSON.parse(manifestText) as {
	name: string;
	short_name: string;
	start_url: string;
	scope: string;
	display: string;
	theme_color: string;
	background_color: string;
	icons: { src: string; sizes: string; type: string; purpose?: string }[];
};

const staticFiles = import.meta.glob('/static/**/*', { query: '?url', import: 'default' });

// The PNGs themselves, as data URLs, so the test can read each one's real size.
const pngs = import.meta.glob('/static/*.png', {
	query: '?inline',
	import: 'default',
	eager: true
}) as Record<string, string>;

// A PNG's width and height are the first two fields of its IHDR chunk:
// big-endian, at bytes 16 and 20, straight after the signature and chunk header.
function pngSize(src: string): string {
	const dataUrl = pngs[`/static${src}`];
	if (!dataUrl) throw new Error(`no such png: ${src}`);
	const bytes = Uint8Array.from(atob(dataUrl.slice(dataUrl.indexOf(',') + 1)), (c) => c.charCodeAt(0));
	const view = new DataView(bytes.buffer);
	return `${view.getUint32(16)}x${view.getUint32(20)}`;
}

describe('the web manifest', () => {
	it('has what an installable app needs', () => {
		expect(manifest.name).toBe('Polaris');
		expect(manifest.short_name).toBeTruthy();
		expect(manifest.start_url).toBe('/');
		expect(manifest.scope).toBe('/');
		expect(manifest.display).toBe('standalone');
	});

	it('paints the splash and status bar the colour the shell declares', () => {
		const declared = appHtml.match(/<meta name="theme-color" content="([^"]+)"/)?.[1];
		expect(manifest.theme_color).toBe(declared);
		expect(manifest.background_color).toBe(declared);
	});

	it('paints the same colour before the stylesheet arrives', () => {
		// The inline background on <html> is the one paint a cold launch is guaranteed: it must be the theme
		// colour, so a stalled first load shows the app's field rather than the browser's white.
		const declared = appHtml.match(/<meta name="theme-color" content="([^"]+)"/)?.[1];
		const inline = appHtml.match(/<html[^>]*style="background:\s*([^";]+)/)?.[1];
		expect(inline).toBe(declared);
	});

	it('has icons of 192 and 512, and a maskable one of each', () => {
		const png = manifest.icons.filter((icon) => icon.type === 'image/png');
		for (const purpose of ['any', 'maskable']) {
			const sizes = png.filter((icon) => icon.purpose === purpose).map((icon) => icon.sizes);
			expect(sizes, purpose).toEqual(expect.arrayContaining(['192x192', '512x512']));
		}
	});

	it('points every icon at a file that exists', () => {
		for (const icon of manifest.icons) {
			expect(Object.keys(staticFiles), icon.src).toContain(`/static${icon.src}`);
		}
	});

	it('names every PNG icon at the size the file really is', () => {
		for (const icon of manifest.icons.filter((icon) => icon.type === 'image/png')) {
			expect(pngSize(icon.src), icon.src).toBe(icon.sizes);
		}
	});

	it('never combines any and maskable on one entry', () => {
		for (const icon of manifest.icons) {
			expect(icon.purpose ?? 'any', icon.src).toMatch(/^(any|maskable)$/);
		}
	});

	it('is linked from the shell', () => {
		expect(appHtml).toContain('href="%sveltekit.assets%/manifest.webmanifest"');
	});
});

describe('the icon set', () => {
	it('links the 180 px touch icon, the only file iOS reads for the Home Screen', () => {
		expect(appHtml).toMatch(/<link rel="apple-touch-icon" href="%sveltekit.assets%\/apple-touch-icon.png"/);
		expect(pngSize('/apple-touch-icon.png')).toBe('180x180');
	});

	it('has the whole house set, rendered from one master', () => {
		for (const file of [
			'favicon.svg',
			'favicon-32.png',
			'apple-touch-icon.png',
			'icon-192.png',
			'icon-512.png',
			'maskable-192.png',
			'maskable-512.png'
		]) {
			expect(Object.keys(staticFiles), file).toContain(`/static/${file}`);
		}
		expect(pngSize('/favicon-32.png')).toBe('32x32');
		expect(faviconSvg).toBe(masterSvg);
	});

	it('has a maskable master that differs from the master only in its framing', () => {
		// draw.mjs writes both from one scene, so anything but the frame differing is the two drifting apart
		// (a hand edit to one file, or a render from a stale master).
		const unframed = (svg: string) => svg.replace(/<g id="frame" transform="[^"]*">/, '<g id="frame">');
		expect(maskableSvg).not.toBe(masterSvg);
		expect(unframed(maskableSvg)).toBe(unframed(masterSvg));
	});

	it('keeps the Atlas sidebar mark at touch-icon size', () => {
		// Sidebar.svelte swaps it for apple-touch-icon.png in Atlas mode, so the two should match.
		expect(pngSize('/atlas-touch-icon.png')).toBe('180x180');
	});
});

// The house rule (homelab docs/project-start.md 2.16, issue #244): the shell is precached and served
// cache-first, and data is never cached. The decisions live in the house package (`@autumnsgrove/shell`), and
// the conformance kit is that rule as cases run against Polaris's own policy — so every app is held to the same
// ones instead of each keeping a hand-typed copy. What is Polaris's alone stays pinned here: its data paths,
// and the kit 2 import that hands the build lists and the shell digest to the worker factory.
describe('the shell cache', () => {
	for (const { name, fn } of shellConformance(policy)) it(name, fn);

	it('names the API, the event stream and the health probe as Polaris data', () => {
		expect(policy.cachePrefix).toBe('polaris-shell-');
		expect([...policy.dataPaths].sort()).toEqual(['/api', '/healthz', '/ws']);
	});
});

const worker = readFileSync(join(import.meta.dirname, '../service-worker/index.ts'), 'utf8');
const viteConfig = readFileSync(join(import.meta.dirname, '../../vite.config.ts'), 'utf8');

describe('the worker wiring', () => {
	it('hands the kit 2 build lists and the digest to the house factory, and writes no cache of its own', () => {
		expect(worker).toMatch(/\$service-worker/);
		expect(worker).toMatch(/shellWorker\(\{/);
		expect(worker).not.toMatch(/\.put\(/);
	});

	it('keys the cache by the house digest of the build sources', () => {
		// Without the content digest a release that only touches the shell ships a byte-identical worker, and
		// a source-only release would leave _app/version.json reporting the old app version.
		expect(viteConfig).toMatch(/buildRevision\(webRoot\)/);
		expect(viteConfig).toMatch(/version: \{ name: shellRev\(\) \}/);
	});
});
