package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Only a standalone, interactive console should start a persistent shell.
// An existing cmd.exe, a redirected command and a scheduled job must return.
func ownConsole() bool {
	var mode uint32
	for _, file := range []*os.File{os.Stdin, os.Stdout} {
		if win("GetConsoleMode", file.Fd(), uintptr(unsafe.Pointer(&mode))) == 0 {
			return false
		}
	}
	var ids [4]uint32
	return win("GetConsoleProcessList", uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids))) == 1
}
func launchCMD() error {
	// Use the system binary. No station, path or user text is interpolated in /K.
	shell := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	shell.Dir = home
	shell.Stdin = os.Stdin
	shell.Stdout = os.Stdout
	shell.Stderr = os.Stderr
	shell.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /D /V:OFF /K "title HAM-AI Radio 1.1 - CMD & color 0A & prompt [HAM-AI] $P$G$S & .\hamai.exe status"`}
	return shell.Run()
}
func showStatus() error {
	c := defaults()
	cfg := path("station.json")
	saved := exists(cfg)
	if saved {
		v, e := config()
		if e != nil {
			return e
		}
		c = v
	}
	call := c.Call
	if call == "" {
		call = "未设置"
	}
	grid := c.Grid
	if grid == "" {
		grid = "未设置"
	}
	model := c.Provider
	if model == "local" {
		model = "local (离线规则)"
	}
	radio := sf("Hamlib #%d  %s", c.RigModel, clean(c.Serial))
	if c.RigModel == 1 {
		radio = "未配置真实型号 (Hamlib Dummy)"
	} else if c.RigModel == 2 {
		radio = "rigctld " + addr(c.RigPort)
	}
	print("====================================================================")
	print("  HAM-AI RADIO   1.1   |   WINDOWS CMD   |   UTC", stamp())
	print("====================================================================")
	print("  MODE ", clean(c.Mode), "  CALL ", clean(call), "  GRID ", clean(grid))
	print("  CAT  ", radio)
	print("  AI   ", clean(model))
	print(sf("  AUDIO   Windows 输入 %d 个   输出 %d 个", api("waveInGetNumDevs"), api("waveOutGetNumDevs")))
	print("  状态查询未打开电台或声卡，未启动发射。")
	if exists(path("STOP")) {
		print("  STOP    已锁定")
	}
	if saved {
		print("  配置   ", cfg)
	} else {
		print("  首次使用可运行 hamai init 创建 station.json。")
	}
	print("--------------------------------------------------------------------")
	print("  hamai devices       列出声卡      hamai rigs 7300    查找机型")
	print("  hamai ai list       查看模型      hamai modes        查看模式")
	print("  hamai monitor FT8   开始接收      hamai help         全部命令")
	print("  hamai doctor        离线自检      hamai stop         请求停发")
	print("--------------------------------------------------------------------")
	return nil
}
