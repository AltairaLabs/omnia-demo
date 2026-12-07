// Reading hack/publish-document.sh's output, for specs that publish a page.

// wrotePage: whether a publish run put the page up itself. The script starts
// the ingest run only after a successful write, and says "already published"
// when the intranet already held the same content (nothing written). Any
// other output (a failure before or at the write) means it wrote nothing.
export function wrotePage(stdout) {
  const out = String(stdout || "");
  return out.includes("==> starting a memory-ingest run") && !out.includes("already published");
}
