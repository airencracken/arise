"use strict";

// The four field guides share an origin on GitHub Pages. Keep Arise's original key.
(() => {
	const key = "arise-dark";
	const system = matchMedia("(prefers-color-scheme: dark)");
	const root = document.documentElement;
	let override = null;
	let button;

	function apply() {
		const dark = override ?? system.matches;
		root.classList.toggle("dark", dark);
		if (button) button.setAttribute("aria-pressed", String(dark));
	}

	function load() {
		try {
			const saved = localStorage.getItem(key);
			override = saved === "true" ? true : saved === "false" ? false : null;
		} catch {
			// Private browsing may only allow a choice for this page.
		}
		apply();
	}

	// Set colors before the stylesheet paints, then bind the header control.
	load();
	system.addEventListener("change", apply);
	window.addEventListener("storage", event => {
		if (event.key === key || event.key === null) load();
	});
	window.addEventListener("pageshow", event => {
		if (event.persisted) load();
	});
	document.addEventListener("DOMContentLoaded", () => {
		button = document.querySelector("#theme");
		apply();
		button.hidden = false;
		button.addEventListener("click", () => {
			override = !root.classList.contains("dark");
			apply();
			try {
				localStorage.setItem(key, String(override));
			} catch {
				// Keep the selection in memory if the browser blocks writes.
			}
		});
	});
})();
