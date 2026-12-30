package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var callRE = regexp.MustCompile(`^[A-Z0-9]?[A-Z][0-9][A-Z]{1,3}$|^[A-Z][0-9][0-9][A-Z]{1,3}$`)
var gridRE = regexp.MustCompile(`^[A-R]{2}[0-9]{2}$`)
var reportRE = regexp.MustCompile(`^R?[+-][0-9]{2}$`)
var callTag = regexp.MustCompile(`(?i)<call:[0-9]+(?::[a-z])?>([A-Z0-9/]+)`)

type Country struct{ ID, Name string }
type Book struct {
	prefix, exact    map[string]Country
	worked, entities map[string]bool
	count            int
}

func newBook() (*Book, error) {
	b := &Book{map[string]Country{}, map[string]Country{}, map[string]bool{}, map[string]bool{}, 0}
	data, e := os.ReadFile(filepath.Join(engine, "cty.dat"))
	if e != nil {
		return nil, e
	}
	var ent Country
	for _, line := range strings.Split(string(data), "\n") {
		if a := strings.Split(line, ":"); len(a) >= 9 {
			ent = Country{strings.TrimSpace(a[7]), strings.TrimSpace(a[0])}
			continue
		}
		if strings.HasPrefix(ent.ID, "*") || ent.ID == "" {
			continue
		}
		for _, s := range strings.Split(strings.TrimSpace(line), ",") {
			s = strings.TrimSpace(s)
			if i := strings.IndexAny(s, "([<{~;"); i >= 0 {
				s = s[:i]
			}
			if s == "" {
				continue
			}
			if strings.HasPrefix(s, "=") {
				b.exact[s[1:]] = ent
			} else {
				b.prefix[s] = ent
			}
		}
	}
	for _, name := range []string{"history.adi", "log.adi", "bridge.adi"} {
		a, e := os.ReadFile(path(name))
		if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		for _, m := range callTag.FindAllSubmatch(a, -1) {
			b.add(norm(string(m[1])))
		}
	}
	return b, nil
}
func (b *Book) entity(s string) Country {
	if e, ok := b.exact[s]; ok {
		return e
	}
	for i := len(s); i > 0; i-- {
		if e, ok := b.prefix[s[:i]]; ok {
			return e
		}
	}
	return Country{}
}
func (b *Book) add(call string) {
	b.count++
	b.worked[call] = true
	if id := b.entity(call).ID; id != "" {
		b.entities[id] = true
	}
}
func coords(g string) (float64, float64) {
	return (float64(g[1]-'A')*10 + float64(g[3]-'0') - 89.5) * math.Pi / 180, (float64(g[0]-'A')*20 + float64(g[2]-'0')*2 - 179) * math.Pi / 180
}
func km(a, b string) int {
	if !gridRE.MatchString(a) || !gridRE.MatchString(b) {
		return 0
	}
	x, y := coords(a)
	z, w := coords(b)
	return int(math.Acos(min(1, max(-1, math.Sin(x)*math.Sin(z)+math.Cos(x)*math.Cos(z)*math.Cos(y-w)))) * 6371)
}

type Choice struct {
	Call, Grid, Entity string
	KM, SNR, Score     int
	NewCall, NewEntity bool
	hz                 int
}
type Session struct {
	C                                       Config
	B                                       *Book
	Target, Locator, Sent, Rec, Last, Phase string
	Tries, Offset, OtherHz                  int
	Start                                   time.Time
	Cooling                                 map[string]time.Time
}

func (s *Session) choices(all []RX, response bool) []Choice {
	var a []Choice
	c := s.C
	for _, d := range all {
		f := strings.Fields(d.Text)
		if len(f) != 3 || f[1] == c.Call || !callRE.MatchString(f[1]) || !gridRE.MatchString(f[2]) || f[2] == "RR73" {
			continue
		}
		if response && f[0] != c.Call || !response && f[0] != "CQ" {
			continue
		}
		dx := f[1]
		if c.SkipWorked && s.B.worked[dx] || time.Now().Before(s.Cooling[dx]) {
			continue
		}
		e := s.B.entity(dx)
		dist := km(c.Grid, f[2])
		v := Choice{dx, f[2], e.Name, dist, d.SNR, 30 + min(20, d.SNR), !s.B.worked[dx], e.ID != "" && !s.B.entities[e.ID], d.Hz}
		if v.NewEntity && c.NewDXCC {
			v.Score += 120
		}
		if v.NewCall {
			v.Score += 50
		}
		if c.PreferDX {
			v.Score += dist / 220
		}
		for _, id := range c.Preferred {
			if norm(id) != "" && (norm(id) == norm(e.Name) || norm(id) == e.ID) {
				v.Score += 300
				break
			}
		}
		a = append(a, v)
	}
	return a
}
func rpt(db int) string { return sf("%+03d", min(30, max(-30, db))) }
func (s *Session) clear() {
	if s.Target != "" {
		if s.Cooling == nil {
			s.Cooling = map[string]time.Time{}
		}
		s.Cooling[s.Target] = time.Now().Add(5 * time.Minute)
	}
	s.Target = ""
	s.Locator = ""
	s.Sent = ""
	s.Rec = ""
	s.Phase = ""
	s.Tries = 0
	s.Last = ""
	s.Offset = 0
}
func (s *Session) send(body, phase string) string {
	s.Last = s.Target + " " + s.C.Call + " " + body
	s.Phase = phase
	s.Tries = 0
	return s.Last
}
func (s *Session) retry() string {
	if s.Tries >= s.C.Retries {
		s.clear()
		return ""
	}
	s.Tries++
	return s.Last
}

// Only valid directed frames can advance the exchange. "done" is committed after a successful final TX.
func (s *Session) step(ctx context.Context, all []RX) (string, error) {
	if s.Phase == "done" {
		return "", errf("QSO 尚未入账")
	}
	if s.Target != "" {
		for _, r := range all {
			f := strings.Fields(r.Text)
			if len(f) != 3 || f[0] != s.C.Call || f[1] != s.Target {
				continue
			}
			x := f[2]
			s.OtherHz = r.Hz
			if s.Phase == "report" && reportRE.MatchString(x) && !strings.HasPrefix(x, "R") {
				s.Sent = rpt(r.SNR)
				s.Rec = x
				return s.send("R"+s.Sent, "ack"), nil
			}
			if s.Phase == "rreport" && reportRE.MatchString(x) && strings.HasPrefix(x, "R") {
				s.Rec = x[1:]
				return s.send("RR73", "done"), nil
			}
			if s.Phase == "ack" && (x == "RR73" || x == "RRR" || x == "73") {
				return s.send("73", "done"), nil
			}
		}
		return s.retry(), nil
	}
	answering := s.Phase == "cq"
	a := s.choices(all, answering)
	if !s.C.AnswerCQ && !answering {
		a = nil
	}
	if len(a) == 0 && answering {
		return s.retry(), nil
	}
	if len(a) == 0 && !s.C.AutoCQ {
		return "", nil
	}
	pick, e := selectAI(ctx, s.C, a)
	if e != nil {
		return "", e
	}
	if pick < 0 {
		if pick != -2 || len(a) > 0 || !s.C.AutoCQ {
			return "", nil
		}
		s.Phase = "cq"
		s.Last = "CQ " + s.C.Call + " " + s.C.Grid
		return s.Last, nil
	}
	p := a[pick]
	s.Target = p.Call
	s.Locator = p.Grid
	s.OtherHz = p.hz
	s.Start = time.Now().UTC()
	if answering {
		s.Sent = rpt(p.SNR)
		return s.send(s.Sent, "rreport"), nil
	}
	return s.send(s.C.Grid, "report"), nil
}
func field(key, v string) string {
	if v == "" {
		return ""
	}
	return sf("<%s:%d>%s ", key, len(v), v)
}
func appendADIF(name, line string) error {
	f, e := os.OpenFile(path(name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if st, e := f.Stat(); e == nil && st.Size() == 0 {
		line = "HAM-AI Radio <ADIF_VER:5>3.1.4 <EOH>\r\n" + line
	}
	if _, e = fmt.Fprint(f, line+"\r\n"); e != nil {
		return e
	}
	return f.Sync()
}
func (s *Session) commit(hz int) error {
	if s.Phase != "done" || s.Rec == "" || s.Sent == "" {
		return errf("通联未完成")
	}
	d := time.Now().UTC()
	line := field("CALL", s.Target) + field("STATION_CALLSIGN", s.C.Call) + field("MY_GRIDSQUARE", s.C.Grid) + field("GRIDSQUARE", s.Locator) + field("QSO_DATE", s.Start.Format("20060102")) + field("TIME_ON", s.Start.Format("150405")) + field("QSO_DATE_OFF", d.Format("20060102")) + field("TIME_OFF", d.Format("150405"))
	if s.C.Mode == "FT4" {
		line += field("MODE", "MFSK") + field("SUBMODE", "FT4")
	} else {
		line += field("MODE", s.C.Mode)
	}
	line += field("FREQ", sf("%.6f", float64(hz+s.Offset)/1e6)) + field("RST_SENT", s.Sent) + field("RST_RCVD", s.Rec) + field("TX_PWR", sf("%d", s.C.PowerW)) + "<EOR>"
	if e := appendADIF("log.adi", line); e != nil {
		return e
	}
	s.B.add(s.Target)
	s.clear()
	return nil
}
func propagation(a []RX, grid string) string {
	if len(a) == 0 {
		return "本时隙未解码到有效信号"
	}
	sum, far, n := 0, 0, 0
	for _, r := range a {
		sum += r.SNR
		f := strings.Fields(r.Text)
		if len(f) == 3 && f[0] == "CQ" {
			n++
			if f[2] != "RR73" {
				far = max(far, km(grid, f[2]))
			}
		}
	}
	return sf("%d 解码 / %d CQ / 平均 %+d dB / 最远网格约 %d km", len(a), n, sum/len(a), far)
}
