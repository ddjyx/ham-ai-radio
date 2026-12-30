package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBridge(t *testing.T) {
	var b bytes.Buffer
	push := func(x any) { binary.Write(&b, binary.BigEndian, x) }
	str := func(s string) { push(uint32(len(s))); b.WriteString(s) }
	push(uint32(0xadbccbda))
	push(uint32(3))
	push(uint32(2))
	str("WSJT-X")
	push(byte(1))
	push(uint32(30000))
	push(int32(-11))
	push(math.Float64bits(.2))
	push(uint32(1210))
	str("~")
	str("CQ K1ABC FN42")
	push(byte(0))
	push(byte(0))
	d, ok := unpackUDP(b.Bytes())
	if !ok || d.rx.SNR != -11 || d.rx.Hz != 1210 || !d.fresh || d.rx.Text != "CQ K1ABC FN42" {
		t.Fatal(d)
	}
	if _, ok = unpackUDP(b.Bytes()[:21]); ok {
		t.Fatal("truncated datagram")
	}
	b.Bytes()[b.Len()-1] = 1
	d, ok = unpackUDP(b.Bytes())
	if !ok || d.fresh {
		t.Fatal("off air marker")
	}
	h := haltPacket(d)
	if binary.BigEndian.Uint32(h[8:]) != 8 || h[len(h)-1] != 0 {
		t.Fatal(h)
	}
}
func TestModel(t *testing.T) {
	c := defaults()
	opts := []Choice{{Call: "JA1ABC", Score: 55}, {Call: "K1ABC", Score: 15}}
	if p, e := selectAI(context.Background(), c, opts); e != nil || p != 0 {
		t.Fatal(e, p)
	}
	for _, tc := range []struct {
		provider, answer string
		valid            bool
	}{
		{"custom", `{"choices":[{"message":{"content":"1"}}]}`, true},
		{"claude", `{"content":[{"text":"1"}]}`, true},
		{"custom", `{"choices":[{"message":{"content":"5"}}]}`, false},
		{"custom", `{"choices":[{"message":{"content":"TX NOW"}}]}`, false},
		{"custom", `{}`, false}} {
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.answer) }))
		c.Provider = tc.provider
		c.Models[c.Provider] = Model{svr.URL, "simulation", ""}
		idx, e := selectAI(context.Background(), c, opts)
		svr.Close()
		if (e == nil) != tc.valid || tc.valid && idx != 1 {
			t.Fatal(tc, e, idx)
		}
	}
}
func TestBandAndRetry(t *testing.T) {
	c := defaults()
	c.Grid = "EN37"
	c.Call = "W9XYZ"
	c.Region = "TEST"
	c.PowerW = 5
	c.LimitW = 4
	c.RigModel = 2
	c.Allowed = []Band{{14074000, 14074000, 14077000}}
	if validate(c) == nil {
		t.Fatal("over limit")
	}
	c.PowerW = 4
	if e := validate(c); e != nil {
		t.Fatal(e)
	}
	s := Session{C: c, B: &Book{}}
	s.Last = "CQ W9XYZ EN37"
	s.Phase = "cq"
	if s.retry() == "" || s.retry() == "" || s.retry() != "" || s.Phase != "" {
		t.Fatal("retry limit")
	}
	next := firstSlot(time.Date(2026, 1, 1, 0, 0, 7, 600000000, time.UTC), lookup("FT4"))
	if next.Second() != 15 {
		t.Fatal(next)
	}
}
