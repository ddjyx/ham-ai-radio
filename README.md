# HAM-AI Radio

面向 Windows x64 的业余无线电命令行工具。在 Windows CMD 中查看声卡、查询 Hamlib 电台型号、解码弱信号和管理 FT8、FT4 标准通联。复古电台演示可单独运行。

## 从源码启动

安装 Go 1.23 或更高版本，在仓库根目录打开 CMD。仓库已包含构建需要的解码组件。

```bat
cd src
set CGO_ENABLED=0
go build -buildvcs=false -trimpath -ldflags="-s -w" -o ..\hamai.exe .
cd ..
hamai.exe status
hamai.exe doctor
hamai.exe cmd
```

也可在构建后双击 `Start-HAM-AI.cmd`。输入 `hamai help` 查看全部命令，输入 `exit` 退出 CMD。程序在 EXE 所在目录保存配置和日志。

| 需要做什么 | 命令 |
| --- | --- |
| 查看 Windows 音频设备 | `hamai devices` |
| 查询 Hamlib 机型 | `hamai rigs 7300` |
| 离线验证 FT8 通联流程 | `hamai simulate FT8` |
| 解码仓库内的合成样本 | `hamai decode FT8 tests\000000_000001.wav` |
| 查看模型配置 | `hamai ai list` |
| 查看模式及收发能力 | `hamai modes` |
| 查看复古台面演示 | `hamai demo` |

## 功能与限制

- 内置 WSJT-X 3.0.2 组件，支持 FT8、FT4、JT4、JT65、JT9、Q65、FST4、FST4W、MSK144 和 WSPR 解码。原生自动通联限于 FT8 和 FT4 的标准交换。
- 通过 Hamlib 控制电台，也可通过本机 UDP 接收 WSJT-X 或 JTDX 发来的解码、状态和 ADIF 记录。
- 默认按离线规则选台，可配置本地或在线模型。密钥通过环境变量读取。使用在线服务前，请核对候选呼号、网格和信号信息的发送范围。

**首次启动不会发射。** 实机使用前请确认当地许可和无人值守条件，用假负载验证音频路由、功率及 PTT 释放，并配置独立硬件超时保护。离线样本和 Hamlib Dummy 测试不能验证实际射频链路。

## 文档与许可

[中文使用手册](使用手册.md) · [构建与测试](BUILD.md) · [样本测试记录](tests/verification.txt)

应用代码采用 [GPL-3.0-or-later](COPYING)。第三方组件保留[各自的许可](licenses/)。仓库附有对应的 WSJT-X 和 Hamlib 上游源码归档。
