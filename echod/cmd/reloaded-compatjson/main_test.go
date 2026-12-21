package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/compat"
)

func TestRunPrintsSupportedList(t *testing.T) {
	var buf bytes.Buffer
	if err := run(&buf); err != nil {
		t.Fatal(err)
	}
	var got struct {
		TECHO5 []string `json:"techo5"`
		Board  string   `json:"board"`
	}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v: %q", err, buf.String())
	}
	if !reflect.DeepEqual(got.TECHO5, compat.SupportedTECHO5) || got.Board != compat.Board || len(got.TECHO5) == 0 {
		t.Fatalf("got %+v", got)
	}
}
