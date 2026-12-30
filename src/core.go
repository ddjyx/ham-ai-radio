// HAM-AI Radio. GPL-3.0-or-later. Windows amd64.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed engine.zip
var payload []byte
var home, engine string
var exe, _ = os.Executable()
var errf = fmt.Errorf
var print = fmt.Println
var sf = fmt.Sprintf

func path(s string) string { return filepath.Join(home, s) }
func tool(s string) string { return filepath.Join(engine, s+".exe") }
func atoi(s string) int    { n, _ := strconv.Atoi(s); return n }

func norm(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }
func exists(p string) bool { _, e := os.Stat(p); return e == nil }
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == 0x9b {
			return ' '
		}
		return r
	}, s)
}
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, tool(name), args...)
	cmd.Dir = engine
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}
func atomicFile(p string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(p), ".writing-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	if x := f.Close(); e == nil {
		e = x
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), p)
}
func unpack() error {
	r, e := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if e != nil {
		return e
	}
	engine = path(sf("engine-3.0.2-%x", sha256.Sum256(payload))[:22])
	if e = os.MkdirAll(engine, 0700); e != nil {
		return e
	}
	for _, f := range r.File {
		p := filepath.Join(engine, filepath.Base(f.Name))
		rd, e := f.Open()
		if e != nil {
			return e
		}
		data, e := io.ReadAll(rd)
		rd.Close()
		if e != nil {
			return e
		}
		if b, e := os.ReadFile(p); e == nil && bytes.Equal(data, b) {
			continue
		}
		if e = atomicFile(p, data); e != nil {
			return e
		}
	}
	return nil
}

type Model struct{ URL, Name, KeyEnv string }
type Band struct{ DialHz, LowHz, HighHz int }
type Config struct {
	Call, Grid, Region, Mode                                             string
	InputID, OutputID                                                    int
	InputName, OutputName                                                string
	RigModel                                                             int
	Serial                                                               string
	Baud                                                                 int
	RigPort                                                              int
	RigMode                                                              string
	Allowed                                                              []Band
	PowerW, LimitW, Minutes, MaxTransmissions, SlotsPerBand              int
	TXAudioPercent                                                       int
	UTCStart, UTCEnd, TimeServer                                         string
	AutoCQ, AnswerCQ, SkipWorked, NewDXCC, PreferDX, AutoBand, FindClear bool
	Preferred                                                            []string
	Retries                                                              int
	Provider                                                             string
	Models                                                               map[string]Model
}

func defaults() Config {
	return Config{
		Mode: "FT8", InputID: -1, OutputID: -1, RigModel: 1, RigPort: 15463, Baud: 19200, RigMode: "PKTUSB",
		Allowed: []Band{}, Minutes: 30, MaxTransmissions: 40, SlotsPerBand: 16, TXAudioPercent: 5, UTCStart: "00:00", UTCEnd: "24:00", TimeServer: "time.windows.com",
		AutoCQ: true, AnswerCQ: true, SkipWorked: true, NewDXCC: true, PreferDX: true, AutoBand: true, FindClear: true, Retries: 2, Preferred: []string{},
		Provider: "local", Models: map[string]Model{
			"ollama":   {"http://127.0.0.1:11434/v1/chat/completions", "qwen2.5:7b", ""},
			"deepseek": {"https://api.deepseek.com/chat/completions", "deepseek-chat", "DEEPSEEK_API_KEY"},
			"openai":   {"https://api.openai.com/v1/chat/completions", "gpt-4.1-mini", "OPENAI_API_KEY"},
			"qwen":     {"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions", "qwen-plus", "DASHSCOPE_API_KEY"},
			"gemini":   {"https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", "gemini-2.5-flash", "GEMINI_API_KEY"},
			"claude":   {"https://api.anthropic.com/v1/messages", "claude-sonnet-4-5", "ANTHROPIC_API_KEY"},
			"custom":   {"", "", "HAMAI_API_KEY"},
		}}
}
func save(c Config) error {
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	return atomicFile(path("station.json"), append(b, '\n'))
}
func config() (Config, error) {
	var c Config
	b, e := os.ReadFile(path("station.json"))
	if os.IsNotExist(e) {
		c = defaults()
		return c, save(c)
	}
	if e != nil {
		return c, e
	}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(b, []byte{239, 187, 191})))
	d.DisallowUnknownFields()
	e = d.Decode(&c)
	if e != nil {
		return c, errf("station.json | %w", e)
	}
	if d.Decode(new(any)) != io.EOF {
		return c, errors.New("station.json 末尾格式错误")
	}
	c.Call = norm(c.Call)
	c.Grid = norm(c.Grid)
	c.Mode = norm(c.Mode)
	return c, nil
}
func install(args []string) error {
	dst := filepath.Join(os.Getenv("LOCALAPPDATA"), "HAM-AI")
	if len(args) > 0 {
		dst = args[0]
	}
	p, e := filepath.Abs(dst)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(p, 0700); e != nil {
		return e
	}
	target := filepath.Join(p, "hamai.exe")
	if !strings.EqualFold(target, exe) {
		data, e := os.ReadFile(exe)
		if e != nil {
			return e
		}
		if exists(target) {
			old, _ := os.ReadFile(target)
			if !bytes.Equal(old, data) {
				return errf("%s 已存在，请指定一个新目录。", target)
			}
		} else if e = atomicFile(target, data); e != nil {
			return e
		}
	}
	home = p
	if _, e = config(); e != nil {
		return e
	}
	if e = unpack(); e != nil {
		return e
	}
	print("安装完成，无需管理员权限。启动命令")
	print(sf(" \"%s\" cmd", target))
	return nil
}
func waitUntil(ctx context.Context, t time.Time) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(t)):
		return nil
	}
}
func stamp() string { return time.Now().UTC().Format("15:04:05") }
func event(s string, a ...any) {
	msg := stamp() + "  " + clean(sf(s, a...))
	if !uiLine(msg) {
		print(msg)
	}
	f, e := os.OpenFile(path(time.Now().UTC().Format("20060102")+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if e == nil {
		fmt.Fprintln(f, msg)
		f.Close()
	}
}
