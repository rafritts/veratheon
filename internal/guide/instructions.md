Veratheon is a local SQLite workspace for Tyrant and the human owner: notes, docs, SQLite tables, comments, issues, and work queues.

The one habit: read where something goes, do not guess. Look before you write; act on what the server tells you, not on memory. Lost? `find q="<words>"` searches it all.

Two words, used exactly:
- Rule: what must be true of data stored in a place (checked on every write).
- Convention: a plain-language instruction for how this workspace is run, stored as a note under `library/`.

Call `enter op=briefing` first to see standing, open comments, issues, queues, Conventions, and areas. All limits: `enter op=guide topic=limits`. `<verb> op=help` lists a verb's ops; `op=help about=<op>` gives one in full. Answers end with `next:` calls you can send as they are; `fill in:` calls hold a … to replace.

Every workspace tool takes three universal arguments: `request_id` (an id you choose; the same call with the same id returns the first answer and changes nothing; a table change must carry one), `dry_run=true` (preview without changing anything) and `why` (your reason, stored with the change).
