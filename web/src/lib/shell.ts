// What the service worker precaches and which requests it may answer, kept out of the worker so a node test
// can pin both halves without a browser (homelab rule 2.16, Polaris issue #244).
//
// The rule is shell-only: one build's own files go into a cache named for that build and are served
// cache-first, so an installed launch paints without a network round trip. Nothing else is cached, and
// every data path goes to the network untouched.

/** The fallback document every client-side route is served from, and the one file not in either build list. */
export const SHELL = '/';

/** Every cache this app owns shares this prefix, so activation drops only its own old versions. */
export const CACHE_PREFIX = 'polaris-shell-';

/** Where a request is answered from. `network` means the worker leaves the request alone. */
export type Route = 'shell' | 'asset' | 'network';

/** The cache for one build. A new build's key gives a new name, so its files never mix with the old. */
export function cacheName(key: string): string {
	return `${CACHE_PREFIX}${key}`;
}

/**
 * The cache key for a build.
 *
 * Not `$service-worker`'s `version`: svelte.config.ts pins `version.name` to `'polaris'` so two builds from
 * the same source are byte-identical (frontend-build-sync.yml depends on it), which makes `version` a
 * constant and a cache named after it would never turn over on a release. The hashed build list does turn
 * over — every release that changes anything renames the file it changed — so the list is the key.
 */
export function buildKey(build: readonly string[], files: readonly string[]): string {
	// FNV-1a, 32 bits, over the sorted paths. Not a security boundary: this only has to differ between two
	// builds, and a collision would mean one release's cache is reused by the next.
	let hash = 0x811c9dc5;
	for (const path of [...build, ...files].sort()) {
		for (let i = 0; i < path.length; i++) {
			hash ^= path.charCodeAt(i);
			hash = Math.imul(hash, 0x01000193) >>> 0;
		}
		hash ^= 0x2f; // a separator, so ['/ab', 'c'] and ['/a', 'bc'] do not collide
		hash = Math.imul(hash, 0x01000193) >>> 0;
	}
	return hash.toString(16).padStart(8, '0');
}

/** Every absolute path one build precaches: the shell, the hashed files and the static files, once each. */
export function precachePaths(build: readonly string[], files: readonly string[]): string[] {
	return [...new Set([SHELL, ...build, ...files])];
}

/** Old cache names this build's activation should delete, leaving anything that is not ours alone. */
export function staleCaches(keys: readonly string[], current: string): string[] {
	return keys.filter((key) => key !== current && key.startsWith(CACHE_PREFIX));
}

export interface Ask {
	method: string;
	pathname: string;
	/** A document navigation, which lands on the shell however deep the route is. */
	navigate: boolean;
	/** A partial-content request; the cache only holds whole files. */
	range: boolean;
	precached: ReadonlySet<string>;
}

// The paths that are always data: the API, the event stream and the health probe. They are refused here
// even if a later change puts one of them in the precache list by mistake.
const dataPrefixes = ['/api/', '/ws'];
const dataPaths = new Set(['/api', '/ws', '/healthz']);

export function route(ask: Ask): Route {
	if (ask.method !== 'GET') return 'network';
	if (ask.range) return 'network';
	if (dataPaths.has(ask.pathname) || dataPrefixes.some((p) => ask.pathname.startsWith(p))) {
		return 'network';
	}
	if (ask.navigate) return 'shell';
	if (ask.precached.has(ask.pathname)) return 'asset';
	return 'network';
}
