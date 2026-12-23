/// <reference no-default-lib="true" />
/// <reference lib="esnext" />
/// <reference lib="webworker" />

// The shell-caching worker (homelab rule 2.16, Polaris issue #244). One build's own files are precached and
// served cache-first so an installed launch paints without a network round trip; every data request goes to
// the network untouched, and nothing but the build's files is ever written to a cache.
//
// SvelteKit 2 hands a worker its two file lists and a version string from `$service-worker`. The version is
// vite.config.ts's digest of app.html and static/ — the outputs whose paths never change — and the lists
// cover the hashed assets; the cache key hashes all three so any change at all turns it over. The decisions
// live in `src/lib/shell.ts` where the node tests pin them.

import { build, files, version } from '$service-worker';
import {
	SHELL,
	buildKey,
	cacheName,
	fallbackCaches,
	precachePaths,
	route,
	staleCaches,
	type Route
} from '../lib/shell';

const CACHE = cacheName(buildKey(version, build, files));
const PRECACHE = precachePaths(build, files);
const PRECACHED = new Set(PRECACHE);

self.addEventListener('install', (event) => {
	event.waitUntil(
		(async () => {
			const cache = await caches.open(CACHE);
			// addAll is atomic: if one file fails the install fails and the previous build stays in charge,
			// rather than a half-cached shell painting a patchwork of two releases.
			await cache.addAll(PRECACHE);
			// A new build takes over without waiting for every tab to close, so a release replaces the cache
			// on the next load instead of leaving an installed app on the build before it (homelab trap 23).
			await self.skipWaiting();
		})()
	);
});

self.addEventListener('activate', (event) => {
	event.waitUntil(
		(async () => {
			const keys = await caches.keys();
			await Promise.all(staleCaches(keys, CACHE).map((key) => caches.delete(key)));
			// The first load after install is this same page: take it over now rather than after a reload.
			await self.clients.claim();
		})()
	);
});

self.addEventListener('fetch', (event) => {
	const url = new URL(event.request.url);
	if (url.origin !== self.location.origin) return;
	const decision = route({
		method: event.request.method,
		pathname: url.pathname,
		navigate: event.request.mode === 'navigate',
		range: event.request.headers.has('range'),
		precached: PRECACHED
	});
	if (decision === 'network') return;
	event.respondWith(fromCache(decision, event.request, url.pathname));
});

// Cache-first for the precache list and the shell. A miss — and every `previous` chunk, which this build's
// cache does not hold — looks in the previous build's cache before the network. Nothing from the network is
// ever written into a cache: only the build's own files belong there.
async function fromCache(
	decision: Exclude<Route, 'network'>,
	request: Request,
	pathname: string
): Promise<Response> {
	const key = decision === 'shell' ? SHELL : pathname;
	if (decision !== 'previous') {
		const cache = await caches.open(CACHE);
		const hit = await cache.match(key);
		if (hit) return hit;
	}
	for (const name of fallbackCaches(await caches.keys(), CACHE)) {
		const older = await caches.open(name);
		const old = await older.match(key);
		if (old) return old;
	}
	return fetch(request);
}
