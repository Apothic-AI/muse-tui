package ui

import (
	"bytes"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// wrapANSI wraps s to limit columns, preserving ANSI escape sequences and
// wide characters, breaking at spaces and after ASCII hyphens and hard-breaking
// over-long words. It is a local copy of github.com/charmbracelet/x/ansi's
// Wrap (MIT, v0.11.6) with one change: upstream commits the pending space and
// then treats a hyphen at a full line as part of the pending word, and only
// wraps when the next rune arrives, so the hyphen and the space before it can
// land on an already-full line. A standalone " -" at the boundary came out one
// to three cells over the width, and the frame clipped the dash off a queued
// message (swarm-2yq99). Here the breakpoint is checked before committing the
// space, and a breakpoint that cannot fit moves to the next line with its word.
func wrapANSI(s string, limit int) string {
	if limit < 1 {
		return s
	}

	var (
		cluster    string
		buf        bytes.Buffer
		word       bytes.Buffer
		space      bytes.Buffer
		spaceWidth int                  // width of the space buffer
		curWidth   int                  // written width of the line
		wordLen    int                  // word buffer width without ANSI escapes
		pstate     = parser.GroundState // initial state
	)

	addSpace := func() {
		if spaceWidth == 0 && space.Len() == 0 {
			return
		}
		curWidth += spaceWidth
		buf.Write(space.Bytes())
		space.Reset()
		spaceWidth = 0
	}

	addWord := func() {
		if word.Len() == 0 {
			return
		}
		addSpace()
		curWidth += wordLen
		buf.Write(word.Bytes())
		word.Reset()
		wordLen = 0
	}

	addNewline := func() {
		buf.WriteByte('\n')
		curWidth = 0
		space.Reset()
		spaceWidth = 0
	}

	i := 0
	for i < len(s) {
		state, action := parser.Table.Transition(pstate, s[i])
		if state == parser.Utf8State {
			var width int
			cluster, width = ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
			i += len(cluster)

			r, _ := utf8.DecodeRuneInString(cluster)
			if r != utf8.RuneError && unicode.IsSpace(r) && r != 0xA0 {
				addWord()
				space.WriteRune(r)
				spaceWidth += width
			} else {
				if wordLen+width > limit {
					// Hardwrap the word if it's too long.
					addWord()
				}
				word.WriteString(cluster)
				wordLen += width
				if curWidth+wordLen+spaceWidth > limit {
					addNewline()
				}
				if wordLen == limit {
					// Hardwrap the word if it's too long.
					addWord()
				}
			}
			pstate = parser.GroundState
			continue
		}

		switch action {
		case parser.PrintAction, parser.ExecuteAction:
			switch r := rune(s[i]); {
			case r == '\n':
				if wordLen == 0 {
					if curWidth+spaceWidth > limit {
						curWidth = 0
					} else {
						buf.Write(space.Bytes())
					}
					space.Reset()
					spaceWidth = 0
				}
				addWord()
				addNewline()
			case unicode.IsSpace(r):
				addWord()
				space.WriteRune(r)
				spaceWidth++
			case r == '-':
				if curWidth+spaceWidth+wordLen+1 <= limit {
					addSpace()
					addWord()
					buf.WriteRune(r)
					curWidth++
				} else {
					// The breakpoint cannot fit after the pending space and
					// word, so treat it as part of the word and wrap the word.
					word.WriteRune(r)
					wordLen++
					if curWidth+wordLen+spaceWidth > limit {
						addNewline()
					}
				}
			default:
				if curWidth == limit {
					addNewline()
				}
				word.WriteRune(r)
				wordLen++
				if wordLen == limit {
					// Hardwrap the word if it's too long.
					addWord()
				}
				if curWidth+wordLen+spaceWidth > limit {
					addNewline()
				}
			}
		default:
			word.WriteByte(s[i])
		}

		if pstate != parser.Utf8State {
			pstate = state
		}
		i++
	}

	if wordLen == 0 {
		if curWidth+spaceWidth > limit {
			curWidth = 0
		} else {
			buf.Write(space.Bytes())
		}
		space.Reset()
		spaceWidth = 0
	}
	addWord()
	return buf.String()
}
