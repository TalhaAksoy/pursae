// Scenario tests of gooike.js on a minimal fake DOM (no jsdom needed): node --test web/gooike/gooike.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const src = fs.readFileSync(path.join(path.dirname(fileURLToPath(import.meta.url)), 'gooike.js'), 'utf8');

class El {
	constructor(tag, attrs = {}) {
		this.tagName = tag.toUpperCase(); this.attrs = { ...attrs }; this.children = []; this.parentNode = null;
		this.hidden = !!attrs.hidden; this.text = attrs.text || ''; this.textContent = this.text; this.checked = !!attrs.checked;
		const set = new Set((attrs.class || '').split(/\s+/).filter(Boolean));
		this.classList = { add: (c) => set.add(c), remove: (c) => set.delete(c), contains: (c) => set.has(c) };
	}
	get attributes() { return Object.entries(this.attrs).map(([name, value]) => ({ name, value })); }
	getAttribute(n) { return n in this.attrs ? this.attrs[n] : null; }
	setAttribute(n, v) { this.attrs[n] = String(v); }
	removeAttribute(n) { delete this.attrs[n]; }
	hasAttribute(n) { return n in this.attrs; }
	set type(v) { this.attrs.type = v; }
	set src(v) { this.attrs.src = v; }
	appendChild(c) { c.parentNode = this; this.children.push(c); return c; }
	insertBefore(c, ref) { c.parentNode = this; const i = ref ? this.children.indexOf(ref) : -1; if (i < 0) this.children.push(c); else this.children.splice(i, 0, c); return c; }
	get nextSibling() { const i = this.parentNode.children.indexOf(this); return this.parentNode.children[i + 1] || null; }
	querySelector() { return null; }
	querySelectorAll() { return []; }
	getClientRects() { return [1]; }
	focus() {}
	closest() { return this; }
	contains() { return true; }
}

// The attribute selectors gooike.js uses: "[data-gooike-owner][id=\"x\"]" and "[id=\"x\"]".
function selectorParts(sel) {
	const parts = []; const re = /\[([a-zA-Z0-9-]+)(?:="([^"]*)")?\]/g;
	let m;
	while ((m = re.exec(sel))) parts.push([m[1], m[2]]);
	return parts;
}
const matches = (el, parts) => parts.every(([n, v]) => (v === undefined ? el.hasAttribute(n) : el.getAttribute(n) === v));

// marker: the server prints data-gooike-owner on the elements it owns; false models a page cached
// before that marker existed.
function setup({ shadow = null, cfg = {}, gpc = false, cats = ['statistics', 'marketing'], cookie = '', saved = null, timers = false, lookalikes = [], marker = true, float = true } = {}) {
	const C = { cookie: 'gooike_consent', days: 365, v: 1, cats: [{ key: 'necessary', signals: [] }, { key: 'statistics', signals: ['analytics_storage'] }, { key: 'marketing', signals: ['ad_storage'] }],
		cookies: { statistics: ['_ga', '_gid', '_ga_*'] }, cm: true, log: true, endpoint: '/beacon', mode: 'gdpr', gpc: true, signals: ['analytics_storage', 'ad_storage'], ...cfg };
	const jar = new Map();
	if (cookie) for (const part of cookie.split(';')) { const [k, ...v] = part.split('='); jar.set(k.trim(), v.join('=')); }
	const body = new El('body'); const head = new El('head');
	const own = (attrs) => (marker ? { ...attrs, 'data-gooike-owner': '1' } : attrs);
	const els = {
		'gooike-config': Object.assign(new El('script'), { textContent: JSON.stringify(C) }),
		'gooike-banner': new El('div', own({ hidden: true })), 'gooike-prefs': new El('div', own({ hidden: true })),
	};
	// float: false models a site with the floating button switched off (the server does not print it).
	if (float) els['gooike-float'] = new El('button', own({ hidden: true }));
	if (saved !== null) els['gooike-saved'] = new El('span', own({ hidden: true, text: saved }));
	for (const [id, el] of Object.entries(els)) el.setAttribute('id', id);
	// Document order: post content first, then the block the server prints in wp_footer.
	const order = [];
	if (shadow) { shadow.setAttribute('id', 'gooike-config'); order.push(shadow); }
	order.push(...lookalikes);
	for (const id of ['gooike-banner', 'gooike-prefs', 'gooike-saved', 'gooike-float', 'gooike-config']) if (els[id]) order.push(els[id]);
	const blocked = cats.map((c, i) => { const s = new El('script', { type: 'text/plain', 'data-gooike-category': c, 'data-gooike-src': 'https://t.example/' + c + '.js' }); body.appendChild(s); return s; });
	const listeners = {}; const beacons = []; const gtag = []; const events = [];
	const doc = {
		readyState: 'complete', documentElement: new El('html'), body, activeElement: null,
		// Document order, so a post element with an id comes before the element the server prints.
		getElementById: (id) => order.find((e) => e.getAttribute('id') === id) || null,
		createElement: (t) => new El(t),
		contains: () => true,
		addEventListener: (n, f) => { (listeners[n] ||= []).push(f); },
		dispatchEvent: (e) => { events.push(e); return true; },
		querySelectorAll(sel) {
			if (sel === 'script#gooike-config[type="application/json"]') return [els['gooike-config']];
			if (sel.startsWith('[data-gooike-category]')) return body.children.filter((e) => e.hasAttribute('data-gooike-category') && !e.hasAttribute('data-gooike-done'));
			if (sel.startsWith('[')) { const parts = selectorParts(sel); return order.filter((e) => matches(e, parts)); }
			return [];
		},
		get cookie() { return [...jar].map(([k, v]) => k + '=' + v).join('; '); },
		set cookie(s) {
			const [pair, ...attrs] = s.split(';'); const i = pair.indexOf('='); const k = pair.slice(0, i).trim();
			if (attrs.some((a) => a.trim() === 'Max-Age=0')) jar.delete(k); else jar.set(k, pair.slice(i + 1));
		},
	};
	const win = { Gooike: undefined, dataLayer: undefined, gtag: (...a) => gtag.push(a), crypto: { randomUUID: () => '0123456789abcdef-0123-4567-89ab-cdef01234567' }, doNotTrack: '0' };
	const ctx = vm.createContext({
		document: doc, window: win, crypto: win.crypto, navigator: { globalPrivacyControl: gpc, doNotTrack: '0', sendBeacon: (u, b) => { beacons.push({ u, b }); return true; } },
		location: { pathname: '/p', protocol: 'https:', hostname: 'example.com', reload() {} }, Blob: class { constructor(p) { this.p = p.join(''); } },
		CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o.detail; } }, setTimeout: timers ? (f) => { f(); return 0; } : () => 0, JSON, Date, Math, Array, Uint8Array, encodeURIComponent, decodeURIComponent, RegExp,
	});
	vm.runInContext(src, ctx);
	const click = (attrs) => { const t = new El('button', attrs); for (const f of listeners.click || []) f({ target: t, preventDefault() {} }); };
	// Blocking external scripts are waited for: finish each load so the next one runs.
	const live = () => { for (let i = 0; i < 10; i++) { const w = body.children.find((e) => e.onload && !e.loaded); if (!w) break; w.loaded = true; w.onload(); } return live0(); };
	const live0 = () => body.children.filter((e) => e.tagName === 'SCRIPT' && !e.hasAttribute('data-gooike-category') && e.attrs.src);
	return { doc, win, els, click, jar, beacons, gtag, events, live, blocked };
}

test('accept all activates blocked scripts, updates Consent Mode and logs', () => {
	const t = setup();
	assert.equal(t.els['gooike-banner'].hidden, false, 'banner shows without a choice');
	assert.equal(t.live().length, 0, 'nothing runs before consent');
	t.click({ 'data-gooike': 'accept' });
	assert.deepEqual(t.live().map((s) => s.attrs.src).sort(), ['https://t.example/marketing.js', 'https://t.example/statistics.js']);
	const upd = t.gtag.find((a) => a[0] === 'consent' && a[1] === 'update');
	assert.equal(upd[2].analytics_storage, 'granted'); assert.equal(upd[2].ad_storage, 'granted');
	assert.equal(t.beacons.length, 1); assert.equal(JSON.parse(t.beacons[0].b.p).action, 'accept_all');
	assert.ok(t.jar.has('gooike_consent'));
	assert.equal(t.els['gooike-banner'].hidden, true);
});

test('a look-alike #gooike-config in post content does not replace the server island', () => {
	const t = setup({ shadow: new El('div', { text: '{"mode":"none"}' }) });
	t.doc.getElementById('gooike-config').textContent = '{"mode":"none"}';
	assert.equal(t.els['gooike-banner'].hidden, false, 'banner still shows');
	assert.equal(t.win.Gooike.granted('marketing'), false, 'nothing optional is granted');
	assert.equal(t.live().length, 0);
});

test('reject keeps scripts inert and denies signals', () => {
	const t = setup();
	t.click({ 'data-gooike': 'reject' });
	assert.equal(t.live().length, 0);
	assert.equal(t.blocked.every((s) => !s.hasAttribute('data-gooike-done')), true);
	const upd = t.gtag.find((a) => a[1] === 'update');
	assert.equal(upd[2].analytics_storage, 'denied'); assert.equal(upd[2].ad_storage, 'denied');
	assert.equal(JSON.parse(t.beacons[0].b.p).action, 'reject_all');
});

test('withdrawing deletes the cookies of the revoked categories', () => {
	const t = setup();
	t.click({ 'data-gooike': 'accept' });
	t.jar.set('_ga', '1'); t.jar.set('_ga_ABC', '2'); t.jar.set('keep', '3');
	t.win.Gooike.withdraw();
	assert.equal(t.jar.has('_ga'), false); assert.equal(t.jar.has('_ga_ABC'), false); assert.equal(t.jar.has('keep'), true);
	assert.equal(t.win.Gooike.granted('statistics'), false);
	assert.equal(JSON.parse(t.beacons.at(-1).b.p).action, 'withdraw');
});

test('Global Privacy Control under an opt-in law decides silently: no banner, nothing optional runs', () => {
	const t = setup({ gpc: true });
	assert.equal(t.els['gooike-banner'].hidden, true);
	assert.equal(t.live().length, 0);
	assert.equal(JSON.parse(t.beacons[0].b.p).action, 'gpc');
	assert.equal(t.win.Gooike.granted('marketing'), false);
});

test('a stored choice is honoured on load without a banner', () => {
	const val = encodeURIComponent(JSON.stringify({ id: 'abc', v: 1, t: Math.floor(Date.now() / 1000), c: ['necessary', 'statistics'], a: 'custom' }));
	const t = setup({ cookie: 'gooike_consent=' + val });
	assert.equal(t.els['gooike-banner'].hidden, true);
	assert.deepEqual(t.live().map((s) => s.attrs.src), ['https://t.example/statistics.js']);
	assert.equal(t.beacons.length, 0, 'restoring a choice is not logged again');
});

test('an element with the banner id in post content does not take the printed banner place', () => {
	const post = new El('div', { id: 'gooike-banner', text: 'post' });
	const t = setup({ lookalikes: [post] });
	assert.equal(t.els['gooike-banner'].hidden, false, 'the printed banner shows');
	assert.equal(post.textContent, 'post', 'the post element is left as it is');
});

test('a page cached before the marker existed binds the last element with the id', () => {
	const post = new El('div', { id: 'gooike-banner', text: 'post' });
	const t = setup({ lookalikes: [post], marker: false });
	assert.equal(t.els['gooike-banner'].hidden, false, 'the printed banner still shows');
	assert.equal(post.textContent, 'post');
});

test('the saved notice is read from the printed element, not from post content', () => {
	const post = new El('span', { id: 'gooike-saved', text: 'post' });
	const t = setup({ cfg: { saved: 'From the config.' }, saved: 'Saved on the page.', lookalikes: [post], timers: true });
	t.click({ 'data-gooike': 'reject' });
	const status = t.doc.body.children.find((e) => e.getAttribute('role') === 'status');
	assert.equal(status.textContent, 'Saved on the page.');
});

test('without a printed saved notice, a post element with its id is not read: the config text is announced', () => {
	const post = new El('span', { id: 'gooike-saved', text: 'post' });
	const t = setup({ cfg: { saved: 'From the config.' }, lookalikes: [post], timers: true });
	t.click({ 'data-gooike': 'reject' });
	const status = t.doc.body.children.find((e) => e.getAttribute('role') === 'status');
	assert.equal(status.textContent, 'From the config.');
});

test('without a printed floating button, a post element with its id is left alone', () => {
	const post = new El('button', { id: 'gooike-float', text: 'post', hidden: false });
	setup({ lookalikes: [post], float: false });
	assert.equal(post.hidden, false, 'the post element is not hidden by the banner');
});

test('the saved notice is read from the page text, so a translated page announces it translated', () => {
	const status = (t) => t.doc.body.children.find((e) => e.getAttribute('role') === 'status');
	let t = setup({ cfg: { saved: 'Your choice has been saved.' }, saved: 'Votre choix a été enregistré.', timers: true });
	t.click({ 'data-gooike': 'reject' });
	assert.equal(status(t).textContent, 'Votre choix a été enregistré.');
	// A page cached before #gooike-saved existed falls back to the config copy.
	t = setup({ cfg: { saved: 'Your choice has been saved.' }, timers: true });
	t.click({ 'data-gooike': 'reject' });
	assert.equal(status(t).textContent, 'Your choice has been saved.');
});
