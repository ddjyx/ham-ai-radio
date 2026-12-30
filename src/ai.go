package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

func selectAI(ctx context.Context, c Config, opts []Choice) (int, error) {
	if c.Provider == "local" {
		best := -1
		for i := range opts {
			if best < 0 || opts[i].Score > opts[best].Score {
				best = i
			}
		}
		if best < 0 && c.AutoCQ {
			return -2, nil
		}
		return best, nil
	}
	m, ok := c.Models[c.Provider]
	if !ok || m.URL == "" || m.Name == "" {
		return -1, errf("请设置模型 URL 和 Name")
	}
	u, e := url.Parse(m.URL)
	if e != nil || u.User != nil || u.Host == "" || u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		return -1, errf("请使用 HTTPS 或本机模型")
	}
	key := os.Getenv(m.KeyEnv)
	if m.KeyEnv != "" && key == "" {
		return -1, errf("未设置环境变量 %s", m.KeyEnv)
	}
	if len(opts) > 32 {
		opts = opts[:32]
	}
	data, _ := json.Marshal(opts)
	prompt := `Rank decoded amateur radio stations. Return only a decimal zero-based array index, or -1 to skip if uncertain. For no candidates, return -2 to call CQ or -1 to stay silent. Prefer higher Score (operator preferences), new entities, reliable paths and longer distances. No other text. Candidates: ` + string(data)
	body := map[string]any{"model": m.Name, "messages": []map[string]string{{"role": "user", "content": prompt}}}
	if c.Provider == "claude" {
		body["max_tokens"] = 32
	}
	b, _ := json.Marshal(body)
	req, e := http.NewRequestWithContext(ctx, "POST", m.URL, bytes.NewReader(b))
	if e != nil {
		return -1, e
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Provider == "claude" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return -1, errf("模型连接失败或超时")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return -1, errf("模型 HTTP %d", res.StatusCode)
	}
	var reply struct {
		Choices []struct{ Message struct{ Content string } }
		Content []struct{ Text string }
	}
	if e = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply); e != nil {
		return -1, errf("模型响应不是预期格式")
	}
	ans := ""
	if len(reply.Choices) > 0 {
		ans = reply.Choices[0].Message.Content
	} else if len(reply.Content) > 0 {
		ans = reply.Content[0].Text
	}
	ans = strings.TrimSpace(ans)
	idx := atoi(ans)
	if ans == "-2" && len(opts) == 0 && c.AutoCQ {
		return -2, nil
	}
	if sf("%d", idx) != ans || idx < -1 || idx >= len(opts) {
		return -1, errf("模型返回了无效的目标编号")
	}
	return idx, nil
}
func aiCLI(ctx context.Context, c Config, args []string) error {
	if len(args) == 0 || args[0] == "list" {
		keys := []string{"local"}
		for k := range c.Models {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			m := c.Models[k]
			sel := " "
			if k == c.Provider {
				sel = "*"
			}
			if k == "local" {
				m.Name = "离线规则评分（不调用大模型）"
			}
			print(sel, k, m.Name, m.KeyEnv)
		}
		return nil
	}
	if len(args) == 2 && args[0] == "use" {
		id := args[1]
		if _, ok := c.Models[id]; !ok && id != "local" {
			return errf("未知模型")
		}
		c.Provider = id
		return save(c)
	}
	if args[0] == "test" {
		i, e := selectAI(ctx, c, []Choice{{Call: "K1ABC", Score: 246, NewCall: true, NewEntity: true, SNR: -6}, {Call: "W9XYZ", Score: 20, SNR: -20}})
		if e == nil {
			print(c.Provider, "演示候选序号", i)
		}
		return e
	}
	return errf("ai list | ai use NAME | ai test")
}
