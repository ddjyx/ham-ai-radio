package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const help = `HAM-AI  v1.1     Windows x64    /    WSJT-X 3.0.2    /    Hamlib

  hamai status                输出当前配置和 Windows 声卡数量
  hamai cmd                   进入 Windows 命令提示符，exit 退出
  hamai demo                  离线复古台面，空格换帧，Q 退出
  hamai install [目录]        安装到指定目录，默认 %LOCALAPPDATA%\HAM-AI
  hamai init                  创建 station.json 和内置组件目录
  hamai doctor                仅音频回环 + Hamlib Dummy 自检
  hamai simulate FT8|FT4      离线双向模拟，逐条编码、加噪和解码
  hamai modes                 模式及能力
  hamai rigs [关键词]         查询 Hamlib 型号编号
  hamai rig                   读取当前配置的 CAT 状态，不发射
  hamai devices               列出声卡编号和名称
  hamai audio IN OUT          将声卡编号和名称保存到配置，不启用收发
  hamai decode FT8 文件.wav   离线解码单个时隙
  hamai monitor [模式]        使用 InputID 接收，无 CAT 写操作
  hamai bridge wsjtx [端口]   监听本机 UDP，默认 2237，支持 jtdx
  hamai ai list               查看模型和密钥环境变量名
  hamai ai use 名称           设置模型，local 为离线评分
  hamai ai test               用两个虚拟台站测试模型
  hamai check                 检查发射配置、设备和时钟，不启动 CAT
  hamai auto --tx             按配置启用有时限的无人值守发射
  hamai stop                  请求同目录运行实例停发并锁定
  hamai reset-stop            清除停发锁，不会自动恢复运行
  hamai log                   显示 ADIF 日志统计
  hamai help                  本页

默认不连接电台。发射前需核实当地许可、天线匹配、硬件超时保护与功率。
建议终端至少 80×25，较小终端自动切换到文本日志。`
const modeText = `MODE     内置接收 / WAV      原生自动收发       桥接
FT8       15 s                CQ / 应答         UDP
FT4        7.5 s              CQ / 应答         UDP
JT4       60 s  A             --                UDP
JT65      60 s  A             --                UDP
JT9       60 s  A             --                UDP
Q65       60 s  A             --                UDP
FST4      60 s                --                UDP
FST4W    120 s                --                UDP
MSK144    15 s 整段解码       --                UDP
WSPR     120 s  wsprd         --                UDP
其他模式  --                  --                取决于外部程序输出
UDP 接收状态、Decode、WSPRDecode、Logged ADIF，可发送 Halt Tx 请求。
原生自动收发仅支持标准呼号和普通 QSO。`

func main() {
	if len(os.Args) == 4 && os.Args[1] == "_ptt_guard" {
		if watchdog(atoi(os.Args[2]), atoi(os.Args[3])) != nil {
			os.Exit(1)
		}
		return
	}
	restore := setupConsole()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	e := run(ctx, os.Args[1:])
	cancel()
	restore()
	if e != nil && !errors.Is(e, context.Canceled) {
		fmt.Fprintln(os.Stderr, "HAM-AI |", e)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	home = filepath.Dir(exe)
	cmd := "status"
	if len(args) == 0 && ownConsole() {
		cmd = "cmd"
	}
	if len(args) > 0 {
		cmd = strings.ToLower(args[0])
		args = args[1:]
	}
	switch cmd {
	case "help", "--help", "-h", "/?":
		print(help)
		return nil
	case "modes":
		print(modeText)
		return nil
	case "version", "--version":
		print("HAM-AI 1.1 windows/amd64  •  WSJT-X 3.0.2")
		return nil
	case "status":
		return showStatus()
	case "cmd":
		return launchCMD()
	case "demo":
		return display(ctx, defaults(), "DEMO · OFF", nil)
	case "install":
		return install(args)
	case "devices":
		devices()
		return nil
	case "stop":
		if e := os.WriteFile(path("STOP"), []byte("operator stop"), 0600); e != nil {
			return e
		}
		print("已写入停发锁。请核实实际电台已解除 PTT。")
		return nil
	case "reset-stop":
		if exists(path("STOP")) {
			return os.Remove(path("STOP"))
		}
		return nil
	case "auto":
		if len(args) != 1 || args[0] != "--tx" {
			return errf("未启用发射，请先查看 hamai help 和 hamai check")
		}
	case "audio", "init", "simulate", "doctor", "rigs", "rig", "decode", "monitor", "bridge", "check", "ai", "log":
	default:
		return errf("未知命令，请运行 hamai help")
	}
	c := defaults()
	var e error
	if cmd != "simulate" && cmd != "doctor" && cmd != "rigs" && cmd != "decode" {
		c, e = config()
		if e != nil {
			return e
		}
	}
	if cmd == "audio" {
		if len(args) != 2 {
			return errf("先用 devices 列出设备，再执行 audio 输入编号 输出编号")
		}
		c.InputID, e = strconv.Atoi(args[0])
		if e != nil {
			return e
		}
		c.OutputID, e = strconv.Atoi(args[1])
		if e != nil {
			return e
		}
		c.InputName, e = device("In", c.InputID)
		if e != nil {
			return e
		}
		c.OutputName, e = device("Out", c.OutputID)
		if e != nil {
			return e
		}
		if e = save(c); e != nil {
			return e
		}
		print("IN", c.InputID, c.InputName, "OUT", c.OutputID, c.OutputName)
		return nil
	}
	if cmd == "ai" {
		return aiCLI(ctx, c, args)
	}
	if cmd == "check" {
		if e = validate(c); e != nil {
			return e
		}
		if e = audioCheck(c, true); e != nil {
			return e
		}
		if exists(path("STOP")) {
			return errf("STOP 已锁定")
		}
		if e = clockCheck(c.TimeServer); e != nil {
			return e
		}
		print("配置、时钟和声卡名称通过。尚未接触 CAT 或测试射频。")
		return nil
	}
	if e = unpack(); e != nil {
		return e
	}
	switch cmd {
	case "init":
		print(path("station.json"))
		print(engine)
		return nil
	case "simulate":
		return simulate(ctx, args)
	case "doctor":
		print("离线自检  /  不连接真实设备")
		for _, m := range modes[:2] {
			if e = loopback(ctx, m, "CQ K1ABC FN42"); e != nil {
				return e
			}
		}
		b, err := newBook()
		if err != nil {
			return err
		}
		print("PASS CTY", len(b.prefix), "前缀")
		if e = dummy(ctx); e != nil {
			return e
		}
		print("PASS 本地自检完成。真实声卡、CAT 机型和在线模型未测试。")
		return nil
	case "rigs":
		out, e := command(ctx, "rigctl-wsjtx", "-l").CombinedOutput()
		if e != nil {
			return e
		}
		filter := norm(strings.Join(args, " "))
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(norm(line), filter) {
				print(strings.TrimSpace(line))
			}
		}
		return nil
	case "rig":
		r, e := openRig(ctx, c)
		if e != nil {
			return e
		}
		defer r.close()
		for _, query := range []string{"f", "m", "s", "t", "l RFPOWER"} {
			v, e := r.query(query)
			if e != nil {
				return e
			}
			print(query, "=", v)
		}
		return nil
	case "decode":
		if len(args) < 2 || len(args) > 3 {
			return errf("decode FT8 file.wav | decode WSPR file.wav [DialHz]")
		}
		m := lookup(args[0])
		if m.Name == "" {
			return errf("请用 modes 查看支持的模式")
		}
		x, e := readWave(args[1])
		if e != nil {
			return e
		}
		dial := 0
		if len(args) == 3 {
			dial, e = strconv.Atoi(args[2])
			if e != nil || dial <= 0 || m.Name != "WSPR" {
				return errf("可选第三项仅用于 WSPR 拨盘频率 (Hz)")
			}
		}
		if m.Name == "WSPR" && dial == 0 {
			print("未指定拨盘频率，MHz 列为相对偏移。")
		}
		out, e := decode(ctx, m, x, time.Now(), dial)
		if e != nil {
			return e
		}
		print(out)
		return nil
	case "log":
		b, e := newBook()
		if e != nil {
			return e
		}
		print(sf("%d 条记录 / %d 个呼号 / %d 个 DXCC 实体（估计）", b.count, len(b.worked), len(b.entities)))
		print(home)
		return nil
	}
	if exists(path("STOP")) {
		return errf("已锁定。确认电台安全后执行 hamai reset-stop")
	}
	nm, _ := syscall.UTF16PtrFromString(`Local\HamAiRadio_Run_v1`)
	h, _, why := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(nm)))
	if h == 0 || why == syscall.Errno(183) {
		return errf("已有运行实例或无法取得台站锁")
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	if cmd == "bridge" {
		if len(args) < 1 || len(args) > 2 || !strings.EqualFold(args[0], "wsjtx") && !strings.EqualFold(args[0], "jtdx") {
			return errf("bridge wsjtx|jtdx [端口]")
		}
		port := 2237
		if len(args) == 2 {
			port, _ = strconv.Atoi(args[1])
		}
		return display(ctx, c, norm(args[0])+" UDP", func(ctx context.Context) error { return bridge(ctx, c, port) })
	}
	title := "RX ONLY"
	if cmd == "monitor" && len(args) > 0 {
		c.Mode = norm(args[0])
	}
	if cmd == "auto" {
		title = "AUTO / RF"
	}
	return display(ctx, c, title, func(ctx context.Context) error { return watch(ctx, c, cmd == "auto") })
}
