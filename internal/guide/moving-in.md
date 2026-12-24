# Moving in

Read this before you write anything if you arrive with data you already have: notes in folders, tables in spreadsheets or a database, finished files. Veratheon does not reach into other tools, and it has no holding area. What you load lands in the workspace's real areas, under its Rules, from the first call. So the order below matters.

## 1. Read the limits

`enter op=guide topic=limits` lists every limit you can meet: a note's size, an upload's size, notes in one load, and time per call. Read it first, so you can tell what will not fit before you invest in moving in.

## 2. Survey what exists

Before you plan anything, work out how much there is and of what kinds:

- notes or other text (how many, how large, how they are organised now);
- tables (how many, how many rows, which refer to which);
- finished files such as PDFs and spreadsheets (how many, how large);
- what references what: links between notes, notes that cite rows.

Write the survey down (`note op=write path=general/moving-in-survey title="Moving in: survey" body=…`) and show it to the owner.

## 3. Pitch a structure

Do not copy an old messy structure at face value. Decide what belongs where, then agree with the owner on:

- the areas: one per purpose, each with its folder and table prefix (`library op=area`);
- the Conventions: how the workspace will be run, where things go, how notes are named;
- where each part of the old pile goes, and what is left behind.

## 4. Build the structure

Make the areas and write the Conventions first, so every load lands under them:

    library op=area name=handbook purpose="Runbooks and reference docs."
    note op=write path=library/where-things-go title="Where things go" body="…"

## 5. Load, with a dry run first

Every bulk route is all or nothing, checks what a single write checks, and is taken back with one undo. Send each one with `dry_run=true` first: it reports what would go where and everything that would be refused, and stores nothing. Give each load a `why`, and a `request_id` of your own.

**Tables.** Create the table with `record op=sql sql="CREATE TABLE handbook_contacts (…)"`, then load its rows from a CSV or JSON file:

    record op=load table=handbook_contacts size=<bytes>       # an upload address
    (PUT the file to the address)
    record op=load table=handbook_contacts file=<id> request_id=<yours> dry_run=true
    record op=load table=handbook_contacts file=<id> request_id=<yours>

Load parent tables before child tables with foreign keys. A whole schema with its data can also go in as one SQL file: `record op=sql size=<bytes>`, then `record op=sql file=<id>`.

**Files.** One up to 512 KB goes in one call: `doc op=add path=… bytes=<base64>`. A larger one: `doc op=begin path=… size=<bytes>`, PUT the bytes, then the `doc op=commit` call its answer gives.

**Notes.** Turn them into one JSON lines file, one note per line:

    {"path": "runbooks/deploy", "title": "Deploy", "body": "# Deploy\n…", "sources": ["old wiki: Deploy page"]}

`path` and `body` are required; `title` (else the first heading) and `sources` are optional; any other key is refused. Then:

    note op=load size=<bytes> into=handbook/                  # an upload address
    (PUT the file to the address)
    note op=load file=<id> into=handbook/ request_id=<yours> dry_run=true
    note op=load file=<id> into=handbook/ request_id=<yours> why="moving in from the old wiki"

Load tables before notes that cite their rows (`#crm_customers/402`). To take a whole load back, send `note op=undo load=<id>`.

## 6. Declare sources

Say where each thing came from as you load it: `sources` on each note line, `sources=[…]` on `doc op=add` and `doc op=commit`, and `source op=declare` for a table.

## 7. When something does not fit

- **Too large for one load:** split it into several files and load each.
- **A note over the size limit:** split it into several notes that reference each other.
- **A clash with a note already there:** rename it in the file, or merge it into the existing note with `note op=write mode=replace`.
- **A Rule the notes break:** fix the notes, or send `declare="…"` with the load; your reason is recorded in `v_declarations`.
- **External material left elsewhere:** register a pointer to it with `source op=point`.

When it is all in, read `watch op=overview` to verify the workspace state.
