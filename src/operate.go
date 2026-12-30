package main

import (
	"context"
	"encoding/binary"
	"math"
	"net"

	"strings"
	"time"
)

func cosine(hz int) float64 { return math.Cos(2 * math.Pi * float64(hz) / 12000) }
func inside(b Band, hz int, m Mode) bool {
	return hz >= 300 && hz <= 2700 && b.DialHz+hz-10 >= b.LowHz && b.DialHz+hz+m.width() <= b.HighHz
}
func freeOffset(x []int16, a []RX, m Mode, b Band, scan bool) int {
	best, low := 0, math.Inf(1)
	for hz := 300; hz <= 2700; hz += 50 {
		if !inside(b, hz, m) || !scan && hz != 1500 {
			continue
		}
		busy := false
		for _, d := range a {
			if abs(d.Hz-hz) < m.width()+25 {
				busy = true
				break
			}
		}
		if busy {
			continue
		}
		cost := 0.
		for f := hz - 10; f < hz+m.width(); f += 10 {
			cost += energy(x, f)
		}
		if cost < low {
			low = cost
			best = hz
		}
	}
	return best
}
func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
func minutes(s string) int {
	if s == "24:00" {
		return 1440
	}
	t, e := time.Parse("15:04", s)
	if e != nil {
		return -1
	}
	return t.Hour()*60 + t.Minute()
}
func allowed(c Config, now time.Time) bool {
	a, b := minutes(c.UTCStart), minutes(c.UTCEnd)
	u := now.UTC()
	k := u.Hour()*60 + u.Minute()
	if a < 0 || a >= 1440 || b < 0 || a == b {
		return false
	}
	if a < b {
		return k >= a && k < b
	}
	return k >= a || k < b
}
func validate(c Config) error {
	if !lookup(c.Mode).tx() {
		return errf("自动模式支持 FT8 / FT4")
	}
	if !callRE.MatchString(c.Call) || !gridRE.MatchString(c.Grid) || c.Grid == "RR73" || strings.TrimSpace(c.Region) == "" {
		return errf("配置实际标准呼号、四位网格和 Region")
	}
	if c.RigModel < 2 {
		return errf("Dummy 只用于 doctor，真实运行请选择 Hamlib 型号")
	}
	if c.RigMode != "PKTUSB" && c.RigMode != "USB" {
		return errf("RigMode 仅支持 PKTUSB 或 USB")
	}
	if c.PowerW < 1 || c.PowerW > c.LimitW || c.LimitW > 2000 || c.TXAudioPercent < 1 || c.TXAudioPercent > 80 {
		return errf("PowerW、LimitW 或 TXAudioPercent 不合适")
	}
	if c.Minutes < 1 || c.Minutes > 1440 || c.MaxTransmissions < 1 || c.MaxTransmissions > 5760 || c.SlotsPerBand < 2 || c.Retries < 0 || c.Retries > 10 {
		return errf("运行时长、发射次数、驻留时隙或重试次数不合适")
	}
	if !c.AutoCQ && !c.AnswerCQ {
		return errf("未选择通联策略")
	}
	if len(c.Allowed) == 0 {
		return errf("尚未设置允许的拨盘频率和射频范围 Allowed")
	}
	for _, b := range c.Allowed {
		if b.DialHz < 10000 || b.DialHz > 100000000000 || b.LowHz < 1 || b.HighHz <= b.LowHz || freeOffset(nil, nil, lookup(c.Mode), b, c.FindClear) == 0 {
			return errf("频率范围内无可用音频偏移 %v", b)
		}
	}
	if !allowed(c, time.Now()) {
		return errf("当前不在配置的 UTC 时段内")
	}
	if c.Provider != "local" {
		if _, ok := c.Models[c.Provider]; !ok {
			return errf("未知模型")
		}
	}
	return nil
}

// A receive-only time check. Does not set the Windows clock.
func clockCheck(host string) error {
	if host == "" {
		return errf("TimeServer 未设置")
	}
	conn, e := net.DialTimeout("udp", net.JoinHostPort(host, "123"), 2500*time.Millisecond)
	if e != nil {
		return e
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2300 * time.Millisecond))
	var q [48]byte
	q[0] = 0x23
	be := binary.BigEndian
	t0 := time.Now()
	be.PutUint32(q[40:], uint32(t0.Unix()+2208988800))
	be.PutUint32(q[44:], uint32((uint64(t0.Nanosecond())<<32)/1e9))
	if _, e = conn.Write(q[:]); e != nil {
		return e
	}
	var b [512]byte
	n, e := conn.Read(b[:])
	t1 := time.Now()
	if e != nil {
		return e
	}
	if n < 48 || b[0]&7 != 4 || b[0]>>6 == 3 || b[1] == 0 || b[1] > 15 || be.Uint64(b[24:]) != be.Uint64(q[40:]) {
		return errf("时间服务器返回无效")
	}
	sec := int64(be.Uint32(b[40:])) - 2208988800
	if sec < 0 {
		sec += 1 << 32
	}
	srv := time.Unix(sec, (int64(be.Uint32(b[44:]))*1e9)>>32)
	delta := srv.Sub(t0.Add(t1.Sub(t0) / 2)).Abs()
	if delta+t1.Sub(t0)/2 > 450*time.Millisecond {
		return errf("系统时钟偏差或网络延迟太大 %s", delta)
	}
	return nil
}
func firstSlot(t time.Time, m Mode) time.Time { return t.UTC().Truncate(m.period()).Add(m.period()) }
func transmit(ctx context.Context, r *Rig, c Config, m Mode, b Band, hz int, w []int16, slot, end time.Time) (err error) {
	at := slot.Add(time.Duration(m.offset()) * time.Second / 12000)
	last := slot.Add(m.period())
	if !inside(b, hz, m) || last.After(end) || !allowed(c, slot) || !allowed(c, last) {
		return errf("到达运行边界，未发射")
	}
	if err = audioCheck(c, true); err != nil {
		return err
	}
	out, err := openAudio("Out", c.OutputID, w)
	if err != nil {
		return err
	}
	defer out.close()
	if err = waitUntil(ctx, slot.Add(-650*time.Millisecond)); err != nil {
		return err
	}
	if err = r.verify(c, b); err != nil {
		return err
	}
	if err = waitUntil(ctx, slot.Add(-60*time.Millisecond)); err != nil {
		return err
	}
	finish, e := guard(r.port, m)
	if e != nil {
		return e
	}
	on := false
	defer func() {
		ok := true
		if on {
			if x := r.off(); x != nil {
				err = x
				ok = false
			}
		}
		if x := finish(ok); x != nil && err == nil {
			err = x
		}
	}()
	if err = waitUntil(ctx, slot.Add(100*time.Millisecond)); err != nil {
		return err
	}
	if time.Now().After(at.Add(-70*time.Millisecond)) || ctx.Err() != nil || exists(path("STOP")) {
		return errf("错过 PTT 时刻或已停发")
	}
	uiRadio(b.DialHz, m.Name, true)
	defer uiRadio(b.DialHz, m.Name, false)
	on = true
	if err = r.set("T 1"); err != nil {
		return err
	}
	if err = r.check("t", "1"); err != nil {
		return err
	}
	if err = waitUntil(ctx, at); err != nil {
		return err
	}
	if time.Since(at) > 90*time.Millisecond || exists(path("STOP")) || ctx.Err() != nil {
		return errf("CAT 切换过慢，停止")
	}
	if err = out.buffer("Write"); err != nil {
		return err
	}
	err = out.waitTX(ctx, last.Add(-350*time.Millisecond), r, b)
	if err != nil {
		out.op("Reset")
	}
	return err
}
func enough(x []int16) bool {
	n := 0
	peaks := 0
	for _, s := range x {
		if abs(int(s)) > 1 {
			n++
		}
		if abs(int(s)) >= 32760 {
			peaks++
		}
	}
	return n > len(x)/100 && peaks < len(x)/20
}
func watch(ctx context.Context, c Config, active bool) error {
	m := lookup(c.Mode)
	if m.Name == "" {
		return errf("不支持模式 %s", c.Mode)
	}
	var r *Rig
	var err error
	if active {
		if e := validate(c); e != nil {
			return e
		}
		if e := clockCheck(c.TimeServer); e != nil {
			return errf("时钟检查 %w", e)
		}
	}
	if e := audioCheck(c, active); e != nil {
		return e
	}
	book, e := newBook()
	if e != nil {
		return e
	}
	s := Session{B: book, C: c}
	if active {
		r, err = openRig(ctx, c)
		if err != nil {
			return err
		}
		defer r.close()
		if err = r.tune(c, c.Allowed[0]); err != nil {
			return err
		}
	}
	epoch := time.Now()
	end := epoch.Add(time.Duration(c.Minutes) * time.Minute)
	checked := epoch
	count, index, dwell := 0, 0, 0
	next := firstSlot(time.Now().Add(550*time.Millisecond), m)
	var last []RX
	for ctx.Err() == nil {
		if active {
			if next.After(end) || count >= c.MaxTransmissions || !allowed(c, time.Now()) {
				event("已达时间或发射次数限制")
				return nil
			}
			if time.Since(checked) > 5*time.Minute {
				if err = clockCheck(c.TimeServer); err != nil {
					return err
				}
				checked = time.Now()
			}
			if c.AutoBand && len(c.Allowed) > 1 && s.Phase == "" && dwell >= c.SlotsPerBand {
				index = (index + 1) % len(c.Allowed)
				dwell = 0
				last = nil
				if err = r.tune(c, c.Allowed[index]); err != nil {
					return err
				}
				event("切换拨盘频率 %d Hz", c.Allowed[index].DialHz)
			}
			if delta := time.Since(epoch) - (time.Now().UTC().Sub(epoch.UTC())); delta.Abs() > 300*time.Millisecond {
				return errf("系统时间发生跳变")
			}
		}
		b := Band{}
		if index < len(c.Allowed) {
			b = c.Allowed[index]
		}
		if time.Until(next) < 100*time.Millisecond {
			next = firstSlot(time.Now().Add(500*time.Millisecond), m)
			s.clear()
		}
		uiRadio(b.DialHz, m.Name, false)
		uiLock.Lock()
		if screen != nil {
			screen.count = book.count
			screen.dxcc = len(book.entities)
			screen.provider = c.Provider
		}
		uiLock.Unlock()
		event("RX  %s  %s UTC  %d Hz  %s", m.Name, next.Format("15:04:05.0"), b.DialHz, c.Provider)
		x, e := capture(ctx, c, m, next)
		if e != nil {
			return e
		}
		if active && !enough(x) {
			return errf("输入静音或削波，退出发射模式")
		}
		txt, e := decode(ctx, m, x, next, b.DialHz)
		if e != nil {
			return e
		}
		dwell++
		a := parseDecodes(txt)
		if m.Name == "WSPR" {
			a = wsprRows(txt, b.DialHz)
		}
		uiActivity(a, false)
		if m.tx() {
			for _, v := range a {
				event("%+3d  %4d  %s", v.SNR, v.Hz, v.Text)
			}
			event("%s", propagation(a, c.Grid))
		} else {
			for _, line := range strings.Split(txt, "\n") {
				event("%s", line)
			}
		}
		slot := next.Add(m.period())
		next = slot
		if !active {
			continue
		}
		if fresh, e := config(); e != nil {
			return errf("运行中配置不可读 %w", e)
		} else if s.Phase == "" {
			s.C.Provider = fresh.Provider
			c.Provider = fresh.Provider
		}
		msg, e := s.step(ctx, a)
		if e != nil {
			return errf("AI 停发 %w", e)
		}
		used := append(append([]RX{}, last...), a...)
		last = a
		if msg == "" {
			continue
		}
		if s.Offset != 0 {
			for _, q := range a {
				if abs(q.Hz-s.Offset) < m.width()+15 && !strings.Contains(q.Text, " "+s.Target+" ") {
					event("原频点已有活动，本轮中止")
					s.clear()
					msg = ""
					break
				}
			}
			if msg == "" {
				continue
			}
		}
		if s.Offset == 0 {
			s.Offset = freeOffset(x, used, m, b, c.FindClear)
		}
		if s.Offset == 0 {
			event("未找到候选频点，本轮跳过")
			s.clear()
			continue
		}
		w, e := encode(ctx, m, msg, s.Offset, c.TXAudioPercent)
		if e != nil {
			return e
		}
		if time.Until(slot) < 520*time.Millisecond {
			if s.Tries > 0 || s.Phase == "done" || s.Phase == "ack" {
				event("超时，放弃本轮")
				s.clear()
				continue
			}
			slot = slot.Add(m.period() * 2)
			event("决策延迟，等待下一同奇偶时隙")
		}
		if slot.Add(m.period()).After(end) {
			return nil
		}
		event("TX PLAN %s UTC  +%d Hz  %s", slot.Format("15:04:05.0"), s.Offset, msg)
		if t := time.Now(); t.Sub(epoch).Abs() > time.Duration(c.Minutes)*time.Minute || (t.Sub(epoch)-t.UTC().Sub(epoch.UTC())).Abs() > 300*time.Millisecond {
			return errf("时间边界变化，停止")
		}
		if e = transmit(ctx, r, c, m, b, s.Offset, w, slot, end); e != nil {
			return e
		}
		count++
		event("TX %d/%d  %s", count, c.MaxTransmissions, msg)
		if s.Phase == "done" {
			dx := s.Target
			if e = s.commit(b.DialHz); e != nil {
				return e
			}
			event("LOG  %s → log.adi", dx)
		}
		next = slot.Add(m.period())
	}
	return ctx.Err()
}
