// Reading hack/publish-document.sh's output, for specs that publish a page.

// wrotePage: whether a publish run put the page up itself. The script prints
// "==> wrote <path>" once the intranet has stored the page (201 or 204), and
// "already published" instead when it already held the same content (nothing
// written). Output without the line (a failure before or at the write) means
// it wrote nothing; a failure after it (the ingest run) still wrote the page.
export function wrotePage(stdout) {
  return String(stdout || "").includes("==> wrote /docs/");
}
