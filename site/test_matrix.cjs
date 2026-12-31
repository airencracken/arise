const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const test = require("node:test");

test("PMS section search distinguishes 8.2.1 from 8.2.10", () => {
	const rows = ["§8.2.1", "§8.2.10", "§8.2.1 §8.2.10", "§8.2.11"].map(textContent => ({
		textContent, dataset: {track: "pms", eapi: "7"},
	}));
	const elements = {};
	for (const id of ["track", "eapi", "query", "count", "list", "filter"]) {
		elements["#case-" + id] = {value: ""};
	}
	elements["#case-list"].querySelectorAll = () => rows;
	const document = {querySelector: id => elements[id]};
	const script = fs.readFileSync(path.join(__dirname, "assets", "site.js"), "utf8");
	vm.runInNewContext(script.slice(script.indexOf("const caseFilter =")), {document});
	function matches(query) {
		elements["#case-query"].value = query;
		elements["#case-filter"].oninput();
		return rows.filter(row => !row.hidden).map(row => row.textContent);
	}
	assert.deepEqual(matches("8.2.1"), ["§8.2.1", "§8.2.1 §8.2.10"]);
	assert.deepEqual(matches("§8.2.10 8.2.1"), ["§8.2.1 §8.2.10"]);
	assert.equal(matches("8.2").length, 4);
	assert.equal(matches("2.1").length, 0);
});

test("disagreement filters combine tools, topic, EAPI, and literal input", () => {
	const rows = [
		{dataset: {kind: "use", tools: "pkgcore", apis: "7 8"}, textContent: "^^ ( a? ( b ) )"},
		{dataset: {kind: "version", tools: "portage pkgcore", apis: "7 9"}, textContent: "=cat/lib-1.01*"},
		{dataset: {kind: "version", tools: "portage", apis: "7 8 9"}, textContent: "~cat/lib-1.01"},
	];
	const elements = {};
	for (const id of ["kind", "api", "tool", "query", "count", "list", "filter"]) {
		elements["#diff-" + id] = {value: ""};
	}
	elements["#diff-list"].querySelectorAll = () => rows;
	const document = {querySelector: id => elements[id]};
	const script = fs.readFileSync(path.join(__dirname, "assets", "site.js"), "utf8");
	vm.runInNewContext(script.slice(script.indexOf("const diffFilter =")), {document, window: {addEventListener() {}}});
	function matches(id, value) {
		elements["#diff-" + id].value = value;
		elements["#diff-filter"].oninput();
		return rows.filter(row => !row.hidden);
	}
	assert.deepEqual(matches("query", "^^ a?"), [rows[0]]);
	assert.equal(matches("query", "").length, 3);
	assert.deepEqual(matches("tool", "pkgcore"), rows.slice(0, 2));
	assert.deepEqual(matches("kind", "version"), [rows[1]]);
	assert.deepEqual(matches("tool", "portage pkgcore"), [rows[1]]);
	assert.deepEqual(matches("api", "8"), []);
	assert.match(elements["#diff-count"].textContent, /No matching/);
	assert.deepEqual(matches("tool", "portage"), [rows[2]]);
});

test("shared controls wait for all videos and cancel pending starts", async () => {
	const button = dataset => ({dataset, setAttribute(key, value) { this[key] = value; }});
	const rates = ["1", "0.5", "0.25"].map(rate => button({rate}));
	const jump = button({seek: "12.5"});
	const videos = Array.from({length: 3}, () => Object.assign(new EventTarget(), {
		readyState: 4, paused: true, currentTime: 0,
		play() { this.paused = false; return Promise.resolve(); },
		pause() { this.paused = true; },
	}));
	const controls = {"[data-play]": {}, "[data-pause]": {}, ".replay-controls": {}, '[role="status"]': {}};
	const lists = {"[data-rate]": rates, "[data-seek]": [jump], video: videos};
	const row = {querySelector: key => controls[key], querySelectorAll: key => lists[key]};
	let tick;
	const document = {querySelectorAll: () => [row]};
	const script = fs.readFileSync(path.join(__dirname, "assets", "site.js"), "utf8");
	vm.runInNewContext(script.slice(script.indexOf("function setupReplays"), script.indexOf("const search =")),
		{document, AbortController, requestAnimationFrame: fn => { tick = fn; }});
	rates[2].onclick();
	videos[2].readyState = 1;
	const pending = jump.onclick();
	await new Promise(resolve => setImmediate(resolve));
	assert.ok(videos.every(v => v.paused && v.currentTime === 12.5 && v.defaultPlaybackRate === 0.25));
	videos[2].dispatchEvent(new Event("canplay"));
	await pending;
	assert.ok(videos.every(v => !v.paused && v.playbackRate === 0.25));
	videos[1].playbackRate = 0.5;
	videos[1].onratechange();
	assert.equal(rates[1]["aria-pressed"], "true");
	assert.ok(videos.every(v => v.playbackRate === 0.5));
	// Simulate one decoder stalling, then catching up without a seek.
	videos[0].currentTime += 0.01;
	videos[1].currentTime += 0.15;
	tick();
	assert.deepEqual(videos.map(v => v.paused), [false, true, false]);
	videos[0].currentTime = videos[2].currentTime = 12.64;
	tick();
	assert.ok(videos.every(v => !v.paused && v.playbackRate === 0.5));
	assert.equal(videos[1].currentTime, 12.65);
	videos[1].currentTime = 16;
	videos[1].dispatchEvent(new Event("seeking"));
	videos[2].dispatchEvent(new Event("canplay"));
	await new Promise(resolve => setImmediate(resolve));
	assert.ok(videos.every(v => v.currentTime === 16 && !v.paused));
	const cancelled = jump.onclick();
	controls["[data-pause]"].onclick();
	tick();
	videos[2].dispatchEvent(new Event("canplay"));
	await cancelled;
	assert.ok(videos.every(v => v.paused));
	const failed = jump.onclick();
	videos[2].dispatchEvent(new Event("error"));
	await failed;
	assert.match(controls['[role="status"]'].textContent, /transcript/);
	assert.ok(videos.every(v => v.paused));
});

test("guides collapse on phones and reopen on desktop without the main menu", () => {
	const media = {matches: true};
	const elements = {
		"#menu": {setAttribute(k, v) { this[k] = v; }},
		"#links": {},
		".guides": {open: true},
	};
	const document = {querySelector: id => elements[id]};
	const script = fs.readFileSync(path.join(__dirname, "assets", "site.js"), "utf8");
	vm.runInNewContext(script.slice(script.indexOf("const menu ="), script.indexOf("if (navigator.clipboard)")), {
		document, matchMedia: () => media,
	});
	assert.equal(elements[".guides"].open, false);
	elements[".guides"].open = true;
	elements["#menu"].onclick();
	assert.equal(elements[".guides"].open, true);
	assert.equal(elements["#links"].hidden, false);
	elements[".guides"].open = false;
	media.matches = false;
	media.onchange();
	assert.equal(elements[".guides"].open, true);
	media.matches = true;
	media.onchange();
	assert.equal(elements[".guides"].open, false);
	assert.equal(elements["#links"].hidden, true);
});

test("theme follows the system until a saved choice overrides it across tabs", () => {
	const events = {};
	const addEventListener = (type, handler) => { events[type] = handler; };
	const system = {matches: true, addEventListener};
	const button = {
		hidden: true, addEventListener,
		setAttribute(name, value) { this[name] = value; },
	};
	const classes = new Set();
	const classList = {
		toggle(name, on) { if (on) classes.add(name); else classes.delete(name); },
		contains: name => classes.has(name),
	};
	const document = {documentElement: {classList}, addEventListener, querySelector: () => button};
	const saved = new Map([["arise-dark", "false"]]);
	const localStorage = {
		getItem: key => saved.get(key), setItem: (key, value) => saved.set(key, value),
	};
	const script = fs.readFileSync(path.join(__dirname, "assets", "theme.js"), "utf8");
	vm.runInNewContext(script, {document, window: {addEventListener}, localStorage, matchMedia: () => system});
	assert.equal(classes.has("dark"), false);
	events.DOMContentLoaded();
	assert.equal(button.hidden, false);
	assert.equal(button["aria-pressed"], "false");
	events.click();
	assert.equal(saved.get("arise-dark"), "true");
	system.matches = false;
	events.change();
	assert.equal(classes.has("dark"), true);
	saved.clear();
	events.storage({key: null});
	assert.equal(classes.has("dark"), false);
	system.matches = true;
	events.change();
	assert.equal(button["aria-pressed"], "true");
	localStorage.getItem = localStorage.setItem = () => { throw new Error("storage blocked"); };
	events.click();
	events.pageshow({persisted: true});
	assert.equal(classes.has("dark"), false);
	assert.equal(button["aria-pressed"], "false");
});
