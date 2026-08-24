# truyenc-crawler

Downloads every chapter of a [truyenc.net](https://truyenc.net) novel and exports it as a
single PDF sized for reading on a phone.

Built on [monkeyd-crawler](https://github.com/tiennm99/monkeyd-crawler), which does the same
job for a different site. The PDF layout and font handling are carried over unchanged; the
part that reads the site is specific to truyenc.net.

## Install

Requires Go 1.26+.

```sh
go build ./cmd/truyenc-crawler
```

## Usage

```sh
./truyenc-crawler -url https://truyenc.net/truyen/su-huynh-ta-thuc-qua-on-trong
```

The PDF is named after the novel unless you pass `-out`.

```sh
# Try the layout on 3 chapters before fetching the whole book
./truyenc-crawler -url <novel url> -limit 3

# Bigger type, A5 page for a tablet
./truyenc-crawler -url <novel url> -page a5 -font-size 14 -out truyen.pdf
```

### Flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `-url` | *required* | Novel landing page URL |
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
| `-content-id` | none | id of the chapter body element, overriding the site's class |
| `-content-class` | none | class of the chapter body element, used when `-content-id` is unset |
| `-dump` | none | Save every fetched page here, to inspect the site's markup |

## How it works

1. Fetch the novel page and read its title and highest chapter number from the page's JSON-LD.
2. Build every chapter URL up to that number.
3. Fetch the chapters concurrently, taking each one's title and body from its own page.
4. Render one PDF, each chapter starting on a new page.

### Why the chapter list is counted rather than scraped

truyenc.net is a Next.js application, and its chapter list is fetched by the browser after
the page loads. The served HTML links only the first chapter and the few newest ones — five
anchors for a two-thousand-chapter book — so collecting links yields almost nothing.

What the HTML does carry is schema.org JSON-LD, and that is where the useful facts are: a
`book-jsonld` block naming the novel and reporting `numberOfPages`.

Chapter URLs are `/truyen/<slug>/chuong-<n>` for every `n` from 1 to `numberOfPages`, which is
the highest chapter number. So the whole book is addressable from one request. Past the end
the URLs stop resolving: `chuong-2097` answers, `chuong-2098` does not.

### A 404 does not mean the chapter is gone

Pages are rendered on demand. A chapter that has never been rendered can fail to render under
a crawl's request rate, and that failure comes back as a `404` which is then served from cache
for a while — long enough to look permanent. `chuong-1608` of the novel above did exactly
that: `404` across more than twenty minutes of probing, then a normal page, carrying a
`last-modified` timestamp seconds old.

So a `404` is not trusted. It is retried once the rest of the book is done, by which point
minutes have passed and the page normally renders. Anything still answering `404` after that
fails the run and is named in the error: a chapter genuinely absent and a chapter the site
merely refused to render are indistinguishable from here, so the crawler does not get to
decide a book is complete without it. Re-running picks them up, and chapters already cached
cost no requests.

Every other failure fails the run immediately.

Because these 404s are provoked by request rate, a run that trips them repeatedly will trip
them less with a lower `-workers` or a longer `-delay`.

If the JSON-LD block is ever missing, the crawler falls back to the chapter links the page
does carry, which yields a short book rather than no book.

### The chapter body and title

The body is the `.reader-content` element. Its other classes are Tailwind utilities that a
rebuild can change freely; this one names the block. Inside it, links, buttons, scripts and
Next.js streaming `<template>` placeholders are dropped as site chrome, while inline emphasis
is kept so italics in the prose survive.

The title comes from each chapter page's own `chapter-jsonld` block, whose `headline` field
holds it. That is deliberate rather than incidental: the chapter heading rendered in the
markup has the publish date run into it, so reading the DOM produces headings with the date
wedged in the middle of the chapter name. The JSON-LD headline is clean.

`-dump` saves the fetched HTML if you want to look. `-content-id` or `-content-class`
overrides the body selector should the site rename it; an override that matches nothing is an
error rather than a silent fall back, so a typo cannot quietly export a different block.

## If the site starts refusing you

Cloudflare fronts truyenc.net and judges the requesting address. From an ordinary home
connection it serves normally. From a datacenter or VPS address it may answer every path —
including `/robots.txt` and `/favicon.ico` — with `403` and `cf-mitigated: challenge`, which
is a JavaScript challenge no HTTP client can solve.

A `403` is treated as final rather than retried, so a blocked run fails fast instead of
spending its retry budget. There is no way around it in-process: run the crawl from an
address with better standing.

## Politeness and caching

Requests are spaced by `-delay` globally, so raising `-workers` does not raise the request
rate. Raw pages are cached under `.cache/`, so re-exporting with different font or page
settings costs no requests. Delete the directory to refetch.

## Tests

```sh
go test ./...
```

Tests run against synthetic fixtures — no network access, and nothing from the real site. The
fixture site is shaped like truyenc.net: a landing page that states its highest chapter number
while linking only two chapters, and chapter pages with a `.reader-content` body, a JSON-LD
title that the body then repeats, and chrome that must not reach the PDF. Chapter numbers can
also be made to answer 404 once, or always, to cover both halves of the retry behaviour.

The fixtures encode the site's shape as observed, so treat the first real run as the actual
test: use `-limit 3` and read the PDF before fetching a whole book.

## Layout

```
cmd/truyenc-crawler/    CLI
export/                 URL -> PDF in one call; shared by the CLI and importers
truyenc/                fetching, JSON-LD and HTML parsing, crawl orchestration
pdfout/                 PDF rendering, font resolution, bundled fallback font
```

## Use as a library

`export.Export` is the whole pipeline. Only `NovelURL` is required; each zero-valued field
falls back to the same default as the matching CLI flag. Because zero means "unset", ask for
*no* cache or *no* request delay with the `NoCache` and `NoDelay` fields rather than by
zeroing `CacheDir` or `Delay`.

```go
result, err := export.Export(ctx, export.Request{
	NovelURL: "https://truyenc.net/truyen/su-huynh-ta-thuc-qua-on-trong",
	OutDir:   tmpDir,
	Limit:    3,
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
respect the site's terms.
