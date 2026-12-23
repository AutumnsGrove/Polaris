/// <reference no-default-lib="true" />
/// <reference lib="esnext" />
/// <reference lib="webworker" />

// The shell-caching worker (homelab rule 2.16, Polaris issue #244). All of it is the house package: the
// precache list, the cache-first fetch decision, the kept previous build and the install/activate/fetch
// wiring live in `@autumnsgrove/shell`. What stays here is the one thing that is Polaris's own — the kit 2
// import that hands over this build's file lists and its digest (vite.config.ts makes `version` the content
// digest of app.html and static/, so a release that only touches those still turns the cache over).

import { shellWorker } from '@autumnsgrove/shell';
import { build, files, version } from '$service-worker';
import { policy } from '../lib/shell';

shellWorker({ ...policy, version, immutable: build, assets: files });
