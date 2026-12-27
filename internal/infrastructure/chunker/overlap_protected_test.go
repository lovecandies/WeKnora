package chunker

import (
	"fmt"
	"strings"
	"testing"
)

// The tests in this file cover two local corrections to the legacy splitter:
//
//  1. the overlap never starts inside a protected block (a fenced code
//     listing, a display formula): a suffix of such a block opened the next
//     chunk with code and a closing fence that had no opening one;
//  2. an inline protected span (inline code, a link) is not a split unit of
//     its own, so a chunk no longer ends in the middle of a sentence right
//     after or before one.

var overlapProtectedBookCfg = SplitterConfig{
	ChunkSize:    1536,
	ChunkOverlap: 192,
	Separators:   []string{"\n\n", "\n", "。"},
}

func overlapProtectedLongParagraph(sentence string, n int) string {
	return strings.TrimSpace(strings.Repeat(sentence+" ", n))
}

func overlapProtectedListing(lines int) string {
	var b strings.Builder
	b.WriteString("```cpp\n")
	for i := 0; i < lines; i++ {
		if i > 0 && i%8 == 0 {
			b.WriteString("\n") // a blank line inside the listing, as real code has
		}
		fmt.Fprintf(&b, "    total = total + weights[%d] * values[%d];\n", i, i)
	}
	b.WriteString("```")
	return b.String()
}

// overlapProtectedNewText returns what chunk i adds beyond the overlap it
// shares with chunk i-1.
func overlapProtectedNewText(chunks []Chunk, i int) string {
	r := []rune(chunks[i].Content)
	if i == 0 {
		return string(r)
	}
	ov := chunks[i-1].End - chunks[i].Start
	if ov < 0 {
		ov = 0
	}
	if ov > len(r) {
		ov = len(r)
	}
	return string(r[ov:])
}

func TestOverlapDoesNotStartInsideFencedCode(t *testing.T) {
	text := "A paragraph that introduces the listing.\n\n" + overlapProtectedListing(30) + "\n\n" +
		overlapProtectedLongParagraph("The text after the listing goes on for a good while.", 26)
	chunks := SplitText(text, overlapProtectedBookCfg)
	if len(chunks) < 2 {
		t.Fatalf("expected the text to be split, got %d chunk(s)", len(chunks))
	}
	for i, c := range chunks {
		if strings.Count(c.Content, "```")%2 != 0 {
			t.Fatalf("chunk %d holds an unpaired code fence:\n%s", i, c.Content)
		}
	}
	if !strings.HasPrefix(strings.TrimLeft(chunks[1].Content, "\n"), "The text after the listing") {
		t.Fatalf("chunk 1 should begin with the paragraph after the listing, got %q",
			overlapProtectedFirstRunes(chunks[1].Content, 80))
	}
}

func TestOverlapDoesNotStartInsideDisplayMath(t *testing.T) {
	formula := "$$\n\\begin{aligned}\n" +
		strings.Repeat("\\operatorname{Var}(X_{t}) &= \\sigma^{2} t + \\alpha_{1} \\beta_{1} + \\gamma_{1} \\\\\n", 5) +
		"\\end{aligned}\n$$"
	text := overlapProtectedLongParagraph("The paragraph before the formula sets the scene.", 20) +
		"\n\n" + formula + "\n\n" +
		overlapProtectedLongParagraph("Here the explanation of every symbol follows at some length.", 24)
	chunks := SplitText(text, overlapProtectedBookCfg)
	if len(chunks) < 2 {
		t.Fatalf("expected the text to be split, got %d chunk(s)", len(chunks))
	}
	for i, c := range chunks {
		if strings.Count(c.Content, "$$")%2 != 0 {
			t.Fatalf("chunk %d holds an unpaired $$:\n%s", i, c.Content)
		}
	}
}

// A block that fits into the overlap whole is still handed on: the sentence
// "where x is ..." keeps the formula it explains.
func TestShortFormulaIsStillRepeatedWhole(t *testing.T) {
	text := overlapProtectedLongParagraph("The paragraph before the formula sets the scene.", 26) + "\n\n" +
		"$$a = b + c$$" + "\n\n" +
		"where " + overlapProtectedLongParagraph("the explanation of every symbol follows at some length.", 24)
	chunks := SplitText(text, overlapProtectedBookCfg)
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	if !strings.HasPrefix(chunks[1].Content, "$$a = b + c$$") {
		t.Fatalf("chunk 1 should begin with the formula, got %q", overlapProtectedFirstRunes(chunks[1].Content, 60))
	}
	if strings.Count(chunks[1].Content, "$$")%2 != 0 {
		t.Fatalf("chunk 1 holds an unpaired $$")
	}
}

func TestOverlapAfterBlockStartsAtTheTextBehindIt(t *testing.T) {
	text := "A paragraph that introduces the listing.\n\n" + overlapProtectedListing(28) + "\n\n" +
		"One short sentence stands between the listing and the next one.\n\n" + overlapProtectedListing(30)
	chunks := SplitText(text, overlapProtectedBookCfg)
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	if !strings.HasPrefix(chunks[1].Content, "One short sentence") {
		t.Fatalf("chunk 1 should begin with the sentence between the listings, got %q",
			overlapProtectedFirstRunes(chunks[1].Content, 60))
	}
	for i, c := range chunks {
		if strings.Count(c.Content, "```")%2 != 0 {
			t.Fatalf("chunk %d holds an unpaired code fence", i)
		}
	}
}

func TestInlineCodeDoesNotEndAChunkMidSentence(t *testing.T) {
	var paras []string
	for i := 0; i < 14; i++ {
		paras = append(paras, fmt.Sprintf(
			"Paragraph %d calls `parseEvents()` first, then `indexVariables()` on the result, and at the very end "+
				"`preProcess()` so that the vector of event dates is read before anything else happens in the product; "+
				"see also [the repository](https://example.org/repo/%d) for the full source of the visitor.", i, i))
	}
	text := strings.Join(paras, "\n\n")
	chunks := SplitText(text, overlapProtectedBookCfg)
	if len(chunks) < 2 {
		t.Fatalf("expected the text to be split, got %d chunk(s)", len(chunks))
	}
	for i := 1; i < len(chunks); i++ {
		prev, next := chunks[i-1].Content, overlapProtectedNewText(chunks, i)
		if !strings.HasSuffix(prev, "\n") && !strings.HasPrefix(next, "\n") {
			t.Fatalf("chunk %d ends in mid-line: ...%q | %q...", i-1,
				overlapProtectedLastRunes(prev, 50), overlapProtectedFirstRunes(next, 50))
		}
	}
}

func TestUnitProtectedSpansKeepsBlocksAndDropsInline(t *testing.T) {
	text := "Text with `code` and a [link](https://example.org).\n\n$$a=b$$\n\n| h |\n|---|\n| 1 |\n\n```\nx\n```\n"
	all := protectedSpans(text)
	units := unitProtectedSpans(text, overlapProtectedBookCfg.Separators)
	if len(all) <= len(units) {
		t.Fatalf("expected fewer unit spans (%d) than protected spans (%d)", len(units), len(all))
	}
	for _, u := range units {
		s := text[u.start:u.end]
		if strings.HasPrefix(s, "`c") || strings.HasPrefix(s, "[link]") {
			t.Fatalf("inline span %q became a unit", s)
		}
	}
	joined := ""
	for _, u := range units {
		joined += text[u.start:u.end]
	}
	for _, want := range []string{"$$a=b$$", "| 1 |", "```\nx\n```"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("block %q is missing from the unit spans", want)
		}
	}
}

// An inline span that holds a separator must stay atomic, or the separator
// split would cut through it.
func TestInlineSpanWithSeparatorStaysAUnit(t *testing.T) {
	text := "前文 `甲。乙` 后文"
	units := unitProtectedSpans(text, []string{"\n\n", "\n", "。"})
	if len(units) != 1 || text[units[0].start:units[0].end] != "`甲。乙`" {
		t.Fatalf("expected the inline code with a separator to stay a unit, got %v", units)
	}
}

func TestSplitOversizeUnitsPreservesProtectedFlag(t *testing.T) {
	text := "```\n" + strings.Repeat("x\n", 20) + "```"
	units := splitOversizeUnits([]splitUnit{{text: text, start: 0, end: len([]rune(text)), protected: true}}, 16)
	if len(units) < 2 {
		t.Fatalf("expected protected unit to be split, got %d piece(s)", len(units))
	}
	for i, u := range units {
		if !u.protected {
			t.Fatalf("piece %d lost protected flag", i)
		}
	}
}

func overlapProtectedFirstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func overlapProtectedLastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}
