package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"
)

const (
	green = "\x1b[38;5;83m"
	mint  = "\x1b[38;5;158m"
	amber = "\x1b[38;5;220m"
	dim   = "\x1b[38;5;35m"
	red   = "\x1b[38;5;203m"
	bg    = "\x1b[48;5;16m"
	reset = "\x1b[0m"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")

func win(n string, a ...uintptr) uintptr { r, _, _ := kernel.NewProc(n).Call(a...); return r }

type point struct{ X, Y int16 }
type info struct {
	Size, Cur                point
	Attr                     uint16
	Left, Top, Right, Bottom int16
	Max                      point
}

var tty bool

func setupConsole() func() {
	var mode uint32
	out := os.Stdout.Fd()
	if win("GetConsoleMode", out, uintptr(unsafe.Pointer(&mode))) == 0 {
		return func() {}
	}
	oldCP := win("GetConsoleOutputCP")
	win("SetConsoleOutputCP", 65001)
	var size info
	win("GetConsoleScreenBufferInfo", out, uintptr(unsafe.Pointer(&size)))
	tty = win("SetConsoleMode", out, uintptr(mode|4)) != 0 && size.Right-size.Left+1 >= 77 && size.Bottom-size.Top+1 >= 24
	return func() {
		if tty {
			fmt.Print(reset, "\x1b[?25h")
		}
		win("SetConsoleMode", out, uintptr(mode))
		if oldCP != 0 {
			win("SetConsoleOutputCP", oldCP)
		}
	}
}
func keyReader(ctx context.Context, keys chan<- uint16) {
	in := os.Stdin.Fd()
	var im uint32
	if win("GetConsoleMode", in, uintptr(unsafe.Pointer(&im))) == 0 {
		return
	}
	type input struct {
		Kind, Pad               uint16
		Down                    uint32
		Repeat, Key, Scan, Char uint16
		Control                 uint32
	}
	for ctx.Err() == nil {
		var n uint32
		if win("GetNumberOfConsoleInputEvents", in, uintptr(unsafe.Pointer(&n))) == 0 {
			return
		}
		if n == 0 {
			time.Sleep(40 * time.Millisecond)
			continue
		}
		var rec input
		if win("ReadConsoleInputW", in, uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&n))) == 0 {
			return
		}
		if rec.Kind == 1 && rec.Down != 0 {
			select {
			case keys <- rec.Key:
			default:
			}
		}
	}
}
func fit(s string, n int) string {
	var b strings.Builder
	w := 0
	for _, r := range clean(s) {
		k := 1
		if unicode.Is(unicode.Han, r) || r >= 0x3000 && r <= 0x9fff || r >= 0xff01 && r <= 0xff60 || r > 0xffff {
			k = 2
		}
		if w+k > n {
			break
		}
		w += k
		b.WriteRune(r)
	}
	return b.String() + strings.Repeat(" ", n-w)
}

var digits = map[rune][3]string{
	'0': {"┌─┐", "│ │", "└─┘"}, '1': {" ┐ ", " │ ", " ┴ "}, '2': {"╶─┐", "┌─┘", "└─╴"}, '3': {"╶─┐", " ─┤", "╶─┘"},
	'4': {"╷ ╷", "└─┤", "  ╵"}, '5': {"┌─╴", "└─┐", "╶─┘"}, '6': {"┌─╴", "├─┐", "└─┘"}, '7': {"╶─┐", "  │", "  ╵"},
	'8': {"┌─┐", "├─┤", "└─┘"}, '9': {"┌─┐", "└─┤", "╶─┘"}, '.': {" ", " ", "▪"}, '-': {"   ", "───", "   "},
}

func freqText(n int) string {
	if n <= 0 {
		return "--.---.---"
	}
	return sf("%02d.%03d.%03d", n/1000000, n/1000%1000, n%1000)
}

type panel struct {
	title, mode, provider, call, grid string
	dial, count, dxcc                 int
	tx, help                          bool
	activity                          []RX
	lines                             []string
}

var screen *panel
var uiLock sync.Mutex

func uiRadio(hz int, mode string, tx bool) {
	uiLock.Lock()
	defer uiLock.Unlock()
	if screen != nil {
		screen.dial = hz
		screen.mode = clean(mode)
		screen.tx = tx
	}
}
func uiActivity(r []RX, appendData bool) {
	uiLock.Lock()
	defer uiLock.Unlock()
	if screen != nil {
		if !appendData {
			screen.activity = nil
		}
		screen.activity = append(screen.activity, r...)
		if len(screen.activity) > 60 {
			screen.activity = screen.activity[len(screen.activity)-60:]
		}
	}
}
func uiLine(s string) bool {
	uiLock.Lock()
	defer uiLock.Unlock()
	if screen == nil {
		return false
	}
	screen.lines = append(screen.lines, s)
	if len(screen.lines) > 4 {
		screen.lines = screen.lines[1:]
	}
	return true
}
func (p panel) frame(color bool) string {
	var b strings.Builder
	wr := func(c, s string) {
		if color {
			b.WriteString(c)
		}
		b.WriteString(s)
	}
	line := func() {
		if color {
			b.WriteString(reset)
		}
		b.WriteString("\r\n")
	}
	bar := func(l, txt, r string) {
		wr(dim+bg, l)
		wr(green+bg, txt)
		wr(dim+bg, strings.Repeat("═", 74-len([]rune(txt)))+r)
		line()
	}
	row := func(c, s string) { wr(dim+bg, "║ "); wr(c+bg, fit(s, 72)); wr(dim+bg, " ║"); line() }
	bar("╔", "═ HAM-AI  /  DIGITAL TRANSCEIVER  ═", "╗")
	st, light := "● RX", green
	if p.tx {
		st, light = "● TX", red
	}
	call := p.call
	if call == "" {
		call = "------"
	}
	row(mint, sf("%-12s  %-9s  %-6s    %-14s       UTC  %s", p.title, call, p.grid, p.mode, stamp()))
	bar("╠", "", "╣")
	right := []string{"VFO  A   /   Hz", st + "    " + p.mode, "AI   " + p.provider}
	for i := 0; i < 3; i++ {
		s := ""
		for _, r := range freqText(p.dial) {
			s += digits[r][i] + " "
		}
		wr(dim+bg, "║   ")
		wr(amber+bg, fit(s, 42))
		col := mint
		if i == 1 {
			col = light
		}
		wr(col+bg, fit(right[i], 27))
		wr(dim+bg, " ║")
		line()
	}
	best := -99
	for _, a := range p.activity {
		best = max(best, a.SNR)
	}
	v := " --"
	n := 0
	if best > -99 {
		n = max(0, min(24, (best+30)*24/40))
		v = sf("%+3d", best)
	}
	row(green, sf("PEAK  %s dB  %s%s     QSO %04d    DXCC %03d", v, strings.Repeat("█", n), strings.Repeat("░", 24-n), p.count, p.dxcc))
	bar("╠", "═ BAND ACTIVITY  ", "╣")
	row(dim, "  dB    DT      Hz      MESSAGE")
	for i := 0; i < 5; i++ {
		s := ""
		col := mint
		j := max(0, len(p.activity)-5) + i
		if j < len(p.activity) {
			r := p.activity[j]
			s = sf("%+4d   %4.1f    %4d     %s", r.SNR, r.DT, r.Hz, r.Text)
			if strings.HasPrefix(r.Text, "CQ ") {
				col = green
			}
		}
		row(col, s)
	}
	bar("╠", "═ OPERATOR  ", "╣")
	msg := p.lines
	if p.help {
		msg = []string{"命令行  hamai devices   /   rigs   /   modes   /   doctor", "配置    station.json    切换模型  hamai ai use NAME", "监听    hamai monitor   或   hamai bridge wsjtx 2237", "停发    ESC 或 hamai stop     F1 返回"}
	}
	for i := 0; i < 4; i++ {
		s := ""
		if i < len(msg) {
			s = msg[i]
		}
		col := mint
		if strings.Contains(s, "TX ") {
			col = amber
		}
		row(col, s)
	}
	bar("╠", "", "╣")
	if p.title == "DEMO · OFF" {
		row(amber, "[F1] 帮助    [SPACE] 下一帧    [P] 暂停    [Q] 退出    离线演示")
	} else {
		row(amber, "[F1] 帮助    [ESC] 紧急停发     [CTRL+C] 退出     HAM-AI   v1.1")
	}
	bar("╚", "", "╝")
	return b.String()
}
func draw() {
	uiLock.Lock()
	defer uiLock.Unlock()
	if screen != nil {
		fmt.Print("\x1b[H" + strings.TrimSuffix(screen.frame(true), "\r\n"))
	}
}
func demoFrame(idx int) panel {
	p := panel{title: "DEMO · OFF", mode: "FT8", provider: "local", call: "W9XYZ", grid: "EN37", dial: 14074000, count: 128, dxcc: 36,
		activity: []RX{{-7, .1, 1240, "CQ JA1ABC PM95"}, {-16, .2, 1860, "CQ DL1ABC JO62"}, {-11, 0, 2210, "CQ VK2ABC QF56"}, {-3, .1, 750, "CQ K1ABC FN42"}}}
	frames := []string{"RX  正在分析 CQ、网格距离与历史记录", "TX  DL1ABC W9XYZ EN37", "RX  W9XYZ DL1ABC -09", "TX  DL1ABC W9XYZ R-16", "RX  W9XYZ DL1ABC RR73", "TX  DL1ABC W9XYZ 73", "LOG  模拟通联结束，未写入真实日志"}
	p.tx = idx%2 == 1
	if idx == 6 {
		p.count++
		p.dxcc++
	}
	p.lines = []string{"模拟台站  /  不访问声卡、电台或在线模型", propagation(p.activity, p.grid), "优先目标  DL1ABC   Germany   ·   新 DXCC 实体", frames[idx]}
	return p
}
func display(ctx context.Context, c Config, title string, job func(context.Context) error) error {
	demo := title == "DEMO · OFF"
	if demo && !tty {
		fmt.Print(demoFrame(0).frame(false))
		return nil
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	in := os.Stdin.Fd()
	var im uint32
	if win("GetConsoleMode", in, uintptr(unsafe.Pointer(&im))) != 0 {
		win("SetConsoleMode", in, uintptr((im|0x80)&^0x40))
		defer win("SetConsoleMode", in, uintptr(im))
	}
	keys := make(chan uint16, 16)
	go keyReader(ctx, keys)
	if tty {
		p := panel{title: title, call: c.Call, grid: c.Grid, mode: c.Mode, provider: c.Provider}
		if demo {
			p = demoFrame(0)
		}
		uiLock.Lock()
		screen = &p
		uiLock.Unlock()
		fmt.Print("\x1b[?1049h\x1b[?25l\x1b[2J")
		draw()
		defer func() { uiLock.Lock(); screen = nil; uiLock.Unlock(); fmt.Print(reset, "\x1b[?25h\x1b[?1049l") }()
	}
	done := make(chan error, 1)
	if !demo {
		go func() { done <- job(ctx) }()
	}
	tick := time.NewTicker(180 * time.Millisecond)
	defer tick.Stop()
	i := 0
	paused := false
	start := time.Now()
	next := func() {
		i = (i + 1) % 7
		uiLock.Lock()
		p := demoFrame(i)
		screen = &p
		uiLock.Unlock()
		start = time.Now()
	}
	for {
		select {
		case e := <-done:
			return e
		case <-ctx.Done():
			if demo {
				return nil
			}
			return <-done
		case k := <-keys:
			if k == 27 || demo && k == 'Q' {
				if !demo {
					os.WriteFile(path("STOP"), []byte("ESC"), 0600)
				}
				stop()
			}
			if tty && k == 112 {
				uiLock.Lock()
				screen.help = !screen.help
				uiLock.Unlock()
			}
			if demo && k == 32 {
				next()
			}
			if demo && k == 'P' {
				paused = !paused
			}
		case <-tick.C:
			if !demo && exists(path("STOP")) {
				stop()
			}
			if demo && !paused && !screen.help && time.Since(start) > 3*time.Second {
				next()
			}
			if tty {
				draw()
			}
		}
	}
}
