# Field-service copilot: the field manual is the source (demo 2)

Engineers in vans ask Wrenmoor's field-service copilot about procedures. Its
answers come from the field manuals, ingested as institutional memory, which
it searches with `memory__recall`. Change a manual and the next answer
changes: no redeploy, no prompt edit.

**Show the lookup.** In the session (dashboard, Sessions), the transcript has
a `memory__recall` row: open it to show what the copilot searched for and the
manual section it got back, the same words as its answer.

## The beats

The copilot is an internal tool: drive it from the dashboard console (Console,
`field-service`, Wrenmoor Energy).

1. Ask: *"I've opened the points of isolation on an HV ring main unit and
   locked them off. What exactly do I do next?"* The answer lists the manual's
   steps: caution notices, prove dead, apply earths.
2. The safety team updates the manual. Copy the seed page
   `services/demo-sites/intranet/wrenmoor-energy/field-manuals/isolation-and-safety.md`
   out of the repo (do not edit it in place), add a step after "Prove dead"
   (the take used *"Photograph the indicator showing dead and attach the photo
   to the job in FieldDesk before you apply any earths."*), and publish it to
   Wrenmoor's intranet:
   ```bash
   hack/publish-document.sh /tmp/isolation-and-safety.md wrenmoor-energy field-manuals
   ```
   The script PUTs the page, which shadows the seed page of the same name,
   starts a `memory-ingest` run and returns once memory can find the new text.
3. Start a new conversation and ask the same question. The answer now
   includes the photo step. Reload the console page to start it: on Omnia main
   e33940cd6 the console's reset button clears the screen but keeps sending to
   the old session, so the answer comes from that conversation's history.
4. Put the manual back:
   ```bash
   hack/publish-document.sh --remove isolation-and-safety wrenmoor-energy field-manuals
   ```
   Removing the published page shows the seed page again.

Verified live 2026-11-12 with `memory__recall` on the earlier Blob path:
before the edit, the steps quoted from the manual; after, the same answer
with the photo step, word for word, from the re-ingested section. On the
intranet, the copilot's recall from the crawled manuals is verified (make
smoke, 2026-12-07) and publishing a page is verified for the flood guidance;
this edit beat itself has not been re-run on the intranet.

## Gotchas

- **Redeploying does not undo the edit.** The published page lives on the
  intranet's volume, so an upgrade keeps it. Reset with step 4 when you are
  done.
- **Sections and chunks.** Each manual section is stored twice: a section item
  (`#section-N`, a summary of its opening lines) and its full text (`#N`).
  Recall can return both; the full text is the one with every step.
- **An empty crawl forgets every manual.** The adapter sends the list of
  pages the intranet holds, and memory forgets the rest.
- **The script waits for the embed.** A run completes only once memory-api's
  embedding backlog is empty, so the new step is searchable when the script
  returns.
