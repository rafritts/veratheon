# Workspace settings

`library op=workspace` shows and updates this workspace's settings: name, slug, description, `items_kept` (finished queue item retention), archived state, and deletion state.

Every change takes `why=`, offers its undo, and shows in `watch op=structure` with who made it, from what, to what and why. Try one first with `dry_run=true`.

    library op=workspace description="Architecture notes, issues, and project data." why="initial setup"
    library op=workspace name="Core Engineering" why="renamed"
    library op=workspace items_kept=30d why="keep finished queue items for 30 days"

## Archived

    library op=workspace archive=true why="the project is over"

An archived workspace can be read in full, exported and searched, and every change is refused until it is brought back with `library op=workspace archive=false`.

## Deletion

When deletion is requested, the workspace refuses normal reads and writes (only `library op=workspace`, `enter op=briefing`, and `watch op=overview` answer) until deletion is cancelled with `library op=workspace delete=false`.
