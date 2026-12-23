package turn

import (
	"context"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
)

// Notices is the message of the house (an openHAB item with a text).
type Notices interface {
	Text() string
	Clear(ctx context.Context) error
}

// SetNotices gives the runner the messages. Without it their tools are not offered. Call it before the
// first turn.
func (r *Runner) SetNotices(n Notices) { r.notices = n }

const (
	noticeReadName  = "notice_read"
	noticeClearName = "notice_clear"
	noticeRule      = "Fragt jemand nach Benachrichtigungen, Nachrichten oder was es Neues gibt, oder warum das Gerät orange leuchtet, nutze notice_read und lies den Text wörtlich vor; damit gilt sie als gelesen. Zum Löschen ohne Vorlesen nutze notice_clear."
)

var noticeTools = []gemini.Tool{
	{Name: noticeReadName, Description: "Liefert die anstehende Benachrichtigung des Hauses zum Vorlesen und markiert sie als gelesen."},
	{Name: noticeClearName, Description: "Löscht die anstehende Benachrichtigung des Hauses, ohne sie vorzulesen."},
}

func (r *Runner) noticeTool(ctx context.Context, name string, st *turnState) map[string]any {
	text := r.notices.Text()
	if text == "" {
		return okResult("result", "Es gibt gerade keine Benachrichtigung.")
	}
	err := r.notices.Clear(ctx)
	if name == noticeReadName {
		// Read even when it could not be emptied: then it is told again later.
		return okResult("text", text)
	}
	if err != nil {
		return errResult("Die Benachrichtigung ließ sich nicht löschen, openHAB antwortet nicht.")
	}
	st.acted = true
	return okResult("result", "Die Benachrichtigung ist gelöscht.")
}
