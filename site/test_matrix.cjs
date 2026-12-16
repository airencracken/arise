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
