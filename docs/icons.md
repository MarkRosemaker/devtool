# App icons

The owner's web apps share one icon style, so that they sit together in a dock
or on a home screen. Read this before you draw the icon of a new app, or before
you redraw one. Read it too before you design a new set of icons that must go
together. [new-webapp.md](new-webapp.md) says where the icon fits in building
an app.

## The family

| App | Mark | Ground | Source |
|---|---|---|---|
| Estate | the front of a house, its flag flying | deep green `#16271e` | [`icons/icon.svg`](https://github.com/MarkRosemaker/estate/blob/main/icons/icon.svg) |
| Atelier | an easel holding a painting | deep brown `#241a13` | none yet: [the rendered icon](https://github.com/MarkRosemaker/atelier/blob/main/frontend/android-chrome-512x512.png) |
| Playhouse | a stage's arch with its curtain | deep maroon `#2a1418` | [`icons/icon.svg`](https://github.com/MarkRosemaker/playhouse/blob/main/icons/icon.svg) |
| Scriptorium | a page with a red initial | deep navy `#171c26` | [`icons/icon.svg`](https://github.com/MarkRosemaker/scriptorium/blob/main/icons/icon.svg) |
| lso | a money tree in a pot: income growing slowly, the Low Stress Options way | deep green `#1f3326` | [`icons/icon.svg`](https://github.com/MarkRosemaker/lso/blob/main/icons/icon.svg) |
| LifeFlow | a sailboat under a small sun, its green pennant flying: life flowing along, nudged the good way | day sky `#8FA8CC` | [`icons/icon.svg`](https://github.com/MarkRosemaker/lifeflow/blob/main/icons/icon.svg) |
| Private File Vault | a gold folder holding a green gem: files kept as precious and as hard to lose | deep navy `#1c2a44` | [`icons/icon.svg`](https://github.com/MarkRosemaker/private-file-vault/blob/main/icons/icon.svg) |

To compare a new mark with the others, render them side by side on one sheet,
as [Finding the mark with the owner](#finding-the-mark-with-the-owner) says.

## The style

- **One object,** recognisable as one thing: a house, an easel, a tree. Not a
  scene, and not two objects together. A detail is welcome where it carries
  the meaning, such as the pennant on the boat or the coins on the tree.
  Clutter is not: sparkles and floating extras made every draft busier.
- **A 16-unit grid** (`viewBox="0 0 16 16"`), in flat shapes. There are no
  gradients, no outlines except a coin's rim, and no text. The object fills
  the square, with about a unit of margin.
- **The ground is a colour,** never black or near-black. Most grounds are dark
  and saturated (green, maroon, navy, brown), which lets the object's light
  colours stand out. A light ground works where the app's mood is bright, as
  LifeFlow's day sky. A ground as pale as the dock's (cream, mint) lets the
  icon vanish. The object uses no black either: dark details are the ground's
  colour or a deep brown.
- **Colours come from the app's palette:** cream, gold or amber, and one
  accent. Green means growth and good things to the owner, and is welcome as a
  small touch.
- **Everything is attached.** A leaf grows from a branch, a boat sits in the
  water with no gap above it, and a coin hangs from the tree. Parts that float
  free read as mistakes.
- **It reads at 16 px,** the size of a browser tab. Check every draft at 512,
  32 and 16 px. Detail that blurs into noise at 16 px goes.
- **It says what the app is for, and how using it feels.** The owner turned
  down marks that looked like work or pressure, such as a stopwatch or a
  planner, for a calm money app and a life app. A mark that names the app too
  literally can also be dull: a file cabinet for a file vault.

## The files

An app holds one file of its own, **`icons/icon.svg`**. It opens with a comment
saying what the mark is, and holds a `<rect id="ground">` and a `<g id="mark">`.
devtool does the rest wherever that file exists:

- **`smoke/icons.cjs`** is the renderer, which devtool rewrites every run. It
  uses the smoke test's Playwright, which `make tools` installs, and writes into
  `frontend/`:
  - `android-chrome-192x192.png`;
  - `android-chrome-512x512.png`;
  - `android-chrome-maskable-512x512.png`, with the mark shrunk to 0.7 so it
    stays inside the circle a launcher keeps;
  - `apple-touch-icon.png`;
  - `favicon.ico`, at 16, 32 and 48 px, with the ground's corners rounded for
    the tab;
  - `favicon-16x16.png` and `favicon-32x32.png`, where the frontend has them.
- **`make icons`** in the generated Makefile runs it. Edit the mark, run
  `make icons`, and commit what it draws.

Where the mark meets the edge, as LifeFlow's sea does, shrinking it about the
centre would leave that part floating. Name the point to shrink it about
instead, as `<g id="mark" data-maskable-origin="8 13.4">` (LifeFlow's
waterline). Draw the part that meets the edge wide enough that it still
reaches the edges once shrunk.

The browser installs the app only once those icons and `devtool.json`'s
`themeColor` and `backgroundColor` are all there; devtool then sets `"pwa":
true`. The two colours are the page's own background, not the icon's ground:
they colour the installed window and the splash screen. Remove any credit for a
former emoji icon from `README/`.

## Finding the mark with the owner

The owner decides; it took four to six rounds for each app. What worked:

1. **Read what the app is for,** in its `README/`, and what it should feel
   like. Start from the feeling as well as the function: lso's money tree came
   from the low stress in "Low Stress Options", LifeFlow's boat from its flow.
2. **Draw four to six candidates** as SVGs on the grid. Render them on one
   sheet, each at 512, 32 and 16 px, with the family above them. Send the sheet
   with a line on each: what it means, and how it reads small.
3. **Take the owner's words literally.** "Not black" also means the ground.
   "Dark colours are fine" means dark grounds, as the family has. "Combine 1b
   and 1c" means exactly those two. Don't add touches nobody asked for.
4. **Narrow down in variations of the favourite,** each changing one thing, such
   as the palette, a detail or the order of the layers. Don't mix new ideas in.
5. **Build only the chosen one.** Render it, look at every output file,
   maskable included, then open the pull request.

## A new set

For a new suite of icons that must go together, settle the rules before any
mark: the grid, how the grounds are chosen, what the colours are for, and the
level of detail. Then draw every mark onto one sheet and judge them together.
A mark that is right alone can still be the odd one out among the rest.
