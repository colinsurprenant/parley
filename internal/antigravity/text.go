package antigravity

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/colinsurprenant/parley/internal/codex"
	"github.com/colinsurprenant/parley/internal/stream"
)

// maxCallBytes is the most one call carries. agy 1.6.5 cut a text of 103,746
// bytes after about 48,000 and put a notice in place of the rest, so this stays
// well under that, and under the 128 KiB Linux allows one argument.
const maxCallBytes = 32 << 10

// withheldNotice is the body of the stub that stands in for a message over
// maxCallBytes, as on the Codex front: the rendered size, the bound and the id.
const withheldNotice = "[parley antigravity] body withheld: this message renders to %d bytes, over the %d byte bound of one message on this front; the full text stays in the stream at id=%s"

// split returns the texts that carry d, in order: all of it in one where it
// fits, and otherwise the gap marker and then each message in one of its own.
func split(d *stream.Delivery, logf func(string, ...any)) []string {
	if text := callText(d); fits(text) {
		return []string{text}
	}
	var texts []string
	if d.Gap {
		if text := callText(&stream.Delivery{Gap: true, GapCursor: d.GapCursor}); fits(text) {
			texts = append(texts, text)
		} else {
			logf("the gap marker cannot be handed over and is skipped; the messages behind it follow")
		}
	}
	for _, m := range d.Messages {
		text := callText(&stream.Delivery{Messages: []stream.Message{m}})
		if !fits(text) {
			n := len(text)
			m.Body = fmt.Sprintf(withheldNotice, n, maxCallBytes, m.ID)
			text = callText(&stream.Delivery{Messages: []stream.Message{m}})
			// Only a header no argument can carry leaves nothing to send.
			if !fits(text) {
				logf("skipping message id=%s, %d bytes: neither it nor a stub for it can be handed over; the text stays in the stream", shownID(m.ID), n)
				continue
			}
			logf("message id=%s goes over as a stub: it comes to %d bytes, over the %d one call carries", shownID(m.ID), n, maxCallBytes)
		}
		texts = append(texts, text)
	}
	return texts
}

// fits reports whether text can be one call's argument.
func fits(text string) bool {
	return len(text) <= maxCallBytes && !strings.ContainsRune(text, 0)
}

// callText is d as it is handed over: a newline, because agy writes on the line
// the text starts on, and then what Render writes, defused.
func callText(d *stream.Delivery) string { return "\n" + defuse(d.Render()) }

// agyTag matches the opening of a tag agy itself wraps a turn's text in.
var agyTag = regexp.MustCompile(`(?i)<(\s*/?\s*(?:SYSTEM_MESSAGE|USER_REQUEST|ADDITIONAL_METADATA)\b)`)

// defuse turns the "<" of agy's own tags into "‹". agy puts a message's text
// between <SYSTEM_MESSAGE> tags and escapes nothing in it, so a peer's text could
// close that one and open a <USER_REQUEST>, which is how the human's words are
// marked. It runs on what Render wrote and not on a body, because Render drops
// characters, and one dropped from inside a tag's name would make the tag. The
// names are the ones seen on agy 1.6.5, and not a promise that there are no others.
func defuse(rendered string) string { return agyTag.ReplaceAllString(rendered, "‹$1") }

// maxDiagnostic bounds one diagnostic, and maxShownID the part of a message's id
// that is shown in one, since the id is the transport's and has no bound of its own.
const (
	maxDiagnostic = 2 << 10
	maxShownID    = 64
)

// Diagnostic is s made safe for the pump to print. What a background command
// printed goes into the session when the command ends, and with no header over it,
// so nothing on this path may quote a peer; and as an id, or a server's words, may
// hold what a peer chose all the same, a line that is printed is one line, is
// bounded, and has agy's tags defused as a delivery has.
func Diagnostic(s string) string {
	s = defuse(codex.PlainLine(s))
	if len(s) > maxDiagnostic {
		s = strings.ToValidUTF8(s[:maxDiagnostic], "") + "…"
	}
	return s
}

// DiagnosticLog is w taking each write as one diagnostic.
func DiagnosticLog(w io.Writer) io.Writer { return diagnosticLog{w} }

type diagnosticLog struct{ w io.Writer }

func (d diagnosticLog) Write(p []byte) (int, error) {
	if _, err := fmt.Fprintln(d.w, Diagnostic(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// shownID is a message's id as a diagnostic names it.
func shownID(id string) string {
	if len(id) > maxShownID {
		return fmt.Sprintf("%q…", strings.ToValidUTF8(id[:maxShownID], ""))
	}
	return fmt.Sprintf("%q", id)
}
