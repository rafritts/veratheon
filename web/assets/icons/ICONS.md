# Icons

Every icon Tyrant uses, by what it means (SPEC-0014). `icons.json` beside this file is the
machine-readable copy; `test/icons.test.mjs` keeps the two in agreement with each other, with
the files in this directory, and with the web client's code.

## Rules

- Code names an icon by its meaning (`settings`, `files`, `new-session`), never by a drawing
  or a platform's symbol name. On the web that is `icon('settings')` (public/icon.js) or
  `<use href="#i-settings"/>` in markup; the server puts every icon into the page (icons.js).
- Two meanings never share a symbol on the same platform.
- A new icon is a new row here (and in `icons.json`) first. Where a platform has no fitting
  symbol, the row names a custom glyph from `custom/`, drawn on the web set's grid and stroke.
- Interface icons take the colour of the text around them. Only agent marks and the app icon
  have colours of their own.
- An icon-only control has an accessible name, and a tooltip where the platform shows them.
  Its target is at least 44 pt on iOS, 48 dp on Android and 40 px on desktop (on the web: 40
  px with a mouse, 44 px on touch screens), whatever the glyph's size.

## Interface icons

Web: [Lucide](https://lucide.dev) 1.93.0, the files copied unmodified from the
`lucide-static` package into `web/lucide/`, with its licence (`web/lucide/LICENSE`). Fluent
names are Segoe Fluent Icons glyph names with their code points.

| Meaning | Means | Web (Lucide) | SF Symbols | Material Symbols | Segoe Fluent Icons | Adwaita |
|---|---|---|---|---|---|---|
| `settings` | Open the app's settings | `settings` | `gearshape` | `settings` | `Setting (E713)` | `emblem-system-symbolic` |
| `session-actions` | Open one session's menu of actions | `ellipsis` | `ellipsis.circle` | `more_vert` | `More (E712)` | `view-more-symbolic` |
| `new-session` | Start a new session | `plus` | `plus` | `add` | `Add (E710)` | `list-add-symbolic` |
| `more-options` | The same action, with options first | `chevron-down` | `chevron.down` | `arrow_drop_down` | `ChevronDown (E70D)` | `pan-down-symbolic` |
| `sessions` | Show the list of sessions (narrow screens) | `menu` | `list.bullet` | `menu` | `GlobalNavButton (E700)` | `open-menu-symbolic` |
| `sidebar` | Hide or show the sessions sidebar (wide screens) | `panel-left` | `sidebar.left` | `side_navigation` | `DockLeft (E90C)` | `sidebar-show-symbolic` |
| `draft` | Write a message before sending it | `pencil` | `square.and.pencil` | `edit` | `Edit (E70F)` | `document-edit-symbolic` |
| `files` | Open the session's files | `folder-open` | `folder` | `folder_open` | `OpenFolderHorizontal (ED25)` | `folder-open-symbolic` |
| `folder` | A folder, in a list of files | `folder` | `folder.fill` | `folder` | `Folder (E8B7)` | `folder-symbolic` |
| `file` | A file, in a list of files | `file` | `doc` | `draft` | `Page (E7C3)` | `text-x-generic-symbolic` |
| `folder-up` | Go up one folder | `arrow-up` | `arrow.up` | `arrow_upward` | `Up (E74A)` | `go-up-symbolic` |
| `session-folder` | Go back to the session's own folder | `house` | `house` | `home` | `Home (E80F)` | `go-home-symbolic` |
| `refresh` | Look again | `rotate-cw` | `arrow.clockwise` | `refresh` | `Refresh (E72C)` | `view-refresh-symbolic` |
| `disclosure` | There is more inside; open it | `chevron-right` | `chevron.right` | `chevron_right` | `ChevronRight (E76C)` | `pan-end-symbolic` |
| `back` | Back to the previous view | `chevron-left` | `chevron.left` | `arrow_back` | `Back (E72B)` | `go-previous-symbolic` |
| `close` | Close or cancel | `x` | `xmark` | `close` | `Cancel (E711)` | `window-close-symbolic` |
| `saved` | Done; it was saved | `check` | `checkmark` | `check` | `CheckMark (E73E)` | `object-select-symbolic` |
| `attach-image` | Attach an image | `image` | `photo` | `image` | `Photo (E91B)` | `image-x-generic-symbolic` |
| `jump-latest` | Jump to the newest output | `arrow-down` | `arrow.down` | `arrow_downward` | `Down (E74B)` | `go-bottom-symbolic` |
| `shell` | A session running a shell, not an agent | `square-terminal` | `apple.terminal` | `terminal` | `CommandPrompt (E756)` | `utilities-terminal-symbolic` |
| `theme-light` | Light theme | `sun` | `sun.max` | `light_mode` | `Brightness (E706)` | `weather-clear-symbolic` |
| `theme-dark` | Dark theme | `moon` | `moon` | `dark_mode` | `QuietHours (E708)` | `weather-clear-night-symbolic` |
| `server` | Open a host's server page: its sessions, devices, Tailscale and log | `server` | `server.rack` | `dns` | `Server (E968)` | `network-server-symbolic` |

`theme-light` and `theme-dark` are the theme switch's (SPEC-0012): it shows the theme a press
will switch to.

## Custom glyphs

None yet. Every icon above has a symbol in each set. Concepts that may need one when an app
shows them as icons (the web shows them as text today): the autocorrect switch, "use this
screen" and the line-break key. The keys bar's captions (Esc, ⇧Tab, ←, ⏎ and so on) are text,
not icons.

## Agent marks

`agents/` is the one source for every app. Each mark is the vendor's own file, as published:
never redrawn, recoloured or restyled. When a file is missing the app shows the agent's
initial on a neutral tile. A mark that would vanish on the light theme has the vendor's own
version for light backgrounds beside it. A mark whose file leaves room around it is drawn
larger (its Scale) and clipped to its box, so every mark reads at about the same size; the
file itself is not changed. Adding an agent is one line in `agents.js` (its `icon` names the
file here), the file, and a row here and in `icons.json`.

| Agent | File | Light theme | Scale | Kind | Source |
|---|---|---|---|---|---|
| `claude` | `claude.svg` | (same) | 1 | vector | Anthropic press kit (anthropic.com/press-kit, media resources zip): Claude logos/4 Claude icon/SVG/ClaudeIcon-Square.svg. The Claude app icon; no separate Claude Code tile is published. |
| `codex` | `codex.svg` | `codex-on-light.svg` | 1.8 | vector | OpenAI brand page (openai.com/brand), OpenAI-logos.zip: SVGs/OAI_OpenAI-Blossom_White.svg, and SVGs/OAI_OpenAI-Blossom_Black.svg for the light theme. The bare blossom, white on the dark theme and black on the light one. No Codex app icon is published. Use is under OpenAI's trademark guidelines. |
| `gemini` | `gemini.png` | (same) | 1 | raster 1645 px | geminicli.com/icon.png (the official site named by the google-gemini/gemini-cli repository; byte-identical to the repository's packages/vscode-ide-companion/assets/icon.png). No vector is published. |
| `antigravity` | `antigravity.svg` | (same) | 1.15 | vector | antigravity.google/press, press assets: antigravity.google/assets/image/brand/antigravity-icon__full-color.svg. |
| `opencode` | `opencode.png` | (same) | 1 | raster 1024 px | opencode.ai/brand: opencode.ai/brand/files/opencode-avatar-dark-1024.png. The vector logo there has no tile and comes in light and dark versions; the avatar is the tile the app showed before and reads on any background. |
| `cursor` | `cursor.png` | (same) | 1 | raster 1024 px | cursor.com/brand, brand assets zip: APP_ICON_25D_DARK.png. The vector there (CUBE_25D.svg) is the cube without its tile. |
| `amp` | `amp.svg` | (same) | 1 | vector | ampcode.com/favicon.svg, the site's icon; the same mark as the App Icon on ampcode.com/press-kit, with rounded corners. |
| `aider` | `aider.png` | (same) | 1 | raster 384 px | aider.chat/assets/icons/android-chrome-384x384.png (from the Aider-AI/aider repository, aider/website/assets/icons/). No full-colour vector is published; the site's safari-pinned-tab.svg is a one-colour mask. |
| `pi` | `pi.svg` | (same) | 1.35 | vector | pi.dev/logo-auto.svg (the site of the badlogic/pi-mono repository). The three-colour logo, which reads on any background. The site's favicon.svg switches between near-black and near-white by the system's colour scheme, not the page's, so in some browsers it vanishes on Tyrant's dark page. |
| `grok` | `grok.png` | (same) | 1.35 | raster 512 px | grok.com/images/android-chrome-512x512.png (grok.com's web app manifest). The site's favicon.svg holds a <foreignObject>, so the PNG is used. |

## App icon

`app/tyrant.svg` is the drawing (TASTE-0017). `npm run app-icons` (scripts/app-icons.mjs)
makes the formats in use from it, without redrawing it:

| Use | Files |
|---|---|
| Web | `public/favicon.svg`, `favicon.ico`, `favicon-32.png`, `apple-touch-icon.png`, `icon-192.png`, `icon-512.png`, `icon-maskable-512.png` |
| Tray helper | `tray/icons/` (below) |

There are no native apps yet, so no icon files are made for them; when one is built, its
formats are made here from the same drawing.

## Tray icon

The tray helper's icon (`tray/`, docs/menu-bar.md, TASTE-0278), made by `npm run
app-icons` from the same drawing through `scripts/tray-icons.mjs`, in two styles: `mono-*.png`,
the crowned face alone in black on transparent, which macOS draws as a template image in the
menu bar's own colour (32 px, shown at 16 pt); and `color-*`, the gold tile as it is, for Linux
(`.png`, 32 px). Its looks are told apart by shape, so they
read without colour, at 16 px, on light and dark bars:

| Look | Means | Mark |
|---|---|---|
| `running` | Tyrant answers, other devices can reach the host, nothing waits | the face as it is |
| `waiting` | A session is waiting for you (macOS: the number waiting beside it) | a solid dot at the top right, cut out of the face (red on the tile) |
| `unreachable` | Other devices cannot reach this host | a slash from top left to bottom right, cut out of the face |
| `unreachable-waiting` | Both | the slash and the dot |
| `stopped` | Tyrant is not answering | the face in outline, faint (on the tile: the tile grey) |
