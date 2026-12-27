package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/msg"
)

// apiClient 经本机 API 操作正在运行的 rsagent。
type apiClient struct {
	cfg   *config.Config
	paths config.Paths
	base  string
	http  *http.Client
}

var errAPIDown = errors.New("rsagent is not running")

func (c *cli) client() (*apiClient, error) {
	paths := config.ResolvePaths(c.o.DataDir)
	cfg, _, err := config.Load(paths.ConfigFile)
	if err != nil {
		return nil, err
	}
	return &apiClient{
		cfg:   cfg,
		paths: paths,
		base:  "http://" + cmp.Or(c.o.Listen, net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.ConsolePort()))),
		http:  &http.Client{Timeout: 90 * time.Second},
	}, nil
}

func (c *apiClient) call(method, path string, body any) (json.RawMessage, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errAPIDown
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		e := &apiError{status: resp.StatusCode}
		_ = json.Unmarshal(data, e)
		return nil, e
	}
	return data, nil
}

// do 发出请求并把结果解析到 out。
func (c *apiClient) do(method, path string, body, out any) error {
	data, err := c.call(method, path, body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// apiError 是 API 返回的错误。
type apiError struct {
	status int
	Text   string `json:"error"` // 以 rsagent 当前的语言写成，LuCI 直接显示
	msg.Payload
}

func (e *apiError) Error() string { return cmp.Or(e.Text, fmt.Sprintf("HTTP %d", e.status)) }

// english 是命令行显示的内容；没有代码的错误只有现成的文字。
func (e *apiError) english() string {
	if e.Code == "" {
		return e.Error()
	}
	if e.Detail == "" {
		return e.In("en")
	}
	return e.In("en") + ": " + e.Detail
}
