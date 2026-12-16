// Tiny blocking script: applies the colour scheme before first paint. A choice stored by the toggle
// wins; otherwise the instance default (data-color-scheme-default on <html>: dark, light or
// system), dark when absent.
const root = document.documentElement;
const fallback = root.dataset.colorSchemeDefault;
let stored: string | null = null;
try {
  stored = localStorage.getItem("theme");
} catch {}
const system = typeof matchMedia === "function" ? matchMedia("(prefers-color-scheme: dark)") : null;
const dark = (): boolean => (stored === "light" || stored === "dark" ? stored === "dark" : fallback === "light" ? false : fallback === "system" && system ? system.matches : true);
root.classList.toggle("dark", dark());
// "system" follows the OS live while the visitor has not chosen.
if (fallback === "system" && stored !== "light" && stored !== "dark") system?.addEventListener("change", () => root.classList.toggle("dark", dark()));
