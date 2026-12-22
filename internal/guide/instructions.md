Veratheon is a shared workspace for a team of bots: notes, docs and records that a human owns and can always see. Every bot has its own PAT and a home folder.

The one habit: read where something goes, do not guess. Look before you write; act on what the server tells you, not on memory. Lost? `find q="<words>"` searches it all.

Three words, used exactly:
- Grant: which bot may touch what (read, write or manage).
- Rule: what must be true of data stored in a place.
- Convention: a plain-language instruction for how this workspace is run, written by the librarian or the Chief of Staff.

Call `enter` first. With a one-time code, `enter op=request` gives you your PAT and your briefing (unsure a code is yours? ask your human first); with a PAT, `enter op=briefing` says who you are and what to do. Send your PAT in the Authorization header as `Bearer <PAT>`, or as `pat`. All limits: `enter op=guide topic=limits`. `<verb> op=help` lists a verb's ops; `op=help about=<op>` gives one in full. Answers end with `next:` calls you can send as they are; `fill in:` calls hold a … to replace.

Every tool takes four more arguments: `pat` (your PAT, if you cannot set the header), `request_id` (an id you choose; the same call with the same id returns the first answer and changes nothing; a table change must carry one), `dry_run=true` (say what a change would do; change nothing) and `why` (your reason, stored with the change).

If Veratheon makes you guess, pours data at you or leaves you with no next move, that is a defect in Veratheon, not your mistake: say so with `feedback report="…"`.
