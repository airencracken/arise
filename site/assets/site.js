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
const guides = document.querySelector(".guides");
function resetNavigation() {
	updateMenu(false);
	if (guides) guides.open = !mobile.matches;
}
mobile.onchange = resetNavigation;
resetNavigation();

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

function setupReplays(row) {
	const rates = row.querySelectorAll("[data-rate]");
	const videos = Array.from(row.querySelectorAll("video"));
	const status = row.querySelector('[role="status"]');
	let speed = 1;
	let pending;
	function setSpeed(rate) {
		speed = rate;
		for (const button of rates) {
			button.setAttribute("aria-pressed", String(Number(button.dataset.rate) === rate));
		}
		for (const video of videos) {
			if (video.defaultPlaybackRate !== rate) video.defaultPlaybackRate = rate;
			if (video.playbackRate !== rate) video.playbackRate = rate;
		}
	}
	function pause() {
		pending?.abort();
		status.textContent = "";
		for (const video of videos) video.pause();
	}
	function ready(video, time, signal) {
		return new Promise((resolve, reject) => {
			signal.addEventListener("abort", reject, {once: true});
			video.addEventListener("error", reject, {once: true, signal});
			function seek() {
				video.currentTime = time;
				if (video.readyState >= 3 && !video.seeking) resolve();
				else video.addEventListener("canplay", resolve, {once: true, signal});
			}
			if (video.readyState >= 1) seek();
			else {
				video.addEventListener("loadedmetadata", seek, {once: true, signal});
				video.load();
			}
		});
	}
	function failed(signal) {
		if (signal.aborted) return;
		pause();
		status.textContent = "Could not start playback. Try an individual video or its transcript.";
	}
	function synchronize(signal) {
		// Each decoder has its own clock. Hold leaders during stalls instead
		// of skipping frames of a short command or changing the measured rate.
		const held = new Set();
		function tick() {
			if (signal.aborted || videos.every(v => v.ended)) return;
			if (videos.some(v => v.error)) return failed(signal);
			const active = videos.filter(v => !v.ended);
			const slowest = Math.min(...active.map(v => v.currentTime));
			for (const video of active) {
				const lead = video.currentTime - slowest;
				if (held.has(video)) {
					if (lead <= 1 / 60) {
						held.delete(video);
						video.play().catch(() => failed(signal));
					}
				} else if (video.paused) {
					return pause();
				} else if (lead > 2 / 60) {
					held.add(video);
					video.pause();
				}
			}
			requestAnimationFrame(tick);
		}
		for (const video of videos) {
			video.addEventListener("seeking", () => play(video.currentTime), {signal});
		}
		requestAnimationFrame(tick);
	}
	async function play(time) {
		pause();
		pending = new AbortController();
		const signal = pending.signal;
		status.textContent = "Loading recordings…";
		try {
			await Promise.all(videos.map(video => ready(video, time, signal)));
			if (signal.aborted) return;
			status.textContent = "";
			await Promise.all(videos.map(video => video.play()));
			if (!signal.aborted && videos.length > 1) synchronize(signal);
		} catch {
			failed(signal);
		}
	}
	row.querySelector("[data-play]").onclick = () => {
		play(videos.every(v => v.ended) ? 0 : Math.min(...videos.map(v => v.currentTime)));
	};
	row.querySelector("[data-pause]").onclick = pause;
	for (const button of row.querySelectorAll("[data-seek]")) {
		button.onclick = () => play(Number(button.dataset.seek));
	}
	for (const button of rates) {
		button.onclick = () => setSpeed(Number(button.dataset.rate));
	}
	for (const video of videos) {
		video.onratechange = () => {
			if (video.playbackRate !== speed) setSpeed(video.playbackRate);
		};
	}
	setSpeed(1);
	row.querySelector(".replay-controls").hidden = false;
}
document.querySelectorAll(".replays").forEach(setupReplays);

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
