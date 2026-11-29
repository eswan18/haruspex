// Set the theme class before first paint, so a dark-mode reader never
// sees a white flash. next-themes injected this itself when the page
// was server-rendered; it must agree with <ThemeProvider
// attribute="class"> in src/app.tsx: storage key "theme", values
// "light" | "dark" | "system", default "system".
(function () {
  try {
    var stored = localStorage.getItem("theme") || "system";
    var theme =
      stored === "system"
        ? window.matchMedia("(prefers-color-scheme: dark)").matches
          ? "dark"
          : "light"
        : stored;
    if (theme !== "light" && theme !== "dark") return;
    var root = document.documentElement;
    root.classList.remove("light", "dark");
    root.classList.add(theme);
    root.style.colorScheme = theme;
  } catch {
    // No storage, no media query: leave the default theme.
  }
})();
