// Draws the Polaris and Atlas icon masters (homelab project-start §2.16, issue #243).
//
//   node design/icon/draw.mjs            # writes polaris.svg, polaris-maskable.svg, atlas.svg beside this file
//   ../homelab/scripts/make_icons.sh design/icon/polaris.svg web/static design/icon/polaris-maskable.svg
//
// The art is a flat redraw of the astrophotograph Polaris used to ship as its icon: a photo can't be the
// master (no photographs, and it wasn't ours to license MIT), and at 32 px it was a blue-grey smear anyway.
// The bright stars are placed by hand, roughly where they sat in the photo; only the faint dust is seeded,
// so every run writes byte-identical SVG. Atlas is the same sky with a flat globe in front of it, so the
// sidebar's two brand marks read as siblings.
//
// The scene is full-bleed, so its edge stars sit outside the central 80% circle an Android launcher keeps.
// The maskable master is the same drawing with only <g id="frame">'s transform changed, and this script
// measures every bright element against that circle rather than trusting the eye (Harbor#117 claimed its
// scene fit and a reviewer found three posts outside it). The dust is texture and is allowed to be cropped.
import { writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// The app's own tokens (app.css :root), converted from oklch: --color-bg is exactly the manifest's
// theme_color, so the icon, the splash screen and the status bar are one colour.
const BG = '#0f0a06'; // --color-bg
const WHITE = '#ece7e1'; // --color-text
const GOLD = '#ffb407'; // --color-accent
const ICE = '#92bed9'; // --color-accent-2
const BLUE = '#cfe2f5'; // the photo's blue-white stars, a lighter --color-accent-2
const OCEAN = '#1c2a35'; // the globe's fill: --color-accent-2's hue near --color-bg's lightness
const DIM = '#6f6860';
const ASH = '#9a948c';
const EMBER = '#b07a2a';

const SPIKE = 0.7; // diffraction-spike length; 1.0 was the first draft, and read as too spiky
const MASKABLE_SCALE = 0.74; // 0.75 left the bottom-right star's spike 1 px outside the safe circle
const SAFE_RADIUS = 256 * 0.8;

const f = (n) => +n.toFixed(1);

function dust() {
	let seed = 1913;
	const rnd = () => (seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648;
	const out = [];
	for (let i = 0; i < 170; i++) {
		const x = f(rnd() * 512);
		const y = f(rnd() * 512);
		const r = f(0.9 + rnd() * 1.6);
		const c = rnd() < 0.12 ? EMBER : rnd() < 0.5 ? DIM : ASH;
		out.push(`<circle cx="${x}" cy="${y}" r="${r}" fill="${c}"/>`);
	}
	return out;
}

// Every bright element registers a bounding circle here, for the safe-zone check.
let extents = [];

function star([x, y, r, length, c]) {
	const L = f(length * SPIKE);
	const w = f(r * 0.45);
	extents.push([x, y, Math.max(L, r)]);
	return (
		`<path fill="${c}" d="M${x} ${y - L}L${x + w} ${y}L${x} ${y + L}L${x - w} ${y}Z` +
		`M${x - L} ${y}L${x} ${y - w}L${x + L} ${y}L${x} ${y + w}Z"/>` +
		`<circle cx="${x}" cy="${y}" r="${r}" fill="${c}"/>`
	);
}

// [x, y, core radius, spike length, colour]
const cluster = [
	[214, 196, 7, 46, BLUE], [286, 206, 6, 38, BLUE], [206, 250, 6, 40, BLUE], [268, 246, 8, 52, GOLD],
	[408, 240, 7, 44, BLUE], [432, 250, 5, 30, GOLD], [118, 278, 6, 40, BLUE], [218, 306, 8, 50, GOLD],
	[334, 312, 6, 40, BLUE], [298, 384, 5, 32, BLUE], [96, 350, 5, 30, BLUE], [60, 178, 5, 30, BLUE],
	[108, 76, 5, 30, BLUE], [336, 66, 6, 36, GOLD], [454, 414, 5, 30, BLUE], [372, 130, 4, 24, WHITE],
	[160, 420, 4, 24, WHITE], [250, 140, 4, 22, WHITE]
];

// An orthographic wireframe: meridians as ellipses, parallels as chords, drawn upright and tilted as a group.
function globe(cx, cy, R, tilt) {
	const sw = 6;
	extents.push([cx, cy, R + sw / 2]);
	const line = (x1, y1, x2, y2) =>
		`<line x1="${x1}" y1="${y1}" x2="${x2}" y2="${y2}" stroke="${ICE}" stroke-width="${sw}"/>`;
	const parts = [`<circle cx="${cx}" cy="${cy}" r="${R}" fill="${OCEAN}"/>`];
	parts.push(`<circle cx="${cx}" cy="${cy}" r="${R}" fill="none" stroke="${ICE}" stroke-width="${sw}"/>`);
	for (const k of [0.5, 0.866]) {
		parts.push(
			`<ellipse cx="${cx}" cy="${cy}" rx="${f(R * k)}" ry="${R}" fill="none" stroke="${ICE}" stroke-width="${sw}"/>`
		);
	}
	parts.push(line(cx, cy - R, cx, cy + R));
	for (const lat of [-0.5, 0, 0.5]) {
		const y = f(cy + R * lat);
		const half = f(R * Math.sqrt(1 - lat * lat));
		parts.push(line(f(cx - half), y, f(cx + half), y));
	}
	return `<g transform="rotate(${tilt} ${cx} ${cy})">${parts.join('')}</g>`;
}

const scenes = {
	polaris: () => [...dust(), ...cluster.map(star)],
	atlas: () => [
		...dust(),
		...[[60, 178, 5, 30, BLUE], [454, 414, 5, 30, BLUE], [96, 420, 4, 24, WHITE], [430, 96, 4, 24, BLUE]].map(star),
		globe(256, 290, 150, -20),
		star([181, 83, 9, 56, GOLD])
	]
};

function svg(body, frame) {
	return [
		'<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="0 0 512 512">',
		`<rect width="512" height="512" fill="${BG}"/>`,
		frame ? `<g id="frame" transform="${frame}">` : '<g id="frame">',
		...body,
		'</g>',
		'</svg>',
		''
	].join('\n');
}

// The furthest any bright element reaches from the centre once the frame scales the scene by `scale`.
function reach(scale) {
	return Math.max(...extents.map(([x, y, r]) => (Math.hypot(x - 256, y - 256) + r) * scale));
}

const here = dirname(fileURLToPath(import.meta.url));
const shift = f(256 * (1 - MASKABLE_SCALE));
const maskableFrame = `translate(${shift} ${shift}) scale(${MASKABLE_SCALE})`;

for (const [name, scene] of Object.entries(scenes)) {
	extents = [];
	const body = scene();
	writeFileSync(join(here, `${name}.svg`), svg(body));
	console.log(`${name}.svg: bright art reaches ${f(reach(1))} px from centre`);
	// Atlas is a sidebar mark, not an installable app, so it has no maskable set.
	if (name !== 'polaris') continue;
	const masked = reach(MASKABLE_SCALE);
	if (masked > SAFE_RADIUS) {
		console.error(`${name}-maskable.svg: reaches ${f(masked)} px, outside the ${SAFE_RADIUS} px safe circle`);
		process.exit(1);
	}
	writeFileSync(join(here, `${name}-maskable.svg`), svg(body, maskableFrame));
	console.log(`${name}-maskable.svg: reaches ${f(masked)} px of the ${SAFE_RADIUS} px safe circle`);
}
