# HAM-AI Radio 1.1 · 构建与测试

本项目面向 Windows AMD64。发行包用 Go 1.27.4 windows/amd64 构建，应用只引用 Go 标准库。源码与二进制一起提供。HAM-AI 应用代码与改编的调制、信道编码代码适用 GPL-3.0-or-later。完整许可见 COPYING。无担保。附带组件保留原许可。

## 离线构建

解压后在本目录打开 Windows CMD。保留 src\engine.zip 的压缩形式。程序依靠 go:embed 内嵌运行文件与矩阵文本。无需联网获取 Go 模块。

~~~bat
cd src
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64
go vet ./...
go test -count=1 -v ./...
go build -buildvcs=false -trimpath -ldflags="-s -w" -o hamai.exe .
hamai.exe status
hamai.exe doctor
hamai.exe simulate FT8
hamai.exe simulate FT4
python -X utf8 ..\check_cli.py hamai.exe
~~~

最后一行可选，需 Python 3.12。测试使用临时目录和回环端口，检查含中文和空格的安装路径、STOP 锁、Dummy PTT、超时及控制管道断开、模拟 UDP 数据报和停发请求。测试时关闭其他 HAM-AI 实例。tests\verification.txt 记录发行文件的样本解码结果。可在源码包根目录执行 `python -X utf8 tests\verify.py src\hamai.exe` 复测预置的 WAV。测试文件均为合成数字通信信号。

- cmd_windows.go 调用 Windows 自带 cmd.exe 并输出本机状态。Start-HAM-AI.cmd 可以与构建出的 EXE 放到一起。
- main.go、core.go 负责 CLI、安装、配置和运行时展开。
- panel_windows.go、audio_windows.go 负责终端和 WinMM。operate.go 执行时隙调度、边界检查与音频窗口选择。
- radio.go 管理 rigctld 与独立守护进程。bridge.go 处理 UDP。
- ai.go、operator.go 实现候选台评分、模型接口、通联步骤和 ADIF。simulate.go 是独立演练。
- codec.go 通过进程调用 jt9、wsprd、ft8code。FT4 数据处理和 GFSK 波形生成参照 WSJT-X v3.0.2 的 lib/ft4、lib/ft8 实现，改变了语言、内存结构和调用方式。matrix.txt 来自该版的 ldpc_174_91_c_generator.f90 和 genft4.f90。

## 上游材料与替换方法

- [WSJT-X 3.0.2](https://github.com/WSJTX/wsjtx/releases/tag/v3.0.2) 的官方安装包 wsjtx-3.0.2-win64.exe 的 SHA-256 为 4d3a5ee72652abe4dc4d74b1e15ea4d96cb4af5b519d8d93139cf9a5e0ebe414。上游源码归档放在本目录，SHA-256 为 574aee4a36c58c4dfeda4f2d659e74542212d4d9c25bfc040feba47c9f2b15d7。WSJT-X 作者及贡献者见 engine.zip 的 AUTHORS、THANKS 及上游源码。
- [Hamlib d042479](https://github.com/Hamlib/Hamlib/tree/d042479) 为内置 rigctld 报告的构建提交。对应源码包随附。命令行程序和动态库使用各自的 GPL 和 LGPL 许可。
- 官方安装包的依赖包含 Qt5Core 5.15.19、FFTW、ICU、PCRE2、libusb、zstd、zlib、double-conversion 和 MinGW 运行库。许可文本放在 licenses 及 engine.zip 中。构建依赖可查上游源码 .github/workflows/build-windows.yml、[MSYS2 包源码](https://github.com/msys2/MINGW-packages)、[Qt 源码](https://code.qt.io/cgit/qt/qtbase.git/) 与 [FFTW 源码](https://www.fftw.org/download.html)。CTY 数据的许可见 cty.dat_copyright.txt。
- 可替换组件后重新构建。解压 src/engine.zip，将兼容的 EXE 或 DLL 替换后按扁平目录重新压缩，保留许可文本。使用上述 go build 命令重新嵌入。启动时程序核对并恢复内置文件，因此修改展开缓存无持久效果。
- 要从官方材料重做资源包，可用 7-Zip 将安装包解到本目录 ws/，解压上游源码到 wsjtx-3.0.2/。安装 Python 和提供 objdump 的 MinGW 后运行 `python src\bundle.py`，递归收集运行依赖并生成矩阵。确保 licenses/ 内的第三方许可一并保留。重新打包的时间戳与压缩方式可能使字节级摘要不同。

