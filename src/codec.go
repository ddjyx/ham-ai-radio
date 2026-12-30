package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// WSJT-X v3.0.2 lib/ft8/ldpc_174_91_c_generator.f90, lib/ft4/genft4.f90.
//
//go:embed matrix.txt
var constants string

type Mode struct {
	Name, Flag string
	Seconds    float64
}

var modes = []Mode{{"FT8", "-8", 15}, {"FT4", "-5", 7.5}, {"JT4", "-4", 60}, {"JT65", "-6", 60}, {"JT9", "-9", 60}, {"Q65", "-3", 60}, {"FST4", "-7", 60}, {"FST4W", "-W", 120}, {"MSK144", "-k", 15}, {"WSPR", "wsprd", 120}}

func lookup(s string) Mode {
	for _, m := range modes {
		if m.Name == norm(s) {
			return m
		}
	}
	return Mode{}
}
func (m Mode) period() time.Duration { return time.Duration(m.Seconds * 1e9) }
func (m Mode) tx() bool              { return m.Name == "FT8" || m.Name == "FT4" }
func (m Mode) offset() int {
	if m.Name == "FT4" {
		return 5424
	}
	return 6000
}
func (m Mode) width() int {
	if m.Name == "FT4" {
		return 90
	}
	return 55
}

var le = binary.LittleEndian

func wave(pcm []int16) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	put := func(v any) { binary.Write(&b, le, v) }
	put(uint32(36 + len(pcm)*2))
	b.WriteString("WAVEfmt ")
	put(uint32(16))
	put(uint16(1))
	put(uint16(1))
	put(uint32(12000))
	put(uint32(24000))
	put(uint16(2))
	put(uint16(16))
	b.WriteString("data")
	put(uint32(len(pcm) * 2))
	put(pcm)
	return b.Bytes()
}
func readWave(p string) ([]int16, error) {
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || info.Size() > 256<<20 {
		return nil, errf("WAV 超出 256 MiB")
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errf("需要 PCM WAV")
	}
	ch, rate := 0, 0
	for i := 12; i+8 <= len(b); {
		id := string(b[i : i+4])
		n := int(le.Uint32(b[i+4:]))
		i += 8
		if i+n > len(b) {
			break
		}
		if id == "fmt " && n >= 16 {
			ch = int(le.Uint16(b[i+2:]))
			rate = int(le.Uint32(b[i+4:]))
			if le.Uint16(b[i:]) != 1 || le.Uint16(b[i+14:]) != 16 || ch < 1 || ch > 2 || (rate != 12000 && rate != 24000 && rate != 48000) {
				return nil, errf("仅支持 12/24/48 kHz, 16-bit PCM, 1 或 2 声道")
			}
		}
		if id == "data" && rate > 0 {
			step := ch * rate / 12000
			out := make([]int16, n/2/step)
			for k := range out {
				sum := 0
				for j := 0; j < step; j++ {
					sum += int(int16(le.Uint16(b[i+(k*step+j)*2:])))
				}
				out[k] = int16(sum / step)
			}
			return out, nil
		}
		i += n + n%2
	}
	return nil, errf("WAV 数据不完整")
}

type RX struct {
	SNR  int
	DT   float64
	Hz   int
	Text string
}

func parseDecodes(out string) []RX {
	var a []RX
	seen := map[string]bool{}
	for _, s := range strings.Split(out, "\n") {
		f := strings.Fields(s)
		if len(f) < 6 || (len(f[0]) != 6 && len(f[0]) != 4) || (len(f[4]) != 1 && f[4] != "$*") {
			continue
		}
		sn, e := strconv.Atoi(f[1])
		if e != nil || sn < -35 || sn > 99 {
			continue
		}
		dt, e := strconv.ParseFloat(f[2], 64)
		if e != nil || math.IsNaN(dt) || math.Abs(dt) > 1.4 {
			continue
		}
		hz, e := strconv.Atoi(f[3])
		if e != nil || hz < 0 || hz > 5500 {
			continue
		}
		if strings.Contains(s, "?") {
			continue
		}
		fields := f[5:]
		if len(fields) > 3 && regexp.MustCompile(`^a[0-9]+$`).MatchString(fields[len(fields)-1]) {
			fields = fields[:len(fields)-1]
		}
		msg := strings.Join(fields, " ")
		if !seen[msg] {
			a = append(a, RX{sn, dt, hz, msg})
			seen[msg] = true
		}
	}
	return a
}
func wsprRows(out string, dial int) []RX {
	var a []RX
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 7 || len(f[0]) != 4 {
			continue
		}
		mhz, e := strconv.ParseFloat(f[3], 64)
		if e != nil {
			continue
		}
		dt, e := strconv.ParseFloat(f[2], 64)
		if e != nil {
			continue
		}
		a = append(a, RX{atoi(f[1]), dt, int(math.Round(mhz*1e6)) - dial, strings.Join(f[5:], " ")})
	}
	return a
}
func decode(ctx context.Context, m Mode, x []int16, t time.Time, dial int) (string, error) {
	if m.Flag == "" {
		return "", errf("不支持此解码模式")
	}
	n := int(m.Seconds * 12000)
	if len(x) < n/2 {
		return "", errf("音频长度不足，%s 需要 %.1f 秒的时隙", m.Name, m.Seconds)
	}
	pc := make([]int16, n)
	copy(pc, x)
	dir, e := os.MkdirTemp(home, ".rx-*")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(dir)
	name := t.UTC().Format("060102_150405") + ".wav"
	if m.Seconds >= 60 {
		name = t.UTC().Format("060102_1504") + ".wav"
	}
	if e = os.WriteFile(filepath.Join(dir, name), wave(pc), 0600); e != nil {
		return "", e
	}
	args := []string{m.Flag, "-p", sf("%g", m.Seconds), "-w", "0", "-d", "2", name}
	prog := "jt9"
	if m.Name == "WSPR" {
		prog = "wsprd"
		args = []string{"-f", sf("%.6f", float64(dial)/1e6), name}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := command(ctx, prog, args...)
	cmd.Dir = dir
	b, e := cmd.CombinedOutput()
	if e != nil {
		return "", errf("%s %w %s", prog, e, clean(string(b)))
	}
	return strings.TrimSpace(string(b)), nil
}

var safeMsg = regexp.MustCompile(`^[A-Z0-9][A-Z0-9 +\-]{2,36}$`)
var data77 = regexp.MustCompile(`(?m)^([01]{77})\r?$`)
var tones79 = regexp.MustCompile(`3140652 [0-7]{29} 3140652 [0-7]{29} 3140652`)

func encode(ctx context.Context, m Mode, msg string, hz, level int) ([]int16, error) {
	if !m.tx() || !safeMsg.MatchString(msg) || hz < 200 || hz > 3000 || level < 1 || level > 100 {
		return nil, errf("无效的标准报文或音频设置")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	b, e := command(ctx, "ft8code", msg).CombinedOutput()
	if e != nil {
		return nil, errf("ft8code %w", e)
	}
	parts := strings.Split(string(b), "\n")
	if len(parts) < 4 || len(parts[2]) < 79 || strings.TrimSpace(parts[2][42:79]) != msg || !strings.Contains(parts[2], "Standard msg") {
		return nil, errf("拒绝非标准或回译不符的报文 %q", msg)
	}
	var tones []int
	if m.Name == "FT8" {
		for _, v := range tones79.Find(b) {
			if v != ' ' {
				tones = append(tones, int(v-'0'))
			}
		}
		if len(tones) != 79 {
			return nil, errf("FT8 符号解析失败")
		}
	} else {
		bits := data77.FindSubmatch(b)
		if len(bits) < 2 {
			return nil, errf("FT4 格式错误")
		}
		tones = ft4tones(bits[1])
	}
	return modulate(tones, hz, level), nil
}

// FT4 whitening and forward error correction, following WSJT-X genft4 and encode174_91.
func ft4tones(data []byte) []int {
	rows := strings.Fields(constants)
	var bits [174]int
	crc := 0
	for i := 0; i < 82; i++ {
		if i < 77 {
			bits[i] = int(data[i] ^ rows[83][i])
		}
		fb := (crc >> 13) ^ bits[i]
		crc = (crc << 1) & 16383
		if fb != 0 {
			crc ^= 0x2757
		}
	}
	for i := 0; i < 14; i++ {
		bits[77+i] = (crc >> (13 - i)) & 1
	}
	for j, row := range rows[:83] {
		for i := 0; i < 91; i++ {
			v := strings.IndexByte("0123456789abcdef", row[i/4])
			bits[91+j] ^= bits[i] & ((v >> (3 - i%4)) & 1)
		}
	}
	a := []int{}
	sync := [][]int{{0, 1, 3, 2}, {1, 0, 2, 3}, {2, 3, 1, 0}, {3, 2, 0, 1}}
	for j := 0; j < 3; j++ {
		a = append(a, sync[j]...)
		for k := 0; k < 29; k++ {
			i := 58*j + 2*k
			v := bits[i]*2 + bits[i+1]
			a = append(a, v^(v>>1))
		}
	}
	return append(a, sync[3]...)
}

// Gaussian frequency shaping. The first FT8 symbol starts 500 ms after UTC slot start.
func modulate(tones []int, hz, level int) []int16 {
	ns, bt, ramp := 1920, 2., 240
	ft4 := len(tones) == 103
	if ft4 {
		ns = 576
		bt = 1
		ramp = ns
	}
	pulse := make([]float64, 3*ns)
	k := math.Pi * math.Sqrt(2/math.Log(2)) * bt
	for i := range pulse {
		t := float64(i+1)/float64(ns) - 1.5
		pulse[i] = (math.Erf(k*(t+.5)) - math.Erf(k*(t-.5))) / 2
	}
	df := make([]float64, (len(tones)+2)*ns)
	for i, v := range tones {
		for j, p := range pulse {
			df[i*ns+j] += p * float64(v)
		}
	}
	if !ft4 {
		for j := 0; j < 2*ns; j++ {
			df[j] += pulse[j+ns] * float64(tones[0])
			df[len(tones)*ns+j] += pulse[j] * float64(tones[len(tones)-1])
		}
		df = df[ns : len(df)-ns]
	}
	out := make([]int16, len(df))
	phase := 0.
	for i, v := range df {
		a := float64(level) * 327.6
		edge := min(i, len(df)-1-i)
		if edge < ramp {
			a *= .5 - .5*math.Cos(math.Pi*float64(edge)/float64(ramp))
		}
		out[i] = int16(a * math.Sin(phase))
		phase += 2 * math.Pi * (float64(hz)/12000 + v/float64(ns))
	}
	return out
}
func loopback(ctx context.Context, m Mode, msg string) error {
	w, e := encode(ctx, m, msg, 1500, 25)
	if e != nil {
		return e
	}
	samples := make([]int16, int(m.Seconds*12000))
	copy(samples[m.offset():], w)
	out, e := decode(ctx, m, samples, time.Now(), 14074000)
	if e != nil {
		return e
	}
	for _, r := range parseDecodes(out) {
		if r.Text == msg {
			print("PASS", m.Name, "PCM → WSJT-X", r.Text, r.Hz, "Hz")
			return nil
		}
	}
	return errf("%s 回环解码未匹配 %q\n%s", m.Name, msg, out)
}
