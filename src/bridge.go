package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"net"
	"strings"
	"time"
)

// WSJT-X Network/NetworkMessage.hpp. Qt big-endian QDataStream, datagrams only from localhost.
type packet struct {
	buf []byte
	ok  bool
}

func (p *packet) take(n int) []byte {
	if n < 0 || len(p.buf) < n {
		p.ok = false
		return nil
	}
	v := p.buf[:n]
	p.buf = p.buf[n:]
	return v
}
func (p *packet) u8() byte {
	if b := p.take(1); b != nil {
		return b[0]
	}
	return 0
}
func (p *packet) u32() uint32 {
	if b := p.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}
func (p *packet) u64() uint64 {
	if b := p.take(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}
func (p *packet) str() string {
	n := p.u32()
	if n == 0xffffffff {
		return ""
	}
	return string(p.take(int(n)))
}

type datagram struct {
	kind, schema   uint32
	id, mode, text string
	freq           int
	tx             bool
	rx             RX
	fresh          bool
}

func unpackUDP(data []byte) (d datagram, ok bool) {
	p := packet{data, true}
	if p.u32() != 0xadbccbda {
		return d, false
	}
	d.schema = p.u32()
	if d.schema < 2 || d.schema > 3 {
		return d, false
	}
	d.kind = p.u32()
	d.id = p.str()
	if !p.ok || len(d.id) > 200 || d.id == "" {
		return d, false
	}
	switch d.kind {
	case 0:
	case 1:
		d.freq = int(p.u64())
		d.mode = p.str()
		p.str()
		p.str()
		p.str()
		p.u8()
		d.tx = p.u8() != 0
	case 2, 10:
		d.fresh = p.u8() != 0
		p.u32()
		d.rx.SNR = int(int32(p.u32()))
		d.rx.DT = math.Float64frombits(p.u64())
		if d.kind == 2 {
			d.rx.Hz = int(p.u32())
			d.mode = p.str()
			d.rx.Text = clean(p.str())
			if len(p.buf) > 0 && p.u8() != 0 {
				d.fresh = false
			}
		} else {
			d.freq = int(p.u64())
			p.u32()
			d.mode = "WSPR"
			d.rx.Text = clean(sf("%s %s %d dBm", p.str(), p.str(), p.u32()))
		}
		if len(p.buf) > 0 && p.u8() != 0 {
			d.fresh = false
		}
	case 12:
		adif := p.str()
		up := strings.ToUpper(adif)
		if i := strings.Index(up, "<EOH>"); i >= 0 {
			if i+5 > len(adif) {
				return d, false
			}
			adif = adif[i+5:]
		}
		d.text = strings.TrimSpace(adif)
		if !callTag.MatchString(d.text) || !strings.HasSuffix(strings.ToUpper(d.text), "<EOR>") {
			return d, false
		}
	default:
		return d, false
	}
	return d, p.ok
}
func haltPacket(d datagram) []byte {
	var b bytes.Buffer
	for _, x := range []uint32{0xadbccbda, d.schema, 8, uint32(len(d.id))} {
		binary.Write(&b, binary.BigEndian, x)
	}
	b.WriteString(d.id)
	b.WriteByte(0)
	return b.Bytes()
}
func bridge(ctx context.Context, c Config, port int) error {
	if port < 1024 || port > 65535 {
		return errf("UDP 端口范围 1024–65535")
	}
	conn, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if e != nil {
		return e
	}
	defer conn.Close()
	event("UDP %s | 等待 WSJT-X / JTDX | 仅监听、日志和手动停发", addr(port))
	var peer *net.UDPAddr
	var latest datagram
	var lastLog string
	var dial int
	var buf [65535]byte
	for ctx.Err() == nil {
		conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		n, a, e := conn.ReadFromUDP(buf[:])
		if ne, ok := e.(net.Error); ok && ne.Timeout() {
			continue
		}
		if e != nil {
			return e
		}
		d, ok := unpackUDP(buf[:n])
		if !ok {
			continue
		}
		if peer != nil && (peer.String() != a.String() || d.id != latest.id) {
			continue
		}
		if peer == nil {
			peer = a
			event("连接 %s", d.id)
		}
		latest = d
		switch d.kind {
		case 1:
			dial = d.freq
			uiRadio(d.freq, d.mode, d.tx)
			event("%s  %d Hz  %s  TX=%t", d.id, d.freq, d.mode, d.tx)
		case 2, 10:
			label := "RX"
			if !d.fresh {
				label = "REPLAY / LOW"
			}
			if d.kind == 10 {
				if dial > 0 {
					d.rx.Hz = d.freq - dial
				} else {
					d.rx.Text = sf("%d Hz %s", d.freq, d.rx.Text)
				}
			}
			uiActivity([]RX{d.rx}, true)
			event("%s  %s %+d dB %d Hz %s", label, d.mode, d.rx.SNR, d.rx.Hz, d.rx.Text)
		case 12:
			if d.text != lastLog {
				if e = appendADIF("bridge.adi", d.text); e != nil {
					return e
				}
				lastLog = d.text
				event("ADIF → bridge.adi")
			}
		}
	}
	if peer != nil && exists(path("STOP")) {
		if _, e = conn.WriteToUDP(haltPacket(latest), peer); e != nil {
			return e
		}
		event("已发送 Halt Tx 请求，请核实对端状态")
	}
	return nil
}
