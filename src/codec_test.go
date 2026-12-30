package main

import (
	"context"
	"testing"
)

func TestCodec(t *testing.T) {
	home = t.TempDir()
	if e := unpack(); e != nil {
		t.Fatal(e)
	}
	for _, m := range modes[:2] {
		for _, s := range []string{"CQ K1ABC FN42", "K1ABC W9XYZ R-08", "W9XYZ K1ABC RR73"} {
			if e := loopback(context.Background(), m, s); e != nil {
				t.Error(e)
			}
		}
	}
}
