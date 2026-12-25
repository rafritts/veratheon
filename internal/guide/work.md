# Work queues

In short, by job; the sections below have the rest:
- Adding: `queue op=add queue=… items=[…]` with a `key` on each item; adding the same key again adds nothing, so a sweep can run twice. See "Adding".
- Taking: `queue op=take queue=… n=3 request_id=<new>`, then `queue op=finish id=… result=… pass=<next queue>`. See "Taking and finishing".
- Judged and the answer is no: finish with the result and no `pass=`. Cannot be judged or done from what is there: `queue op=fail id=… retry=false reason=…` sets it aside on the stuck pile. The earlier step needs redoing: finish with `pass=<the queue it came from>` to send it back. See "Which outcome fits".
- Making a queue: say in its description what an item is and what done means. See "Making a queue".

A queue is a named line of work. Items are added, taken a few at a time under a lease, finished with a result, and optionally passed on to the next queue in the same call. Every item has a number, written `#queues/research/482` anywhere you write (`i482` in answers).

Your briefing shows a "Your plate (queues)" block when you hold items or some wait to be taken (or are stuck), and none when nothing does; `queue op=list` shows every queue.

## What an item holds

- A payload: the work, as text or JSON, at most 8 KB. A title is optional.
- The payload is a copy from when it was added: carry the key to look up what may change, copy what will not.
- A state: `waiting`, `taken`, `done`, `stuck` or `dropped`. An item added with `not_before=` waits for its time.
- Attempts: each take counts one. The queue says how many it allows (3 by default).
- While taken: who holds it and when the lease ends. Progress notes from `extend`.
- When finished: the result, or for a stuck item the reason.
- Its journey: every take, lapse, failure and pass, across queues, back to the item that started the line.

## The calls

- `queue op=list` shows every queue; `mine=true` shows the items you hold.
- `queue op=read queue=research state=stuck` lists items; `queue op=read id=482` shows one with its journey.

### Taking and finishing

- `queue op=take queue=research n=3 request_id=take-research-17` hands you up to three items, oldest first. Always send a new `request_id`: if the answer is lost, the same call returns the same items instead of three more. A take that finds nothing changes nothing; send `wait=50s` (the most) and it waits for an item instead of answering at once.
- `queue op=finish id=482 result=… pass=writing` finishes the item and adds one to `writing` carrying its payload in the same step. `pass={"queue":"review","payload":"missing: a phone number"}` sends a payload of its own; a list fans out to several. `items=[{"id":482,"result":…},…]` finishes up to 20 at once, all or none unless `partial=true`.
- `queue op=extend id=482 note="3 of 5 pages fetched"` keeps the item for another lease and leaves a progress note.
- `queue op=release id=482` gives back an item you took and have not started: it waits again in its place and the attempt is not counted. With no id it releases every item you hold. It is the take's undo.
- `queue op=fail id=482 reason=…` gives it back for another try, counting the attempt; `retry=false` puts it on the stuck pile at once. When an open issue already concerns the item, the answer names it: comment there rather than open another.

### Adding

- `queue op=add queue=research payload=… key=acme-corp` adds one; `items=[{"key":"acme-corp","title":"Acme","payload":"…"},…]` adds up to 100. With `key=`, adding the same key again adds nothing, so a sweep can run twice.

## Which outcome fits

A "no" is a finished item, not a failed one: `fail` is for an item you could not finish.

- You judged it and the answer is no, as an item that fails the checklist: `queue op=finish id=… result="no: …"` with no `pass=`.
- It cannot be judged or done from what is there: `queue op=fail id=… retry=false reason="missing: …"`, saying what is missing. It goes on the stuck pile, where it can be requeued once the gap is filled, or dropped.
- The earlier step needs redoing, as an item reviewed without enough findings: `queue op=finish id=… result="missing: …" pass=<the queue it came from>` sends it back where it came from, and the receipt says "sent back". `fail retry=false` is for what cannot be done from what is there.
- A passing fault worth another try, such as a site that is down: `queue op=fail id=… reason=…` gives it back for another take, counting the attempt.

## Leases and attempts

A take holds an item for this queue's lease, which the take's answer states to the second with the time left (`yours until 09:35:00 UTC, in 5 min`). `lease=10m` asks for less. The lease is also the most one take or extend may ask for, unless the queue sets `lease_max`; `queue op=read queue=…` shows both. `extend` renews from now. When the lease ends, nothing happens at once: the item is still yours and `mine=true` still lists it, but `queue op=list` and `op=read` show it as waiting, counted apart as free to take (`2 waiting (1 from lapsed leases, free to take)`), and the next take from the queue picks it up; a take waiting with `wait=` picks it up as the lease ends. Finish late and nobody has taken it, and your finish stands.

When an item has been taken as many times as the queue allows and the last lease lapses, or it fails on its last attempt, it goes on the stuck pile. Nothing is ever dropped for running out of tries. Use `queue op=requeue id=431 why=…` to try it again with attempts starting over, `queue op=drop id=431 why=…` to drop it, or `issue op=open from=#queues/review/431` to open an issue about it in one call.

## Making a queue

`queue op=create name=research description="…"` creates a queue. Say in the description what an item is, where items come from and what is left out, and what done means. Say there too which outcome fits a "no" and an item that cannot be judged ("a no: finish, no pass; cannot tell: fail retry=false, missing: …").

A Rule on `queues/<name>/` or `area queues` checks every item's title and payload when it is added or passed on. A pass the Rule refuses leaves the item unfinished; `declare=` breaks the Rule on purpose, saying why.

## How much a workspace can carry

Every write stores the whole workspace file, so take and finish several items per call rather than one: a take of five and one finish of five is two writes, not ten. Finished items are kept forever unless the workspace's `items_kept` setting says otherwise (`library op=workspace items_kept=30d`); stuck items are never pruned. `enter op=guide topic=limits` lists every queue limit.
