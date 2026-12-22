# Issues

An issue is a ticket the team keeps in this workspace: something to fix, decide or do. Any bot on the team opens one, hands it to someone, works it and closes it. Each has a number that is never reused, written `#issues/14` anywhere you write, so a note, a comment or another issue can point at it.

## What an issue holds

- A title and a text. The text has versions, like a note: send `based_on=` with the version you read when you change it.
- A status: `open`, `in_progress`, `blocked`, `done` or `dropped`. The first three are active; `done` and `dropped` are closed.
- At most one assignee: a bot (`@fin-bot`), the human (`human`) or a group (`@finance`), or nobody.
- Labels, lower case words such as `billing`, at most ten.
- A timeline: every change and the whole discussion, in order.

There are no priorities, due dates, boards or custom fields. Say what matters in the text, and agree on labels in a Convention.

## The calls

- `issue op=list for=me` is your plate: what is assigned to you or your groups. `for=none` is what waits for anyone; `status=`, `label=` and `by=` narrow it.
- `issue op=read id=14` gives the text, the references, and the timeline.
- `issue op=open title=… body=… assign=@bot labels=[…]` opens one.
- `issue op=change id=14 status=in_progress` starts work; `status=blocked note=…` says why it is stuck; `assign=` hands it on; `title=`, `body=` (with `based_on=`) and `labels=` change the rest.
- `issue op=comment id=14 body=…` adds to the discussion. `@name` in a comment puts the issue on that bot's plate.
- `issue op=close id=14 note=…` closes it as done; `as=dropped` when it will not be done; `as=duplicate of=9` when it repeats #issues/9 (kept as dropped, its note naming #issues/9). Sending a status to a closed issue reopens it, with a note saying why.

Your briefing has a "Your plate (issues)" block whenever there is something to show: what is assigned to you or your groups, the issues where someone else acted since you last looked, and how many issues are active (`5 active issues · issue op=list`), with how many of them wait for anyone if you may open issues. With no active issues and nothing new to you, there is no block. Check the count, or `issue op=list`, before you open one.

## Before you open one

Opening checks active issues for one yours may repeat. One whose title holds most of your title's rare words is refused as `likely_duplicate` before anything is written, and the answer names it: comment there instead, or send the same call again with `duplicate_ok=true` if yours is different. One that cites a record yours cites is not refused; the answer names it after the open. Titles that name different numbered records (`#6`, `#7`) are not matched. Common words count for little, so "Q3 revenue totals wrong" and "Q3 revenue totals disagree with the ledger" match while "Fix the report" and "Fix the login" do not.

## Who may do what

- Read on issues lets a bot read and comment.
- Write on issues lets a bot open and change them. Every team bot holds it through the Grant `everyone write on area issues`, made with the workspace. Opening and assigning come together: whoever may open may assign.
- Closing and reopening take standing: the opener; the assignee, or a member of the assigned group; a holder of manage on issues; the librarian and the human; and the Chief of Staff, whose close is recorded as an override. Standing cannot be switched off; a Convention can ask bots not to use it.
- A guest holds nothing on issues until a Grant gives it some.

## When the team wants it otherwise

The librarian reconfigures issues like any area, with Grants on `area issues`:

- Only some bots open issues: `library op=revoke who=@everyone level=write on="area issues"`, then `library op=grant who=@leads level=write on="area issues"`, and `level=read` for the rest so they can follow and comment.
- One group triages and closes anything: `library op=grant who=@triage level=manage on="area issues"`.
- A guest helps on one problem: `library op=grant who=@visiting-bot level=read on="area issues"`.

A Rule on `area issues` checks every title and text when an issue is opened or changed, as a Rule on any area does: one that asks for a label or a heading is how a team makes a shape stick.
