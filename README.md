# truyenc-crawler

Downloads every chapter of a [truyenc.net](https://truyenc.net) novel and exports it as a
single PDF sized for reading on a phone.

Built on [monkeyd-crawler](https://github.com/tiennm99/monkeyd-crawler), which does the same
job for a different site. The PDF layout and font handling are carried over unchanged; the
part that reads the site was rewritten, for the reason in the next section.

## Read this first: the site is behind a Cloudflare challenge

Every path on truyenc.net — the novel pages, `/robots.txt`, even `/favicon.ico` — answers
`403` with `cf-mitigated: challenge`. That is a Cloudflare *managed challenge*: the response
is a page of JavaScript that has to run and post back a token before any content is served.
No HTTP client can do that, and no amount of browser-shaped headers changes it. Reader and
extraction services do not get through either — Microlink refuses the URL as
`"uses antibot protection"`, and the Internet Archive has no snapshot of the site at all.

So the crawler needs a browser session to borrow. You solve the challenge once in your own
browser and hand over the cookie:

1. Open the novel page in your browser and let the check finish.
2. Copy the `cf_clearance` cookie (devtools → Application → Cookies) and your exact
   User-Agent (`navigator.userAgent` in the console).
3. Pass both:

```sh
./truyenc-crawler -url https://truyenc.net/truyen/su-huynh-ta-thuc-qua-on-trong \
  -cookie 'cf_clearance=<value>' \
  -user-agent '<the exact string from that browser>'
```

Both are required together. Cloudflare binds the cookie to the User-Agent that solved the
challenge *and* to your IP address, so a mismatched pair is refused as firmly as no cookie at
all. The cookie also expires; refresh it the same way when a crawl starts failing. A
`-cookie-file` accepts the same thing from disk, in either raw header form or the Netscape
`cookies.txt` that browser export extensions write.

When a run is blocked, it says so and stops rather than spending its retry budget on a
request that cannot start succeeding.

## Install

Requires Go 1.26+.

```sh
go build ./cmd/truyenc-crawler
```

## Usage

```sh
./truyenc-crawler -url https://truyenc.net/truyen/su-huynh-ta-thuc-qua-on-trong \
  -cookie 'cf_clearance=...' -user-agent '...'
```

The PDF is named after the novel unless you pass `-out`.

```sh
# Try the layout on 3 chapters before fetching the whole book
./truyenc-crawler -url <novel url> -cookie '...' -user-agent '...' -limit 3

# Bigger type, A5 page for a tablet
./truyenc-crawler -url <novel url> -cookie '...' -user-agent '...' \
  -page a5 -font-size 14 -out truyen.pdf
```

### Flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `-url` | *required* | Novel landing page URL |
| `-cookie` | none | Cookie header from a browser that has passed the challenge |
| `-cookie-file` | none | Read that cookie from a file (raw header or Netscape `cookies.txt`) |
| `-user-agent` | a Chrome string | Must match the browser the cookie came from |
| `-out` | novel title | Output PDF path |
| `-page` | `phone` | Page size: `phone`, `a5`, `a4` |
| `-font-size` | `10` | Body font size in points |
| `-line-spacing` | `1.55` | Line height as a multiple of font size |
| `-margin` | `6` | Page margin in mm |
| `-font` | auto | Path to a `.ttf`; defaults to a system font, else the bundled one |
| `-workers` | `4` | Concurrent chapter fetches |
| `-delay` | `400ms` | Minimum delay between requests |
| `-retries` | `3` | Retries per request |
| `-limit` | `0` | Fetch only the first N chapters (0 = all) |
| `-cache` | `.cache` | Cache directory for raw pages (empty to disable) |
| `-content-id` | none | id of the chapter body element, skipping content detection |
| `-content-class` | none | class of the chapter body element, used when `-content-id` is unset |
| `-dump` | none | Save every fetched page here, to inspect the site's markup |

## How it works

1. Fetch the novel page and collect its chapter links.
2. Follow the chapter list's pagination until no new pages turn up.
3. Put the list in reading order and fetch every chapter concurrently.
4. Render one PDF, each chapter starting on a new page.

### The extractor does not know this site's markup

Normally a crawler names the chapter body with a selector — `#chapter-content` or whatever the
site calls it. That could not be done here: the markup was never visible, for the reason
above, and a guessed class name is the worst kind of wrong, because it *fails silently* and
produces an empty chapter instead of an error.

So the chapter body is found by scoring the page, the same idea as
[Readability](https://github.com/mozilla/readability) and
[Defuddle](https://github.com/kepano/defuddle): the block holding the most prose and the
fewest links is the chapter. Text is claimed by the innermost block containing it, and
enclosing blocks inherit only half the score — otherwise every block's text would also count
for `<body>`, which then wins on any page carrying two runs of prose and drags the site's
navigation into the PDF.

This costs a little accuracy against a hand-written selector and buys not having to know the
markup at all, which also means a site redesign does not break the crawl. Once you have seen
the real HTML — `-dump` will save it — `-content-id` or `-content-class` names the body
directly and skips the scoring. An override that matches nothing is an error rather than a
silent fall back to scoring, so a typo cannot quietly export a different block.

The chapter list is found the same way: every same-host link that looks like a chapter is
grouped by its container, and only the richest container is kept. That is what separates the
real list from the "latest chapters" teaser and the breadcrumb, which link real chapters too
but live elsewhere and are far fewer. Collecting chapter links document-wide instead would mix
the teaser's newest-first entries into the list and reorder the book.

### Two site behaviours the extractor still handles

**Chapter text served through CSS.** The ancestor site puts part of every chapter in the
stylesheet rather than the markup — empty elements, with the words supplied by `:before`
rules:

```html
Buổi <span class="w-a1b2"></span> hôm ấy
```

```css
.w-a1b2:before { content: "sáng"; }
```

Reading DOM text alone drops those words with no visible error. The extractor parses the
rules and substitutes each word back, and the *scorer* counts them too — a body that is mostly
empty spans otherwise scores near zero and loses to the site's own menu.

**Chapter URLs cannot be generated.** Numbering has gaps and slugs are not uniform between
novels, so chapter links are always parsed from the page rather than built from a count.
Chapters are ordered by the number in their label when every chapter has one, which survives
both a newest-first list and list pages fetched out of order; otherwise the site's own order
is kept, reversed when it runs newest-first.

## Politeness and caching

Requests are spaced by `-delay` globally, so raising `-workers` does not raise the request
rate. Raw pages are cached under `.cache/`, so re-exporting with different font or page
settings costs no requests. Delete the directory to refetch.

## Tests

```sh
go test ./...
```

Tests run against synthetic fixtures — no network access, and nothing from the real site.
They cover the CSS-injected words, the newest-first ordering, paginated chapter lists,
numbering gaps, challenge detection, and a full URL-to-PDF run against a local fixture site.

Since the real site could not be reached while writing this, those fixtures encode what these
sites have in common rather than what truyenc.net specifically does. Treat the first real run
as the actual test: use `-limit 3` and read the PDF before fetching a whole book.

## Layout

```
cmd/truyenc-crawler/    CLI
export/                 URL -> PDF in one call; shared by the CLI and importers
truyenc/                fetching, content detection, HTML/CSS parsing, crawl orchestration
pdfout/                 PDF rendering, font resolution, bundled fallback font
```

## Use as a library

`export.Export` is the whole pipeline. Only `NovelURL` is required; each zero-valued field
falls back to the same default as the matching CLI flag. Because zero means "unset", ask for
*no* cache or *no* request delay with the `NoCache` and `NoDelay` fields rather than by
zeroing `CacheDir` or `Delay`.

```go
result, err := export.Export(ctx, export.Request{
	NovelURL:  "https://truyenc.net/truyen/su-huynh-ta-thuc-qua-on-trong",
	OutDir:    tmpDir,
	Cookie:    "cf_clearance=...",
	UserAgent: "...",
})
```

## Why the default page is 90×160 mm

Phone readability is governed by page *shape* more than by font size. A PDF viewer scales a
whole page to fit the screen, so a large font on an A4 page still ends up small: the page is
about three times wider than a phone screen and gets shrunk to match. The default page is cut
to a 9:16 ratio so it fills the screen at 100% zoom, where the default 10 pt renders at a
comfortable size with roughly 43 characters per line and 26 lines per page.

Use `-page a5` or `-page a4` for a tablet or for printing.

## Fonts

The PDF embeds a TrueType font, and Vietnamese needs one covering the Latin Extended
Additional block — a basic-Latin font silently drops the diacritics. The font is resolved in
this order:

1. the path given to `-font` / `Request.FontFile`, which is an error if it cannot be read — a
   named font is not silently substituted;
2. a system font known to cover Vietnamese (see `pdfout.FindFont`);
3. the bundled DejaVu Sans, compiled into the binary.

Step 3 means rendering never depends on the host having fonts installed. See
[`pdfout/fonts/NOTICE.md`](pdfout/fonts/NOTICE.md) for the bundled font's provenance and
licensing.

## Scope

Downloaded text stays on your machine. Only fetch content you are allowed to read offline, and
respect the site's terms. The cookie you pass is a credential for your own browser session —
do not commit it; `.gitignore` already covers `cookies.txt`.
