package main

import (
	"context"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var mm = syscall.NewLazyDLL("winmm.dll")

func api(name string, a ...uintptr) uintptr { v, _, _ := mm.NewProc(name).Call(a...); return v }

type caps struct {
	Mid, Pid           uint16
	Version            uint32
	Name               [32]uint16
	Formats            uint32
	Channels, Reserved uint16
	Support            uint32
}

func device(dir string, id int) (string, error) {
	var c caps
	size := unsafe.Sizeof(c)
	if dir == "In" {
		size -= 4
	}
	if id < 0 || id >= int(api("wave"+dir+"GetNumDevs")) || api("wave"+dir+"GetDevCapsW", uintptr(id), uintptr(unsafe.Pointer(&c)), size) != 0 {
		return "", errf("wave%s 设备 %d 不存在，请运行 devices", dir, id)
	}
	return syscall.UTF16ToString(c.Name[:]), nil
}
func devices() {
	for _, dir := range []string{"In", "Out"} {
		n := int(api("wave" + dir + "GetNumDevs"))
		print("wave"+dir, "共", n, "个设备")
		for i := 0; i < n; i++ {
			if s, e := device(dir, i); e == nil {
				print(sf("  %2d  %s", i, s))
			}
		}
	}
}
func audioCheck(c Config, tx bool) error {
	a, e := device("In", c.InputID)
	if e != nil {
		return e
	}
	if c.InputName != "" && c.InputName != a {
		return errf("输入设备名称发生变化")
	}
	if tx {
		b, e := device("Out", c.OutputID)
		if e != nil {
			return e
		}
		if b != c.OutputName || a != c.InputName {
			return errf("发射要求设备 ID 和完整名称与 devices 一致")
		}
	}
	return nil
}

type format struct {
	Tag, Channels      uint16
	Rate, Avg          uint32
	Align, Bits, Extra uint16
}
type waveHdr struct {
	Data           uintptr
	Len, Recorded  uint32
	User           uintptr
	Flags, Loops   uint32
	Next, Reserved uintptr
}
type stream struct {
	dir     string
	h       uintptr
	hdr     *waveHdr
	pin     runtime.Pinner
	samples []int16
}

func (s *stream) op(op string, args ...uintptr) error {
	code := api("wave"+s.dir+op, append([]uintptr{s.h}, args...)...)
	if code != 0 {
		return errf("WinMM %s%s 错误 %d", s.dir, op, code)
	}
	return nil
}
func (s *stream) buffer(op string) error {
	return s.op(op, uintptr(unsafe.Pointer(s.hdr)), unsafe.Sizeof(*s.hdr))
}
func (s *stream) close() {
	s.op("Reset")
	s.buffer("UnprepareHeader")
	s.op("Close")
	s.pin.Unpin()
	runtime.KeepAlive(s)
}
func openAudio(dir string, id int, x []int16) (*stream, error) {
	f := format{1, 1, 12000, 24000, 2, 16, 0}
	s := &stream{dir: dir, samples: x, hdr: &waveHdr{Len: uint32(2 * len(x))}}
	s.pin.Pin(&x[0])
	s.pin.Pin(s.hdr)
	s.hdr.Data = uintptr(unsafe.Pointer(&x[0]))
	code := api("wave"+dir+"Open", uintptr(unsafe.Pointer(&s.h)), uintptr(id), uintptr(unsafe.Pointer(&f)), 0, 0, 0)
	if code != 0 {
		s.pin.Unpin()
		return nil, errf("WinMM %s 打开失败 (%d)，检查声卡是否支持 12 kHz 单声道 PCM", dir, code)
	}
	if e := s.buffer("PrepareHeader"); e != nil {
		s.close()
		return nil, e
	}
	return s, nil
}
func (s *stream) wait(ctx context.Context, deadline time.Time) error {
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	for atomic.LoadUint32(&s.hdr.Flags)&1 == 0 {
		if time.Now().After(deadline) {
			return errf("声卡超时")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}
func (s *stream) waitTX(ctx context.Context, deadline time.Time, r *Rig, b Band) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	next := time.Now().Add(time.Second)
	for atomic.LoadUint32(&s.hdr.Flags)&1 == 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if exists(path("STOP")) {
			return errf("收到停发请求")
		}
		if time.Now().After(deadline) {
			return errf("声卡输出超时")
		}
		if time.Now().After(next) {
			if e := r.check("t", "1"); e != nil {
				return e
			}
			if e := r.check("f", sf("%d", b.DialHz)); e != nil {
				return e
			}
			next = time.Now().Add(time.Second)
		}
	}
	return ctx.Err()
}
func capture(ctx context.Context, c Config, m Mode, start time.Time) ([]int16, error) {
	n := int(m.Seconds * 12000)
	// For the longer modes leave margin for decoding before the next slot.
	if m.Seconds >= 60 {
		n -= 24000
	}
	if m.Name == "MSK144" {
		n -= 7200
	}
	if m.Name == "FT8" {
		n = 164400
	}
	if m.Name == "FT4" {
		n = 74400
	}
	x := make([]int16, n)
	if e := waitUntil(ctx, start.Add(-500*time.Millisecond)); e != nil {
		return nil, e
	}
	s, e := openAudio("In", c.InputID, x)
	if e != nil {
		return nil, e
	}
	defer s.close()
	if e = s.buffer("AddBuffer"); e != nil {
		return nil, e
	}
	if e = waitUntil(ctx, start); e != nil {
		return nil, e
	}
	if time.Since(start) > 150*time.Millisecond {
		return nil, errf("错过接收时隙")
	}
	if e = s.op("Start"); e != nil {
		return nil, e
	}
	if e = s.wait(ctx, start.Add(m.period()+time.Second)); e != nil {
		return nil, e
	}
	if int(s.hdr.Recorded) != n*2 {
		return nil, errf("声卡采样不完整")
	}
	return x, nil
}

// Measure narrow-band energy in the last receive window. Skip bins near recent decodes.
func energy(x []int16, hz int) float64 {
	const samples = 1200
	if len(x) < samples*2 {
		return 0
	}
	k := 2 * cosine(hz)
	v := 0.
	for j := 0; j < 4; j++ {
		a, b := 0., 0.
		i := (len(x) - samples) * (j + 1) / 5
		for _, w := range x[i : i+samples] {
			a, b = float64(w)+k*a-b, a
		}
		v += max(0, a*a+b*b-k*a*b)
	}
	return v
}
