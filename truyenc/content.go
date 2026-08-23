package truyenc

import (
	"strings"

	"golang.org/x/net/html"
)

// The chapter body is located by scoring the document rather than by a CSS
// selector for this particular site.
//
// A selector is the obvious approach and the one this crawler's ancestor used,
// but it could not be written here: the site sits behind a Cloudflare JavaScript
// challenge, so its markup could not be inspected while writing this, and a
// guessed class name fails silently — producing an empty chapter rather than an
// error. Scoring is the same idea as Readability and Defuddle: the element
// holding the most prose and the fewest links is the article. It costs a little
// accuracy against a hand-written selector and buys not having to know the
// markup at all, which also means a site redesign does not break the crawl.
//
// Pass -content-id or -content-class once the real container is known; the
// override skips scoring entirely.

// contentTags are the elements that can hold a chapter body. Scoring every
// element would let an inline <span> win on a short chapter.
var contentTags = map[string]bool{
	"div": true, "article": true, "section": true, "main": true, "td": true, "body": true,
}

// minContentScore is the lowest score a candidate may have and still be taken
// for a chapter body. Well under a real chapter, well over a navigation blurb.
const minContentScore = 200

// linkTextPenalty weights link text against prose. Squaring the non-link share
// pushes navigation blocks and chapter indexes — which are almost all links —
// below any real prose, without excluding prose that carries a stray footnote
// link.
const linkTextPenalty = 2

// ancestorShare is the fraction of a block's score its enclosing blocks
// inherit, as a reciprocal: 2 means half.
//
// Some share has to pass upward, because sites split a chapter body across
// sibling blocks and only their common wrapper holds all of it. Passing all of
// it upward is what breaks: every block's text would count for <body> too,
// which then wins on any page carrying two separate runs of prose, and the
// crawler exports the site's furniture along with the chapter. Half is enough
// for a wrapper to beat several children between them, and little enough that
// it loses to a single child holding everything.
const ancestorShare = 2

// contentStats is a run of text, split by whether it sits inside a link.
type contentStats struct {
	text     int
	linkText int
}

// subtree is what one node reports to its parent.
type subtree struct {
	// own is the text not already claimed by a nested candidate block, so a
	// paragraph counts for the innermost block containing it rather than for
	// every one of its ancestors as well.
	own contentStats

	// childScore is the discounted score of the candidate blocks inside.
	childScore int
}

// FindContent returns the element most likely to hold the chapter body.
//
// It returns nil when nothing in the document carries enough text, which the
// caller reports as an error: a chapter page that yields no candidate is a
// fetch that went wrong — a challenge page, an error page, a login wall — not a
// chapter that happens to be short.
func FindContent(doc *html.Node, words map[string]string) *html.Node {
	var best *html.Node
	var bestScore int

	// walk visits the subtree once, scoring every candidate on the way back up.
	var walk func(n *html.Node, inLink bool) subtree
	walk = func(n *html.Node, inLink bool) subtree {
		var acc subtree

		switch n.Type {
		case html.TextNode:
			// Runs of whitespace carry no information; counting them would let
			// a heavily indented wrapper outscore its own text.
			acc.own.text = len(collapseSpaces(n.Data))
			if inLink {
				acc.own.linkText = acc.own.text
			}
			return acc

		case html.ElementNode:
			// Checked before skipTags, which drops anchors: extraction wants
			// link text gone, but scoring has to measure it. Letting skipTags
			// drop anchors here would report every block as link-free and
			// leave a chapter index scoring like prose.
			if n.Data == "a" {
				inLink = true
			}
			if skipTags[n.Data] || hasJunkClass(n) {
				return acc
			}
			// An element whose text comes from a CSS rule is empty in the
			// markup. Counting only DOM text would understate a chapter body
			// by however much of it the site serves through CSS.
			if word, ok := injectedWord(n, words); ok {
				acc.own.text = len(word)
				if inLink {
					acc.own.linkText = acc.own.text
				}
				return acc
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			child := walk(c, inLink)
			acc.own.text += child.own.text
			acc.own.linkText += child.own.linkText
			acc.childScore += child.childScore
		}

		if n.Type != html.ElementNode || !contentTags[n.Data] {
			return acc
		}

		score := contentScore(acc.own) + acc.childScore
		// Ties go to the outer block, which is reached later because scoring
		// happens on the way back up. That is what keeps a chapter split
		// across sibling blocks whole, the wrapper being the only node holding
		// all of it. A wrapper around a single block scores strictly lower than
		// that block, so the tighter fit still wins where it should.
		if score >= bestScore && score >= minContentScore {
			best, bestScore = n, score
		}
		// The text is claimed now; enclosing blocks inherit a share of the
		// score in its place.
		return subtree{childScore: score / ancestorShare}
	}
	walk(doc, false)

	return best
}

// contentScore rewards prose and penalises link text.
func contentScore(s contentStats) int {
	if s.text <= 0 {
		return 0
	}
	prose := s.text - s.linkText
	if prose <= 0 {
		return 0
	}
	// prose * (prose/text)^linkTextPenalty, in integer arithmetic.
	score := prose
	for i := 0; i < linkTextPenalty; i++ {
		score = score * prose / s.text
	}
	return score
}

// ElementByIDOrClass returns the element matching an explicit override, or nil
// when neither is set or neither matches.
func ElementByIDOrClass(doc *html.Node, id, class string) *html.Node {
	if id = strings.TrimSpace(id); id != "" {
		if n := elementByID(doc, id); n != nil {
			return n
		}
	}
	if class = strings.TrimSpace(class); class != "" {
		if n := findNode(doc, func(n *html.Node) bool {
			return n.Type == html.ElementNode && hasClass(n, class)
		}); n != nil {
			return n
		}
	}
	return nil
}
