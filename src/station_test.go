package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRig(t *testing.T) {
	home = t.TempDir()
	if e := unpack(); e != nil {
		t.Fatal(e)
	}
	if e := dummy(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func TestQSO(t *testing.T) {
	home = t.TempDir()
	if e := unpack(); e != nil {
		t.Fatal(e)
	}
	b, e := newBook()
	if e != nil {
		t.Fatal(e)
	}
	if b.entity("K1ABC").ID != "K" || b.entity("JA1ABC").ID != "JA" {
		t.Fatal("cty.dat", b.entity("JA1ABC"), b.entity("K1ABC"))
	}
	c := defaults()
	c.Call = "W9XYZ"
	c.Grid = "EN37"
	s := Session{C: c, B: b}
	for _, q := range [][2]string{{"CQ K1ABC FN42", "K1ABC W9XYZ EN37"}, {"W9XYZ AA1AA -09", "K1ABC W9XYZ EN37"}, {"W9XYZ K1ABC -10", "K1ABC W9XYZ R-08"}, {"W9XYZ K1ABC RR73", "K1ABC W9XYZ 73"}} {
		msg, e := s.step(context.Background(), []RX{{-8, .1, 750, q[0]}})
		if e != nil || msg != q[1] {
			t.Fatal(e, msg, q)
		}
	}
	if e = s.commit(14074000); e != nil {
		t.Fatal(e)
	}
	data, _ := os.ReadFile(path("log.adi"))
	if !strings.Contains(string(data), "<RST_SENT:3>-08") || !b.worked["K1ABC"] {
		t.Fatal(string(data))
	}
	for _, q := range [][2]string{{"CQ K1ABC FN42", "CQ W9XYZ EN37"}, {"W9XYZ JA1ABC PM95", "JA1ABC W9XYZ -08"}, {"W9XYZ JA1ABC R+02", "JA1ABC W9XYZ RR73"}} {
		msg, e := s.step(context.Background(), []RX{{-8, .1, 800, q[0]}})
		if e != nil || msg != q[1] {
			t.Fatal(e, msg, q)
		}
	}
	if e = s.commit(14074000); e != nil || b.count != 2 {
		t.Fatal(e)
	}
}
func TestLimits(t *testing.T) {
	c := defaults()
	if validate(c) == nil {
		t.Fatal("default TX")
	}
	c.UTCStart = "23:55"
	c.UTCEnd = "01:00"
	if !allowed(c, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) || allowed(c, time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)) {
		t.Fatal("midnight")
	}
	b := Band{14074000, 14075000, 14076000}
	m := lookup("FT8")
	if inside(b, 900, m) || inside(b, 1990, m) || !inside(b, 1500, m) {
		t.Fatal("edge")
	}
	if freeOffset(nil, []RX{{-10, 0, 1500, "CQ K1ABC FN42"}}, m, b, false) != 0 {
		t.Fatal("occupied")
	}
}
