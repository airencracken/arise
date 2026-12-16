"use strict";

const theme = document.querySelector("#theme");
function setTheme(dark) {
	document.documentElement.classList.toggle("dark", dark);
	theme.setAttribute("aria-pressed", String(dark));
}
theme.hidden = false;
try {
	setTheme(localStorage.getItem("arise-dark") === "true");
} catch {
	// Storage may be unavailable in private browsing.
}
theme.onclick = () => {
	const dark = !document.documentElement.classList.contains("dark");
	setTheme(dark);
	try {
		localStorage.setItem("arise-dark", String(dark));
	} catch {
		// The selection still applies on this page.
	}
};

const menu = document.querySelector("#menu");
const links = document.querySelector("#links");
const mobile = matchMedia("(max-width: 820px)");
function updateMenu(open) {
	menu.setAttribute("aria-expanded", String(open));
	links.hidden = mobile.matches && !open;
}
menu.hidden = false;
menu.onclick = () => updateMenu(links.hidden);
mobile.onchange = () => updateMenu(false);
updateMenu(false);

if (navigator.clipboard) {
	for (const pre of document.querySelectorAll("pre")) {
		const code = pre.querySelector("code");
		const button = document.createElement("button");
		const icon = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="13" height="13" rx="2"/><path d="M15 5V3H3v12h2"/></svg>';
		button.className = "copy";
		button.innerHTML = icon;
		button.setAttribute("aria-label", "Copy code");
		button.onclick = async () => {
			try {
				await navigator.clipboard.writeText(code.textContent.trimEnd());
				button.textContent = "Done";
			} catch {
				getSelection().selectAllChildren(code);
				button.textContent = "Select";
			}
			setTimeout(() => { button.innerHTML = icon; }, 1800);
		};
		pre.append(button);
	}
}

const search = document.querySelector("#command-filter");
if (search) {
	const rows = Array.from(document.querySelectorAll("details"));
	function filter() {
		const terms = search.value.trim().toLowerCase().split(/\s+/);
		let count = 0;
		for (const row of rows) {
			const text = row.textContent.toLowerCase();
			row.hidden = !terms.every(term => text.includes(term));
			if (!row.hidden) count++;
		}
		document.querySelector("#filter p").textContent = count
			? count + " of " + rows.length + " commands"
			: "No commands found. Try a shorter search.";
	}
	function openCommand() {
		const row = rows.find(item => item.id === location.hash.slice(1));
		if (!row) return;
		search.value = "";
		filter();
		row.open = true;
		row.scrollIntoView();
	}
	document.querySelector("#filter").hidden = false;
	search.oninput = filter;
	window.addEventListener("hashchange", openCommand);
	filter();
	openCommand();
}

const caseFilter = document.querySelector("#case-filter");
if (caseFilter) {
	const list = document.querySelector("#case-list");
	const cases = Array.from(list.querySelectorAll("tbody tr"), row => ({
		row, text: row.textContent.toLowerCase(),
	}));
	function showCases() {
		const track = document.querySelector("#case-track").value;
		const eapi = document.querySelector("#case-eapi").value;
		const terms = document.querySelector("#case-query").value.toLowerCase().trim().split(/\s+/).map(term => {
			// Match a section or its descendants, never a longer sibling.
			if (/^§?\d+(?:\.\d+)+$/.test(term)) {
				const prefix = "§" + term.replace(/^§/, "").replaceAll(".", "\\.");
				const section = new RegExp(prefix + "(?![0-9])");
				return text => section.test(text);
			}
			return text => text.includes(term);
		});
		let count = 0;
		for (const {row, text} of cases) {
			row.hidden = !!((track && row.dataset.track !== track) ||
				(eapi && row.dataset.eapi !== eapi) || !terms.every(matches => matches(text)));
			if (!row.hidden) count++;
		}
		document.querySelector("#case-count").textContent = count
			? count + " of " + cases.length + " cases"
			: "No matching cases. Try a different suite, EAPI or search.";
		list.scrollTop = 0;
	}
	caseFilter.hidden = false;
	caseFilter.oninput = showCases;
	showCases();
}

const diffFilter = document.querySelector("#diff-filter");
if (diffFilter) {
	const list = document.querySelector("#diff-list");
	const rows = Array.from(list.querySelectorAll("tbody tr"));
	function showDifferences() {
		const kind = document.querySelector("#diff-kind").value;
		const tool = document.querySelector("#diff-tool").value;
		const api = document.querySelector("#diff-api").value;
		const terms = document.querySelector("#diff-query").value.toLowerCase().trim().split(/\s+/);
		let count = 0;
		for (const row of rows) {
			const text = row.textContent.toLowerCase();
			row.hidden = !!((kind && row.dataset.kind !== kind) ||
				(api && !row.dataset.apis.split(" ").includes(api)) ||
				!row.dataset.tools.includes(tool) || !terms.every(term => text.includes(term)));
			if (!row.hidden) count++;
		}
		document.querySelector("#diff-count").textContent = count
			? count + " of " + rows.length + " examples"
			: "No matching examples. Try a different filter or search.";
		list.scrollTop = 0;
	}
	function openDifference() {
		const target = rows.find(row => row.id === location.hash.slice(1));
		if (!target) return;
		if (target.hidden) {
			for (const field of diffFilter.querySelectorAll("select, input")) field.value = "";
			showDifferences();
		}
		target.scrollIntoView({block: "center"});
	}
	window.addEventListener("hashchange", openDifference);
	window.addEventListener("pageshow", openDifference);
	diffFilter.hidden = false;
	diffFilter.oninput = showDifferences;
	showDifferences();
}
