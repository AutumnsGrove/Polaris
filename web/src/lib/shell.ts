// Polaris's half of the shell cache rule (homelab docs/project-start.md §2.16, Polaris issue #244): its cache
// prefix and the paths that are always data. Everything else — the precache list, the fetch decision, the
// build key, the worker itself — is the house package, `@autumnsgrove/shell`, and `pwa.test.ts` runs that
// package's conformance kit against this policy, so every app is held to the same cases.
//
// The data paths are Polaris's own: the API, the event stream and the health probe. They are refused here even
// if a later change puts one of them in a build list, so no answer that depends on a live round trip can ever
// be served from a cache.
//
// The conformance kit is deliberately NOT imported here: the worker entry imports this file, and the kit is
// test code — importing it here would ship it inside service-worker.js.

import type { Policy } from '@autumnsgrove/shell';

/** Every cache Polaris owns starts with this, so activation drops only its own old versions. */
export const policy: Policy = {
	cachePrefix: 'polaris-shell-',
	dataPaths: ['/api', '/ws', '/healthz']
};
