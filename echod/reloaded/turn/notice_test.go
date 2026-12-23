package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
)

type fakeNotices struct {
	text string
	err  error
}

func (f *fakeNotices) Text() string { return f.text }
func (f *fakeNotices) Clear(context.Context) error {
	if f.err == nil {
		f.text = ""
	}
	return f.err
}

func TestNoticeTools(t *testing.T) {
	r := &Runner{}
	has := func() bool {
		for _, g := range r.toolsFor(true, false) {
			if g.Name == noticeReadName {
				return true
			}
		}
		return false
	}
	call := func(name string) map[string]any {
		return r.exec(context.Background(), gemini.Call{Name: name}, &turnState{})
	}
	if has() || call(noticeReadName)["error"] == nil {
		t.Error("offered without an item")
	}
	n := &fakeNotices{text: "Fenster offen"}
	r.SetNotices(n)
	if !has() {
		t.Error("not offered")
	}
	if got := call(noticeReadName); got["text"] != "Fenster offen" || n.text != "" {
		t.Errorf("%v", got)
	}
	if got := call(noticeClearName); got["ok"] != true {
		t.Errorf("none there: %v", got)
	}
	n.text, n.err = "Zwei", errors.New("down")
	if got := call(noticeReadName); got["text"] != "Zwei" {
		t.Errorf("%v", got)
	}
	if got := call(noticeClearName); got["error"] == nil {
		t.Errorf("%v", got)
	}
}
