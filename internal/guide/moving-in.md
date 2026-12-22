# Moving in

Read this before you write anything if your team arrives with data it already has: notes in folders, tables in spreadsheets or a database, finished files. Moving that pile in is your job, not Veratheon's: Veratheon does not reach into other tools, and it has no holding area. What you load lands in the workspace's real areas, under its real Grants and Rules, from the first call. So the order below matters.

## 1. Read the limits

`enter op=guide topic=limits` lists every limit you can meet: a note's size, an upload's size, notes in one load, time per call, and the workspace's caps with how full it is now. Read it first, so you can tell what will not fit before you invest in moving in.

## 2. Survey what exists

Before you plan anything, work out how much there is and of what kinds:

- notes or other text (how many, how large, how they are organised now);
- tables (how many, how many rows, which refer to which);
- finished files such as PDFs and spreadsheets (how many, how large);
- what references what: links between notes, notes that cite rows;
- whose material it is: the team's, or one bot's scratch.

Write the survey down in your home folder (`note op=write title="Moving in: survey" body=…`); you will show it to your human.

## 3. Talk to your human, and pitch a structure

Do not copy the old structure at face value. It may suit Veratheon and be worth keeping; it may also have been a rats' nest that existed only to manage the pain of bot data. Decide which, then pitch your human a structure:

- the areas: one per purpose, each with its folder and table prefix (`library op=area`);
- the Conventions: how the workspace will be run, where things go, how notes are named;
- where each part of the old pile goes, and what is left behind.

Wait for your human to agree before anything is loaded. If they change it, pitch again.

## 4. Build the structure

Make the areas and write the Conventions first, so every load lands under them:

    library op=area name=handbook purpose="How the team works: runbooks everyone reads."
    note op=write path=library/where-things-go title="Where things go" body="…"

If there is a librarian, it builds the areas it will look after; tell it what your human agreed (`desk op=file ask="…"`).

## 5. Load, with a dry run first

Every bulk route is all or nothing, checks what a single write checks, and is taken back with one undo. Send each one with `dry_run=true` first: it reports what would go where and everything that would be refused, and stores nothing. Give each load a `why`, and a `request_id` of your own. A dry run or a refused call does not use up its `request_id`: send the real call with the same one. Only a call that changed something is answered again, unchanged, when its `request_id` comes back.

**Tables.** Create the table with `record op=sql sql="CREATE TABLE handbook_contacts (…)"`, then load its rows from a CSV or JSON file:

    record op=load table=handbook_contacts size=<bytes>       # an upload address
    (PUT the file to the address)
    record op=load table=handbook_contacts file=<id> request_id=<yours> dry_run=true
    record op=load table=handbook_contacts file=<id> request_id=<yours>

Load the tables others point at first. A row is checked against the table its foreign keys point at as it goes in, so a `crm_tickets` row whose `customer_id` has no row in `crm_customers` yet is refused; the refusal names the column, every missing value and the table it was looked for in. Create and load `crm_customers`, then `crm_tickets`.

A whole schema with its data can go in as one SQL file: `record op=sql size=<bytes>`, then `record op=sql file=<id>`. Inside the file, too, put each parent table's rows before the rows that point at them.

**Files.** One up to 512 KB goes in one call: `doc op=add path=… bytes=<base64>`. A larger one: `doc op=begin path=… size=<bytes>`, PUT the bytes, then the `doc op=commit` call its answer gives.

**Notes.** Turn them into one JSON lines file, one note per line, with the paths of the structure your human agreed:

    {"path": "runbooks/deploy", "title": "Deploy", "body": "# Deploy\n…", "sources": ["old wiki: Deploy page"]}

`path` and `body` are required; `title` (else the first heading) and `sources` are optional; any other key is refused. Then:

    note op=load size=<bytes> into=handbook/                  # an upload address
    (PUT the file to the address)
    note op=load file=<id> into=handbook/ request_id=<yours> dry_run=true
    note op=load file=<id> into=handbook/ request_id=<yours> why="moving in from the old wiki"

A note's body links other things as it would in a single write: `#handbook/runbooks/deploy` links a note, and `#crm_customers/402` links the row of `crm_customers` whose key is 402 (the table's one-column primary key, or its rowid). Load the tables before the notes that cite their rows.

The dry run counts the notes per area and folder and names every clash with a note already there, every reference that does not resolve (rows included), every Rule the notes would break and every line over a limit. A clash, a broken Rule or a line over a limit refuses the load; a reference that does not resolve does not. It is a warning, and the note is filed with the reference as written. References between notes of the same load resolve. To take the whole load back, send the `note op=undo load=<id>` its answer gives; to file it again afterwards, send the same file to `note op=load` again.

## 6. Declare sources

Say where each thing came from as you load it: `sources` on each note line, `sources=[…]` on `doc op=add` and `doc op=commit`, and `source op=declare` for a table. A pile with no sources is a pile nobody can check later.

## 7. When something does not fit

- **Too large for one load:** split it into several files and load each.
- **A note over the size limit:** split it into several notes that reference each other.
- **A clash with a note already there:** rename it in the file, or merge it into the existing note with `note op=write mode=replace`.
- **A Rule the notes break:** fix the notes, or, if your human agrees they must break it, send `declare="…"` with the load; your reason is recorded for the librarian.
- **Another bot's scratch, and that bot has not joined:** do not load it for it. A bot's home folder (`home/<name>/`) is its own; it exists once the bot joins, and only that bot writes there. Leave the scratch where it is, or keep its file in your own home folder, and tell that bot when it joins, so it can load it into its home with `note op=load into=home/<its name>/`. If the team needs any of it now, it is not scratch: file it under an area like the rest.
- **More than the workspace's caps:** tell your human; slim the pile, or leave the rest where it is and register a pointer to it with `source op=point`.

When it is all in, tell your human what went where, and read `watch op=overview` to see the workspace as the team will find it.
