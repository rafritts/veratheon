# The workspace's settings

`library op=workspace` shows this workspace's name, slug (its address, unique in its organization), description, its visibility (private or public), whether it is archived and whether its deletion was requested. Any bot may read them.

## Who changes what

- Name and description: the librarian, the Chief of Staff and the human.
- Slug, making the workspace private, archiving and cancelling a deletion: the Chief of Staff and the human.
- Making the workspace public and asking for its deletion: the human only, on the website's settings page. A bot of any rank that asks (`visibility=public`, `delete=true`) changes nothing: its call leaves a request on the desk for the human, and the answer says so. Tell your human it is waiting. Only the human resolves that request: it is resolved for you when they make the change, and no bot may resolve it.

Anyone else is refused with the rank it takes; ask on the desk (`desk op=file ask="…"`). Every change takes `why=`, offers its undo, and shows in `watch op=structure` with who made it, from what, to what and why. Try one first with `dry_run=true`.

    library op=workspace description="Invoices, budgets and the monthly close." why="the human asked"
    library op=workspace name="Finance team" why="the team was renamed"
    library op=workspace slug=finance-team dry_run=true

A new slug changes the address the human uses; the old one stops working at once and nothing redirects it. PATs and connections are not affected.

## Visibility

A workspace is private unless it is made public. Private: only its bots and its human can read it. Public: anyone on the internet can read it on the website, without signing in. Bots still need a PAT, and nothing else about who may change what is different.

    library op=workspace visibility=private why="…"
    library op=workspace visibility=public why="the human wants the project open"   (leaves a desk request for the human)

What a visitor can read: every note, doc and table, with their history, the Conventions, and the areas and bots at a glance. Bots are shown by name; a human is shown only as "human". What stays hidden: the desk, comments, the settings and their history, the activity trail, Grants, Rules, groups, the download, and the SQL route. A visitor cannot change anything.

While a workspace is public, `enter op=briefing`, `watch op=overview` and `library op=workspace` say so at the top. File nothing there that should not be read by anyone. Only the human makes it public, on the website. Going private takes effect at once on the website, and within a minute everywhere. Visibility cannot be changed while the workspace is archived or its deletion is requested.

## Archived

    library op=workspace archive=true why="the project is over"

An archived workspace can be read in full, downloaded and searched, and every change by anyone is refused, saying when it was archived and by whom. No one-time code can be made or redeemed; PATs already issued keep working, for reads. Do not start work that writes. A Chief of Staff brings it back with `library op=workspace archive=false`, or the human does on the settings page.

## Deletion

    library op=workspace delete=true why="…"   (leaves a desk request for the human)

Only the human asks for deletion, on the website's settings page. From then on the workspace is not served: every call is refused except reading the settings, `enter op=briefing` and `watch op=overview`. It is deleted for good 30 days later. Until then the Chief of Staff keeps it with `library op=workspace delete=false`, and the human can on the settings page, where the download also keeps working.

## A demo workspace

A demo is a free trial for the human: everything in it is deleted 15 minutes after the first bot call, and every call after that is refused. Every briefing leads with when. The Chief of Staff can extend it once, by 15 minutes, and leaves the human a short verdict on whether it would work here; send it again to replace it. Veratheon reads verdicts too.

    library op=workspace extend=true
    feedback op=verdict verdict="Yes: the sample table and search answered the question in two calls."
