import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';
import { buildRevision } from '@autumnsgrove/shell/node';
import { fileURLToPath } from 'node:url';

const webRoot = fileURLToPath(new URL('.', import.meta.url));

// The shell cache's identity, and SvelteKit's own version stamp: the house digest of the build's sources —
// src/, static/, the config and the lockfile (Polaris#261 review). The hashed assets under _app/immutable/
// rename themselves when their contents change, but the shell and everything in static/ keep the same path
// forever — so their *contents* have to go into the version, or a release that only touches those would ship a
// byte-identical service-worker.js and an installed app would never update its cache. Deterministic: same
// source, same digest, and it still moves on a source-only release.
const shellRev = () => buildRevision(webRoot);

export default defineConfig({
	plugins: [
		sveltekit({
			compilerOptions: {
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			// Static SPA build: plain HTML/CSS/JS, no Node server at runtime.
			// The Go backend embeds `build/` via go:embed and serves it directly —
			// fallback: 'index.html' makes this a client-routed single page app.
			adapter: adapter({
				pages: 'build',
				assets: 'build',
				fallback: 'index.html',
				precompress: false,
				strict: true
			}),
			// SvelteKit stamps a __sveltekit_<random> global into the client
			// bundle by default, regenerated randomly on every build — used for
			// SvelteKit's own built-in "new version, reload" detection, which
			// this app doesn't use at all (state.svelte.ts's checkVersion/
			// /api/version is a separate, purpose-built mechanism; see its own
			// doc comments). Left random, that stamp alone makes web/build/
			// non-reproducible between two otherwise-identical builds — every
			// chunk that transitively imports the module containing it gets a
			// new content hash too, cascading into most of the bundle. Pinned
			// to a deterministic digest (shellRev, over app.html and static/)
			// so two builds from the same source are byte-identical, which is
			// what frontend-build-sync.yml's CI check (and the Docker image's
			// own from-source frontend build) both assume — and so the shell
			// cache's key, and the worker script itself, turn over whenever
			// the shell or a static file changes.
			version: { name: shellRev() }
		})
	],
	server: {
		// Pinned off Vite's default (5173) — that port is permanently
		// claimed by another project (Lattice/Aspen) on this machine.
		port: 45173,
		// Local dev: `vite dev` proxies API + WebSocket calls to the Go
		// backend running on :8899, so the frontend gets hot reload while
		// still talking to the real agent loop.
		proxy: {
			'/api': 'http://localhost:8899',
			'/ws': {
				target: 'ws://localhost:8899',
				ws: true
			}
		}
	}
});
