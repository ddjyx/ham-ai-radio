package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Rig struct {
	port   int
	daemon *exec.Cmd
	conn   net.Conn
	rd     *bufio.Reader
	mutex  sync.Mutex
}

func addr(port int) string { return sf("127.0.0.1:%d", port) }
func dialRig(port int) (*Rig, error) {
	conn, e := net.DialTimeout("tcp4", addr(port), 500*time.Millisecond)
	if e != nil {
		return nil, e
	}
	return &Rig{conn: conn, rd: bufio.NewReader(conn), port: port}, nil
}
func openRig(ctx context.Context, c Config) (*Rig, error) {
	if c.RigPort < 1024 || c.RigPort > 65535 || c.RigModel < 1 {
		return nil, errf("RigPort / RigModel 无效")
	}
	if c.RigModel == 2 {
		return dialRig(c.RigPort)
	}
	l, e := net.Listen("tcp4", addr(c.RigPort))
	if e != nil {
		return nil, errf("Hamlib 端口占用或不可用 %w", e)
	}
	l.Close()
	args := []string{"-m", strconv.Itoa(c.RigModel), "-T", "127.0.0.1", "-t", strconv.Itoa(c.RigPort)}
	if c.RigModel != 1 {
		if !regexp.MustCompile(`(?i)^COM[1-9][0-9]{0,2}$`).MatchString(c.Serial) || c.Baud <= 0 {
			return nil, errf("请配置 Serial 如 COM4 和 Baud")
		}
		args = append(args, "-r", c.Serial, "-s", strconv.Itoa(c.Baud))
	}
	cmd := command(context.Background(), "rigctld-wsjtx", args...)
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for i := 0; i < 50; i++ {
		select {
		case e = <-done:
			return nil, errf("rigctld 无法启动 %v，请核对型号、端口和波特率", e)
		case <-ctx.Done():
			cmd.Process.Kill()
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if r, er := dialRig(c.RigPort); er == nil {
			r.daemon = cmd
			return r, nil
		}
	}
	cmd.Process.Kill()
	return nil, errf("rigctld 无响应")
}
func (r *Rig) close() {
	if r.conn != nil {
		r.conn.Close()
	}
	if r.daemon != nil {
		r.daemon.Process.Kill()
	}
}
func (r *Rig) query(cmd string) (string, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.conn == nil {
		return "", errf("CAT 已断开")
	}
	r.conn.SetDeadline(time.Now().Add(850 * time.Millisecond))
	fail := func(e error) (string, error) { r.conn.Close(); r.conn = nil; return "", errf("CAT %s %w", cmd, e) }
	if _, e := fmt.Fprintf(r.conn, "+%s\n", cmd); e != nil {
		return fail(e)
	}
	var values []string
	for i := 0; i < 30; i++ {
		s, e := r.rd.ReadString('\n')
		if e != nil {
			return fail(e)
		}
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "RPRT ") {
			if s != "RPRT 0" {
				return "", errf("Hamlib %s %s", cmd, s)
			}
			if len(values) == 0 {
				return "", nil
			}
			return values[0], nil
		}
		if i == 0 || s == "" {
			continue
		}
		if _, v, ok := strings.Cut(s, ": "); ok {
			s = v
		}
		values = append(values, s)
	}
	return fail(errf("响应不完整"))
}
func (r *Rig) check(k, want string) error {
	got, e := r.query(k)
	if e != nil {
		return e
	}
	if got != want {
		return errf("CAT %s 应为 %s，读回 %s", k, want, got)
	}
	return nil
}
func (r *Rig) set(cmd string) error { _, e := r.query(cmd); return e }
func (r *Rig) off() error {
	if e := r.set("T 0"); e == nil {
		if e = r.check("t", "0"); e == nil {
			return nil
		}
	}
	// Retry on an independent connection if the control socket failed.
	return stopPort(r.port)
}
func stopPort(port int) error {
	var e error
	for i := 0; i < 3; i++ {
		var x *Rig
		x, e = dialRig(port)
		if e == nil {
			e = x.set("T 0")
			if e == nil {
				e = x.check("t", "0")
			}
			x.close()
			if e == nil {
				return nil
			}
		}
	}
	return errf("无法确认已松开 PTT，请立即检查电台！ %v", e)
}
func (r *Rig) verify(c Config, b Band) error {
	for _, p := range [][2]string{{"t", "0"}, {"s", "0"}, {"f", strconv.Itoa(b.DialHz)}, {"m", c.RigMode}} {
		if e := r.check(p[0], p[1]); e != nil {
			return e
		}
	}
	p, e := r.query("l RFPOWER")
	if e != nil {
		return e
	}
	v, err := strconv.ParseFloat(p, 64)
	if err != nil || !(v > 0 && v <= 1) {
		return errf("RFPOWER 读回异常")
	}
	mw, e := r.query(sf("2 %.6f %d %s", v, b.DialHz, c.RigMode))
	if e != nil {
		return e
	}
	n := atoi(mw)
	if n <= 0 || n > c.LimitW*1000 || n > c.PowerW*1000+100 {
		return errf("功率换算超限或不可用 %s mW", mw)
	}
	return nil
}
func (r *Rig) tune(c Config, b Band) error {
	if e := r.check("t", "0"); e != nil {
		return e
	}
	if e := r.check("s", "0"); e != nil {
		return e
	}
	if e := r.set(sf("F %d", b.DialHz)); e != nil {
		return e
	}
	if e := r.set("M " + c.RigMode + " 0"); e != nil {
		return e
	}
	p, e := r.query(sf("4 %d %d %s", c.PowerW*1000, b.DialHz, c.RigMode))
	if e != nil {
		return e
	}
	v, err := strconv.ParseFloat(p, 64)
	if err != nil || !(v > 0 && v <= 1) || math.IsNaN(v) {
		return errf("此型号不支持可靠的功率换算")
	}
	if e = r.set(sf("L RFPOWER %.6f", v)); e != nil {
		return e
	}
	time.Sleep(120 * time.Millisecond)
	return r.verify(c, b)
}
func dummy(ctx context.Context) error {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	p := l.Addr().(*net.TCPAddr).Port
	l.Close()
	c := defaults()
	c.RigPort = p
	c.PowerW = 5
	c.LimitW = 5
	r, e := openRig(ctx, c)
	if e != nil {
		return e
	}
	defer r.close()
	if e = r.tune(c, Band{DialHz: 14074000}); e != nil {
		return e
	}
	if e = r.set("T 1"); e != nil {
		return e
	}
	e = r.check("t", "1")
	if x := r.off(); x != nil {
		return x
	}
	if e != nil {
		return e
	}
	print("PASS Hamlib Dummy | 14.074 MHz · PKTUSB · 5 W · PTT 0 → 1 → 0")
	return nil
}

// The child has an independent deadline and receives EOF if its controller dies.
func watchdog(port, ms int) error {
	if port < 1024 || port > 65535 || ms < 1000 || ms > 14500 {
		return errf("watchdog 参数错误")
	}
	fmt.Println("READY")
	ch := make(chan bool, 1)
	go func() { var v [1]byte; _, e := io.ReadFull(os.Stdin, v[:]); ch <- e == nil && v[0] == 'K' }()
	select {
	case done := <-ch:
		if done {
			return nil
		}
	case <-time.After(time.Duration(ms) * time.Millisecond):
	}
	if e := stopPort(port); e != nil {
		return e
	}
	return errf("PTT 超时或主进程连接中断")
}
func guard(port int, m Mode) (func(bool) error, error) {
	ms := 14100
	if m.Name == "FT4" {
		ms = 6300
	}
	cmd := exec.Command(exe, "_ptt_guard", strconv.Itoa(port), strconv.Itoa(ms))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x200, HideWindow: true}
	input, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	rd := bufio.NewReader(out)
	s, e := rd.ReadString('\n')
	if e != nil || strings.TrimSpace(s) != "READY" {
		input.Close()
		cmd.Wait()
		return nil, errf("PTT 看门狗未就绪")
	}
	return func(ok bool) error {
		if ok {
			input.Write([]byte{'K'})
		}
		input.Close()
		return cmd.Wait()
	}, nil
}
