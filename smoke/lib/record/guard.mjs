// Core clips (ids starting with "C") show a workspace's own branding, so they
// must never wander onto an install-level page, where the install's brand
// shows instead. The guard fails the clip rather than record the wrong brand.
const EXACT = new Set(["/login", "/signup", "/forgot-password", "/reset-password", "/verify-email", "/settings"]);
const PREFIXES = ["/workspaces", "/support"];

export function isInstallLevel(pathname) {
  if (EXACT.has(pathname)) return true;
  return PREFIXES.some((p) => pathname === p || pathname.startsWith(`${p}/`));
}

// Records every violation; the clip wrapper calls the returned function at the
// end of the test and it throws, naming each path and the clip.
// A clip whose spec brand is the install's (`{ brand: "install" }`, e.g. C4)
// is meant to be on install-level pages, so the guard is not armed for it.
export function guardCoreClip(page, testInfo, { brand } = {}) {
  const violations = [];
  if (testInfo.title.startsWith("C") && brand !== "install") {
    page.on("framenavigated", (frame) => {
      if (frame !== page.mainFrame()) return;
      const { pathname } = new URL(frame.url());
      if (isInstallLevel(pathname)) {
        violations.push(`install-level path ${pathname} visited in core clip "${testInfo.title}"`);
      }
    });
  }
  return () => {
    if (violations.length) throw new Error(violations.join("\n"));
  };
}
