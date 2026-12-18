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

test("disagreement filters combine tools, topic, EAPI and literal input", () => {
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

test("terminal player shares speed, pauses hidden recordings and seeks within the selected clip", () => {
	function button(dataset = {}) {
		return {dataset, setAttribute(key, value) { this[key] = value; }, getAttribute(key) { return this[key]; }};
	}
	const figures = ["film-arise", "film-recovery"].map(id => {
		const jump = button({seek: "12.5"});
		const video = {
			closest: () => figure, pause() { this.paused = true; }, play() { this.paused = false; return Promise.resolve(); },
		};
		const figure = {
			id, jump, video, querySelector: key => key === "video" ? video : {}, querySelectorAll: () => [jump],
		};
		return figure;
	});
	const choices = figures.map(f => Object.assign(button(), {"aria-controls": f.id}));
	const rates = ["1", "0.5", "0.25"].map(rate => button({rate}));
	const nodes = {"[aria-controls]": choices, "[data-rate]": rates, video: figures.map(f => f.video)};
	const player = {querySelectorAll: key => nodes[key], querySelector: () => ({})};
	const document = {querySelector: () => player, getElementById: id => figures.find(f => f.id === id)};
	const location = {hash: "#film-recovery"};
	const history = {replaceState(state, title, hash) { location.hash = hash; }};
	const script = fs.readFileSync(path.join(__dirname, "assets", "site.js"), "utf8");
	vm.runInNewContext(script.slice(script.indexOf("const replays ="), script.indexOf("const search =")),
		{document, location, history, window: {addEventListener() {}}});
	const [arise, recovery] = figures;
	assert.ok(arise.hidden && !recovery.hidden);
	rates[2].onclick();
	recovery.jump.onclick();
	assert.equal(recovery.video.currentTime, 12.5);
	assert.equal(recovery.video.paused, false);
	assert.equal(recovery.video.playbackRate, 0.25);
	choices[0].onclick();
	assert.equal(location.hash, "#film-arise");
	assert.ok(recovery.hidden && recovery.video.paused && !arise.hidden);
	assert.equal(arise.video.defaultPlaybackRate, 0.25);
	assert.equal(arise.video.playbackRate, 0.25);
	arise.video.playbackRate = 0.5;
	arise.video.onratechange();
	assert.equal(rates[1]["aria-pressed"], "true");
	assert.equal(rates[2]["aria-pressed"], "false");
	assert.equal(recovery.video.playbackRate, 0.5);
});
