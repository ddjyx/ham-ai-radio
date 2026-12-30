package main

import (
	"context"
	"os"
	"strings"
	"time"
)

// A contained RF-free rehearsal. Every incoming and outgoing frame takes the full PCM path.
func simulate(ctx context.Context, args []string) error {
	m := lookup("FT8")
	if len(args) > 0 {
		m = lookup(args[0])
	}
	if !m.tx() {
		return errf("simulate FT8|FT4")
	}
	root := home
	dir, e := os.MkdirTemp(root, ".sim-*")
	if e != nil {
		return e
	}
	home = dir
	defer func() { home = root; os.RemoveAll(dir) }()
	b, e := newBook()
	if e != nil {
		return e
	}
	c := defaults()
	c.Mode = m.Name
	c.Call = "W9XYZ"
	c.Grid = "EN37"
	c.PowerW = 5
	s := Session{C: c, B: b}
	print("SIM", m.Name, "· 内存音频 / 离线评分 / 临时日志 / 不访问声卡和电台")
	viaPCM := func(msg string, hz int) (RX, error) {
		w, e := encode(ctx, m, msg, hz, 15)
		if e != nil {
			return RX{}, e
		}
		x := make([]int16, int(m.Seconds*12000))
		copy(x[m.offset():], w)
		seed := uint32(42)
		for i := range x {
			seed = 1664525*seed + 1013904223
			x[i] += int16(int(seed>>18) - 8192)
		}
		out, e := decode(ctx, m, x, time.Now(), 14074000)
		if e != nil {
			return RX{}, e
		}
		for _, d := range parseDecodes(out) {
			if d.Text == msg {
				return d, nil
			}
		}
		return RX{}, errf("模拟报文未解出 %q，输出 %s", msg, out)
	}
	for _, msg := range []string{"CQ K1ABC FN42", "W9XYZ K1ABC -10", "W9XYZ K1ABC RR73", "", "W9XYZ JA1ABC PM95", "W9XYZ JA1ABC R-07"} {
		var rows []RX
		if msg != "" {
			a, e := viaPCM(msg, 1250)
			if e != nil {
				return e
			}
			rows = []RX{a}
			print(sf("  RX  %4d  %+3d dB    %s", a.Hz, a.SNR, a.Text))
		}
		reply, e := s.step(ctx, rows)
		if e != nil {
			return e
		}
		if reply == "" {
			return errf("模拟通联中断")
		}
		s.Offset = 1850
		d, e := viaPCM(reply, s.Offset)
		if e != nil {
			return e
		}
		print(sf("  TX  %4d  %+3d dB    %s", d.Hz, d.SNR, d.Text))
		if s.Phase == "done" {
			if e = s.commit(14074000); e != nil {
				return e
			}
			print("  ✓   QSO", b.count)
		}
	}
	log, e := os.ReadFile(path("log.adi"))
	if e != nil || strings.Count(string(log), "<EOR>") != 2 {
		return errf("模拟 ADIF 校验不通过")
	}
	print("PASS  主叫及应答流程通过 · 已核对 2 条模拟 ADIF，真实日志未变")
	return nil
}
