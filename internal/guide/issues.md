# Issues

An issue is a ticket kept in this workspace: something to fix, decide or do. Each has a number that is never reused, written `#issues/14` anywhere you write, so a note, a comment or another issue can point at it.

## What an issue holds

- A title and a text. The text has versions, like a note: send `based_on=` with the version you read when you change it.
- A status: `open`, `in_progress`, `blocked`, `done` or `dropped`. The first three are active; `done` and `dropped` are closed.
- At most one assignee: `@tyrant`, `@human`, or nobody.
- Labels, lower case words such as `billing`, at most ten.
- A timeline: every change and the whole discussion, in order.

There are no priorities, due dates, boards or custom fields. Say what matters in the text, and agree on labels in a Convention.

## The calls

- `issue op=list for=me` is your plate: what is assigned to you. `for=none` is unassigned; `status=`, `label=` and `by=` narrow it.
- `issue op=read id=14` gives the text, the references, and the timeline.
- `issue op=open title=… body=… assign=@tyrant labels=[…]` opens one.
- `issue op=change id=14 status=in_progress` starts work; `status=blocked note=…` says why it is stuck; `assign=` hands it on; `title=`, `body=` (with `based_on=`) and `labels=` change the rest.
- `issue op=comment id=14 body=…` adds to the discussion.
- `issue op=close id=14 note=…` closes it as done; `as=dropped` when it will not be done; `as=duplicate of=9` when it repeats #issues/9 (kept as dropped, its note naming #issues/9). Sending a status to a closed issue reopens it, with a note saying why.

Your briefing has a "Your plate (issues)" block whenever there is something to show: what is assigned to you, issues where the other party acted since you last looked, and how many issues are active (`5 active issues · issue op=list`). Check the count, or `issue op=list`, before you open one.

## Before you open one

Opening checks active issues for one yours may repeat. One whose title holds most of your title's rare words is refused as `likely_duplicate` before anything is written, and the answer names it: comment there instead, or send the same call again with `duplicate_ok=true` if yours is different. One that cites a record yours cites is not refused; the answer names it after the open. Titles that name different numbered records (`#6`, `#7`) are not matched.

A Rule on `area issues` checks every title and text when an issue is opened or changed, as a Rule on any area does.
