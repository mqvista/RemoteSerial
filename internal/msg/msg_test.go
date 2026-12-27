package msg

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestPayload(t *testing.T) {
	err := fmt.Errorf("while deciding: %w", AccessPendingExpired().With(io.ErrUnexpectedEOF))
	if !errors.Is(err, AccessPendingExpired()) || !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, AccessNotConnected()) {
		t.Fatal("errors.Is does not see through the message")
	}
	data, _ := json.Marshal(PayloadOf(err))
	if want := `{"code":"access.pendingExpired","detail":"unexpected EOF"}`; string(data) != want {
		t.Errorf("got %s", data)
	}
	if p := PayloadOf(io.EOF); p.Code != "" || p.Detail != "EOF" {
		t.Errorf("plain error: %+v", p)
	}
}

func TestIn(t *testing.T) {
	m := AccessNotConnected()
	en, tw := m.In("en"), m.In("zh-TW")
	if en == tw || en == m.Code || m.In("fr") != en {
		t.Errorf("en %q, zh-TW %q, fr %q", en, tw, m.In("fr"))
	}
	if got := (Msg{Code: "no.such"}).In("en"); got != "no.such" {
		t.Errorf("unknown code: %q", got)
	}
}
