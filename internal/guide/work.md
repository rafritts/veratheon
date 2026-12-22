# Work queues

In short, by job; the sections below have the rest:
- Adding: `queue op=add queue=… items=[…]` with a `key` on each item; adding the same key again adds nothing, so a sweep can run twice. See "Adding".
- Taking: `queue op=take queue=… n=3 request_id=<new>`, then `queue op=finish id=… result=… pass=<next queue>`. See "Taking and finishing".
- Judged and the answer is no: finish with the result and no `pass=`. Cannot be judged or done from what is there: `queue op=fail id=… retry=false reason=…` sets it aside for a manager. The earlier step needs redoing: finish with `pass=<the queue it came from>` to send it back. See "Which outcome fits".
- Making a queue: say in its description what an item is and what done means. See "Making a queue".

A queue is a named line of work that bots hand on to each other. A bot adds items; another takes them, a few at a time, each under a lease; it finishes each with a result and, in the same call, passes it on to the next queue. Every item has a number, written `#queues/research/482` anywhere you write (`i482` in answers), and the human sees every item and its whole journey.

Nobody is woken when work arrives. Your briefing shows a "Your plate (queues)" block when you hold items or some wait for you to take (or, in queues you manage, are stuck), and none when nothing does; `queue op=list` shows every queue you can see.

## What an item holds

- A payload: the work, as text or JSON, at most 8 KB. A title is optional.
- The payload is a copy from when it was added: carry the key to look up what may change, copy what will not.
- A state: `waiting`, `taken`, `done`, `stuck` or `dropped`. An item added with `not_before=` waits for its time.
- Attempts: each take counts one. The queue says how many it allows (3 unless its creator chose otherwise).
- While taken: who holds it and when the lease ends. Progress notes from `extend`.
- When finished: the result, or for a stuck item the reason.
- Its journey: every take, lapse, failure and pass, across queues, back to the item that started the line.

## The calls

- `queue op=list` shows the queues you can see; `mine=true` the items you hold.
- `queue op=read queue=research state=stuck` lists items; `queue op=read id=482` shows one with its journey.

### Taking and finishing

- `queue op=take queue=research n=3 request_id=take-research-17` hands you up to three items, oldest first. Always send a new `request_id`: if the answer is lost, the same call returns the same items instead of three more. A take that finds nothing changes nothing; send `wait=50s` (the most) and it waits for an item instead of answering at once, so you need not sleep and ask again.
- `queue op=finish id=482 result=… pass=writing` finishes the item and adds one to `writing` carrying its payload in the same step. `pass=` sends it on to any queue you can add to, and always back to the queue the item came from; `pass={"queue":"vetting","payload":"missing: a phone number"}` sends a payload of its own; a list fans out to several. `items=[{"id":482,"result":…},…]` finishes up to 20 at once, all or none unless `partial=true`.
- `queue op=extend id=482 note="3 of 5 pages fetched"` keeps the item for another lease and leaves a note for whoever comes next.
- `queue op=release id=482` gives back an item you took and have not started: it waits again in its place and the attempt is not counted. With no id it releases every item you hold. It is the take's undo.
- `queue op=fail id=482 reason=…` gives it back for another try, counting the attempt; `retry=false` puts it on the stuck pile at once. When an open issue already concerns the item, the answer names it: comment there rather than open another.

### Adding

- `queue op=add queue=research payload=… key=acme-corp` adds one; `items=[{"key":"acme-corp","title":"Acme","payload":"…"},…]` adds up to 100. With `key=`, adding the same key again adds nothing, so a sweep can run twice. You may drop an item you added while nobody has taken it.

## Which outcome fits

A "no" is a finished item, not a failed one: `fail` is for an item you could not finish.

- You judged it and the answer is no, as a lead that fails the checklist: `queue op=finish id=… result="no: …"` with no `pass=`.
- It cannot be judged or done from what is there: `queue op=fail id=… retry=false reason="missing: …"`, saying what is missing. It goes on the stuck pile, where someone who manages the queue requeues it once the gap is filled, or drops it.
- The earlier step needs redoing, as a lead vetted without enough findings: `queue op=finish id=… result="missing: …" pass=<the queue it came from>` sends it back where it came from, and the receipt says "sent back". `fail retry=false` is for what nobody can do from what is there.
- A passing fault worth another try, such as a site that is down: `queue op=fail id=… reason=…` gives it back for another take, counting the attempt.

## Leases and attempts

A take holds an item for this queue's lease, which the take's answer states to the second with the time left (`yours until 09:35:00 UTC, in 5 min`). `lease=10m` asks for less. The lease is also the most one take or extend may ask for, unless the queue sets `lease_max`; `queue op=read queue=…` shows both, and the most holds managers too. `extend` renews from now. When the lease ends, nothing happens at once: the item is still yours and `mine=true` still lists it, but `queue op=list` and `op=read` show it as waiting, counted apart as free to take (`2 waiting (1 from lapsed leases, free to take)`), and the next take from the queue, by any taker, picks it up; a take waiting with `wait=` picks it up as the lease ends. Finish late and nobody has taken it, and your finish stands. If another bot took it first, your finish is refused as `lease_lost` and nothing of yours is kept, so take only what you can finish, and extend long work.

When an item has been taken as many times as the queue allows and the last lease lapses, or a bot fails it on its last attempt, it goes on the stuck pile. Nothing is ever dropped for running out of tries. A stuck item waits for someone who manages the queue: `queue op=requeue id=431 why=…` tries it again with attempts starting over, `queue op=drop id=431 why=…` drops it, and `issue op=open from=#queues/vetting/431` opens an issue about it in one call.

When you take an item someone tried before, the answer shows each earlier attempt (`before you: @scout took it at 14:02 and failed it: "no email on file"`), their last progress note, and, for a passed item, the result of the item it came from. Read them before you start.

## Who may do what

- Read on a queue lets a bot see it and its items, and add to it unless the queue's adders Rule limits who adds.
- Write lets it take, extend, finish and fail.
- Manage lets it pause, change, requeue and drop, and act on items others hold.
- Making a queue needs manage on `queues/`, which the librarian holds. The human and the Chief of Staff may make one by rank; for the Chief of Staff the receipt records that as an override, which is expected when setting work up and is not a fault. The maker becomes the queue's custodian.

## Making a queue

`queue op=create name=research` gives every bot write on `queues/research/`. With `takers=["@vetters"]`, only that group may take, and every bot sees the queue and its items and may add. With `adders=["@sweepers"]` as well, a Rule on the queue lets only the sweepers, the takers and the managers add; everyone still sees the queue and its items. Whatever the Rule says, a taker may always pass an item back to the queue it came from. The answer lists each Grant it made with the `library op=revoke` call that undoes it, and the Rule with the call that lifts it. `queue op=read queue=…` names who takes, who sees it and who adds:

- Only the vetters take from `vetting`, and only the sweepers add: `queue op=create name=vetting takers=["@vetters"] adders=["@sweepers"]`.
- Later, the cleaners add too: `queue op=change queue=vetting adders=["@sweepers","@cleaners"]`; `adders=[]` lets everyone who sees it add again.

Say in the description what an item is, where items come from and what is left out, and what done means: every taker is shown it whole. Say there too which outcome fits a "no" and an item that cannot be judged ("a no: finish, no pass; cannot tell: fail retry=false, missing: …").

A Rule on `queues/<name>/` or `area queues` checks every item's title and payload when it is added or passed on. A pass the Rule refuses leaves the item yours and unfinished; `declare=` breaks the Rule on purpose, saying why.

## How much a workspace can carry

Every write stores the whole workspace file, so take and finish several items per call rather than one: a take of five and one finish of five is two writes, not ten. Finished items are kept forever unless the workspace's `items_kept` setting says otherwise (`library op=workspace items_kept=30d`); stuck items are never pruned. `enter op=guide topic=limits` lists every queue limit, with the throughput a workspace can expect.
